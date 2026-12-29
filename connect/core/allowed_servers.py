"""core/allowed_servers.py - which media servers one may sign in at.

On a Docker install only. Beacon has no accounts of its own: who signs in is
whoever a media server says they are, administrators included. Anyone can run
a media server, so the ones that count are chosen here.

Always allowed are Beacon's own library and SERVER_URL. On a new install the
server of the first administrator to sign in joins them, and until then the
login is open - unless SERVER_URL has said already where it is. An install
from before this rule starts with every server somebody has signed in at. Any
other is refused, and listed for an administrator to allow.

Subsonic and Jellyfin servers go by their address, Plex by the server's id as
plex.tv confirms it (routes/devices.py). Linked servers (core/linked_servers.py)
are not asked about: they only add music to an account that is signed in.
"""

import logging
import os
import time
from urllib.parse import urlsplit

from core import accounts, auth, device_keys, media_login
from core.accounts import normalize_server_url
from core.store import installation, section
from media.login_errors import (
    REASON_PLEX_UNCONFIRMED,
    REASON_SERVER_NOT_ALLOWED,
    LoginFailed,
)

logger = logging.getLogger("connect.allowed_servers")

_SECTION = "login_servers"
# Anyone may try an address, so what is remembered of that stays small.
_MAX_ASKED = 20
_MAX_ADDRESS = 300
_ASKED_AGAIN_SECONDS = 3600


def _same(entry: dict, server_type: str, server_url: str) -> bool:
    return entry.get("server_type") == server_type.lower() and normalize_server_url(
        str(entry.get("server_url", ""))
    ) == normalize_server_url(server_url)


def _entries(state: dict, name: str) -> list[dict]:
    entries = state.get(name)
    return [e for e in entries if isinstance(e, dict)] if isinstance(entries, list) else []


def _is_fixed(server_type: str, server_url: str) -> bool:
    """Allowed by how Beacon was set up, whatever the list says."""
    if server_type.lower() == "subsonic" and media_login.is_own_library_url(server_url):
        return True
    configured = os.getenv("SERVER_URL", "")
    return bool(configured) and normalize_server_url(configured) == normalize_server_url(server_url)


def _is_open(state: dict) -> bool:
    """Whether anybody may still come first. With SERVER_URL set, whoever runs
    Beacon has chosen the server."""
    return bool(state.get("open")) and not os.getenv("SERVER_URL")


def _used_so_far() -> list[dict]:
    """Every server an account has signed in at, or a key was made for."""
    found: list[dict] = []

    def add(server_type, server_url) -> None:
        if not (isinstance(server_type, str) and isinstance(server_url, str) and server_url):
            return
        if not any(_same(e, server_type, server_url) for e in found):
            found.append({"server_type": server_type.lower(), "server_url": server_url})

    for document in accounts.all_servers():
        data = document.read()
        if data.get("known_accounts"):
            add(data.get("server_type"), data.get("server_url"))
    for document in accounts.all_settings():
        data = document.read()
        # Filed under the address there, which says nothing about a Plex server.
        if data.get("server_type") != "plex":
            add(data.get("server_type"), data.get("server_url"))
    for account in device_keys.accounts_with_keys():
        add(account.server_type, account.server_url)
    return found


def _state() -> dict:
    stored = section(installation().read(), _SECTION)
    if stored:
        return stored
    used = _used_so_far()
    first = {"open": not used, "allowed": used}

    def note(data: dict) -> None:
        if not section(data, _SECTION):
            data[_SECTION] = first

    state = section(installation().update(note), _SECTION) or first
    logger.info(
        "[login-servers] Open until an administrator signs in"
        if _is_open(state)
        else f"[login-servers] {len(_entries(state, 'allowed'))} server(s) allowed"
    )
    return state


def _allows(state: dict, server_type: str, server_url: str) -> bool:
    return (
        _is_open(state)
        or _is_fixed(server_type, server_url)
        or any(_same(e, server_type, server_url) for e in _entries(state, "allowed"))
    )


def is_allowed(server_type: str, server_url: str) -> bool:
    return not auth.HOSTED or _allows(_state(), server_type, server_url)


def may_stay(server_type: str, server_url: str, address: str, username: str) -> bool:
    """Whether a session signed in there still counts. A Plex login plex.tv
    has not confirmed only did while the login was open: until then a server
    may call itself what it likes."""
    if not is_allowed(server_type, server_url):
        return False
    if not auth.HOSTED or server_type.lower() != "plex" or username:
        return True
    return _is_open(_state()) or _is_fixed(server_type, address)


