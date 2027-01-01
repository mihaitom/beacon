"""core/login_tries.py - too many wrong passwords at the login page.

On a Docker install only, where the login can be open to the internet. The
media server behind it sees every guess come from connect, so its own limit
(if it has one) cannot tell who is guessing.

Counted per address and per account: the account's own limit stops a guesser
who changes address. Neither may lock out people who do nothing wrong, so a
login that has worked goes past, and a device that keeps sending its outdated
one counts once. The logins devices keep go past after a restart as well.
"""

import hashlib
import hmac
import json
import logging
import secrets
import threading
import time
from collections import OrderedDict
from collections.abc import Callable
from urllib.parse import parse_qs

from fastapi import Request

from core import auth
from core.accounts import normalize_server_url
from core.party import RateLimiter
from core.store import installation_secrets, section
from core.trusted_proxies import client_ip
from media.login_errors import (
    REASON_REJECTED,
    REASON_TOO_MANY_TRIES,
    LoginFailed,
    login_failed,
)

logger = logging.getLogger("connect.login_tries")

_LIMIT, _WINDOW = 10, 300.0
_MAX_REMEMBERED = 2000

_limiter = RateLimiter()
_lock = threading.Lock()
# Digests of logins, True for one that worked. Salted, so that a memory dump
# holds nothing to try passwords against in advance.
_seen: OrderedDict[str, bool] = OrderedDict()
_salt = secrets.token_hex(16)

# In secrets.json: {"key": ..., "logins": {digest: {"at": ..., "session": ...}}}
_SECTION = "confirmed_logins"
# A Subsonic login is salted anew on every device, so an account has several.
_MAX_KEPT_PER_SESSION = 20
_MAX_KEPT = 1000
_KEEP_AGAIN_SECONDS = 86400


def client_address(request: Request) -> str:
    """Who asks, as a FastAPI dependency."""
    peer = request.client.host if request.client else ""
    return client_ip(peer, request.headers.get("x-forwarded-for"))


def _server(server_type: str, url: str) -> str:
    return f"{server_type}:{normalize_server_url(url)}"


def _digest(*parts: str) -> str:
    raw = json.dumps((_salt, *parts)).encode()
    return hashlib.sha256(raw).hexdigest()


def _kept_digest(kept: dict, *parts: str) -> str:
    key = str(kept.get("key", "")).encode()
    return hmac.new(key, json.dumps(parts).encode(), hashlib.sha256).hexdigest()


def _is_kept(*parts: str) -> bool:
    kept = section(installation_secrets().read(), _SECTION)
    return _kept_digest(kept, *parts) in section(kept, "logins")


def _forget_kept(*parts: str) -> None:
    if not _is_kept(*parts):
        return

    def change(data: dict) -> None:
        kept = section(data, _SECTION)
        section(kept, "logins").pop(_kept_digest(kept, *parts), None)

    installation_secrets().update(change, keep_damaged=True)


def subsonic_user(credential: str) -> str:
    return parse_qs(credential).get("u", [""])[0]


def _holds_password(server_type: str, credential: str) -> bool:
    """A Subsonic login without token and salt is the password itself, or a
    key somebody may have chosen. Neither is kept on disk, digest or not."""
    if server_type != "subsonic":
        return False
    sent = parse_qs(credential)
    return "p" in sent or "apiKey" in sent or not (sent.get("t") and sent.get("s"))


def keep(server_type: str, url: str, credential: str, session_id: str) -> None:
    """The server has just confirmed this login of a device, which goes on
    sending it: it goes past the limit after a restart too."""
    if not auth.HOSTED or _holds_password(server_type, credential):
        return
    user = subsonic_user(credential) if server_type == "subsonic" else ""
    parts = (_server(server_type, url), user, credential)
    now = int(time.time())

    def change(data: dict) -> None:
        kept = section(data, _SECTION)
        kept.setdefault("key", secrets.token_hex(32))
        logins = section(kept, "logins")
        login = _kept_digest(kept, *parts)
        if login in logins and now - logins[login]["at"] < _KEEP_AGAIN_SECONDS:
            return
        logins[login] = {"at": now, "session": session_id}
        newest = sorted(logins, key=lambda k: logins[k]["at"], reverse=True)
        own = [k for k in newest if logins[k]["session"] == session_id]
        surplus = set(own[_MAX_KEPT_PER_SESSION:])
        rest = [k for k in newest if k not in surplus]
        kept["logins"] = {k: logins[k] for k in rest[:_MAX_KEPT]}
        data[_SECTION] = kept

    installation_secrets().update(change, keep_damaged=True)


def issued(server_type: str, url: str, token: str) -> None:
    """The server has just given Beacon this token for a right password or an
    approval. The sign-in it is for comes in a request of its own."""
    _remember(_digest(_server(server_type, url), "", token), True)


def _remember(login: str, worked: bool) -> bool | None:
    """What was known of it before."""
    with _lock:
        before = _seen.pop(login, None)
        _seen[login] = worked
        while len(_seen) > _MAX_REMEMBERED:
            _seen.popitem(last=False)
    return before


def guarded[T](
    ask: Callable[[], T], client: str, server_type: str, url: str, username: str, secret: str
) -> T:
    """`ask`, which has the server check a login, unless there were too many
    wrong ones. Check and count sit around the call in its worker thread: a
    burst gets no further than there are threads."""
    if not auth.HOSTED:
        return ask()
    server = _server(server_type, url)
    parts = (server, username, secret)
    login = _digest(*parts)
    keys = [f"address:{client}"]
    if username:
        keys.append(f"account:{server}:{username.casefold()}")
    if (
        _seen.get(login) is not True
        and any(_limiter.exceeded(k, _LIMIT, _WINDOW) for k in keys)
        and not _is_kept(*parts)
    ):
        logger.warning(f"[login] Refused, too many wrong passwords: {username} from {client}")
        raise LoginFailed(REASON_TOO_MANY_TRIES, "Beacon")
    try:
        answer = ask()
    except Exception as e:
        if login_failed(e).reason == REASON_REJECTED:
            # A login that worked and no longer does is an old one, not a guess.
            old = _remember(login, False) is not None or _is_kept(*parts)
            _forget_kept(*parts)
            if not old:
                logger.warning(f"[login] Wrong password: {username} from {client}")
                for key in keys:
                    _limiter.hit(key, _LIMIT, _WINDOW)
        raise
    _remember(login, True)
    return answer


def forget_all() -> None:
    """For the tests."""
    _limiter.clear()
    with _lock:
        _seen.clear()
