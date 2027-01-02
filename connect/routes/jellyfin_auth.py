"""routes/jellyfin_auth.py — POST /jellyfin/login, Quick Connect

Converts a Jellyfin username/password into an AccessToken + user id via
Jellyfin's own /Users/AuthenticateByName, so the frontend can then call
POST /config exactly like it already does for Subsonic (see
routes/devices.py's ConfigRequest.credential, which expects an
already-resolved token for both server types, not a raw password).
Session-less, like /config's own first call — there's no session to attach
this to yet.

Quick Connect is an alternate login path: /jellyfin/quickconnect/initiate
starts a request and returns a short code the user approves on another
already-authenticated device (or Jellyfin's own web UI); the frontend then
polls /jellyfin/quickconnect/connect with the returned secret until it
reports authenticated=true, at which point that same call has already
exchanged the secret for a real token — no separate exchange step needed.
"""

import asyncio
import logging

from fastapi import APIRouter, Depends, HTTPException
from pydantic import BaseModel, Field

from core import allowed_servers, login_access, login_tries, media_gate, media_login
from core.auth import require_token
from core.client_id import jellyfin_login_device
from media.jellyfin import (
    authenticate_by_name,
    authenticate_with_quick_connect,
    check_quick_connect_authenticated,
    initiate_quick_connect,
)
from media.login_errors import (
    REASON_FORBIDDEN,
    REASON_QUICK_CONNECT_DISABLED,
    REASON_REJECTED,
    LoginFailed,
    login_failed,
)

logger = logging.getLogger("connect.jellyfin_auth")
router = APIRouter(dependencies=[Depends(require_token)])


class _ServerRequest(BaseModel):
    url: str
    # For a login page in front of the server, see ConfigRequest.access.
    access: dict | None = None
    # Which browser or app this is, in its own words. Missing from an older one.
    device: str = Field(default="", max_length=100)

    def login_device(self) -> str:
        """Hashed on the way, so nobody can name somebody else's device."""
        return jellyfin_login_device("login", self.device) if self.device else ""


def _address(url: str, access: dict | None) -> str:
    return media_gate.address_for(url, access) if access else url


async def _entered_access(req: _ServerRequest, username: str = "", password: str = ""):
    """(access, device key) for this login, see media_login.access_for().
    Every route here starts with it, before it asks the server anything."""
    await asyncio.to_thread(allowed_servers.check, "jellyfin", req.url)
    if req.access and media_login.server_locked():
        raise HTTPException(
            status_code=403, detail="This deployment does not allow an access of one's own"
        )
    return await asyncio.to_thread(
        media_login.access_for, "jellyfin", req.url, username, req.access, "", password
    )


async def _with_access_key(
    result: dict, req: _ServerRequest, access: dict | None, key: str, username: str, password: str
) -> dict:
    """Jellyfin has accepted the login, so the access is kept for it here:
    /config only gets the token and could not seal it with the password."""
    login_tries.issued("jellyfin", req.url, result["token"])
    if access and not key and username:
        key = await asyncio.to_thread(
            login_access.store, "jellyfin", req.url, username, password, access
        )
    return {**result, "access_key": key} if key else result


class JellyfinLoginRequest(_ServerRequest):
    username: str
    password: str


@router.post("/jellyfin/login")
async def jellyfin_login(
    req: JellyfinLoginRequest, client: str = Depends(login_tries.client_address)
):
    access, key = await _entered_access(req, req.username, req.password)
    try:
        result = await asyncio.to_thread(
            login_tries.guarded,
            lambda: authenticate_by_name(
                _address(req.url, access), req.username, req.password, req.login_device()
            ),
            client,
            "jellyfin",
            req.url,
            req.username,
            req.password,
        )
    except Exception as e:
        logger.warning(f"[jellyfin-login] {req.url} failed: {e}")
        raise login_failed(e) from e
    return await _with_access_key(result, req, access, key, req.username, req.password)


class JellyfinQuickConnectInitiateRequest(_ServerRequest):
    pass


@router.post("/jellyfin/quickconnect/initiate")
async def jellyfin_quickconnect_initiate(req: JellyfinQuickConnectInitiateRequest):
    access, _ = await _entered_access(req)
    try:
        return await asyncio.to_thread(
            initiate_quick_connect, _address(req.url, access), req.login_device()
        )
    except Exception as e:
        logger.warning(f"[jellyfin-quickconnect] {req.url} initiate failed: {e}")
        failed = login_failed(e)
        # Jellyfin answers a switched-off Quick Connect with 401 (403 on
        # older versions), which would otherwise read as a wrong password
        # on a form that never asked for one.
        if failed.reason in (REASON_REJECTED, REASON_FORBIDDEN):
            raise LoginFailed(REASON_QUICK_CONNECT_DISABLED, str(e)) from e
        raise failed from e


class JellyfinQuickConnectConnectRequest(_ServerRequest):
    secret: str


@router.post("/jellyfin/quickconnect/connect")
async def jellyfin_quickconnect_connect(req: JellyfinQuickConnectConnectRequest):
    """Polled by the login screen every couple of seconds. Returns
    {"authenticated": false} while the user hasn't approved the request on
    another device yet — once they have, this same call also does the
    secret→token exchange and returns {"authenticated": true, token,
    user_id, username} in one step, so the frontend never needs a third
    endpoint."""
    access, key = await _entered_access(req)
    address = _address(req.url, access)
    try:
        authenticated = await asyncio.to_thread(
            check_quick_connect_authenticated, address, req.secret
        )
    except Exception as e:
        logger.warning(f"[jellyfin-quickconnect] {req.url} status check failed: {e}")
        raise login_failed(e) from e

    if not authenticated:
        return {"authenticated": False}

    try:
        result = await asyncio.to_thread(authenticate_with_quick_connect, address, req.secret)
    except Exception as e:
        logger.warning(f"[jellyfin-quickconnect] {req.url} exchange failed: {e}")
        raise login_failed(e) from e
    return await _with_access_key(
        {"authenticated": True, **result}, req, access, key, result["username"], ""
    )
