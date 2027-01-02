"""core/server_link.py - a desktop app's pairing with a Beacon server.

The desktop keeps writing locally, so playing never waits for the network.
What the server has not acknowledged goes out from a background task, and
reading asks the server first and falls back to the local copy.

One link per installation, belonging to the account that made it. A desktop
can have held other logins, and their plays and settings never leave here.

The file is plain text, mode 0600, for the reason in core/api_keys.py. The key
in it never goes back to the renderer.

Docker installs have no use for this and refuse it (BEACON_HOSTED, set in
start.sh): the URL comes from a signed-in listener, and connect would be
making requests to wherever one of them pointed it.
"""

import asyncio
import ipaddress
import json
import logging
import os
import socket
import threading
import time
from typing import BinaryIO, NamedTuple
from urllib.parse import urlencode, urlsplit

import httpx

from core import (
    account_settings,
    api_keys,
    audiomuse,
    external_source,
    lyrics_offsets,
    lyrics_shared,
    lyrics_sheets,
    milkdrop_presets,
    play_history,
)
from core.account_settings import LINKED_FIELDS
from core.paths import pairings_dir
from core.play_history import Account

logger = logging.getLogger("connect.server_link")

AVAILABLE = not os.getenv("BEACON_HOSTED")

_DATA_DIR = pairings_dir()
_FILENAME = "server-link.json"

KEY_HEADER = "X-Beacon-Device-Key"
INVALID_KEY_DETAIL = "Invalid device key"
# The server refused the sign-in a key was asked for with (pair_by_sign_in).
SIGN_IN_REFUSED_DETAIL = "Wrong sign-in"
# What a key needs to be a desktop app's: core/device_keys.py has the others.
SYNC_SCOPE = "sync"
# Set up the server's external sources from here; only an admin's key has it.
SOURCES_SCOPE = "sources"

CONNECTED = "connected"
WRONG_KEY = "wrong_key"
UNREACHABLE = "unreachable"
SERVER_TOO_OLD = "server_too_old"
# A login page or forward auth answered instead of Beacon.
BLOCKED = "blocked"
OTHER_ACCOUNT = "other_account"
KEY_OF_ANOTHER_ACCOUNT = "key_of_another_account"
INVALID_URL = "invalid_url"
INSECURE_URL = "insecure_url"
SIGN_IN_REFUSED = "sign_in_refused"
TOO_MANY_TRIES = "too_many_tries"
TOO_MANY_KEYS = "too_many_keys"

_PENDING_FIELDS = (
    "pending_settings",
    "pending_milestones",
    "pending_lyrics_offsets",
    "pending_lyrics_sheets",
    "pending_milkdrop_presets",
)

_BATCH_SIZE = 500
# With its sheet an entry can be 800 bytes, and the server takes 256 KB.
_OFFSET_BATCH_SIZE = 200
_SHEET_BATCH_SIZE = 100
# Milkdrop presets go a few at a time: each can be up to
# milkdrop_presets.MAX_PRESET_BYTES, and the Docker image's nginx takes 4 MB
# per request under /device-link/ (ng.conf.template).
_PRESET_BATCH_SIZE = 5
IDLE_SECONDS = 300.0
_BACKOFF_BASE_SECONDS = 30.0
_BACKOFF_MAX_SECONDS = 3600.0

# A renderer waits on the settings at login, so a server that has gone
# quiet must not hold that up for long.
_SETTINGS_TIMEOUT = httpx.Timeout(3.0)
_TIMEOUT = httpx.Timeout(15.0, connect=3.0)

_lock = threading.Lock()
_transport: httpx.BaseTransport | None = None
_async_transport: httpx.AsyncBaseTransport | None = None
_state = CONNECTED
_failures = 0
_loop: asyncio.AbstractEventLoop | None = None
_wake_event: asyncio.Event | None = None


class LinkError(Exception):
    def __init__(self, state: str):
        super().__init__(state)
        self.state = state


def _path() -> str:
    return os.path.join(_DATA_DIR, _FILENAME)


def _is_well_formed(link: object) -> bool:
    """A file edited by hand is no pairing, and everything that reads one can
    then rely on these."""
    if not isinstance(link, dict):
        return False
    account = link.get("account")
    identity = link.get("settings_identity")
    return (
        isinstance(link.get("url"), str)
        and isinstance(link.get("key"), str)
        and isinstance(account, dict)
        and set(account) == set(Account._fields)
        and all(isinstance(value, str) for value in account.values())
        and (
            identity is None
            or (
                isinstance(identity, list)
                and len(identity) == 3
                and all(isinstance(part, str) for part in identity)
            )
        )
        and all(isinstance(link.get(field, {}), dict) for field in _PENDING_FIELDS)
    )


