"""core/linked_servers.py - further media servers an account has linked.

The server somebody signs in to says who they are in Beacon; linked ones
only add their music (docs/plans/multi-server.md). Their logins are kept
here, per account, so that a server linked in one browser is there on the
phone too: Jellyfin's and Plex's access token, Subsonic's salted token
query. Never a password, and never sent back to a client.

In plain text, with the file readable by its owner only. connect has to use
them unattended, so a key to decrypt them would have to lie next to them.

The linked clients hang on the main client (`media.linked`), reached through
the ids of their songs (media/server_ids.py).
"""

import asyncio
import hashlib
import logging
import os
import secrets
from dataclasses import asdict, dataclass, field
from urllib.parse import urlsplit

import httpx

from core import (
    accounts,
    cast_permissions,
    login_tries,
    media_gate,
    media_login,
    server_link,
)
from core.accounts import normalize_server_url
from core.client_id import jellyfin_login_device
from core.session import SessionState, registry
from media import (
    JellyfinClient,
    PlexClient,
    SubsonicClient,
    resolve_account,
    server_ids,
    server_type_name,
)
from media.jellyfin import (
    authenticate_by_name,
    authenticate_with_quick_connect,
    check_quick_connect_authenticated,
    initiate_quick_connect,
)
from media.login_errors import (
    REASON_ACCESS_NEEDS_HTTPS,
    REASON_FORBIDDEN,
    REASON_INVALID_URL,
    REASON_QUICK_CONNECT_DISABLED,
    REASON_REJECTED,
    REASON_UNEXPECTED_RESPONSE,
    LoginFailed,
    login_failed,
)
from media.plex import login_behind_server_token

logger = logging.getLogger("connect.linked_servers")

SERVER_TYPES = ("subsonic", "jellyfin", "plex")
MAX_SERVERS = 10
MAX_NAME = 60

Account = tuple[str, str, str]


class LinkRefused(Exception):
    """`reason` is what the app has a text for."""

    def __init__(self, reason: str):
        super().__init__(reason)
        self.reason = reason


@dataclass
class LinkedServer:
    key: str
    name: str
    server_type: str
    url: str
    credential: str
    username: str = ""
    user_id: str = ""
    machine_identifier: str = ""
    access: dict | None = None
    is_admin: bool = False
    software: str = ""
    #: When the account moved its marks from here into Beacon's own library
    #: (Unix milliseconds), 0 before: its plays are counted there since.
    moved_in: int = 0
    #: "ok", "unreachable" or "sign_in"; not stored.
    state: str = field(default="ok", compare=False)

    def public(self) -> dict:
        """What the app gets to see."""
        return {
            "key": self.key,
            "name": self.name,
            "server_type": self.server_type,
            "url": self.url,
            "username": self.username,
            "is_admin": self.is_admin,
            "software": self.software,
            "has_access": bool(self.access),
            "moved_in": self.moved_in,
            "state": self.state,
        }


# ── storage ──────────────────────────────────────────────────────────────────


def account_of(session: SessionState) -> Account | None:
    """The account /config verified, None for one without a confirmed name
    (Plex before plex.tv has said it): its servers could be anybody's."""
    if not session.authenticated or not session.account_username:
        return None
    return (session.account_server_type, session.account_server_url, session.account_username)


def _account_key(account: Account) -> str:
    server_type, server_url, username = account
    return f"{server_type}|{normalize_server_url(server_url)}|{username.casefold()}"


def _entries(data: dict) -> list[dict]:
    servers = data.get("linked_servers")
    return [s for s in servers if isinstance(s, dict)] if isinstance(servers, list) else []


def stored_all() -> list[list[dict]]:
    """Every account's added servers as stored: for a question about the
    installation, not one to act on."""
    return [_entries(document.read()) for document in accounts.all_secrets()]


def _entry(stored: dict) -> LinkedServer:
    return LinkedServer(**{k: v for k, v in stored.items() if k in LinkedServer.__annotations__})


def stored_for(account: Account) -> list[LinkedServer]:
    try:
        return [_entry(stored) for stored in _entries(accounts.secrets(*account).read())]
    except TypeError as e:
        logger.warning(f"[linked-servers] Load failed: {e}")
        return []


def _change(account: Account, change) -> None:
    """Applies `change` to the account's list. Raises when that cannot be
    stored."""

    def apply(data: dict) -> None:
        servers = change([_entry(stored) for stored in _entries(data)])
        if servers:
            data["identity"] = accounts.identity(*account)
            data["linked_servers"] = [
                {k: v for k, v in asdict(server).items() if k != "state"} for server in servers
            ]
        else:
            data.pop("linked_servers", None)

    accounts.secrets(*account).update(apply, must_save=True)


