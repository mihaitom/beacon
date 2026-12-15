"""routes/take_in.py - music from a linked server taken into Beacon's own
library as files.

  GET  /own-library/take-in/sources   which linked servers hand out files
  POST /own-library/take-in/check     what taking these in would do
  POST /own-library/take-in           queue them

The rest (the queue's state, stopping it, clearing what is through) is the
library's own API, passed on by routes/own_library.py.

An artist, album or song is named by its id as the app has it; connect
reads its songs on the linked server (core/take_in.py) and hands them to
the library, which checks them against what it has and fetches each file
back through routes/library_take_in.py. Administrators of the library only,
which the library decides. Only where the linked server hands out its
files, asked of it every time (docs/plans/own-library.md, "Taking music in
from other servers").
"""

import asyncio
import json
import logging

from fastapi import APIRouter, Depends, HTTPException
from pydantic import BaseModel, Field

from core import take_in
from core.auth import require_token
from core.session import SessionState, require_authenticated_session
from media.base import UnknownServer, linked_client

from .own_library import LIBRARY_LOGIN, UNREACHABLE, _error_key, _library

logger = logging.getLogger("connect.take_in")

router = APIRouter(prefix="/own-library/take-in", dependencies=[Depends(require_token)])

# Reading a large artist on a slow server, and the library matching it.
_LIBRARY_SECONDS = 120


class TakeInRequest(BaseModel):
    server: str = Field(min_length=1, max_length=64)
    library: int
    artists: list[str] = Field(default_factory=list, max_length=100)
    albums: list[str] = Field(default_factory=list, max_length=500)
    songs: list[str] = Field(default_factory=list, max_length=take_in.MAX_SONGS)


@router.get("/sources")
async def sources(session: SessionState = Depends(require_authenticated_session)):
    """For each linked server, whether it hands this account its files: the
    menus offer taking music in only from those."""
    return {"servers": await take_in.sources(_library(session))}


async def _songs(session: SessionState, req: TakeInRequest) -> tuple[object, list[dict]]:
    media = _library(session)
    try:
        linked = linked_client(media, req.server)
    except UnknownServer as e:
        raise HTTPException(status_code=404, detail="unknown_server") from e
    if linked is media:
        raise HTTPException(status_code=404, detail="unknown_server")
    try:
        ids = take_in.ids_of(req.server, req.artists, req.albums, req.songs)
    except ValueError as e:
        raise HTTPException(status_code=400, detail="not_of_this_server") from e
    try:
        if not await take_in.may_download(linked):
            raise HTTPException(status_code=403, detail="downloads_not_allowed")
        songs = await take_in.read(linked, *ids)
    except take_in.TooMany as e:
        raise HTTPException(status_code=413, detail="too_many_songs") from e
    except HTTPException:
        raise
    except Exception as e:
        logger.warning(f"[take-in] {req.server} not read: {e!r}")
        raise HTTPException(status_code=502, detail="server_unreadable") from e
    if not songs:
        raise HTTPException(status_code=404, detail="nothing_found")
    return linked, songs


async def _ask(session: SessionState, path: str, req: TakeInRequest) -> dict:
    linked, songs = await _songs(session, req)
    payload = {
        "library": req.library,
        "server": req.server,
        "serverName": getattr(getattr(linked, "link", None), "name", "") or "",
        "songs": songs,
    }
    try:
        response = await asyncio.to_thread(
            _library(session).own_library_request,
            "POST",
            path,
            json.dumps(payload).encode(),
            None,
            _LIBRARY_SECONDS,
        )
    except Exception as e:
        logger.warning(f"[take-in] the library failed: {e}")
        raise HTTPException(status_code=502, detail=UNREACHABLE) from e
    if response.status_code == 401:
        raise HTTPException(status_code=502, detail=LIBRARY_LOGIN)
    if response.status_code == 503 and _error_key(response) == "unavailable":
        # The library runs without a connect it could fetch through.
        raise HTTPException(status_code=503, detail="unavailable")
    if response.status_code >= 500:
        raise HTTPException(status_code=502, detail=UNREACHABLE)
    if response.status_code != 200:
        raise HTTPException(status_code=response.status_code, detail=_error_key(response))
    return response.json()


@router.post("/check")
async def check(req: TakeInRequest, session: SessionState = Depends(require_authenticated_session)):
    """How many songs, how many the library has already, and whether the
    rest fits; nothing is queued."""
    return await _ask(session, "take-in/check", req)


@router.post("")
async def start(req: TakeInRequest, session: SessionState = Depends(require_authenticated_session)):
    """Queues the songs; the library works through them in the background."""
    answer = await _ask(session, "take-in", req)
    logger.info(f"[take-in] {answer.get('songs', 0)} songs asked for from {req.server}")
    return answer
