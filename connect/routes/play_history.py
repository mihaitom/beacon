"""routes/play_history.py - the log behind the Stats page's dated figures.

Every route takes the account from the session /config verified, which
CONNECT_TOKEN alone does not identify (see core/play_history.py). A server
administrator may read another account on the same server, nothing more.
The path avoids "log" and "track", which ad-blocker lists match on.
"""

import asyncio
import os
import tempfile
from typing import Literal

from fastapi import APIRouter, Depends, HTTPException, Query, Request
from pydantic import BaseModel, Field

from core import cast_permissions, lastfm, play_history, play_history_import, server_link
from core.auth import require_token
from core.play_history import Account
from core.session import SessionState, require_authenticated_session

router = APIRouter(prefix="/play-history", dependencies=[Depends(require_token)])

_MAX_TEXT = 2000
# A ListenBrainz export of a decade of daily listening is tens of megabytes.
_MAX_EXPORT_BYTES = 512 * 1024 * 1024

# Matches core/play_history.py's PERIOD_DAYS, plus the one window that is
# not a number of days. Validated here so a typo comes back as a 422 naming
# the alternatives instead of silently meaning all-time.
Period = Literal["week", "month", "quarter", "half_yearly", "year", "all_time"]


class Listen(BaseModel):
    song_id: str = Field(max_length=_MAX_TEXT)
    title: str = Field(max_length=_MAX_TEXT)
    artist: str = Field(default="", max_length=_MAX_TEXT)
    artist_id: str = Field(default="", max_length=_MAX_TEXT)
    album: str = Field(default="", max_length=_MAX_TEXT)
    album_id: str = Field(default="", max_length=_MAX_TEXT)
    cover_art_id: str = Field(default="", max_length=_MAX_TEXT)
    genre: str = Field(default="", max_length=_MAX_TEXT)
    duration: float = Field(default=0, ge=0)


class ImportRequest(BaseModel):
    source: Literal["lastfm", "listenbrainz"]
    username: str = Field(min_length=1, max_length=200)
    again: bool = False


class Milestones(BaseModel):
    plays: int = Field(ge=0)
    hours: int = Field(ge=0)
    streak: int = Field(ge=0)
    records: int = Field(default=0, ge=0)


def _own(session: SessionState) -> Account | None:
    """None for a session the server gave no name for (possible on Plex):
    with nothing to file it under, it has no log."""
    if not session.account_username:
        return None
    return Account(
        session.account_server_type, session.account_server_url, session.account_username
    )


def _known_accounts(session: SessionState) -> list[str]:
    return cast_permissions.known_accounts(session.account_server_type, session.account_server_url)


def _require_admin(session: SessionState) -> None:
    if not session.account_is_admin:
        raise HTTPException(status_code=403, detail="Server administrator rights required")


def _readable_account(session: SessionState, username: str | None) -> Account | None:
    """The account a read is about: the session's own, or another one on
    the same server when a server administrator names it. None only for the
    session's own, nameless account (possible on Plex)."""
    own = _own(session)
    if username is None or (own is not None and username == own.username):
        return own
    _require_admin(session)
    if username not in _known_accounts(session):
        raise HTTPException(status_code=404, detail="No such account on this server")
    return Account(session.account_server_type, session.account_server_url, username)


def _empty_summary() -> dict:
    return {
        "available": False,
        "total": 0,
        "timestamps": [],
        "live_since": None,
        "recent_plays": {},
        "top": {"songs": [], "artists": [], "albums": [], "genres": []},
    }