def _read() -> dict | None:
    try:
        with open(_path(), encoding="utf-8") as f:
            link = json.load(f)
    except FileNotFoundError:
        return None
    except (OSError, ValueError) as e:
        logger.warning(f"[server-link] Could not read the pairing: {e}")
        return None
    if not _is_well_formed(link):
        logger.warning("[server-link] Ignoring a pairing file of the wrong shape")
        return None
    return link


def _write(link: dict) -> None:
    tmp = f"{_path()}.tmp"
    os.makedirs(_DATA_DIR, exist_ok=True)
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        json.dump(link, f)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, _path())


def _note(state: str) -> None:
    global _state, _failures
    _state = state
    _failures = 0 if state == CONNECTED else _failures + 1


def _note_answered() -> None:
    """A pull got through, so the state a failed pass left is out of date. A
    pass finds out whether sending works as well."""
    if _state != CONNECTED:
        _note(CONNECTED)
        wake()


def _is_private_host(host: str) -> bool:
    try:
        infos = socket.getaddrinfo(host, None)
    except OSError:
        return False
    return bool(infos) and all(
        # Not is_private: that leaves out 100.64.0.0/10, which is Tailscale's.
        not ipaddress.ip_address(str(info[4][0]).split("%")[0]).is_global
        for info in infos
    )


def clean_url(url: str) -> str:
    """Raises LinkError for anything but plain http(s), and for http to a
    public address: the key and a listening history would cross it readable."""
    url = url.strip().rstrip("/")
    try:
        parts = urlsplit(url)
        host = parts.hostname
        # Only reading it checks it.
        _ = parts.port
    except ValueError as e:
        raise LinkError(INVALID_URL) from e
    # A ? or # would swallow the path that gets appended to this.
    if (
        parts.scheme not in ("http", "https")
        or not host
        or parts.username
        or parts.password
        or "?" in url
        or "#" in url
    ):
        raise LinkError(INVALID_URL)
    if parts.scheme == "http" and not _is_private_host(host):
        raise LinkError(INSECURE_URL)
    return url


def _call(
    url: str,
    key: str | None,
    method: str,
    path: str,
    body: dict | None = None,
    timeout: httpx.Timeout = _TIMEOUT,
    upload: BinaryIO | None = None,
) -> dict:
    """Raises LinkError saying what stands in the way. `upload` is sent as
    the raw body instead of `body` as JSON. Without a key only for asking
    for one (pair_by_sign_in)."""
    headers = {KEY_HEADER: key} if key else {}
    if upload is not None:
        headers["Content-Type"] = "application/zip"
    # Redirects are not followed: with forward auth, one is the login page.
    try:
        with httpx.Client(transport=_transport, timeout=timeout, follow_redirects=False) as client:
            response = client.request(
                method,
                f"{url}/device-link{path}",
                headers=headers,
                json=body if upload is None else None,
                content=upload,
            )
    # UnicodeError: a host name that is not valid IDNA gets past httpx's own check.
    except (httpx.InvalidURL, UnicodeError) as e:
        raise LinkError(INVALID_URL) from e
    except httpx.HTTPError as e:
        raise LinkError(UNREACHABLE) from e
    if response.is_redirect:
        raise LinkError(BLOCKED)
    if response.status_code in (401, 403):
        detail = _detail(response)
        if detail == INVALID_KEY_DETAIL:
            raise LinkError(WRONG_KEY)
        raise LinkError(SIGN_IN_REFUSED if detail == SIGN_IN_REFUSED_DETAIL else BLOCKED)
    if response.status_code == 404:
        raise LinkError(SERVER_TOO_OLD)
    if response.status_code == 429:
        raise LinkError(TOO_MANY_TRIES)
    if response.status_code == 409 and _detail(response) == "Too many device keys":
        raise LinkError(TOO_MANY_KEYS)
    if not response.is_success:
        raise LinkError(UNREACHABLE)
    try:
        answer = response.json()
    except ValueError as e:
        # An older Docker image answers unknown paths with the app's own
        # index.html, as a 200.
        raise LinkError(SERVER_TOO_OLD) from e
    if not isinstance(answer, dict):
        raise LinkError(SERVER_TOO_OLD)
    return answer


# For what core/shared_claims.py sends while the music is changing.
SHORT_TIMEOUT = _SETTINGS_TIMEOUT


def current() -> dict | None:
    """The pairing, or None."""
    return _read()


