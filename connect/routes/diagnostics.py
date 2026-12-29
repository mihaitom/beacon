"""routes/diagnostics.py - the setup summary and the log view in Settings.

The summary (GET /diagnostics) holds no addresses or names, so every signed-in
session may ask for it. The log is different: it names addresses, speakers,
accounts and songs, on a server those of every user. Only an administrator of
the media server reads it there. Without Docker it is also whoever sits at the
machine Beacon runs on: the desktop app's window talks to its own connect over
loopback. See core/diagnostics.py and core/log_reader.py.
"""

import asyncio
import ipaddress
import time

from fastapi import APIRouter, Depends, HTTPException, Query
from fastapi.responses import StreamingResponse

from core import auth, client_origin, diagnostics, log_names, log_reader
from core.auth import require_token
from core.session import SessionState, require_authenticated_session

router = APIRouter(dependencies=[Depends(require_token)])


@router.get("/diagnostics")
async def get_diagnostics(session: SessionState = Depends(require_authenticated_session)):
    return await diagnostics.report(session.media)


def _on_this_machine() -> bool:
    """Whether the request comes from the machine connect runs on. Never in the
    Docker image: a tunnel on the same host makes everybody look local there."""
    if auth.HOSTED:
        return False
    try:
        return ipaddress.ip_address(client_origin.current() or "").is_loopback
    except ValueError:
        return False


def require_log_reader(
    session: SessionState = Depends(require_authenticated_session),
) -> SessionState:
    if not (session.account_is_admin or _on_this_machine()):
        raise HTTPException(status_code=403, detail="Server administrator rights required")
    return session


def _filters(
    start: str = "",
    end: str = "",
    problems: bool = False,
    category: list[str] = Query(default=[]),
    q: str = "",
) -> log_reader.Filters:
    return log_reader.Filters(start, end, problems, tuple(category), q)


@router.get("/diagnostics/log", dependencies=[Depends(require_log_reader)])
async def get_log(since: str | None = None, filters: log_reader.Filters = Depends(_filters)):
    """The newest entries through the filters, or with `since` (the cursor
    of the last answer) only what was written after it."""
    if since:
        return await asyncio.to_thread(log_reader.read_since, since, filters)
    return await asyncio.to_thread(log_reader.read, filters)


@router.get("/diagnostics/log/download", dependencies=[Depends(require_log_reader)])
async def download_log(filters: log_reader.Filters = Depends(_filters)):
    if not await asyncio.to_thread(log_reader.log_files):
        raise HTTPException(status_code=404, detail="No log yet")
    name = time.strftime("beacon-%Y%m%d-%H%M.log")
    # What the view shows; unfiltered, the files as they are.
    unfiltered = filters == log_reader.Filters()
    return StreamingResponse(
        log_reader.chunks() if unfiltered else log_reader.filtered_chunks(filters),
        media_type="text/plain; charset=utf-8",
        headers={"Content-Disposition": f'attachment; filename="{name}"'},
    )


@router.get("/diagnostics/log/names", dependencies=[Depends(require_log_reader)])
def get_log_names() -> dict[str, list[str]]:
    """The names the log view replaces before the log is shared."""
    return log_names.known_names()
