"""routes/devices.py — /config, /health, /device-stop

Discovery lives in routes/discovery.py, volume in routes/volume.py, and
/join + /claim in routes/join.py — split out since this file used to mix all
of it together.
"""

import asyncio
import hashlib
import itertools
import logging
import os
from urllib.parse import parse_qs, urlsplit

from fastapi import APIRouter, Depends, Header, HTTPException, Query
from pydantic import BaseModel

from core import (
    account_settings,
    allowed_servers,
    auth,
    cast_permissions,
    client_cert,
    linked_servers,
    login_access,
    login_addresses,
    login_tries,
    media_login,
    radio_history,
    session_keys,
)
from core.accounts import normalize_server_url
from core.auth import require_token
from core.cast_position import resync_position_periodically
from core.claims import claims
from core.ffmpeg import ffmpeg_available
from core.radio_position import RadioPositionTracker
from core.session import (
    SessionState,
    build_status_dict,
    current_reconnect_args,
    get_session,
    registry,
    require_authenticated_session,
)
from core.state import delivery_class_for, first_radio_position_delivery, radio_dispatch_url
from delivery import (
    AirPlayDelivery,
    BaseDelivery,
    ChromecastDelivery,
    DeliveryManager,
    DlnaDelivery,
    SonosDelivery,
)
from delivery.sonos import halt_if_possible
from media import (
    MediaClient,
    PlexClient,
    ResolvedAccount,
    login_target,
    resolve_account,
    server_type_name,
)
from media.login_errors import (
    NO_VERDICT,
    REASON_INVALID_URL,
    REASON_OTHER_ACCOUNT,
    REASON_PLEX_UNCONFIRMED,
    REASON_REJECTED,
    REASON_SERVER_NOT_ALLOWED,
    REASON_UNREACHABLE,
    LoginFailed,
    login_failed,
)
from media.plex import login_behind_server_token
from routes.login_servers import sign_out_refused

logger = logging.getLogger("connect.devices")
router = APIRouter(dependencies=[Depends(require_token)])

# When SERVER_LOCK=true, /config's url must match one of these (mirrors the
# frontend's own server-lock — see src/renderer/features/action-required/
# utils/server-lock.ts's normalizeServerUrl) — otherwise a caller who knows
# the shared CONNECT_TOKEN could hand /config a *different*, real media
# server's valid credentials and still reach this deployment's LAN devices.
# Left unenforced if SERVER_URL isn't set, so it can't accidentally lock
# everyone out on a deployment that hasn't been given one.
_SERVER_LOCK = media_login.server_locked()
_LOCKED_URLS = media_login.locked_urls()
# What /health hands the login screen to skip asking for a server URL at all
# once SERVER_LOCK is on (see ServerLoginView.vue).
_LOCKED_LOGIN_URL = os.getenv("SERVER_URL", "")
# What kind of server SERVER_LOCK points at — only meaningful together with
# _LOCKED_LOGIN_URL above. Defaults to "subsonic" for backwards compatibility
# with deployments that lock a server without setting this (all of them,
# before Jellyfin support existed).
_LOCKED_SERVER_TYPE = os.getenv("SERVER_TYPE", "subsonic").strip().lower()


class ConfigRequest(BaseModel):
    credential: str
    url: str
    # "subsonic" (covers Navidrome) or "jellyfin". Defaults to subsonic for
    # backwards compatibility with older clients that don't send a type.
    server_type: str = "subsonic"
    # Jellyfin requires the user GUID for item lookups; ignored for Subsonic.
    user_id: str = ""
    # Plex's playlist writes need the *server's* clientIdentifier (from
    # list_resources()/the server picker, not the account) to build a
    # server://{machineIdentifier}/... item URI — see media/plex_bridge.py's
    # _playlist_item_uri(). Ignored for Subsonic/Jellyfin.
    machine_identifier: str = ""
    # Shown to other sessions as "in use by {username}" for claimed devices.
    username: str = ""
    # Plex only, and only on the /config right after a PIN login: the
    # account token, which is what can name the account behind the server
    # token (see _resolve_plex_name()). Never stored.
    plex_account_token: str = ""
    # Where connect should reach the server instead of `url`, entered on the
    # login page (core/login_addresses.py). None leaves the account's choice
    # as it is, which is what a reload or another device sends; "" removes it.
    internal_url: str | None = None
    # What gets past a login page in front of the server: entered on the login
    # page, or opened with this device's key or the account's password
    # (core/login_access.py). The password comes along only for this.
    access: dict | None = None
    access_key: str = ""
    password: str = ""