def call(link: dict, method: str, path: str, body: dict | None, timeout: httpx.Timeout) -> dict:
    """_call() for another module, against `link`'s server."""
    return _call(link["url"], link["key"], method, path, body=body, timeout=timeout)


def stream_target(link: dict, path: str) -> tuple[str, dict]:
    return f"{link['url']}/device-link{path}", {KEY_HEADER: link["key"]}


def async_transport() -> httpx.AsyncBaseTransport | None:
    return _async_transport


def check_stream_answer(response: httpx.Response) -> None:
    """_call()'s refusals, for a stream whose body is not JSON."""
    if response.is_redirect:
        raise LinkError(BLOCKED)
    if response.status_code in (401, 403):
        raise LinkError(WRONG_KEY)
    if response.status_code == 404:
        raise LinkError(SERVER_TOO_OLD)
    if not response.is_success:
        raise LinkError(UNREACHABLE)
    if not response.headers.get("content-type", "").startswith("text/event-stream"):
        # An older Docker image answers unknown paths with its index.html.
        raise LinkError(SERVER_TOO_OLD)


def _detail(response: httpx.Response) -> object:
    try:
        return response.json().get("detail")
    except (ValueError, AttributeError):
        return None


def _account_of(link: dict) -> Account:
    return Account(**link["account"])


def _identity_of(link: dict) -> tuple[str, str, str] | None:
    identity = link.get("settings_identity")
    return None if identity is None else tuple(identity)


def is_linked(account: Account | None) -> bool:
    link = _read()
    return link is not None and account is not None and _account_of(link) == account


def status(current: Account | None) -> dict:
    link = _read()
    if link is None:
        return {"available": AVAILABLE, "linked": False}
    account = _account_of(link)
    return {
        "available": AVAILABLE,
        "linked": True,
        "url": link["url"],
        "remote_username": link.get("remote_username", ""),
        "state": _state if current == account else OTHER_ACCOUNT,
        "last_sync_at": link.get("last_sync_at"),
        "unsent": play_history.count_unsent(account),
        # Which settings Settings marks as shared with the server.
        "shared_settings": sorted(LINKED_FIELDS),
    }


def pair(
    account: Account, settings_identity: tuple[str, str, str] | None, url: str, key: str
) -> dict:
    """Checks the key against the server before anything is kept. Raises
    LinkError when that fails.

    Fields only this desktop knows go up, and for the rest the server wins,
    which is the rule every login applies anyway. Milestones do not go up:
    the plays they were counted against have not arrived yet, and the
    server's baseline is set after they have."""
    url = clean_url(url)
    info = _call(url, key, "GET", "/info")
    if info.get("device_link") != 1:
        raise LinkError(SERVER_TOO_OLD)
    # A key made for somebody's own app: refused here in those words, rather
    # than as the first sync call that it may not make.
    if SYNC_SCOPE not in info.get("scopes", [SYNC_SCOPE]):
        raise LinkError(WRONG_KEY)
    # Only the name can be compared: the two sides file an account under
    # different server ids and addresses. Without this, a mixed-up key would
    # put this account's plays and settings into somebody else's.
    if str(info.get("username", "")).casefold() != account.username.casefold():
        raise LinkError(KEY_OF_ANOTHER_ACCOUNT)
    pending: dict = {}
    if settings_identity is not None:
        remote = _call(url, key, "GET", "/settings", timeout=_SETTINGS_TIMEOUT)
        local = account_settings.load(*settings_identity)
        pending = {k: v for k, v in local.items() if k in LINKED_FIELDS and k not in remote}
    remote_offsets = _call(url, key, "GET", "/lyrics-offsets").get("offsets") or {}
    pending_offsets = {
        song: seconds
        for song, seconds in lyrics_offsets.load(account).items()
        if song not in remote_offsets
    }
    pending_picks = {
        song: {**sheet, "unless_picked": True}
        for song, sheet in lyrics_sheets.load(account).items()
        if lyrics_sheets.pick_stands(sheet)
    }
    pending_presets = _presets_newer_here(url, key, account)
    servers = _remote_linked_servers(url, key)
    play_history.forget_sent(account)
    with _lock:
        _write(
            {
                "url": url,
                "key": key,
                "account": account._asdict(),
                "settings_identity": settings_identity,
                "remote_username": info.get("username", ""),
                "scopes": _scopes_of(info),
                "pending_settings": pending,
                "pending_milestones": {},
                "pending_lyrics_offsets": pending_offsets,
                "pending_lyrics_sheets": pending_picks,
                "pending_milkdrop_presets": pending_presets,
                "linked_servers": servers,
                "backfill": True,
                "last_sync_at": None,
            }
        )
    _note(CONNECTED)
    logger.info(f"[server-link] Paired with {url}")
    wake(force=True)
    return status(account)


