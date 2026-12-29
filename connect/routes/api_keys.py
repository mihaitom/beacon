"""routes/api_keys.py — GET /api-keys, POST /api-keys/{service}

The installation-wide keys for external services (core/api_keys.py). The
frontend's Settings section drives every one of them through here, so a new
keyed service is a registry entry plus its own module, not another pair of
routes.

For everyone on this Beacon, so on a Docker install only an administrator
sees and sets them. The key
itself is never sent back — only whether one is set, and whether it came
from the environment.
"""

from fastapi import APIRouter, Depends, HTTPException
from pydantic import BaseModel

from core import api_keys
from core.auth import require_token
from core.session import require_installation_admin

router = APIRouter(
    prefix="/api-keys", dependencies=[Depends(require_token), Depends(require_installation_admin)]
)


class ApiKeyRequest(BaseModel):
    key: str


def _statuses() -> dict:
    return {service: api_keys.status(service) for service in api_keys.SERVICES}


@router.get("")
def list_keys() -> dict:
    return {"keys": _statuses()}


# Sync `def`, like routes/account_settings.py's handlers and for the same
# reason: this writes a file, which would otherwise block the event loop.
@router.post("/{service}")
def set_key(service: str, req: ApiKeyRequest) -> dict:
    # The service is checked against the fixed registry rather than used as
    # a filename directly - see core/api_keys.py's own docstring.
    if service not in api_keys.SERVICES:
        raise HTTPException(status_code=404, detail=f"Unknown service {service!r}")
    api_keys.set(service, req.key)
    return {"keys": _statuses()}