async def _resolve_plex_name(
    media: PlexClient, account: ResolvedAccount, req: ConfigRequest
) -> ResolvedAccount:
    """Fills in the account name Plex's server token cannot give. Right after
    a PIN login the frontend sends the account token along; plex.tv says
    whose the server token is and for which server, and that is remembered
    (core/cast_permissions.py) so a later /config with only the server
    token - a reload, a restart - still knows. Anything that fails leaves
    the name empty, which the cast rules treat as "not listed"."""
    server_id = account.server_id or (
        f"plex://{req.machine_identifier}" if req.machine_identifier else ""
    )
    name, owned = "", None
    if req.plex_account_token:
        try:
            login = await asyncio.to_thread(
                login_behind_server_token, req.plex_account_token, media.token
            )
        except Exception as e:
            logger.warning(f"[config] Could not confirm the Plex account at plex.tv: {e}")
            login = None
        if login and login.username:
            name, owned = login.username, login.owned
            # Not what the server at that address calls itself.
            server_id = f"plex://{login.machine_identifier}"
            await asyncio.to_thread(
                cast_permissions.remember_plex_account, media.token, server_id, name, owned
            )
    if not name:
        name = await asyncio.to_thread(cast_permissions.known_plex_account, media.token, server_id)
        owned = await asyncio.to_thread(cast_permissions.owns_plex_server, media.token, server_id)
    if auth.HOSTED and account.is_admin and name and owned is None:
        # Remembered before plex.tv was asked about this. The server at that
        # address says administrator, but anybody can choose the address.
        raise LoginFailed(REASON_PLEX_UNCONFIRMED, req.url)
    return account._replace(
        username=name,
        verified=bool(name),
        server_id=server_id,
        is_admin=account.is_admin and (owned is True or (owned is None and not auth.HOSTED)),
    )


def _clean_internal_url(internal_url: str, url: str) -> str:
    """As it is stored: "" for none, which the login address itself is too."""
    cleaned = internal_url.strip().rstrip("/")
    if not cleaned or cleaned == url.rstrip("/"):
        return ""
    try:
        parts = urlsplit(cleaned)
        # .port raises for one out of range.
        valid = parts.scheme in ("http", "https") and bool(parts.hostname) and parts.port != 0
    except ValueError:
        valid = False
    if not valid or parts.query or parts.fragment:
        raise LoginFailed(REASON_INVALID_URL, cleaned, internal=True)
    return cleaned


def _login_name(account: ResolvedAccount | None, req: ConfigRequest) -> str:
    """The name the login address confirmed. A Subsonic server that cannot
    say it (no getUser.view) has still accepted the one in the login."""
    if account and account.username:
        return account.username
    if req.server_type.lower() == "subsonic":
        return _subsonic_param(req, "u")
    return ""


def _subsonic_param(req: ConfigRequest, name: str) -> str:
    return parse_qs(req.credential).get(name, [""])[0]


def _account_name(login_name: str, req: ConfigRequest) -> str:
    """The name to file this login's things under. As the frontend spells it
    where that is the confirmed name; a name nobody confirmed counts only in
    the desktop app, whose one user it can only be."""
    if login_name:
        same = req.username.casefold() == login_name.casefold()
        return req.username if same else login_name
    return "" if auth.HOSTED else req.username


def _login_password(req: ConfigRequest) -> str:
    """The password sent along, if it is the one in the login. Jellyfin's
    login is a token by now, and routes/jellyfin_auth.py saw the password."""
    if req.server_type.lower() != "subsonic" or not req.password:
        return ""
    salted = f"{req.password}{_subsonic_param(req, 's')}".encode()
    return req.password if hashlib.md5(salted).hexdigest() == _subsonic_param(req, "t") else ""


async def _check_access_login(media, account: ResolvedAccount | None, req: ConfigRequest) -> str:
    """A Subsonic server can take the user from the login page in front of it
    and check no password. It then signs in whoever the access belongs to,
    which has to be who was typed in, and any password would do.

    Returns the password to seal a newly entered access with. Only one that
    was checked: with a typo in it, no other device could open the access. ""
    leaves it to this device's key."""
    typed = _subsonic_param(req, "u")
    named = bool(account and account.username)
    if named and account.username.casefold() != typed.casefold():
        raise LoginFailed(REASON_OTHER_ACCOUNT, account.username)
    if named and req.access is None:
        return ""
    password = _login_password(req)
    try:
        if await asyncio.to_thread(media.checks_password):
            return password
    except Exception as e:
        raise login_failed(e) from e
    if not named:
        raise LoginFailed(REASON_OTHER_ACCOUNT)
    if not password or media.server_software != "navidrome":
        return ""
    # The login of Navidrome's web page checks it even then.
    try:
        token = await asyncio.to_thread(media.navidrome_login, typed, password)
    except Exception as e:
        logger.info(f"[config] Navidrome could not check the password: {e}")
        return ""
    if token is None:
        raise LoginFailed(REASON_REJECTED, "Navidrome's own login")
    return password


