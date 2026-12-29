"""routes/login_servers.py - the media servers one may sign in at, for an
administrator (core/allowed_servers.py). Docker only: the desktop app belongs
to the person using it."""

import asyncio
import logging

from fastapi import APIRouter, Depends, HTTPException
from pydantic import BaseModel, Field

from core import allowed_servers, auth, local_mixes, media_login
from core.accounts import normalize_server_url
from core.auth import require_token
from core.session import SessionState, registry, require_installation_admin
from routes.playback import stop_playback

logger = logging.getLogger("connect.login_servers")
router = APIRouter(prefix="/login-servers", dependencies=[Depends(require_token)])


async def _admin(session: SessionState = Depends(require_installation_admin)) -> SessionState:
    # With SERVER_LOCK the operator has decided already.
    if not auth.HOSTED or (media_login.server_locked() and media_login.locked_urls()):
        raise HTTPException(status_code=404, detail="not_available")
    return session


class LoginServer(BaseModel):
    server_type: str = Field(max_length=20)
    server_url: str = Field(min_length=1, max_length=300)


def _is_own(server_type: str, server_url: str, session: SessionState) -> bool:
    return server_type == session.account_server_type and normalize_server_url(
        server_url
    ) == normalize_server_url(session.account_server_url)


def _overview(session: SessionState) -> dict:
    overview = allowed_servers.overview()
    for entry in overview["allowed"]:
        entry["mine"] = _is_own(entry["server_type"], entry["server_url"], session)
    return overview


async def _end(session: SessionState) -> None:
    """What it plays included: the speakers are not theirs any more."""
    try:
        await stop_playback(session)
        await session.visualizer.shutdown()
        local_mixes.stop_session(session.session_id)
    except Exception:
        logger.exception(f"[login-servers] Could not stop session {session.session_id}")
    await registry.remove(session.session_id)


async def sign_out_refused() -> None:
    """Ends the sessions of servers that are no longer allowed."""
    refused = [
        session
        for session in registry.all()
        if session.authenticated
        and not await asyncio.to_thread(
            allowed_servers.may_stay,
            session.account_server_type,
            session.account_server_url,
            session.media.base_url,
            session.account_username,
        )
    ]
    for session in refused:
        registry.sign_out(session)
    await asyncio.gather(*(_end(session) for session in refused))


@router.get("")
async def get_login_servers(session: SessionState = Depends(_admin)) -> dict:
    return await asyncio.to_thread(_overview, session)


@router.post("")
async def allow_login_server(req: LoginServer, session: SessionState = Depends(_admin)) -> dict:
    if not await asyncio.to_thread(allowed_servers.allow, req.server_type, req.server_url):
        raise HTTPException(status_code=404, detail="unknown_server")
    logger.info(f"[login-servers] {session.account_username} allowed {req.server_url}")
    return await asyncio.to_thread(_overview, session)


@router.delete("")
async def remove_login_server(
    server_type: str, server_url: str, session: SessionState = Depends(_admin)
) -> dict:
    if _is_own(server_type, server_url, session):
        raise HTTPException(status_code=409, detail="own_server")
    if not await asyncio.to_thread(allowed_servers.remove, server_type, server_url):
        raise HTTPException(status_code=404, detail="unknown_server")
    logger.info(f"[login-servers] {session.account_username} removed {server_url}")
    await sign_out_refused()
    return await asyncio.to_thread(_overview, session)
