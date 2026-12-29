"""core/login_tries.py - too many wrong passwords at the login page.

On a Docker install only, where the login can be open to the internet. The
media server behind it sees every guess come from connect, so its own limit
(if it has one) cannot tell who is guessing.

Counted per address and per account: the account's own limit stops a guesser
who changes address. Neither may lock out people who do nothing wrong, so a
login that has worked goes past, and a device that keeps sending its outdated
one counts once.
"""

import hashlib
import logging
import secrets
import threading
from collections import OrderedDict
from collections.abc import Callable

from fastapi import Request

from core import auth
from core.accounts import normalize_server_url
from core.party import RateLimiter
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


def client_address(request: Request) -> str:
    """Who asks, as a FastAPI dependency."""
    peer = request.client.host if request.client else ""
    return client_ip(peer, request.headers.get("x-forwarded-for"))


def _digest(*parts: str) -> str:
    return hashlib.sha256("\0".join((_salt, *parts)).encode()).hexdigest()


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
    server = f"{server_type}:{normalize_server_url(url)}"
    login = _digest(server, username, secret)
    keys = [f"address:{client}"]
    if username:
        keys.append(f"account:{server}:{username.casefold()}")
    if _seen.get(login) is not True and any(_limiter.exceeded(k, _LIMIT, _WINDOW) for k in keys):
        logger.warning(f"[login] Refused, too many wrong passwords: {username} from {client}")
        raise LoginFailed(REASON_TOO_MANY_TRIES, "Beacon")
    try:
        answer = ask()
    except Exception as e:
        # A login that worked and no longer does is an old one, not a guess.
        if login_failed(e).reason == REASON_REJECTED and _remember(login, False) is None:
            logger.warning(f"[login] Wrong password: {username} from {client}")
            _limiter.prune(_WINDOW)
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