async def _who_signed_in(
    media, req: ConfigRequest, client: str
) -> tuple[ResolvedAccount | None, bool]:
    """The account behind the login as the login address reports it, and
    whether that address was reached. If it was not, a login it confirmed
    before still counts for an account with an internal address; the caller
    then has to get in there. Raises LoginFailed for anything else."""
    server_type = req.server_type.lower()
    try:
        # Verify the credential actually authenticates before trusting it — the
        # shared CONNECT_TOKEN only proves "this request came through our nginx",
        # not that the caller is a legitimate media-server user (see
        # core/session.py's require_authenticated_session).
        await asyncio.to_thread(
            login_tries.guarded,
            media.ping,
            client,
            server_type,
            req.url,
            _subsonic_param(req, "u") if server_type == "subsonic" else "",
            req.credential,
        )
    except LoginFailed as e:
        known = None
        # An access just entered has to work, whatever was confirmed before.
        if media_login.takes_own_internal_url(server_type) and req.access is None:
            if e.reason in NO_VERDICT:
                known = await asyncio.to_thread(
                    login_addresses.confirmed_login, server_type, req.url, req.credential
                )
            elif e.reason == REASON_REJECTED:
                await asyncio.to_thread(
                    login_addresses.forget_login, server_type, req.url, req.credential
                )
        if known is None:
            logger.warning(f"[config] Rejected — {server_type} server at {req.url}: {e.reason}")
            raise
        logger.info(f"[config] {req.url} not reached ({e.reason}), login confirmed earlier")
        return ResolvedAccount(known[0], known[1], True), False

    # Ask the server who this credential actually belongs to, rather than
    # trusting the request body's `username` (see
    # docs/plans/cast-permissions.md). A failure here is not fatal to the login:
    # browsing and local playback don't need it, and cast permission
    # enforcement treats an unresolved account as "not listed" rather than
    # as an open door (core/cast_permissions.py's is_allowed()).
    try:
        # Never `req.username`: a server may tell an administrator about
        # anybody, and the login would become theirs.
        asked = _subsonic_param(req, "u") if server_type == "subsonic" else req.username
        account = await resolve_account(media, asked)
    except Exception as e:
        logger.warning(f"[config] Could not resolve the account for {req.url}: {e}")
        account = None
    if isinstance(media, PlexClient):
        account = await _resolve_plex_name(media, account or ResolvedAccount("", False, False), req)
    return account, True


async def _at_internal_address(media, internal_url: str, required: bool) -> MediaClient:
    """The client that fetches the music from `internal_url`. An address that
    does not work is an error if it was just entered or nothing else is left;
    otherwise the login address takes over until the next sign-in."""
    inside = media_login.client_for(media_login.capture(media), internal_url)
    try:
        await asyncio.to_thread(inside.ping)
    except LoginFailed as e:
        logger.warning(f"[config] Internal address {internal_url} not usable: {e.reason}")
        if required:
            raise LoginFailed(e.reason, e.detail, internal=True) from e
        return media
    return inside


def _take_over_settings(identity: tuple[str, str, str], server: str, typed: str) -> None:
    """Up to 2.1 the settings lay under the name as typed, also where the
    server calls the account something else. Not if that is somebody's real
    name: anything can be typed."""
    server_type, url, name = identity
    known = cast_permissions.known_accounts(server_type.lower(), server)
    if typed.casefold() in (known_name.casefold() for known_name in known):
        return
    # max@example.org or EXAMPLE\max for max.
    if name.casefold() not in (typed.split("@")[0].casefold(), typed.split("\\")[-1].casefold()):
        return
    settings = account_settings.load(server_type, url, typed)
    if not settings or account_settings.load(*identity):
        return
    try:
        account_settings.save(*identity, settings)
    except OSError:
        pass  # Logged there. The settings start over, the login is fine.