def mark_moved_in(account: Account, key: str, at: int) -> None:
    """Notes that the account moved from server `key` into its own library."""

    def change(servers: list[LinkedServer]) -> list[LinkedServer]:
        for server in servers:
            if server.key == key:
                server.moved_in = at
        return servers

    _change(account, change)
    _attach_everywhere(account)


# ── what the operator allows ─────────────────────────────────────────────────


def _allowed_addresses() -> set[str]:
    raw = os.getenv("LINKED_SERVER_URLS", "")
    return {normalize_server_url(url) for url in raw.split(",") if url.strip()}


def _only_named_servers() -> bool:
    """SERVER_LOCK promises one server only, unless the operator names more."""
    return media_login.server_locked()


def linking_allowed() -> bool:
    return not _only_named_servers() or bool(_allowed_addresses())


def _address_allowed(url: str) -> bool:
    return not _only_named_servers() or normalize_server_url(url) in _allowed_addresses()


# ── the paired server's list ─────────────────────────────────────────────────


def shared_list(account: Account) -> list[dict]:
    """What a paired desktop learns about the account's linked servers: where
    they are, the key their songs go by in the shared history, and whether
    there is a login page or a certificate to get past first."""
    return [
        {
            "key": server.key,
            "name": server.name,
            "server_type": server.server_type,
            "url": server.url,
            "username": server.username,
            # "beacon" for another Beacon's library, which a desktop signs in
            # to with a sign-in of its own rather than the account password.
            "software": server.software,
            "has_access": bool(server.access),
            "moved_in": server.moved_in,
        }
        for server in stored_for(account)
        if _address_allowed(server.url)
    ]


def _offered(account: Account, known: set[str]) -> list[LinkedServer]:
    """The servers of the Beacon server this desktop is paired with that
    nobody has signed in to here yet."""
    main = normalize_server_url(account[1])
    return [
        LinkedServer(**{k: v for k, v in entry.items() if k != "has_access"}, credential="")
        for entry in server_link.linked_servers_of(account)
        if entry["key"] not in known
        and entry["server_type"] in SERVER_TYPES
        and server_ids.server_of(server_ids.join(entry["key"], "1")) == entry["key"]
        and normalize_server_url(entry["url"]) != main
        and _address_allowed(entry["url"])
    ]


def offered(session: SessionState) -> list[dict]:
    account = account_of(session)
    if account is None:
        return []
    known = {server.key for server in stored_for(account)}
    guarded = {e["key"] for e in server_link.linked_servers_of(account) if e.get("has_access")}
    return [
        {**server.public(), "has_access": server.key in guarded}
        for server in _offered(account, known)
    ]


def _entry_to_sign_in(account: Account, key: str) -> LinkedServer | None:
    """The linked or offered server `key`."""
    stored = stored_for(account)
    candidates = [*stored, *_offered(account, {server.key for server in stored})]
    return next((server for server in candidates if server.key == key), None)


# ── clients ──────────────────────────────────────────────────────────────────


def build(server: LinkedServer):
    """The client for a linked server. Always through a gate of its own
    (core/media_gate.py), and never with the operator's internal address,
    which leads to the main server."""
    inside = media_gate.address_for(server.url, media_gate.linked_access(server.access))
    if server.server_type == "plex":
        client = PlexClient(
            server.url,
            token=server.credential,
            internal_url=inside,
            machine_identifier=server.machine_identifier,
        )
    elif server.server_type == "jellyfin":
        client = JellyfinClient(
            server.url, token=server.credential, user_id=server.user_id, internal_url=inside
        )
    else:
        client = SubsonicClient(server.url, credential=server.credential, internal_url=inside)
        client.server_software = server.software
    client.access = media_gate.linked_access(server.access)
    client.link = server
    # As /config files an account: Plex by the server's id.
    plex_id = server.machine_identifier if server.server_type == "plex" else ""
    address = f"plex://{plex_id}" if plex_id else server.url
    client.account = (server.server_type, address, server.username)
    return client


def _unchanged(client, server: LinkedServer) -> bool:
    """Whether `client` still leads to `server`. Its gate is asked for too:
    one nobody used for long has been dropped."""
    inside = media_gate.address_for(server.url, media_gate.linked_access(server.access))
    return client.link == server and client.internal_url == inside


