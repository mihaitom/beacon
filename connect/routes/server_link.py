"""routes/server_link.py - this desktop's pairing with a Beacon server, for
its Settings page. The account comes from the verified session. See
core/server_link.py."""

import threading

from fastapi import APIRouter, Depends, HTTPException
from pydantic import BaseModel, Field

from core import device_keys, server_link, shared_claims
from core.auth import require_token
from core.server_link import LinkError
from core.session import SessionState, require_authenticated_session, session_account
from media.subsonic import SubsonicClient

router = APIRouter(prefix="/server-link", dependencies=[Depends(require_token)])

# The login page's "also share" leaves an existing pairing alone, quietly.
ALREADY_PAIRED = "already_paired"
# Held from the check that nothing is paired until the pairing is written:
# two at once would each have a key made, and one of them left unused.
_pairing = threading.Lock()


class PairRequest(BaseModel):
    url: str = Field(min_length=1, max_length=2000)
    key: str = Field(min_length=1, max_length=200)


class PairBySignInRequest(BaseModel):
    # What the key is listed as on the server, say "Beacon on Linux".
    label: str = Field(min_length=1, max_length=100)


def _require_available() -> None:
    if not server_link.AVAILABLE:
        raise HTTPException(status_code=404, detail="Not available on this installation")


@router.get("")
def get_link(session: SessionState = Depends(require_authenticated_session)) -> dict:
    return server_link.status(session_account(session))


@router.put("", dependencies=[Depends(_require_available)])
def pair(req: PairRequest, session: SessionState = Depends(require_authenticated_session)) -> dict:
    account = session_account(session)
    if account is None:
        raise HTTPException(status_code=409, detail="This account has no play history")
    try:
        return server_link.pair(
            account, device_keys.settings_identity_of(session), req.url, req.key
        )
    except LinkError as e:
        return {"available": True, "linked": False, "error": e.state}


@router.put("/by-sign-in", dependencies=[Depends(_require_available)])
def pair_by_sign_in(
    req: PairBySignInRequest, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    """Pairs with the Beacon whose library this session signed in to, with
    the sign-in itself instead of a key: the login page's "also share"
    box. Never with the address a caller names, only the session's own."""
    account = session_account(session)
    if account is None:
        raise HTTPException(status_code=409, detail="This account has no play history")
    media = session.media
    if not isinstance(media, SubsonicClient) or media.server_software != "beacon":
        raise HTTPException(status_code=404, detail="Not signed in to a Beacon")
    login = media.token_login()
    if login is None:
        raise HTTPException(status_code=409, detail="No sign-in to hand on")
    if not _pairing.acquire(blocking=False):
        raise HTTPException(status_code=409, detail=ALREADY_PAIRED)
    try:
        if server_link.current() is not None:
            raise HTTPException(status_code=409, detail=ALREADY_PAIRED)
        return server_link.pair_by_sign_in(
            account,
            device_keys.settings_identity_of(session),
            session.account_server_url,
            login,
            req.label,
        )
    except LinkError as e:
        return {"available": True, "linked": False, "error": e.state}
    finally:
        _pairing.release()


@router.delete("", dependencies=[Depends(_require_available)])
def unpair(_session: SessionState = Depends(require_authenticated_session)) -> dict:
    shared_claims.withdraw()
    server_link.unpair()
    return {"available": True, "linked": False}
