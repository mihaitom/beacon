"""routes/account_settings.py — GET/POST the settings that follow an
account across devices (language, recommendations opt-in, enabled lyrics
providers, autoplay batch size). See core/account_settings.py's own
docstring for why this exists and what it deliberately doesn't cover
(device-local settings, handled entirely in the renderer — see
services/accountKey.ts). Machine-to-machine, gated by CONNECT_TOKEN like
routes/log_level.py's control plane — the (server_type, server_url,
username) identity below is a partition key, not a credential.
"""

import logging

from fastapi import APIRouter, Depends
from pydantic import BaseModel

from core import account_settings, server_link
from core.auth import require_token

logger = logging.getLogger("connect.account_settings")
router = APIRouter(prefix="/account-settings", dependencies=[Depends(require_token)])


class AccountSettingsPatch(BaseModel):
    server_type: str
    server_url: str
    username: str
    settings: dict


# Both handlers are sync `def`, not `async def`, on purpose: core/
# account_settings.py reads and writes a JSON file (and takes a
# threading.Lock around it), which would otherwise block the whole event
# loop — every stream, every WebSocket — for the duration. FastAPI runs a
# sync handler in its threadpool instead, which is exactly what blocking
# file IO wants.
@router.get("")
def get_account_settings(server_type: str, server_url: str, username: str) -> dict:
    identity = (server_type, server_url, username)
    # The renderer does not know about a paired server: what it reads here
    # is simply the account's settings. A mirror, so the app still has them
    # with the server away.
    linked = server_link.pull_settings(identity)
    if linked:
        try:
            account_settings.save(*identity, linked)
        except OSError:
            # Logged where it failed. What the server said still counts.
            return {**account_settings.load(*identity), **linked}
    return account_settings.load(*identity)


@router.post("")
def update_account_settings(req: AccountSettingsPatch) -> dict:
    saved = account_settings.save(req.server_type, req.server_url, req.username, req.settings)
    server_link.note_settings_changed((req.server_type, req.server_url, req.username), req.settings)
    return saved
