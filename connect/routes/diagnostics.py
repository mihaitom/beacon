"""routes/diagnostics.py - what connect adds to the setup summary in
Settings > System. See core/diagnostics.py for what it holds and why it
holds no addresses or names."""

from fastapi import APIRouter, Depends

from core import diagnostics
from core.auth import require_token
from core.session import SessionState, require_authenticated_session

router = APIRouter(dependencies=[Depends(require_token)])


@router.get("/diagnostics")
async def get_diagnostics(session: SessionState = Depends(require_authenticated_session)):
    return await diagnostics.report(session.media)
