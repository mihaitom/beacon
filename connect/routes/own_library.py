"""routes/own_library.py - Beacon's own library's API, passed through.

  GET, POST /own-library/{path}   the library's /library/v1/{path}

Only for a session signed in to Beacon's own library (it reports the
server type "beacon") and only for its admins. connect asks with the
session's own credential, so the library checks the account too and
stays safe alone. What the API answers is in library/internal/api.
"""

import asyncio
import logging
import re

from fastapi import APIRouter, Depends, HTTPException, Request, Response

from core.auth import require_token
from core.session import SessionState, require_authenticated_session
from media.subsonic import SubsonicClient

logger = logging.getLogger("connect.own_library")

router = APIRouter(prefix="/own-library", dependencies=[Depends(require_token)])

# Refusals always carry a detail: a bare 403 reads to the frontend as
# something in front of connect blocking it (services/connect/pollGate.ts),
# and a 401 as its own session lapsing.
NOT_OWN_LIBRARY = "not_own_library"
NOT_ADMIN = "not_admin"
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


@router.api_route("/{path:path}", methods=["GET", "POST"])
async def own_library_api(
    path: str, request: Request, session: SessionState = Depends(require_authenticated_session)
):
    media = _library(session)
    if not session.account_is_admin:
        raise HTTPException(status_code=403, detail=NOT_ADMIN)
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