def pair_by_sign_in(
    account: Account,
    settings_identity: tuple[str, str, str] | None,
    url: str,
    login: dict,
    label: str,
) -> dict:
    """pair() with a key the server makes for a sign-in to its own library,
    which `login` (user, token, salt) proves, instead of one copied from its
    Settings. Raises LinkError as pair() does; SERVER_TOO_OLD also for a
    server without a library beside it, which keeps the key form."""
    url = clean_url(url)
    answer = _call(url, None, "POST", "/pair", body={**login, "label": label})
    key = answer.get("key")
    if not isinstance(key, str) or not key:
        raise LinkError(SERVER_TOO_OLD)
    try:
        return pair(account, settings_identity, url, key)
    except LinkError:
        # Nobody else holds it: given back, or it would sit on the server
        # unused, taking one of the account's places.
        try:
            _call(url, key, "DELETE", "/self")
        except LinkError as e:
            logger.warning(f"[server-link] Could not give back an unused key: {e.state}")
        raise


def unpair() -> None:
    """The local log and settings stay as they are."""
    with _lock:
        try:
            os.remove(_path())
        except FileNotFoundError:
            pass
    _forget_api_keys()
    external_source.forget_pairing()
    _note(CONNECTED)


def _scopes_of(info: dict) -> list[str]:
    scopes = info.get("scopes")
    return [s for s in scopes if isinstance(s, str)] if isinstance(scopes, list) else []


def may_set_up_sources() -> bool:
    """Whether a source the server shares may be changed here: unpaired, or
    paired with a key made by one of the server's admins."""
    link = _read()
    return link is None or SOURCES_SCOPE in link.get("scopes", [])


def note_settings_changed(identity: tuple[str, str, str], patch: dict) -> None:
    """Queues a change made on this desktop. No-op unless it is the paired
    account's."""
    with _lock:
        link = _read()
        if link is None or _identity_of(link) != identity:
            return
        changed = {k: v for k, v in patch.items() if k in LINKED_FIELDS}
        if not changed:
            return
        link.setdefault("pending_settings", {}).update(changed)
        _write(link)
    wake()


def pull_settings(identity: tuple[str, str, str]) -> dict | None:
    """The server's settings with this desktop's unsent changes on top, or
    None when the local copy has to answer."""
    link = _read()
    if link is None or _identity_of(link) != identity:
        return None
    try:
        remote = _call(link["url"], link["key"], "GET", "/settings", timeout=_SETTINGS_TIMEOUT)
    except LinkError as e:
        _note(e.state)
        return None
    _note_answered()
    settings = {k: v for k, v in remote.items() if k in LINKED_FIELDS}
    settings.update(link.get("pending_settings") or {})
    return settings


def note_milestones(account: Account, seen: dict) -> None:
    with _lock:
        link = _read()
        if link is None or _account_of(link) != account:
            return
        link["pending_milestones"] = seen
        _write(link)
    wake()


def summary_for(account: Account) -> dict | None:
    """What the server knows plus what it has not received, or None when
    the local log has to answer."""
    link = _read()
    if link is None or _account_of(link) != account:
        return None
    try:
        remote = _call(link["url"], link["key"], "GET", "/summary")
    except LinkError as e:
        _note(e.state)
        return None
    _note_answered()
    return play_history.with_unsent(account, remote)


def charts_for(account: Account, period: str) -> dict | None:
    """The charts over one window from the server, with this desktop's
    unsent plays on top, or None when the local log has to answer."""
    link = _read()
    if link is None or _account_of(link) != account:
        return None
    try:
        remote = _call(link["url"], link["key"], "GET", f"/charts?period={period}")
    except LinkError as e:
        _note(e.state)
        return None
    _note_answered()
    return play_history.with_unsent_charts(account, remote, period)


def plays_for(account: Account, since: int, until: int) -> dict | None:
    """One window's plays from the server, with this desktop's unsent ones
    among them, or None when the local log has to answer."""
    link = _read()
    if link is None or _account_of(link) != account:
        return None
    try:
        remote = _call(link["url"], link["key"], "GET", f"/plays?since={since}&until={until}")
    except LinkError as e:
        _note(e.state)
        return None
    _note_answered()
    return play_history.with_unsent_plays(account, remote, since, until)


# A ListenBrainz export goes out whole before the server answers, over
# whatever line the desktop has to it.
_UPLOAD_TIMEOUT = httpx.Timeout(300.0, connect=3.0)


