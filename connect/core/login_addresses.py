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

None where SERVER_LOCK is set, see core/media_login.py's internal_url_for().
"""

import hashlib
import time

from core import accounts
from core.accounts import normalize_server_url
from core.store import section

#: How long a confirmed login counts without the login address having been
#: asked again.
CONFIRMED_FOR_SECONDS = 90 * 86400
# A reload confirms the same login again; writing the file once a day is enough.
_REFRESH_SECONDS = 86400
# A Subsonic login is salted anew on every device, so an account has several.
_MAX_LOGINS_PER_ACCOUNT = 20


def _login_key(server_type: str, server_url: str, credential: str) -> str:
    raw = f"{server_type}|{normalize_server_url(server_url)}|{credential}"
    return hashlib.sha256(raw.encode()).hexdigest()


def chosen(server_type: str, server_url: str, username: str) -> str:
    """The account's internal address, "" for none."""
    if not username:
        return ""
    data = accounts.secrets(server_type, server_url, username).read()
    return section(data, "login_address").get("internal_url", "")


def choose(server_type: str, server_url: str, username: str, internal_url: str) -> None:
    """Sets the account's internal address; "" removes it, and with it the
    logins remembered for it."""
    if not username:
        return

    def change(data: dict) -> None:
        if section(data, "login_address").get("internal_url", "") == internal_url:
            return
        if internal_url:
            data["identity"] = accounts.identity(server_type, server_url, username)
            logins = section(data, "login_address").get("logins", {})
            data["login_address"] = {"internal_url": internal_url, "logins": logins}
        else:
            data.pop("login_address", None)

    accounts.secrets(server_type, server_url, username).update(change)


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

    def change(data: dict) -> None:
        address = section(data, "login_address")
        if not address:
            return
        logins = address["logins"]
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
        address["logins"] = {k: logins[k] for k in newest[:_MAX_LOGINS_PER_ACCOUNT]}

    accounts.secrets(server_type, server_url, username).update(change)


def confirmed_login(
    server_type: str, server_url: str, credential: str, now: float | None = None
) -> tuple[str, bool] | None:
    """(username, is_admin) as the login address last confirmed them for
    exactly this login, or None."""
    stamp = time.time() if now is None else now
    login = _login_key(server_type, server_url, credential)
    for document in accounts.secrets_on(server_type, server_url):
        known = section(document.read(), "login_address").get("logins", {}).get(login)
        if known and stamp - known["confirmed_at"] < CONFIRMED_FOR_SECONDS:
            return known["username"], known["is_admin"]
    return None


def forget_login(server_type: str, server_url: str, credential: str) -> None:
    """The login address has refused this login, so it no longer counts
    while that address is down either."""
    login = _login_key(server_type, server_url, credential)
    for document in accounts.secrets_on(server_type, server_url):
        document.update(
            lambda data: section(data, "login_address").get("logins", {}).pop(login, None)
        )
