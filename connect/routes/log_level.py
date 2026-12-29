"""routes/log_level.py — GET/POST the backend's own runtime log verbosity.

Settings' log-level dropdown (SettingsView.vue) reads/writes this instead of
requiring the LOG_LEVEL env var + a container restart. For everyone on this
Beacon, so on a Docker install only an administrator sets it.
"""

import logging

from fastapi import APIRouter, Depends, HTTPException
from pydantic import BaseModel

from core.auth import require_token
from core.log_level import LEVELS, apply, current_level
from core.session import require_authenticated_session, require_installation_admin

logger = logging.getLogger("connect.log_level")
router = APIRouter(dependencies=[Depends(require_token), Depends(require_authenticated_session)])


class LogLevelRequest(BaseModel):
    level: str


@router.get("/log-level")
async def get_log_level():
    return {"level": current_level(), "levels": LEVELS}


@router.post("/log-level", dependencies=[Depends(require_installation_admin)])
async def set_log_level(req: LogLevelRequest):
    level = req.level.strip().upper()
    if level not in LEVELS:
        raise HTTPException(status_code=422, detail=f"Invalid log level: {req.level!r}")
    apply(level)
    return {"level": level}