# Counts /config calls, see SessionState.config_seq.
_config_calls = itertools.count(1)


@router.post("/config")
async def configure(req: ConfigRequest, client: str = Depends(login_tries.client_address)):
    """Verifies a login against its media server and hands out the key to the
    account's session, which every other route wants to see."""
    # Claimed before anything slow below, see SessionState.config_seq.
    seq = next(_config_calls)
    # Whatever else it says it is, it is asked as a Subsonic server.
    server_type = req.server_type.lower()
    if server_type not in ("jellyfin", "plex"):
        server_type = "subsonic"
    # Everything below has to judge it as the same one.
    req.server_type = server_type
    if server_type == "subsonic" and len(parse_qs(req.credential).get("u", [])) > 1:
        # Which of them the server checks is anybody's guess.
        raise LoginFailed(REASON_REJECTED, "more than one user name")
    if _SERVER_LOCK and _LOCKED_URLS and req.url.rstrip("/") not in _LOCKED_URLS:
        logger.warning(f"[config] Rejected — url outside SERVER_LOCK allow-list: {req.url}")
        raise HTTPException(
            status_code=403,
            detail="Server URL does not match the locked server for this deployment",
        )

    if _SERVER_LOCK and req.internal_url:
        logger.warning("[config] Rejected — SERVER_LOCK allows no internal address of one's own")
        raise HTTPException(
            status_code=403, detail="This deployment does not allow an internal address"
        )
    if _SERVER_LOCK and req.access:
        logger.warning("[config] Rejected — SERVER_LOCK allows no access of one's own")
        raise HTTPException(
            status_code=403, detail="This deployment does not allow an access of one's own"
        )
    await asyncio.to_thread(allowed_servers.check, server_type, req.url)
    # The own library is reached where it runs, by everyone.
    own_internal_url = media_login.takes_own_internal_url(
        server_type
    ) and not media_login.is_own_library_url(req.url)
    # None: keep what the account has chosen before.
    entered = None
    if own_internal_url and req.internal_url is not None:
        entered = _clean_internal_url(req.internal_url, req.url)
    if not media_login.is_own_library_url(req.url):
        await asyncio.to_thread(login_target.check, req.url)
    if entered:
        await asyncio.to_thread(login_target.check, entered, True)

    access, access_key = await asyncio.to_thread(
        media_login.access_for,
        server_type,
        req.url,
        _login_name(None, req),
        req.access,
        req.access_key,
        _login_password(req),
    )

    # Asked at the login address, who it is included. An internal address
    # the account chose only comes in below, after that.
    media = media_login.build_client(
        server_type,
        req.url,
        req.credential,
        req.user_id,
        req.machine_identifier,
        access=access,
    )

    account, reached = await _who_signed_in(media, req, client)
    sealing_password = ""
    if access and reached and server_type == "subsonic":
        sealing_password = await _check_access_login(media, account, req)
    resolved = getattr(media, "resolved_url", "") or ""

    login_name = _login_name(account, req)
    name = _account_name(login_name, req)
    server_url = (account.server_id if account else "") or req.url
    first_admin = await asyncio.to_thread(
        allowed_servers.admit,
        server_type,
        server_url,
        req.url,
        # A Subsonic or Jellyfin server is its address.
        server_type != "plex" or bool(account and account.verified),
        bool(account and account.is_admin),
    )
    if first_admin:
        # Before anything below can fail: nobody is first a second time.
        await sign_out_refused()
    signed_in_with = media
    internal_url = ""
    if own_internal_url:
        stored = await asyncio.to_thread(login_addresses.chosen, server_type, req.url, login_name)
        internal_url = stored if entered is None else entered
        if internal_url:
            media = await _at_internal_address(
                media, internal_url, required=internal_url != stored or not reached
            )
        elif not reached:
            # Just removed, with nothing else to reach the server at.
            raise LoginFailed(REASON_UNREACHABLE, req.url)

    session = await registry.get_or_create(
        session_keys.session_id_for(
            server_type, normalize_server_url(server_url), login_name, req.credential
        )
    )
    if reached:
        await asyncio.to_thread(
            login_tries.keep, server_type, req.url, req.credential, session.session_id
        )
    if account and account.username:
        linked_to = (server_type_name(media), account.server_id or req.url, account.username)
        await asyncio.to_thread(linked_servers.attach, media, linked_to, session.media)
    else:
        # Good enough for the radio stations kept here, the only thing that
        # goes by it, not for the linked servers' logins. Logins that send no
        # name either share one list per server.
        media.account = (server_type_name(media), server_url, name)

    key = session_keys.key_for(session.session_id, req.credential)
    if session.config_seq > seq:
        logger.info(
            f"[config] Superseded by a newer /config call for this session — "
            f"discarding this one's result ({req.url})"
        )
        registry.let_in(key, session, signed_in_with)
        return {"status": "ok", "session": key}

    session.config_seq = seq
    session.media = media
    session.authenticated = True
    registry.let_in(key, session, signed_in_with)
    # Issued for the previous login, which may have been someone else.
    session.navidrome_token = ""
    session.account_server_type = server_type_name(media)
    session.account_server_url = server_url
    session.account_username = account.username if account else ""
    session.account_is_admin = bool(account and account.is_admin)
    session.account_role_known = account is not None
    session.settings_identity = (req.server_type, req.url, name) if name else None
    # The verified name when there is one, so "in use by" shows the real account.
    session.display_name = (account.username if account else "") or name
    if not await asyncio.to_thread(
        allowed_servers.may_stay, server_type, server_url, req.url, session.account_username
    ):
        # Removed, or somebody else's was the first, while this one was asked.
        registry.sign_out(session)
        raise LoginFailed(REASON_SERVER_NOT_ALLOWED, req.url)
    if session.settings_identity:
        asked_as = (server_type, normalize_server_url(req.url), req.username)
        session.settings_identities[asked_as] = session.settings_identity
    if name and req.username and req.username != name:
        await asyncio.to_thread(
            _take_over_settings, session.settings_identity, session.account_server_url, req.username
        )
    await asyncio.to_thread(
        radio_history.carry_over,
        session.session_id,
        req.server_type,
        req.url,
        [identity for identity in (login_name and req.user_id, name) if identity],
    )
    # Remember the verified account for the cast-permissions picker: it is
    # the one account list that works across every server type (see
    # core/cast_permissions.py's known_accounts). Off the event loop — it
    # reads and rewrites a JSON file.
    if account and account.username:
        await asyncio.to_thread(
            cast_permissions.record_account,
            session.account_server_type,
            session.account_server_url,
            account.username,
        )

    if own_internal_url:
        await asyncio.to_thread(
            login_addresses.choose, server_type, req.url, login_name, internal_url
        )
        if reached:
            await asyncio.to_thread(
                login_addresses.remember_login,
                server_type,
                req.url,
                login_name,
                req.credential,
                session.account_is_admin,
            )

    if access and not access_key and login_name:
        access_key = await asyncio.to_thread(
            login_access.store, server_type, req.url, login_name, sealing_password, access
        )

    if server_type == "jellyfin":
        logger.info(
            f"[config] Jellyfin configured & verified: {req.url} "
            f"(internal: {media.internal_url}, user_id: {req.user_id or 'missing'})"
        )
    elif server_type == "plex":
        logger.info(f"[config] Plex configured & verified: {req.url}")
    else:
        logger.info(
            f"[config] Subsonic configured & verified: {req.url} (internal: {media.internal_url})"
        )

    # Where the verification request actually landed, if that isn't what was
    # typed — a login given as http:// against a server that redirects to
    # https:// verifies fine (every client here follows redirects, see
    # media/http_client.py) and then pays a 301 on every request for the rest
    # of the session. The frontend adopts this so later requests go straight
    # to the address that answered. Only reported when it genuinely differs
    # and only for clients that can tell us (see SubsonicClient._get); an
    # internal-URL override deliberately reports nothing, since that address
    # is ours to reach, not necessarily the browser's.
    answer = {"status": "ok", "session": key}
    if resolved and resolved != req.url.rstrip("/"):
        logger.info(f"[config] Login URL {req.url} actually resolves to {resolved}")
        answer["resolved_url"] = resolved
    # The account's choice, so the next sign-in on this device can show it.
    if internal_url:
        answer["internal_url"] = internal_url
    if access_key:
        answer["access_key"] = access_key
    return answer


