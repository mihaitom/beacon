"""routes/diagnostics.py - the setup summary and the log view in Settings.

The summary (GET /diagnostics) holds no addresses or names, so every signed-in
session may ask for it. The log is different: it names addresses, speakers,
accounts and songs, on a server those of every user. Only an administrator of
the media server reads it there, or whoever sits at the machine Beacon runs
on - which is always the case for the desktop app, whose window talks to its
own connect over loopback. See core/diagnostics.py and core/log_reader.py.
"""

import asyncio
import ipaddress
import time
from typing import Literal

from fastapi import APIRouter, Depends, HTTPException, Query
from fastapi.responses import StreamingResponse

from core import client_origin, diagnostics, log_reader
from core.auth import require_token
from core.session import SessionState, require_authenticated_session

router = APIRouter(dependencies=[Depends(require_token)])


@router.get("/diagnostics")
async def get_diagnostics(session: SessionState = Depends(require_authenticated_session)):
    return await diagnostics.report(session.media)


def _on_this_machine() -> bool:
    """Whether the request comes from the machine connect runs on. Behind the
    Docker image's nginx this is the browser's own address, not nginx's."""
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


Source = Literal["connect", "app", "app-previous"]


def _filters(
    start: str = "",
    end: str = "",
    problems: bool = False,
    category: list[str] = Query(default=[]),
    q: str = "",
) -> log_reader.Filters:
    return log_reader.Filters(start, end, problems, tuple(category), q)


@router.get("/diagnostics/log", dependencies=[Depends(require_log_reader)])
async def get_log(
    source: Source = "connect",
    since: str | None = None,
    filters: log_reader.Filters = Depends(_filters),
):
    """The newest entries through the filters, or with `since` (the cursor
    of the last answer) only what was written after it."""
    if since:
        return await asyncio.to_thread(log_reader.read_since, source, since, filters)
    return await asyncio.to_thread(log_reader.read, source, filters)


@router.get("/diagnostics/log/download", dependencies=[Depends(require_log_reader)])
async def download_log(source: Source = "connect"):
    if not await asyncio.to_thread(log_reader.source_files, source):
        raise HTTPException(status_code=404, detail="No log yet")
    prefix = "beacon" if source == "connect" else f"beacon-{source}"
    name = time.strftime(f"{prefix}-%Y%m%d-%H%M.log")
    return StreamingResponse(
        log_reader.chunks(source),
        media_type="text/plain; charset=utf-8",
        headers={"Content-Disposition": f'attachment; filename="{name}"'},
    )