def _linked() -> dict:
    link = _read()
    if link is None:
        raise LinkError(UNREACHABLE)
    return link


def import_status_on_server() -> dict:
    """The import of the paired account, which runs on the server: the Stats
    page reads its log. Raises LinkError."""
    link = _linked()
    return _call(link["url"], link["key"], "GET", "/import")


def start_import_on_server(request: dict) -> dict:
    """Has the server fetch from ListenBrainz. Raises LinkError."""
    link = _linked()
    return _call(link["url"], link["key"], "POST", "/import", request)


def upload_export_to_server(path: str) -> dict:
    """Hands a ListenBrainz export on to the server. Raises LinkError."""
    link = _linked()
    with open(path, "rb") as file:
        return _call(
            link["url"],
            link["key"],
            "POST",
            "/import/listenbrainz-export",
            timeout=_UPLOAD_TIMEOUT,
            upload=file,
        )


def note_lyrics_offsets(account: Account, offsets: dict[str, float]) -> None:
    with _lock:
        link = _read()
        if link is None or _account_of(link) != account:
            return
        link.setdefault("pending_lyrics_offsets", {}).update(offsets)
        _write(link)
    wake()


def pull_lyrics_offsets(
    account: Account,
) -> tuple[dict[str, float], dict[str, lyrics_sheets.SheetRef]] | None:
    """The server's corrections with this desktop's unsent ones on top, and
    the sheets they are for, or None when the local copy has to answer."""
    link = _read()
    if link is None or _account_of(link) != account:
        return None
    try:
        remote = _call(
            link["url"], link["key"], "GET", "/lyrics-offsets", timeout=_SETTINGS_TIMEOUT
        )
    except LinkError as e:
        _note(e.state)
        return None
    _note_answered()
    # Read again: one may have been made while the server was asked. One sent
    # meanwhile still counts, as the answer may be from before it.
    now = _read()
    if now is None or _account_of(now) != account:
        return None
    unsent = {
        **(link.get("pending_lyrics_offsets") or {}),
        **(now.get("pending_lyrics_offsets") or {}),
    }
    # Missing from a server older than this.
    sheets = remote.get("sheets") or {}
    return (
        {**(remote.get("offsets") or {}), **unsent},
        {song: sheet for song, sheet in sheets.items() if song not in unsent},
    )


def note_lyrics_sheets(account: Account, sheets: dict[str, lyrics_sheets.Sheet]) -> None:
    with _lock:
        link = _read()
        if link is None or _account_of(link) != account:
            return
        pending = link.setdefault("pending_lyrics_sheets", {})
        for song, sheet in sheets.items():
            # Found before the server heard that "no lyrics" was taken back:
            # it has to hear both.
            if lyrics_sheets.takes_back_none(pending.get(song)) and not sheet["picked"]:
                sheet = {**sheet, "instead_of": lyrics_sheets.NONE}
            pending[song] = sheet
        _write(link)
    wake()


def links(account: Account) -> bool:
    link = _read()
    return link is not None and _account_of(link) == account


class PulledSheet(NamedTuple):
    sheet: lyrics_sheets.Sheet | None = None
    correction: lyrics_offsets.Correction | None = None
    #: What others on the server picked; None where it did not say.
    shared: lyrics_shared.Shared | None = None


def pull_lyrics_sheet(account: Account, song_id: str) -> PulledSheet:
    """The sheet the server has for this song and the timing correction that
    goes with it, each None when the local copy has to answer. A sheet the
    server lacks and this desktop has goes up, which is also how those from
    before the pairing get there, and so does a pick made here where the
    server only has one found by itself."""
    link = _read()
    # Asked for every song, with its lyrics waiting on the answer: a server
    # known to be away is left to the sync to find again.
    if link is None or _account_of(link) != account or _failures:
        return PulledSheet()
    pending = (link.get("pending_lyrics_sheets") or {}).get(song_id)
    if pending and (pending["picked"] or lyrics_sheets.takes_back_none(pending)):
        return PulledSheet()
    try:
        remote = _call(
            link["url"],
            link["key"],
            "GET",
            f"/lyrics-sheets?{urlencode({'song_id': song_id})}",
            timeout=_SETTINGS_TIMEOUT,
        )
    except LinkError as e:
        if e.state != SERVER_TOO_OLD:
            _note(e.state)
        return PulledSheet()
    _note_answered()
    # Missing from a server older than this.
    offset = remote.get("offset")
    correction = None
    if offset is not None and song_id not in (link.get("pending_lyrics_offsets") or {}):
        correction = lyrics_offsets.Correction(offset, remote.get("offset_sheet"))
    sheet, shared = remote.get("sheet"), remote.get("shared")
    own = lyrics_sheets.sheet_of(account, song_id)
    # Having any other than our "no lyrics", the server heard it taken back.
    gives_way = lyrics_sheets.shows_none(own) or not lyrics_sheets.pick_stands(own)
    if sheet and (sheet["picked"] or gives_way):
        return PulledSheet(sheet, correction, shared)
    if own and not pending:
        note_lyrics_sheets(account, {song_id: own})
    if sheet and correction and correction.sheet is None:
        # As far as anybody knows, made for the sheet not taken over.
        correction = None
    return PulledSheet(None, correction, shared)