@router.post("/sign-out", dependencies=[Depends(require_authenticated_session)])
async def sign_out(
    x_connect_session: str | None = Header(default=None), session: str | None = Query(default=None)
) -> dict:
    """This login only; a device with the very same one signs in again by
    itself. What is playing on speakers plays on."""
    registry.forget_key(x_connect_session or session or "")
    return {"status": "ok"}


@router.get("/health")
async def health(session: SessionState = Depends(get_session)):
    return {
        "ffmpeg": ffmpeg_available(),
        "navidrome_configured": bool(session.media.base_url),
        # Reachable pre-login (get_session doesn't require authenticated=True)
        # — ServerLoginView.vue checks this before rendering, so a
        # SERVER_LOCK=true deployment never shows a URL field/server-type
        # picker for a server the user isn't actually free to change anyway.
        "server_lock": (
            {"url": _LOCKED_LOGIN_URL, "server_type": _LOCKED_SERVER_TYPE}
            if _SERVER_LOCK and _LOCKED_LOGIN_URL
            else None
        ),
        # Beacon's own library, when it runs beside connect: a fourth kind of
        # server on the login page, at this address (127.0.0.1, not shown).
        "own_library_url": media_login.own_library_url() or None,
        # Whether it may ask for a client certificate.
        "own_certificate": not media_login.server_locked() and not client_cert.configured(),
        # The account's role as the login address reports it. Asking through
        # /rest would ask the internal address, which the account chose.
        "session_is_admin": (
            session.account_is_admin
            if session.authenticated and session.account_role_known
            else None
        ),
        # What the *currently authenticated* session is actually talking to
        # — distinct from server_lock above (a login-screen hint that exists
        # even pre-auth, and only set at all for a locked deployment). Lets
        # the frontend gate Navidrome/Jellyfin-specific UI correctly even in
        # an unlocked, multi-server deployment (see services/capabilities.ts).
        "session_server_type": (server_type_name(session.media) if session.authenticated else None),
        # Which Subsonic server it is ("navidrome"), for the features only
        # one of them has. Empty where the server does not say.
        "session_server_software": (
            getattr(session.media, "server_software", "") if session.authenticated else None
        ),
        # Signed in to the library beside connect rather than another
        # Beacon's: only then is this Beacon where that library is managed.
        "session_library_beside": (
            session.authenticated and media_login.is_own_library_url(session.account_server_url)
        ),
    }