def attach(media, account: Account, previous=None) -> None:
    """Says whose client `media`, the main one, is, and hangs the account's
    linked servers on it. Asks none of them anything, so a dead one cannot
    hold up a login. What was known about their state on `previous`, the
    client before this one, is kept. Nothing is built anew for an unchanged
    server, so this can run per request."""
    media.account = account
    if not all(account):
        return
    before = getattr(previous or media, "linked", {})
    linked = {}
    for server in stored_for(account):
        if not _address_allowed(server.url):
            continue
        known = before.get(server.key)
        if known is not None:
            server.state = known.link.state
            if _unchanged(known, server):
                linked[server.key] = known
                continue
        linked[server.key] = build(server)
    media.linked = linked


def _attach_everywhere(account: Account) -> None:
    wanted = _account_key(account)
    for session in registry.all():
        current = account_of(session)
        if current is not None and _account_key(current) == wanted:
            attach(session.media, current)


# ── linking ──────────────────────────────────────────────────────────────────

# What each server type answers without a login, and that names it.
_PUBLIC_PATH = {
    "subsonic": "/rest/ping.view",
    "jellyfin": "/System/Info/Public",
    "plex": "/identity",
}
_MAX_REDIRECTS = 3


def _checked_url(url: str) -> str:
    cleaned = url.strip().rstrip("/")
    try:
        parts = urlsplit(cleaned)
        valid = parts.scheme in ("http", "https") and bool(parts.hostname) and parts.port != 0
    except ValueError:
        valid = False
    if not valid or parts.query or parts.fragment or parts.username:
        raise LoginFailed(REASON_INVALID_URL, "address of a linked server")
    return cleaned


def _settled(server_type: str, url: str) -> str:
    """Where `url` leads on its own host, usually from http to https. Asked
    without the login: afterwards nothing follows a redirect with it."""
    path = _PUBLIC_PATH[server_type]
    current = url
    try:
        with httpx.Client(timeout=5, follow_redirects=False) as client:
            for _ in range(_MAX_REDIRECTS):
                response = client.get(current + path)
                if not response.has_redirect_location:
                    return current
                target = response.url.join(response.headers["location"])
                base = str(target.copy_with(query=None, fragment=None))
                if target.host != urlsplit(url).hostname or not base.endswith(path):
                    return current
                current = base.removesuffix(path)
    except (httpx.HTTPError, httpx.InvalidURL):
        # The login itself says what is wrong with the address.
        return current
    return current


async def _identity(media) -> str:
    """What names the server whichever way it is reached. A Subsonic server
    has nothing of the kind, so its address has to do."""
    kind = server_type_name(media)
    if kind == "subsonic":
        return normalize_server_url(media_gate.source_address(media))
    if kind == "plex":
        from media import plex_bridge

        identity = await plex_bridge.machine_identifier(media)
    else:
        info = await asyncio.to_thread(media._get, "/System/Info/Public")
        identity = str(info.get("Id") or "")
    if not identity:
        raise LoginFailed(REASON_UNEXPECTED_RESPONSE, "the server does not say its id")
    return identity


def _key_for(server_type: str, identity: str) -> str:
    """The same on every device and after linking anew: it ends up in the
    play history, in queues and in the shared cover cache."""
    return hashlib.sha256(f"{server_type}|{identity}".encode()).hexdigest()[:10]


async def _is_main(main, server: LinkedServer, identity: str) -> bool:
    if server_type_name(main) != server.server_type:
        return False
    if server.server_type == "subsonic":
        own = {normalize_server_url(main.base_url), normalize_server_url(main.internal_url)}
        return identity in own
    try:
        return await _identity(main) == identity
    except Exception as e:
        logger.warning(f"[linked-servers] The main server does not say its id: {e}")
        return normalize_server_url(main.base_url) == normalize_server_url(server.url)


def _jellyfin_device(account: Account, replaces: str) -> str:
    """Jellyfin's DeviceId to sign in under. Signing in again takes the place
    of the last time. One linked anew may turn out to be linked already, and
    must not have ended that login by then."""
    return jellyfin_login_device("linked", *account, replaces or secrets.token_hex(16))


async def _exchange_password(server: LinkedServer, password: str, client: str, device: str) -> None:
    """Jellyfin's password for a token. Through the server's own gate like
    everything after it, so the password stays with that one address."""
    address = media_gate.address_for(server.url, media_gate.linked_access(server.access))
    try:
        login = await asyncio.to_thread(
            login_tries.guarded,
            lambda: authenticate_by_name(address, server.username, password, device),
            client,
            "jellyfin",
            server.url,
            server.username,
            password,
        )
    except Exception as e:
        raise login_failed(e) from e
    login_tries.issued("jellyfin", server.url, login["token"])
    server.credential, server.user_id = login["token"], login["user_id"]