def _remote_preset_index(url: str, key: str) -> dict[str, float] | None:
    """Each of the server's presets with its stamp, or None for a server
    from before presets were shared."""
    try:
        remote = _call(url, key, "GET", "/milkdrop-presets", timeout=_SETTINGS_TIMEOUT)
    except LinkError as e:
        if e.state != SERVER_TOO_OLD:
            raise
        return None
    return {row["id"]: row["updated_at"] for row in remote.get("presets") or []}


def _presets_newer_here(url: str, key: str, account: Account) -> dict[str, float]:
    remote = _remote_preset_index(url, key) or {}
    return {
        row["id"]: row["updated_at"]
        for row in milkdrop_presets.index(account)
        if row["updated_at"] > remote.get(row["id"], -1.0)
    }


def note_milkdrop_presets(account: Account, stamps: dict[str, float]) -> None:
    """Presets changed here, by id with their new stamp: the rows
    themselves are read again when they are sent, they can be large."""
    with _lock:
        link = _read()
        if link is None or _account_of(link) != account:
            return
        link.setdefault("pending_milkdrop_presets", {}).update(stamps)
        _write(link)
    wake()


def pull_milkdrop_presets(account: Account) -> None:
    """Takes what the server has newer than here into the local copy,
    which then answers - with the server away too. Unsent changes made here
    are newer still, and stay."""
    link = _read()
    if link is None or _account_of(link) != account:
        return
    try:
        remote = _remote_preset_index(link["url"], link["key"])
        if remote is None:
            return
        local = {row["id"]: row["updated_at"] for row in milkdrop_presets.index(account)}
        wanted = [pid for pid, stamp in remote.items() if stamp > local.get(pid, -1.0)]
        for start in range(0, len(wanted), _PRESET_BATCH_SIZE):
            batch = wanted[start : start + _PRESET_BATCH_SIZE]
            answer = _call(
                link["url"],
                link["key"],
                "GET",
                f"/milkdrop-presets/rows?ids={','.join(batch)}",
                timeout=_SETTINGS_TIMEOUT,
            )
            milkdrop_presets.merge(account, answer.get("presets") or [])
    except LinkError as e:
        _note(e.state)
        return
    _note_answered()


def relay_now_playing(report: dict | None) -> bool:
    """Passes on what this desktop plays, None for nothing. Whether the
    server has a use for it; not reaching it counts as no, and the next song
    asks again."""
    link = _read()
    if link is None:
        return False
    try:
        answer = _call(
            link["url"],
            link["key"],
            *(("PUT", "/now-playing") if report is not None else ("DELETE", "/now-playing")),
            body=report,
            timeout=_SETTINGS_TIMEOUT,
        )
    except LinkError:
        return False
    return bool(answer.get("wanted"))


def _send_listens(link: dict, account: Account) -> None:
    backfill = bool(link.get("backfill"))
    while True:
        rows = play_history.unsent_listens(account, _BATCH_SIZE)
        if not rows:
            break
        # Only a 2xx gets here: _call raises for everything else.
        _call(link["url"], link["key"], "POST", "/listens", {"listens": rows, "backfill": backfill})
        play_history.mark_sent([row["id"] for row in rows])
        if len(rows) < _BATCH_SIZE:
            break


def _forget_sent(link: dict, field: str, sent: dict) -> None:
    with _lock:
        current = _read()
        if current is None or current["key"] != link["key"]:
            return
        # A value changed again while this was on its way is still unsent.
        current[field] = {k: v for k, v in current[field].items() if k not in sent or sent[k] != v}
        _write(current)


def _send_settings(link: dict) -> None:
    sent = dict(link.get("pending_settings") or {})
    if not sent:
        return
    _call(link["url"], link["key"], "PATCH", "/settings", {"settings": sent})
    _forget_sent(link, "pending_settings", sent)