async def _group_followers_of(
    coordinator_dev, remaining: list[BaseDelivery]
) -> list[tuple[SonosDelivery, object]]:
    """The Sonos deliveries in `remaining` that are actually grouped behind
    `coordinator_dev`, paired with their resolved SoCo device.

    Stopping a Sonos coordinator silences everything grouped behind it, so
    those speakers have to be unjoined and re-dispatched first (see
    /device-stop). Every other Sonos has its own independent stream and must
    be left alone: a speaker not in this group is its own coordinator, and
    restarting it is an audible gap on a device the user never touched.

    A device whose group can't be read is counted as a follower — that is
    the conservative half of the trade: a redundant restart is a stutter, a
    missed one is a speaker that goes quiet and stays quiet.
    """

    def _follows(rem_dev) -> bool:
        try:
            group = rem_dev.group
            if group is None or group.coordinator is None:
                return False
            return group.coordinator.uid == coordinator_dev.uid
        except Exception as ex:
            logger.warning(
                f"[device-stop] Could not read {getattr(rem_dev, 'player_name', '?')}'s group "
                f"({ex}) — treating it as a follower"
            )
            return True

    followers: list[tuple[SonosDelivery, object]] = []
    for rem in remaining:
        if not isinstance(rem, SonosDelivery):
            continue
        try:
            rem_dev = await asyncio.to_thread(rem._get_device)
        except Exception as ex:
            logger.warning(f"[device-stop] Could not resolve follower {rem.target}: {ex}")
            continue
        if await asyncio.to_thread(_follows, rem_dev):
            followers.append((rem, rem_dev))
    return followers


