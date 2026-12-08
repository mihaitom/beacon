"""core/login_addresses.py - the internal address an account chose for its
media server on the login page (see docs/plans/login-connection-options.md).

The address somebody signs in with says who they are; the internal one only
supplies the music. It belongs to the account, not to the device it was
entered on: all devices of an account share one session, so a phone without
it would otherwise move a running cast back to the detour.

Next to it, the logins of such an account that the login address has
confirmed, as hashes. They keep the music going on the internal address while
the login address cannot be reached, without taking the internal server's
word for who is asking.

The operator's NAVIDROME_INTERNAL_URL/JELLYFIN_INTERNAL_URL and SERVER_LOCK
come first, see core/media_login.py's internal_url_for().
"""

import hashlib
import json
import logging
import os
import threading
import time

from core.cast_permissions import normalize_server_url
from core.paths import data_dir

logger = logging.getLogger("connect.login_addresses")

_PATH = os.path.join(data_dir(), "login_addresses.json")

# Read-modify-write over one file, from threadpool workers.
_lock = threading.Lock()

#: How long a confirmed login counts without the login address having been
#: asked again.
CONFIRMED_FOR_SECONDS = 90 * 86400
# A reload confirms the same login again; writing the file once a day is enough.
_REFRESH_SECONDS = 86400
# A Subsonic login is salted anew on every device, so an account has several.
_MAX_LOGINS_PER_ACCOUNT = 20


def _account_key(server_type: str, server_url: str, username: str) -> str:
    return f"{server_type}|{normalize_server_url(server_url)}|{username.casefold()}"


def _login_key(server_type: str, server_url: str, credential: str) -> str:
    raw = f"{server_type}|{normalize_server_url(server_url)}|{credential}"
    return hashlib.sha256(raw.encode()).hexdigest()


def _read() -> dict[str, dict] | None:
    """The accounts by key, None for a file that exists and cannot be read."""
    try:
        with open(_PATH, encoding="utf-8") as f:
            data = json.load(f)
    except FileNotFoundError:
        return {}
    except (OSError, ValueError) as e:
        logger.warning(f"[login-addresses] Load failed: {e}")
        return None
    if not isinstance(data, dict):
        logger.warning("[login-addresses] Load failed: not a JSON object")
        return None
    return data


def _write(accounts: dict[str, dict]) -> None:
    tmp = f"{_PATH}.tmp"
    try:
        os.makedirs(os.path.dirname(_PATH), exist_ok=True)
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(accounts, f, indent=2)
            f.flush()
            os.fsync(f.fileno())
        os.replace(tmp, _PATH)
    except OSError as e:
        logger.error(f"[login-addresses] Save failed: {e}")


def chosen(server_type: str, server_url: str, username: str) -> str:
    """The account's internal address, "" for none."""
    if not username:
        return ""
    with _lock:
        accounts = _read() or {}
    return accounts.get(_account_key(server_type, server_url, username), {}).get("internal_url", "")


def choose(server_type: str, server_url: str, username: str, internal_url: str) -> None:
    """Sets the account's internal address; "" removes it, and with it the
    logins remembered for it."""
    if not username:
        return
    key = _account_key(server_type, server_url, username)
    with _lock:
        # An unreadable file is started over: what it held can be typed again.
        accounts = _read() or {}
        if accounts.get(key, {}).get("internal_url", "") == internal_url:
            return
        if internal_url:
            accounts.setdefault(key, {"logins": {}})["internal_url"] = internal_url
        else:
            del accounts[key]
        _write(accounts)


def remember_login(
    server_type: str,
    server_url: str,
    username: str,
    credential: str,
    is_admin: bool,
    now: float | None = None,
) -> None:
    """The login address has just confirmed this login. Kept only for an
    account with an internal address, which is all it is needed for."""
    stamp = int(time.time() if now is None else now)
    login = _login_key(server_type, server_url, credential)
    with _lock:
        accounts = _read() or {}
        account = accounts.get(_account_key(server_type, server_url, username))
        if account is None:
            return
        logins = account["logins"]
        known = logins.get(login)
        if (
            known
            and known["is_admin"] == is_admin
            and known["username"] == username
            and stamp - known["confirmed_at"] < _REFRESH_SECONDS
        ):
            return
        logins[login] = {"username": username, "is_admin": is_admin, "confirmed_at": stamp}
        newest = sorted(logins, key=lambda k: logins[k]["confirmed_at"], reverse=True)
        account["logins"] = {k: logins[k] for k in newest[:_MAX_LOGINS_PER_ACCOUNT]}
        _write(accounts)


def confirmed_login(
    server_type: str, server_url: str, credential: str, now: float | None = None
) -> tuple[str, bool] | None:
    """(username, is_admin) as the login address last confirmed them for
    exactly this login, or None."""
    stamp = time.time() if now is None else now
    login = _login_key(server_type, server_url, credential)
    with _lock:
        accounts = _read() or {}
    for account in accounts.values():
        known = account["logins"].get(login)
        if known and stamp - known["confirmed_at"] < CONFIRMED_FOR_SECONDS:
            return known["username"], known["is_admin"]
    return None


def forget_login(server_type: str, server_url: str, credential: str) -> None:
    """The login address has refused this login, so it no longer counts
    while that address is down either."""
    login = _login_key(server_type, server_url, credential)
    with _lock:
        accounts = _read() or {}
        found = [a for a in accounts.values() if a["logins"].pop(login, None)]
        if found:
            _write(accounts)
