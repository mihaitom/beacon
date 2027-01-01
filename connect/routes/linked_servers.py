"""routes/linked_servers.py - linking further media servers to the account
(core/linked_servers.py). Everyone may, for themselves.

A refused login is never answered with 401: the app reads that as its own
session having ended and signs the user out of Beacon.
"""

import asyncio
import logging
from dataclasses import replace

from fastapi import APIRouter, Depends
from fastapi.responses import JSONResponse
from pydantic import BaseModel, Field

from core import linked_servers, login_tries
from core.auth import require_token
from core.linked_servers import LinkedServer, LinkRefused
from core.session import SessionState, require_authenticated_session
from media import linked_bridge
from media.login_errors import LoginFailed

logger = logging.getLogger("connect.linked_servers")
router = APIRouter(prefix="/linked-servers", dependencies=[Depends(require_token)])


class LinkRequest(BaseModel):
    server_type: str
    url: str = Field(max_length=2000)
    #: As in /config. Jellyfin takes a user name and password instead, which
    #: is exchanged for a token here and not kept.
    credential: str = Field(default="", max_length=8000)
    password: str = Field(default="", max_length=2000)
    user_id: str = ""
    machine_identifier: str = ""
    username: str = Field(default="", max_length=500)
    name: str = Field(default="", max_length=200)
    #: Plex, right after the PIN login: says whose the server token is.
    plex_account_token: str = Field(default="", max_length=2000)
    #: For a login page in front of the server, see ConfigRequest.access.
    access: dict | None = None
    #: The key of a linked server to sign in to again, or of an offered one.
    replaces: str = ""
    #: `credential` is a sign-in password another Beacon's library has just
    #: made for this link: revoked there if the link is not made.
    fresh_sign_in: bool = False


class QuickConnectRequest(BaseModel):
    url: str = Field(max_length=2000)
    access: dict | None = None
    replaces: str = ""
    #: From the first answer, to ask whether the code has been approved.
    secret: str = Field(default="", max_length=500)

    def server(self) -> LinkedServer:
        return LinkedServer(
            key="",
            name="",
            server_type="jellyfin",
            url=self.url,
            credential="",
            access=self.access,
        )


class RenameRequest(BaseModel):
    name: str = Field(min_length=1, max_length=200)


def _refused(error: LinkRefused) -> JSONResponse:
    return JSONResponse(
        {"detail": "Linking refused", "error": "link_refused", "reason": error.reason},
        status_code=409,
    )


def _not_signed_in(error: LoginFailed) -> JSONResponse:
    status = 400 if error.status_code in (401, 403) else error.status_code
    return JSONResponse(error.body(), status_code=status)


def _answer(session: SessionState) -> dict:
    confirmed = linked_servers.account_of(session) is not None
    return {
        "allowed": linked_servers.linking_allowed(),
        "account_confirmed": confirmed,
        "servers": linked_servers.listed(session),
        "offered": linked_servers.offered(session),
    }


@router.get("")
async def get_linked(
    check: bool = False, session: SessionState = Depends(require_authenticated_session)
):
    """`check` asks each server how it is first, instead of repeating what
    the last request to it showed."""
    if check:
        keys = getattr(session.media, "linked", {})
        await asyncio.gather(*(linked_bridge.check(session.media, key) for key in keys))
    return _answer(session)


@router.post("", response_model=None)
async def post_linked(
    req: LinkRequest,
    session: SessionState = Depends(require_authenticated_session),
    client: str = Depends(login_tries.client_address),
):
    server = LinkedServer(
        key="",
        name=req.name,
        server_type=req.server_type.lower(),
        url=req.url,
        credential=req.credential,
        username=req.username,
        user_id=req.user_id,
        machine_identifier=req.machine_identifier,
        access=req.access,
    )
    unused = replace(server, software="beacon") if req.fresh_sign_in else None
    try:
        linked = await linked_servers.link(
            session, server, req.replaces, req.password, req.plex_account_token, asked_by=client
        )
        unused = None
    except LinkRefused as e:
        return _refused(e)
    except LoginFailed as e:
        logger.warning(f"[linked-servers] Not linked: {e.reason}")
        return _not_signed_in(e)
    finally:
        if unused is not None:
            await asyncio.to_thread(linked_servers.sign_out_of_beacon, unused)
    return {**_answer(session), "key": linked.key}


@router.post("/quickconnect/initiate", response_model=None)
async def post_quick_connect(
    req: QuickConnectRequest, session: SessionState = Depends(require_authenticated_session)
):
    try:
        return await linked_servers.start_quick_connect(session, req.server(), req.replaces)
    except LinkRefused as e:
        return _refused(e)
    except LoginFailed as e:
        logger.warning(f"[linked-servers] No Quick Connect: {e.reason}")
        return _not_signed_in(e)


@router.post("/quickconnect/connect", response_model=None)
async def post_quick_connect_status(
    req: QuickConnectRequest, session: SessionState = Depends(require_authenticated_session)
):
    """Polled like /jellyfin/quickconnect/connect, with the same answer."""
    try:
        login = await linked_servers.quick_connect_login(
            session, req.server(), req.replaces, req.secret
        )
    except LinkRefused as e:
        return _refused(e)
    except LoginFailed as e:
        logger.warning(f"[linked-servers] Quick Connect failed: {e.reason}")
        return _not_signed_in(e)
    return {"authenticated": True, **login} if login else {"authenticated": False}


@router.patch("/{key}", response_model=None)
async def patch_linked(
    key: str, req: RenameRequest, session: SessionState = Depends(require_authenticated_session)
):
    try:
        await linked_servers.rename(session, key, req.name)
    except LinkRefused as e:
        return _refused(e)
    return _answer(session)


@router.delete("/{key}", response_model=None)
async def delete_linked(key: str, session: SessionState = Depends(require_authenticated_session)):
    try:
        await linked_servers.unlink(session, key)
    except LinkRefused as e:
        return _refused(e)
    return _answer(session)