# Sync `def` wherever only files are touched: FastAPI runs those in its
# threadpool, which keeps blocking IO off the event loop.
@router.post("")
def record_listen(
    listen: Listen, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    account = _own(session)
    if account is None:
        return {"recorded": False}
    recorded = play_history.record(account, listen.model_dump())
    if recorded and server_link.is_linked(account):
        server_link.wake()
    return {"recorded": recorded}


@router.get("/summary")
def get_summary(
    username: str | None = None,
    session: SessionState = Depends(require_authenticated_session),
) -> dict:
    account = _readable_account(session, username)
    if account is None:
        return {**_empty_summary(), "milestones": None}
    own = _own(session)
    if username is None:
        # A paired desktop shows the server's log; an administrator looking
        # at another account on this server still gets that account's own.
        from_server = server_link.summary_for(own)
        if from_server is not None:
            return from_server
    result = play_history.summary(account)
    if username is None or (own is not None and username == own.username):
        # Another account's milestones are nobody else's to celebrate.
        result["milestones"] = play_history.milestones(account)
    return result


@router.get("/charts")
def get_charts(
    period: Period = "all_time",
    username: str | None = None,
    session: SessionState = Depends(require_authenticated_session),
) -> dict:
    """The same charts for one window, which is what the Stats page's period
    picker asks for. Readable exactly like the summary: own account, or
    another one for a server administrator."""
    account = _readable_account(session, username)
    if account is None:
        return {"period": period, "total": 0, "top": _empty_summary()["top"]}
    if username is None:
        # A paired desktop shows the server's log; an administrator looking
        # at another account on this server still gets that account's own.
        from_server = server_link.charts_for(account, period)
        if from_server is not None:
            return from_server
    return play_history.period_charts(account, period)


# A calendar day, with room for the 25-hour one a clock change makes.
_MAX_WINDOW_SECONDS = 2 * 86_400


@router.get("/plays")
def get_plays(
    since: int = Query(ge=0),
    until: int = Query(ge=0),
    username: str | None = None,
    session: SessionState = Depends(require_authenticated_session),
) -> dict:
    """The plays of one day of the listening year, in the order played.
    Readable exactly like the summary: own account, or another one for a
    server administrator."""
    if not 0 < until - since <= _MAX_WINDOW_SECONDS:
        raise HTTPException(status_code=422, detail="The window has to be one day at most")
    account = _readable_account(session, username)
    if account is None:
        return {"items": [], "more": False}
    if username is None:
        from_server = server_link.plays_for(account, since, until)
        if from_server is not None:
            return from_server
    return play_history.plays_between(account, since, until)


@router.get("/accounts")
def get_accounts(session: SessionState = Depends(require_authenticated_session)) -> dict:
    _require_admin(session)
    return {"accounts": sorted(_known_accounts(session), key=str.casefold)}


@router.put("/milestones")
def put_milestones(
    seen: Milestones, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    account = _own(session)
    if account is not None:
        play_history.save_milestones(account, seen.model_dump())
        server_link.note_milestones(account, seen.model_dump())
    return {"status": "ok"}


# ── importing ────────────────────────────────────────────────────────────
#
# The local_* helpers do the work on the log kept here. A desktop paired with
# a server passes all three on instead (core/server_link.py), since the page
# shows the server's log; the server runs the same helpers for it from
# routes/device_link.py.


async def local_import_status(account: Account) -> dict:
    saved = await asyncio.to_thread(play_history.import_state, account)
    return play_history_import.status(account, saved)


async def local_start_import(account: Account, req: ImportRequest) -> dict:
    if req.source == "lastfm" and not lastfm.is_configured():
        raise HTTPException(status_code=409, detail="No Last.fm API key configured")
    saved = await asyncio.to_thread(play_history.import_state, account)
    play_history_import.start(account, req.source, req.username, saved, again=req.again)
    return play_history_import.status(account, saved)


async def receive_export(request: Request) -> str:
    """The raw body written to a file, its path returned: an export can be
    larger than is worth holding in memory. The caller removes the file."""
    os.makedirs(play_history._DIR, exist_ok=True)
    handle, path = tempfile.mkstemp(dir=play_history._DIR, suffix=".zip")
    try:
        size = 0
        with os.fdopen(handle, "wb") as file:
            async for chunk in request.stream():
                size += len(chunk)
                if size > _MAX_EXPORT_BYTES:
                    raise HTTPException(status_code=413, detail="Larger than any export")
                await asyncio.to_thread(file.write, chunk)
    except BaseException:
        os.remove(path)
        raise
    return path


async def local_upload_export(account: Account, request: Request) -> dict:
    if play_history_import.is_running(account):
        raise HTTPException(status_code=409, detail="An import is already running")
    # Removed by the import once it has been read.
    play_history_import.start_export(account, await receive_export(request))
    return await local_import_status(account)


def _forwarded(call, *args) -> dict:
    """A paired desktop's answer from its server."""
    try:
        return call(*args)
    except server_link.LinkError as e:
        raise HTTPException(status_code=502, detail=f"Server: {e.state}") from e


def _account_with_log(session: SessionState) -> Account:
    account = _own(session)
    if account is None:
        raise HTTPException(status_code=409, detail="This account has no play history")
    return account


@router.get("/import")
async def get_import(session: SessionState = Depends(require_authenticated_session)) -> dict:
    account = _own(session)
    if account is None:
        return {"status": "none"}
    if await asyncio.to_thread(server_link.is_linked, account):
        return await asyncio.to_thread(_forwarded, server_link.import_status_on_server)
    return await local_import_status(account)


@router.post("/import")
async def start_import(
    req: ImportRequest, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    account = _account_with_log(session)
    if await asyncio.to_thread(server_link.is_linked, account):
        return await asyncio.to_thread(
            _forwarded, server_link.start_import_on_server, req.model_dump()
        )
    return await local_start_import(account, req)


@router.post("/import/listenbrainz-export")
async def upload_listenbrainz_export(
    request: Request, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    """The archive a listener downloaded from ListenBrainz, as the raw body."""
    account = _account_with_log(session)
    if not await asyncio.to_thread(server_link.is_linked, account):
        return await local_upload_export(account, request)
    path = await receive_export(request)
    try:
        return await asyncio.to_thread(_forwarded, server_link.upload_export_to_server, path)
    finally:
        await asyncio.to_thread(os.remove, path)