def _send_lyrics_offsets(link: dict) -> None:
    items = list((link.get("pending_lyrics_offsets") or {}).items())
    if not items:
        return
    known = _sheets_corrected(_account_of(link))
    for start in range(0, len(items), _OFFSET_BATCH_SIZE):
        sent = dict(items[start : start + _OFFSET_BATCH_SIZE])
        _call(link["url"], link["key"], "PATCH", "/lyrics-offsets", _with_sheets(sent, known))
        _forget_sent(link, "pending_lyrics_offsets", sent)


def _sheets_corrected(account: Account) -> dict[str, lyrics_offsets.Correction]:
    """The corrections whose sheet is known. One that does not say is for the
    match picked here, if there is one: that is what it has been moving."""
    picks = lyrics_sheets.load(account)
    found = {}
    for song, correction in lyrics_offsets.corrections(account).items():
        pick = picks.get(song)
        if correction.sheet is None and pick and pick["picked"]:
            correction = correction._replace(sheet={"source": pick["source"], "id": pick["id"]})
        if correction.sheet:
            found[song] = correction
    return found


def _with_sheets(offsets: dict[str, float], known: dict[str, lyrics_offsets.Correction]) -> dict:
    """An older server leaves `sheets` unread."""
    sheets = {
        song: known[song].sheet
        for song, seconds in offsets.items()
        if song in known and known[song].seconds == seconds
    }
    return {"offsets": offsets, **({"sheets": sheets} if sheets else {})}


def _send_lyrics_sheets(link: dict) -> None:
    """What a server from before sheets were shared does not take stays
    pending, as with the presets below."""
    items = list((link.get("pending_lyrics_sheets") or {}).items())
    for start in range(0, len(items), _SHEET_BATCH_SIZE):
        sent = dict(items[start : start + _SHEET_BATCH_SIZE])
        try:
            _call(link["url"], link["key"], "PATCH", "/lyrics-sheets", {"sheets": sent})
        except LinkError as e:
            if e.state != SERVER_TOO_OLD:
                raise
            return
        _forget_sent(link, "pending_lyrics_sheets", sent)


def _send_milkdrop_presets(link: dict, account: Account) -> None:
    """A server from before presets were shared answers 404, which must not
    hold up the rest of the sync; what is pending stays for a newer one."""
    ids = list(link.get("pending_milkdrop_presets") or {})
    for start in range(0, len(ids), _PRESET_BATCH_SIZE):
        batch = milkdrop_presets.rows(account, ids[start : start + _PRESET_BATCH_SIZE])
        if batch:
            try:
                _call(link["url"], link["key"], "PATCH", "/milkdrop-presets", {"presets": batch})
            except LinkError as e:
                if e.state != SERVER_TOO_OLD:
                    raise
                return
        sent = {row["id"]: row["updated_at"] for row in batch}
        # Gone from here altogether (never stored, say): nothing to send.
        sent.update(
            {
                pid: link["pending_milkdrop_presets"][pid]
                for pid in ids[start : start + _PRESET_BATCH_SIZE]
                if pid not in sent
            }
        )
        _forget_sent(link, "pending_milkdrop_presets", sent)


def _send_milestones(link: dict) -> None:
    sent = link.get("pending_milestones") or {}
    if not sent:
        return
    _call(link["url"], link["key"], "PUT", "/milestones", sent)
    with _lock:
        current = _read()
        if current is None or current["key"] != link["key"]:
            return
        if current.get("pending_milestones") == sent:
            current["pending_milestones"] = {}
            _write(current)


def _adopt_api_keys(link: dict) -> None:
    body = _call(link["url"], link["key"], "GET", "/api-keys")
    lent = body.get("keys") or {}
    audiomuse_key = api_keys.get(audiomuse.SERVICE)
    for service in api_keys.SERVICES:
        key = lent.get(service)
        api_keys.set_shared(service, key if isinstance(key, str) else "")
    # AudioMuse's token is no use without the address it belongs to.
    urls = body.get("urls") if isinstance(body.get("urls"), dict) else {}
    url = urls.get("audiomuse")
    audiomuse.set_shared_url(url if isinstance(url, str) else "")
    if api_keys.get(audiomuse.SERVICE) != audiomuse_key:
        audiomuse.forget_cached_state()


def _forget_api_keys() -> None:
    """They were lent for as long as this desktop is paired."""
    for service in api_keys.SERVICES:
        api_keys.set_shared(service, "")
    audiomuse.set_shared_url("")
    audiomuse.forget_cached_state()


