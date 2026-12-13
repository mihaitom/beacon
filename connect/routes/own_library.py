"""routes/own_library.py - Beacon's own library's API, passed through.

  POST /own-library/sign-in       the account password for a generated one
  GET, POST, PATCH, DELETE
       /own-library/{path}        the library's /library/v1/{path}

The library takes the account password only to hand out a password for
one sign-in, and that is what the login builds its Subsonic credential
from (docs/plans/own-library.md, "Accounts and passwords"). Everything
else is only for a session signed in to Beacon's own library (it reports
the server type "beacon"). connect asks with the session's own credential
and leaves deciding who may do what to the library, which checks every
request itself. What the API answers is in library/internal/api.
"""

import asyncio
import logging
import re

from fastapi import APIRouter, Depends, HTTPException, Request, Response
from pydantic import BaseModel

from core import media_login
from core.auth import require_token
from core.party import RateLimiter
from core.session import SessionState, require_authenticated_session
from core.trusted_proxies import client_ip
from media import http_client
from media.login_errors import (
    REASON_RATE_LIMITED,
    REASON_REJECTED,
    REASON_UNEXPECTED_RESPONSE,
    LoginFailed,
    json_answer,
    login_failed,
)
from media.subsonic import SubsonicClient

logger = logging.getLogger("connect.own_library")

router = APIRouter(prefix="/own-library", dependencies=[Depends(require_token)])

# Refusals always carry a detail: a bare 403 reads to the frontend as
# something in front of connect blocking it (services/connect/pollGate.ts),
# and a 401 as its own session lapsing.
NOT_OWN_LIBRARY = "not_own_library"
LIBRARY_LOGIN = "own_library_login"
UNREACHABLE = "own_library_unreachable"

# Plain path segments only, so nothing here leads outside /library/v1/.
_API_PATH = re.compile(r"^([A-Za-z0-9_-]+(/[A-Za-z0-9_-]+)*)?$")

_MAX_BODY = 1 << 20


def _library(session: SessionState) -> SubsonicClient:
    media = session.media
    if not isinstance(media, SubsonicClient) or media.server_software != "beacon":
        raise HTTPException(status_code=404, detail=NOT_OWN_LIBRARY)
    return media


class SignInRequest(BaseModel):
    url: str
    username: str
    password: str
    # What the sign-in is listed as in the account's passwords.
    name: str = ""
    # Where connect reaches the server instead of `url`, as for /config.
    internal_url: str = ""


def _sign_in_address(req: SignInRequest) -> str:
    if media_login.server_locked():
        locked = media_login.locked_urls()
        if locked and req.url.rstrip("/") not in locked:
            raise HTTPException(status_code=403, detail="not_the_locked_server")
        chosen = ""
    else:
        chosen = req.internal_url.strip()
    return (
        chosen or media_login.internal_url_for("subsonic", req.url, req.username) or req.url
    ).rstrip("/")


def _is_own_library(address: str) -> bool:
    """Asked without a login: every Subsonic server says what it is in a
    refusal too. Anything that does not answer that way is left to the
    login itself, which says better why it failed (a login page in front,
    a certificate, an address it cannot reach)."""
    try:
        response = http_client.get(
            f"{address}/rest/ping.view",
            params={"f": "json", "v": "1.16.1", "c": "beacon"},
            timeout=10,
        )
        answer = json_answer(response).get("subsonic-response", {})
    except Exception as e:
        logger.debug(f"[own-library] {address} is not asked to sign in: {e}")
        return False
    return isinstance(answer, dict) and answer.get("type") == "beacon"


# Wrong passwords, per address and per account, before connect stops asking
# the library: a browser gets past CONNECT_TOKEN through nginx, so nothing
# else stands between it and guessing. The account's own limit is what
# stops a guesser that changes address.
_FAILURES_PER_ADDRESS = (10, 300.0)
_FAILURES_PER_ACCOUNT = (10, 300.0)
limiter = RateLimiter()


def _sign_in(address: str, req: SignInRequest, client: str) -> dict:
    if not _is_own_library(address):
        raise HTTPException(status_code=404, detail=NOT_OWN_LIBRARY)
    buckets = (
        (f"sign-in:{client}", _FAILURES_PER_ADDRESS),
        (f"sign-in-user:{req.username.casefold()}", _FAILURES_PER_ACCOUNT),
    )
    if any(limiter.exceeded(key, *budget) for key, budget in buckets):
        logger.warning(
            f"[own-library] sign-in refused, too many tries: {req.username} from {client}"
        )
        raise LoginFailed(REASON_RATE_LIMITED, "Beacon")
    try:
        response = http_client.post(
            f"{address}/library/v1/sign-in",
            json={"username": req.username, "password": req.password, "name": req.name},
            # The library logs a refusal with it, for CrowdSec or fail2ban.
            headers={"X-Real-IP": client},
            timeout=15,
        )
    except Exception as e:
        raise login_failed(e) from e
    if response.status_code == 401:
        for key, budget in buckets:
            limiter.hit(key, *budget)
            limiter.prune(budget[1])
        raise LoginFailed(REASON_REJECTED, "Beacon's library")
    if response.status_code != 200:
        raise LoginFailed(REASON_UNEXPECTED_RESPONSE, f"HTTP {response.status_code}")
    return response.json()


@router.post("/sign-in")
async def sign_in(req: SignInRequest, request: Request):
    """404 not_own_library for any other server: the login then goes on as
    it always has. Otherwise the library's answer, the generated password
    in it."""
    address = _sign_in_address(req)
    peer = request.client.host if request.client else ""
    client = client_ip(peer, request.headers.get("x-forwarded-for"))
    answer = await asyncio.to_thread(_sign_in, address, req, client)
    logger.info(f"[own-library] {answer.get('username')} signed in")
    return answer


@router.api_route("/{path:path}", methods=["GET", "POST", "PATCH", "DELETE"])
async def own_library_api(
    path: str, request: Request, session: SessionState = Depends(require_authenticated_session)
):
    media = _library(session)
    if not _API_PATH.match(path):
        raise HTTPException(status_code=404, detail="not_found")
    body = await request.body()
    if len(body) > _MAX_BODY:
        raise HTTPException(status_code=413, detail="too_large")
    try:
        response = await asyncio.to_thread(media.own_library_request, request.method, path, body)
    except Exception as e:
        logger.warning(f"[own-library] {request.method} /{path} failed: {e}")
        raise HTTPException(status_code=502, detail=UNREACHABLE) from e
    if response.status_code == 401:
        # The session's credential no longer works there: the library's
        # problem, not this session's.
        raise HTTPException(status_code=502, detail=LIBRARY_LOGIN)
    if response.status_code >= 500:
        raise HTTPException(status_code=502, detail=UNREACHABLE)
    if response.status_code >= 400:
        # The library's key ({"error": ...}) as connect's detail.
        raise HTTPException(status_code=response.status_code, detail=_error_key(response))
    return Response(
        content=response.content,
        status_code=response.status_code,
        media_type=response.headers.get("content-type", "application/json"),
    )


def _error_key(response) -> str:
    try:
        answer = response.json()
    except ValueError:
        answer = None
    key = answer.get("error") if isinstance(answer, dict) else None
    return key if isinstance(key, str) and key else f"http_{response.status_code}"