def _note_asked(server_type: str, server_url: str, address: str) -> None:
    """For the administrator's list. The address is a stranger's to choose."""
    parts = urlsplit(address)
    if parts.scheme not in ("http", "https") or "@" in parts.netloc or len(address) > _MAX_ADDRESS:
        return
    now = int(time.time())

    def note(data: dict) -> None:
        state = dict(section(data, _SECTION))
        asked = _entries(state, "asked")
        known = next((e for e in asked if _same(e, server_type, server_url)), None)
        if known and now - int(known.get("at") or 0) < _ASKED_AGAIN_SECONDS:
            return
        entry = {
            "server_type": server_type.lower(),
            "server_url": server_url,
            "address": address,
            "at": now,
        }
        state["asked"] = [entry, *(e for e in asked if e is not known)][:_MAX_ASKED]
        data[_SECTION] = state

    installation().update(note, keep_damaged=True)


def _refuse(server_type: str, server_url: str, address: str) -> None:
    logger.warning(f"[login-servers] Refused a sign-in at {address}: server not allowed")
    _note_asked(server_type, server_url, address)
    raise LoginFailed(REASON_SERVER_NOT_ALLOWED, address)


def check(server_type: str, url: str) -> None:
    """Before anything is sent to `url`. Raises LoginFailed. Plex is only
    known once plex.tv has said which server it is, see admit()."""
    if server_type.lower() != "plex" and not is_allowed(server_type, url):
        _refuse(server_type, url, url)


def _add(data: dict, server_type: str, server_url: str, address: str) -> None:
    state = dict(section(data, _SECTION))
    entry = {"server_type": server_type.lower(), "server_url": server_url, "address": address}
    state["allowed"] = [*_entries(state, "allowed"), entry]
    data[_SECTION] = state


def admit(server_type: str, server_url: str, address: str, confirmed: bool, admin: bool) -> bool:
    """The last word on a login that has been verified. True if it was the
    first administrator's, whose server is now the one allowed. `server_url`
    is what the rules know the server by, `confirmed` whether that is more
    than the server's own claim."""
    if not auth.HOSTED:
        return False
    closed_now = False

    def close(data: dict) -> None:
        nonlocal closed_now
        state = dict(section(data, _SECTION))
        if not state.get("open"):
            return
        closed_now = True
        data[_SECTION] = {**state, "open": False}
        if not _is_fixed(server_type, server_url):
            _add(data, server_type, server_url, address)

    state = _state()
    if os.getenv("SERVER_URL"):
        # Whoever runs Beacon has chosen, and that was the right address.
        # Taking SERVER_URL away later opens nothing.
        decided = _is_fixed(server_type, address)
    else:
        decided = admin and confirmed
    if state.get("open") and decided:
        installation().update(close)
        if closed_now:
            logger.info(f"[login-servers] Closed, starting with {address}")
        state = _state()
    if _is_fixed(server_type, address):
        # Everything after the login only knows a Plex server by its id.
        if not _allows(state, server_type, server_url):
            installation().update(lambda data: _add(data, server_type, server_url, address))
        return closed_now
    if not confirmed and not _is_open(state):
        raise LoginFailed(REASON_PLEX_UNCONFIRMED, address)
    if not _allows(state, server_type, server_url):
        _refuse(server_type, server_url, address)
    return closed_now


def _shown(entry: dict) -> dict:
    return {
        "server_type": entry.get("server_type", ""),
        "server_url": entry.get("server_url", ""),
        "address": entry.get("address") or entry.get("server_url", ""),
    }


def overview() -> dict:
    state = _state()
    # A Plex server in SERVER_URL has an entry for its id, but is not a choice.
    allowed = [
        e
        for e in _entries(state, "allowed")
        if not _is_fixed(str(e.get("server_type", "")), _shown(e)["address"])
    ]
    asked = [
        {**_shown(e), "at": e.get("at", 0)}
        for e in _entries(state, "asked")
        if not _allows(state, str(e.get("server_type", "")), str(e.get("server_url", "")))
    ]
    return {"allowed": [_shown(e) for e in allowed], "asked": asked}


def allow(server_type: str, server_url: str) -> bool:
    """One of those that were refused; False for any other."""
    done = False

    def change(data: dict) -> None:
        nonlocal done
        state = dict(section(data, _SECTION))
        asked = _entries(state, "asked")
        entry = next((e for e in asked if _same(e, server_type, server_url)), None)
        if entry is None:
            return
        done = True
        state["asked"] = [e for e in asked if e is not entry]
        state["allowed"] = [*_entries(state, "allowed"), _shown(entry)]
        data[_SECTION] = state

    installation().update(change, must_save=True)
    return done


def remove(server_type: str, server_url: str) -> bool:
    """Off either list."""
    done = False

    def change(data: dict) -> None:
        nonlocal done
        state = dict(section(data, _SECTION))
        for name in ("allowed", "asked"):
            entries = _entries(state, name)
            kept = [e for e in entries if not _same(e, server_type, server_url)]
            if len(kept) != len(entries):
                done = True
                state[name] = kept
        data[_SECTION] = state

    installation().update(change, must_save=True)
    return done
