"""routes/account_settings.py — GET/POST the settings that follow an
account across devices (language, recommendations opt-in, enabled lyrics
providers, autoplay batch size). See core/account_settings.py's own
docstring for why this exists and what it deliberately doesn't cover
(device-local settings, handled entirely in the renderer — see
services/accountKey.ts). Always the settings of the account signed in: the
identity in the request only says whose the app takes them for.
"""

import logging

from fastapi import APIRouter, Depends, HTTPException
from pydantic import BaseModel

from core import account_settings, accounts, server_link
from core.auth import require_token
from core.session import SessionState, require_authenticated_session

logger = logging.getLogger("connect.account_settings")
router = APIRouter(
    prefix="/account-settings",
    dependencies=[Depends(require_token), Depends(require_authenticated_session)],
)


class AccountSettingsPatch(BaseModel):
    server_type: str
    server_url: str
    username: str
    settings: dict


def _identity(
    session: SessionState, server_type: str, server_url: str, username: str
) -> tuple[str, str, str] | None:
    """Where the session's settings are filed; None for an account nobody
    could name. Refused for another account: a change made just before
    somebody else signed in would otherwise become theirs."""
    identity = session.settings_identity
    if identity is None:
        return None
    known = session.settings_identities.get(
        (server_type.lower(), accounts.normalize_server_url(server_url), username)
    )
    if known:
        return known
    asked = (server_type, server_url, username or identity[2])
    if accounts.settings(*asked).path != accounts.settings(*identity).path:
        raise HTTPException(status_code=403, detail="Not the account signed in")
    return identity


# Both handlers are sync `def`, not `async def`, on purpose: core/
# account_settings.py reads and writes a JSON file (and takes a
# threading.Lock around it), which would otherwise block the whole event
# loop — every stream, every WebSocket — for the duration. FastAPI runs a
# sync handler in its threadpool instead, which is exactly what blocking
# file IO wants.
@router.get("")
def get_account_settings(
    server_type: str,
    server_url: str,
    username: str,
    session: SessionState = Depends(require_authenticated_session),
) -> dict:
    identity = _identity(session, server_type, server_url, username)
    if identity is None:
        return {}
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
def update_account_settings(
    req: AccountSettingsPatch, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    identity = _identity(session, req.server_type, req.server_url, req.username)
    if identity is None:
        return {}
    saved = account_settings.save(*identity, req.settings)
    server_link.note_settings_changed(identity, req.settings)
    return saved