async def _stop_sonos(
    name: str, matched: BaseDelivery | None, remaining: list[BaseDelivery]
) -> tuple[bool, str | None]:
    """Stop one Sonos without taking the rest of its group down with it.
    See _stop_one() for what it returns."""
    # Resolved through the delivery's own cache (delivery/sonos.py's
    # _cached_device()) rather than a fresh discovery: a full SSDP sweep
    # here blocks a worker thread for the whole discovery timeout while the
    # handler holds play_lock, so every /play, /pause and /seek on this
    # session waits it out — right in the middle of a device switch, which
    # is exactly when the frontend fires them. See
    # SonosDelivery._get_device()'s own docstring for the multicast cost
    # this cache exists to avoid.
    stopped = matched if isinstance(matched, SonosDelivery) else SonosDelivery(name)
    try:
        target_dev = await asyncio.to_thread(stopped._get_device)
    except Exception as ex:
        logger.warning(f"[device-stop] Sonos '{name}' not found on network: {ex}")
        return False, None

    is_coord = await asyncio.to_thread(lambda: target_dev.is_coordinator)
    logger.debug(f"[device-stop] {name} is_coordinator={is_coord}")

    # Only the devices actually following *this* coordinator — a standalone
    # Sonos is its own coordinator, so `is_coord and remaining` alone was
    # true whenever any second Sonos was still active, and each of those got
    # unjoined and re-dispatched even though it was playing its own
    # independent stream. That is an audible restart on a speaker the user
    # never touched, and it is what made switching between two Sonos
    # speakers stutter.
    followers = await _group_followers_of(target_dev, remaining) if is_coord and remaining else []

    need_restart = False
    if followers:
        logger.info(f"[device-stop] Ungrouping {len(followers)} follower(s) …")
        for rem, rem_dev in followers:
            try:
                await asyncio.to_thread(rem_dev.unjoin)
                logger.debug(f"[device-stop] {rem.target} ungrouped")
            except Exception as ex:
                logger.warning(f"[device-stop] unjoin {rem.target}: {ex}")
        await asyncio.sleep(0.3)
        need_restart = True
    elif not is_coord:
        await asyncio.to_thread(target_dev.unjoin)
        await asyncio.sleep(0.1)

    try:
        await asyncio.to_thread(halt_if_possible, target_dev.stop)
    except Exception as e:
        logger.exception(f"[device-stop] {name}")
        return need_restart, str(e)
    logger.info(f"[device-stop] {name} stopped")
    return need_restart, None


async def _stop_one(
    device_type: str, name: str, matched: BaseDelivery | None, remaining: list[BaseDelivery]
) -> tuple[bool, str | None]:
    """Stop the one device. Returns whether the remaining devices need the
    stream dispatched again, and the error if the stop failed - the two
    together, since a Sonos coordinator that refuses to stop has already
    split its followers off, and they still need their stream back."""
    try:
        if device_type == "sonos":
            return await _stop_sonos(name, matched, remaining)
        if device_type == "chromecast":
            await ChromecastDelivery(name).stop()
        elif device_type == "dlna":
            await DlnaDelivery(name).stop()
        else:
            await (matched or AirPlayDelivery(name)).stop()
    except Exception as e:
        logger.exception(f"[device-stop] {name}")
        return False, str(e)
    return False, None


async def _end_playback_without_devices(session: SessionState) -> None:
    """The last device is gone."""
    st = session.state
    st.is_streaming = False
    st.active_delivery = None
    # Radio's own teardown, matching /stop's (see stop_playback()). A queued
    # track needs no equivalent — its ffmpeg lives inside the device's own
    # GET /stream connection and dies with it — but a relay does not: it
    # keeps fetching the station and holding its ffmpeg open until the
    # session is reaped, which is exactly the per-station cost the relay
    # exists to avoid paying more than once. radio_info goes with it rather
    # than lingering as "relayed" with no relay behind it; nothing can reach
    # it again anyway, since /join refuses a session that isn't streaming.
    st.radio_info = None
    session.stop_radio_metadata_watch()
    await session.stop_radio_relay()


def _hand_over_radio_tracker(
    session: SessionState, matched: BaseDelivery, new_delivery: BaseDelivery | DeliveryManager
) -> None:
    """Move core/radio_position.py's tracker off the stopped device, when it
    was the one being polled (it only ever tracks Chromecast/DLNA, so this
    can differ from the resync candidate)."""
    st = session.state
    tracker = session.radio_position_tracker
    if tracker is None or tracker.delivery is not matched:
        return
    # What a fresh dispatch to this station would use.
    replacement = first_radio_position_delivery(
        new_delivery, radio_dispatch_url(session.stream_key, st.radio_info)
    )
    if replacement is None:
        session.radio_position_tracker = None
        return
    # started_at carried over from the tracker being replaced, not defaulted
    # to now: `replacement` is a device that has been playing this same
    # station all along and is *not* re-dispatched here, so its buffer
    # filled back when the outgoing tracker was created. Without this,
    # buffer_lag() reads negative for it and the visualizer loses its lag
    # correction for the rest of the session — see that method's own comment.
    new_tracker = RadioPositionTracker(
        session, replacement, st.clock.play_generation, started_at=tracker.started_at
    )
    new_tracker.start()
    session.radio_position_tracker = new_tracker