async def _prepare(account: Account, server: LinkedServer, replaces: str) -> None:
    """Settles where `server` is and what gets past a login page in front of
    it, before anything is sent there."""
    if server.server_type not in SERVER_TYPES:
        raise LoginFailed(REASON_INVALID_URL, "unknown server type")
    server.url = _checked_url(server.url)
    if not linking_allowed() or not _address_allowed(server.url):
        raise LinkRefused("not_allowed")
    old = None
    if replaces:
        old = await asyncio.to_thread(_entry_to_sign_in, account, replaces)
        if old is None:
            raise LinkRefused("unknown_server")
        if old.server_type != server.server_type:
            raise LinkRefused("other_server")
    if server.access:
        server.access = await asyncio.to_thread(media_gate.checked_access, server.access)
    server.url = await asyncio.to_thread(_settled, server.server_type, server.url)
    if not _address_allowed(server.url):
        raise LinkRefused("not_allowed")
    # The app never gets the access back, so it cannot send it again. Only to
    # where it was entered for: another address could be anybody's.
    if (
        old is not None
        and not server.access
        and media_gate.origin_of(old.url) == media_gate.origin_of(server.url)
    ):
        server.access = old.access
    if server.access and not media_login.may_carry_access(server.url):
        raise LoginFailed(REASON_ACCESS_NEEDS_HTTPS, "address of a linked server")


def _confirmed(session: SessionState) -> Account:
    account = account_of(session)
    if account is None:
        raise LinkRefused("account_unconfirmed")
    return account


async def start_quick_connect(session: SessionState, server: LinkedServer, replaces: str) -> dict:
    """Jellyfin's code to approve elsewhere. Not the login page's route, which
    knows neither the stored access nor what SERVER_LOCK allows here."""
    account = _confirmed(session)
    await _prepare(account, server, replaces)
    address = media_gate.address_for(server.url, media_gate.linked_access(server.access))
    device = _jellyfin_device(account, replaces)
    try:
        return await asyncio.to_thread(initiate_quick_connect, address, device)
    except Exception as e:
        failed = login_failed(e)
        # What Jellyfin answers with Quick Connect switched off.
        if failed.reason in (REASON_REJECTED, REASON_FORBIDDEN):
            raise LoginFailed(REASON_QUICK_CONNECT_DISABLED, str(e)) from e
        raise failed from e


async def quick_connect_login(
    session: SessionState, server: LinkedServer, replaces: str, secret: str
) -> dict | None:
    """The login once the code has been approved, None until then."""
    await _prepare(_confirmed(session), server, replaces)
    address = media_gate.address_for(server.url, media_gate.linked_access(server.access))
    try:
        if not await asyncio.to_thread(check_quick_connect_authenticated, address, secret):
            return None
        login = await asyncio.to_thread(authenticate_with_quick_connect, address, secret)
    except Exception as e:
        raise login_failed(e) from e
    login_tries.issued("jellyfin", server.url, login["token"])
    return login


async def _remember_plex_account(server: LinkedServer, server_id: str, account_token: str) -> None:
    """What /config does after a PIN login (routes/devices.py): a server token
    does not name its account, plex.tv does. Moving in needs the name to
    know whose of Beacon's own data on that server it may take."""
    try:
        login = await asyncio.to_thread(login_behind_server_token, account_token, server.credential)
    except Exception as e:
        logger.warning(f"[linked-servers] Could not confirm the Plex account at plex.tv: {e}")
        return
    if login and login.username and server_id == f"plex://{login.machine_identifier}":
        await asyncio.to_thread(
            cast_permissions.remember_plex_account,
            server.credential,
            server_id,
            login.username,
            login.owned,
        )