def _sync_sources(link: dict, scopes: list[str]) -> None:
    """A server from before external sources were shared answers 404 here,
    which must not hold up the rest of the sync."""
    try:
        if SOURCES_SCOPE in scopes:
            sent = external_source.outgoing()
            remote = _call(link["url"], link["key"], "PATCH", "/external-sources", sent)
            external_source.tokens_sent(sent)
        else:
            remote = _call(link["url"], link["key"], "GET", "/external-sources")
    except LinkError as e:
        if e.state != SERVER_TOO_OLD:
            raise
        return
    external_source.adopt_from_server(remote)


_SERVER_FIELDS = ("key", "name", "server_type", "url", "username")


def _moved_in(entry: dict) -> int:
    value = entry.get("moved_in")
    return value if isinstance(value, int) and not isinstance(value, bool) and value > 0 else 0


def _remote_linked_servers(url: str, key: str) -> list[dict]:
    """The media servers linked on the server; none for one from before
    that could be."""
    try:
        listed = _call(url, key, "GET", "/linked-servers", timeout=_SETTINGS_TIMEOUT)
    except LinkError as e:
        if e.state != SERVER_TOO_OLD:
            raise
        return []
    entries = listed.get("servers")
    return [
        {
            **{field: entry[field] for field in _SERVER_FIELDS},
            "software": entry["software"] if isinstance(entry.get("software"), str) else "",
            "has_access": entry.get("has_access") is True,
            "moved_in": _moved_in(entry),
        }
        for entry in (entries if isinstance(entries, list) else [])
        if isinstance(entry, dict) and all(isinstance(entry.get(f), str) for f in _SERVER_FIELDS)
    ]


def _adopt_linked_servers(link: dict) -> None:
    servers = _remote_linked_servers(link["url"], link["key"])
    with _lock:
        current = _read()
        if current is None or current["key"] != link["key"]:
            return
        if current.get("linked_servers") != servers:
            current["linked_servers"] = servers
            _write(current)


def linked_servers_of(account: tuple[str, str, str]) -> list[dict]:
    """The media servers the paired server knows for this account, as of the
    last pass. core/linked_servers.py offers them for signing in."""
    link = _read()
    if link is None or tuple(_account_of(link)) != tuple(account):
        return []
    servers = link.get("linked_servers")
    return servers if isinstance(servers, list) else []


def _mark_synced(link: dict, now: float, scopes: list[str]) -> None:
    with _lock:
        current = _read()
        if current is None or current["key"] != link["key"]:
            return
        current["backfill"] = False
        current["last_sync_at"] = int(now)
        current["scopes"] = scopes
        _write(current)


def send_once(now: float | None = None) -> bool:
    """Everything still unsent, in one pass. False if it has to be tried
    again later."""
    link = _read()
    if link is None:
        return True
    try:
        # First, so a pass with nothing to send still finds a server that
        # has gone or a key that was revoked.
        scopes = _scopes_of(_call(link["url"], link["key"], "GET", "/info"))
        _send_listens(link, _account_of(link))
        _send_settings(link)
        # The sheets first: a correction is only taken for the one picked.
        _send_lyrics_sheets(link)
        _send_lyrics_offsets(link)
        _send_milkdrop_presets(link, _account_of(link))
        _send_milestones(link)
        _adopt_api_keys(link)
        _sync_sources(link, scopes)
        _adopt_linked_servers(link)
    except LinkError as e:
        _note(e.state)
        if e.state == WRONG_KEY:
            _forget_api_keys()
            external_source.forget_pairing()
        logger.info(f"[server-link] Sync paused: {e.state}")
        return False
    _mark_synced(link, time.time() if now is None else now, scopes)
    _note(CONNECTED)
    return True


def wake(force: bool = False) -> None:
    """Asks for a pass soon. Ordinary changes wait out a backoff in progress:
    a song ending is no reason to think the server has come back."""
    if _loop is None or _wake_event is None or (_failures and not force):
        return
    _loop.call_soon_threadsafe(_wake_event.set)


def _next_delay() -> float:
    if not _failures:
        return IDLE_SECONDS
    return min(_BACKOFF_BASE_SECONDS * 2 ** (_failures - 1), _BACKOFF_MAX_SECONDS)


async def run() -> None:
    global _loop, _wake_event
    if not AVAILABLE:
        return
    _loop = asyncio.get_running_loop()
    _wake_event = asyncio.Event()
    while True:
        try:
            await asyncio.to_thread(send_once)
        except Exception:
            logger.exception("[server-link] Sync pass failed")
        try:
            await asyncio.wait_for(_wake_event.wait(), timeout=_next_delay())
        except TimeoutError:
            pass
        _wake_event.clear()


def reset_for_tests() -> None:
    global _state, _failures, _loop, _wake_event
    _state = CONNECTED
    _failures = 0
    _loop = None
    _wake_event = None