async def _hand_over_to_remaining(
    session: SessionState,
    remaining: list[BaseDelivery],
    matched: BaseDelivery | None,
    resync_candidate: BaseDelivery | None,
    need_restart: bool,
) -> None:
    """The devices still playing become the session's target, and take over
    whatever the stopped one was doing for it."""
    st = session.state
    new_delivery: BaseDelivery | DeliveryManager = (
        remaining[0] if len(remaining) == 1 else DeliveryManager.from_deliveries(remaining)
    )
    st.active_delivery = new_delivery

    # Not while paused: that would start music in a room nobody pressed play
    # in, and /resume dispatches to the whole set anyway.
    if need_restart and st.is_streaming and not st.clock.is_paused:
        reconnect_args = current_reconnect_args(session)
        logger.info(f"[device-stop] Restarting stream: {reconnect_args[0]}")
        try:
            await new_delivery.play(*reconnect_args)
        except Exception:
            logger.exception("[device-stop] Restart error")

    if st.is_streaming and st.radio_info and matched is not None:
        _hand_over_radio_tracker(session, matched, new_delivery)

    # After the tracker handover above, not before: where a tracker covers
    # this delivery it calibrates the clock from its own readings, and the
    # resync task stands aside instead of polling the same device again (see
    # core/cast_position.py's _tracked_for_radio()).
    if st.is_streaming and matched is not None and resync_candidate is matched:
        asyncio.create_task(
            resync_position_periodically(session, new_delivery, st.clock.play_generation)
        )


@router.post("/device-stop")
async def stop_device(
    device_type: str,
    name: str,
    session: SessionState = Depends(require_authenticated_session),
):
    """Stop one device while keeping others playing.

    For Sonos coordinators: unjoins remaining followers first so the coordinator's
    stop command doesn't kill the whole group, then restarts the stream on them.
    """
    type_cls = delivery_class_for(device_type) or AirPlayDelivery

    # Serialized under session.play_lock, same as /play, /pause, /seek etc.
    # (see that field's docstring) — without it, a concurrent /play reading
    # session.state.active_delivery mid-way through this handler could
    # overwrite the active_delivery this function computes below, or vice
    # versa, leaving tracked state out of sync with what's actually playing.
    async with session.play_lock:
        active = session.state.active_delivery
        candidates = (
            active.deliveries if isinstance(active, DeliveryManager) else [active] if active else []
        )
        # The actual live instance being stopped, if found — AirPlay in
        # particular needs this: its RAOP stream task/connection live on the
        # instance itself (see delivery/airplay.py), so stopping a freshly
        # constructed AirPlayDelivery(name) would be a no-op that never
        # touches the real stream, leaving it playing forever.
        matched = next(
            (d for d in candidates if isinstance(d, type_cls) and d.target == name), None
        )
        remaining: list[BaseDelivery] = [d for d in candidates if d is not matched]
        # Which delivery the session's running resync_position_periodically()
        # task is polling: it picks the first position-capable one and holds
        # onto it for the whole track. If that is the device being stopped
        # here, that task retires itself on its next wake (see
        # is_still_targeted()) and the remaining devices would be left with no
        # position resync at all for the rest of the track — so a replacement
        # gets started. Any other device going away leaves that task polling
        # a device it still legitimately owns, and starting a second one for
        # the same candidate would just double the round trips.
        resync_candidate = next((d for d in candidates if d.SUPPORTS_POSITION), None)

        logger.info(
            f"[device-stop] {device_type}:{name} — remaining: "
            f"{[d.target for d in remaining] or 'none'}"
        )

        # Not returned early on: a device that refused to stop must still be
        # taken out of active_delivery below, since its claim is released
        # either way — otherwise /status keeps reporting a target this
        # session no longer owns, the picker re-ticks its checkbox from that,
        # and the frontend and the claim registry disagree about who has the
        # speaker. Reported at the end.
        need_restart, stop_error = await _stop_one(device_type, name, matched, remaining)

        # Released whether or not the stop itself worked — same reasoning as
        # /play's and /join's own claim release on a failed dispatch (see
        # core/session.py's release_claims()), just for the opposite
        # direction: without this, /discover kept reporting device_in_use
        # for a device that was never confirmed to still be playing
        # anything.
        await claims.release(device_type, name, session.session_id)

        if remaining:
            await _hand_over_to_remaining(
                session, remaining, matched, resync_candidate, need_restart
            )
        else:
            await _end_playback_without_devices(session)

    await session.event_bus.broadcast(build_status_dict(session))
    if stop_error:
        return {"error": stop_error}
    return {"status": "stopped", "device": name}