async def link(
    session: SessionState,
    server: LinkedServer,
    replaces: str = "",
    password: str = "",
    plex_account_token: str = "",
    *,
    asked_by: str,
) -> LinkedServer:
    """Checks the login and keeps the server for the session's account.
    `replaces` is the key of one signed in to again, or of one the paired
    server offers, which it keeps: its address may be another one here, and
    the key is in the history by then.
    `password` is for Jellyfin, which gives out a token for it, and
    `plex_account_token` for Plex, which is not kept either. `asked_by`
    is the address of who asks, for the limit on wrong passwords."""
    account = _confirmed(session)
    await _prepare(account, server, replaces)

    if password and server.server_type == "jellyfin":
        await _exchange_password(server, password, asked_by, _jellyfin_device(account, replaces))
    client = build(server)
    await asyncio.to_thread(
        login_tries.guarded,
        client.ping,
        asked_by,
        server.server_type,
        server.url,
        # Not server.username, which the request may say anything in.
        login_tries.subsonic_user(server.credential) if server.server_type == "subsonic" else "",
        server.credential,
    )
    try:
        identity = await _identity(client)
    except Exception as e:
        raise login_failed(e) from e
    key = _key_for(server.server_type, identity)
    if await _is_main(session.media, server, identity):
        raise LinkRefused("main_server")

    known = {entry.key: entry for entry in await asyncio.to_thread(stored_for, account)}
    old = known.get(key)
    if replaces:
        old = await asyncio.to_thread(_entry_to_sign_in, account, replaces)
        if old is None:
            raise LinkRefused("unknown_server")
        same = old.server_type == server.server_type and (
            key == replaces or server.server_type == "subsonic"
        )
        if not same or (key != replaces and key in known):
            raise LinkRefused("other_server")
        key = replaces
    elif key in known:
        raise LinkRefused("already_linked")
    if key not in known and len(known) >= MAX_SERVERS:
        raise LinkRefused("too_many")

    try:
        who = await resolve_account(client, server.username)
        server.username = who.username or server.username
        server.is_admin = who.is_admin
        if who.server_id and plex_account_token:
            await _remember_plex_account(server, who.server_id, plex_account_token)
    except Exception as e:
        # Only the scan button hangs on it.
        logger.info(f"[linked-servers] The server does not say who signed in: {e}")
    server.key = key
    server.software = getattr(client, "server_software", "")
    # Signing in again, or here to one the paired server has, keeps it.
    server.moved_in = old.moved_in if old else 0
    server.name = server.name.strip()[:MAX_NAME] or (
        old.name if old else urlsplit(server.url).hostname or server.server_type
    )

    def replace(servers: list[LinkedServer]) -> list[LinkedServer]:
        if any(entry.key == key for entry in servers):
            return [server if entry.key == key else entry for entry in servers]
        return [*servers, server]

    await asyncio.to_thread(_change, account, replace)
    stored = known.get(key)
    if stored is not None and stored.credential != server.credential:
        await asyncio.to_thread(sign_out_of_beacon, stored)
    server.state = "ok"
    _attach_everywhere(account)
    # What was attached before carried its old state over.
    for other in registry.all():
        attached = getattr(other.media, "linked", {}).get(key)
        if attached is not None and account_of(other) == account:
            attached.link.state = "ok"
    logger.info(f"[linked-servers] Linked a {server.server_type} server ({key})")
    return server


async def rename(session: SessionState, key: str, name: str) -> None:
    account = account_of(session)
    name = name.strip()[:MAX_NAME]
    if account is None or not name:
        raise LinkRefused("unknown_server")

    def change(servers: list[LinkedServer]) -> list[LinkedServer]:
        found = [entry for entry in servers if entry.key == key]
        if not found:
            raise LinkRefused("unknown_server")
        found[0].name = name
        return servers

    await asyncio.to_thread(_change, account, change)
    _attach_everywhere(account)


def sign_out_of_beacon(server: LinkedServer) -> None:
    """Another Beacon's library gave the link a sign-in password of its own,
    listed there under the account's sign-ins: revoked once the link no
    longer uses it, or failed to be made with it. Only for one stored here
    or just made, never one the paired server lends. A library that cannot
    be reached keeps it until revoked there."""
    if server.software != "beacon":
        return
    try:
        response = build(server).own_library_request("POST", "sign-out")
        if response.status_code != 200:
            raise RuntimeError(f"HTTP {response.status_code}")
    except Exception as e:
        logger.info(f"[linked-servers] The sign-in at {server.key} was not revoked: {e}")


async def unlink(session: SessionState, key: str) -> None:
    account = account_of(session)
    if account is None:
        raise LinkRefused("unknown_server")
    stored = next(
        (entry for entry in await asyncio.to_thread(stored_for, account) if entry.key == key),
        None,
    )
    await asyncio.to_thread(
        _change, account, lambda servers: [entry for entry in servers if entry.key != key]
    )
    _attach_everywhere(account)
    if stored is not None:
        await asyncio.to_thread(sign_out_of_beacon, stored)


def listed(session: SessionState) -> list[dict]:
    """The session's linked servers, those the operator no longer allows
    left out."""
    linked = getattr(session.media, "linked", {})
    account = account_of(session)
    # A move made on the paired server counts here too.
    paired = {
        entry["key"]: entry.get("moved_in", 0)
        for entry in (server_link.linked_servers_of(account) if account else [])
    }
    return [
        {**public, "moved_in": max(public["moved_in"], paired.get(public["key"], 0))}
        for public in (client.link.public() for client in linked.values())
    ]
