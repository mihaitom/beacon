"""routes/own_library.py - Beacon's own library's API, passed through.

  POST /own-library/sign-in       the account password for a generated one
  GET  /own-library/setup         whether a setup code waits (first start, reset)
  POST /own-library/setup[/folders|/reset]
                                  the setup itself, with the code from the log
  POST /own-library/duplicates/{id}/resolve, POST /own-library/duplicates/keep,
  GET  /own-library/duplicates
                                  passed on, and the plays of resolved
                                  duplicates carried to the kept copy
  POST /own-library/move-in[/check], GET /own-library/move-in/state
                                  the account's marks read from a server it
                                  linked, checked and moved into the library,
                                  with what Beacon itself keeps for it, in
                                  the background
  GET, POST, PATCH, DELETE
       /own-library/{path}        the library's /library/v1/{path}

The library takes the account password only to hand out a password for
one sign-in, and that is what the login builds its Subsonic credential
from (docs/plans/own-library.md, "Accounts and passwords"). Everything
else is only for a session signed in to Beacon's own library (it reports
the server type "beacon"). connect asks with the session's own credential
and leaves deciding who may do what to the library, which checks every
request itself. What the API answers is in library/internal/api.
"""

import asyncio
import json
import logging
import re
import time

from fastapi import APIRouter, Depends, HTTPException, Request, Response
from fastapi.responses import JSONResponse
from pydantic import BaseModel, Field

from core import (
    allowed_servers,
    linked_servers,
    login_access,
    media_gate,
    media_login,
    move_in,
    move_in_beacon,
    play_history,
)
from core.auth import require_token
from core.party import RateLimiter
from core.session import SessionState, get_session, require_authenticated_session
from core.trusted_proxies import client_ip
from media import http_client, login_target
from media.base import UnknownServer, linked_client
from media.login_errors import (
    REASON_REJECTED,
    REASON_TOO_MANY_TRIES,
    REASON_UNEXPECTED_RESPONSE,
    LoginFailed,
    json_answer,
    login_failed,
)
from media.subsonic import SubsonicClient

from .devices import _clean_internal_url

logger = logging.getLogger("connect.own_library")

router = APIRouter(prefix="/own-library", dependencies=[Depends(require_token)])

# Refusals always carry a detail: a bare 403 reads to the frontend as
# something in front of connect blocking it (services/connect/pollGate.ts),
# and a 401 as its own session lapsing.
NOT_OWN_LIBRARY = "not_own_library"
LIBRARY_LOGIN = "own_library_login"
UNREACHABLE = "own_library_unreachable"

# Plain path segments only, so nothing here leads outside /library/v1/.
_API_PATH = re.compile(r"^([A-Za-z0-9_-]+(/[A-Za-z0-9_-]+)*)?$")

_MAX_BODY = 1 << 20


def _library(session: SessionState) -> SubsonicClient:
    media = session.media
    if not isinstance(media, SubsonicClient) or media.server_software != "beacon":
        raise HTTPException(status_code=404, detail=NOT_OWN_LIBRARY)
    return media


class SignInRequest(BaseModel):
    url: str
    username: str
    password: str
    # What the sign-in is listed as in the account's passwords.
    name: str = ""
    # Where connect reaches the server instead of `url`, as for /config.
    internal_url: str = ""
    # For a login page in front of the server, see ConfigRequest.access.
    access: dict | None = None


def _sign_in_address(req: SignInRequest) -> str:
    if media_login.is_own_library_url(req.url):
        return media_login.own_library_url()
    if media_login.server_locked():
        locked = media_login.locked_urls()
        if locked and req.url.rstrip("/") not in locked:
            raise HTTPException(status_code=403, detail="not_the_locked_server")
        chosen = ""
    else:
        chosen = _clean_internal_url(req.internal_url, req.url)
    return (
        chosen or media_login.internal_url_for("subsonic", req.url, req.username) or req.url
    ).rstrip("/")


def _is_own_library(address: str) -> bool:
    """Asked without a login: every Subsonic server says what it is in a
    refusal too. Anything that does not answer that way is left to the
    login itself, which says better why it failed (a login page in front,
    a certificate, an address it cannot reach)."""
    try:
        response = http_client.get(
            f"{address}/rest/ping.view",
            params={"f": "json", "v": "1.16.1", "c": "beacon"},
            timeout=10,
        )
        answer = json_answer(response).get("subsonic-response", {})
    except Exception as e:
        logger.debug(f"[own-library] {address} is not asked to sign in: {e}")
        return False
    return isinstance(answer, dict) and answer.get("type") == "beacon"


# Wrong passwords, per address and per account, before connect stops asking
# the library: a browser gets past CONNECT_TOKEN through nginx, so nothing
# else stands between it and guessing. The account's own limit is what
# stops a guesser that changes address.
_FAILURES_PER_ADDRESS = (10, 300.0)
_FAILURES_PER_ACCOUNT = (10, 300.0)
limiter = RateLimiter()


def _past_login_page(address: str, req: SignInRequest) -> tuple[str, dict | None, str]:
    """(address to ask, access, device key). An access just entered is used
    even with an internal address, so that only one that works is kept. A
    stored one is only needed without."""
    access, key = media_login.access_for(
        "subsonic", req.url, req.username, req.access, "", req.password
    )
    if access and (req.access or address == req.url.rstrip("/")):
        login_target.check(req.url)
        return media_gate.address_for(req.url, access), access, key
    return address, access, key


def _sign_in(address: str, req: SignInRequest, client: str) -> dict:
    if address != media_login.own_library_url():
        login_target.check(address, internal=bool(req.internal_url.strip()))
    address, access, access_key = _past_login_page(address, req)
    if not _is_own_library(address):
        raise HTTPException(status_code=404, detail=NOT_OWN_LIBRARY)
    buckets = (
        (f"sign-in:{client}", _FAILURES_PER_ADDRESS),
        (f"sign-in-user:{req.username.casefold()}", _FAILURES_PER_ACCOUNT),
    )
    if any(limiter.exceeded(key, *budget) for key, budget in buckets):
        logger.warning(
            f"[own-library] sign-in refused, too many tries: {req.username} from {client}"
        )
        raise LoginFailed(REASON_TOO_MANY_TRIES, "Beacon")
    try:
        response = http_client.post(
            f"{address}/library/v1/sign-in",
            json={"username": req.username, "password": req.password, "name": req.name},
            # The library logs a refusal with it, for CrowdSec or fail2ban.
            headers={"X-Real-IP": client},
            timeout=15,
        )
    except Exception as e:
        raise login_failed(e) from e
    if response.status_code == 401:
        for key, budget in buckets:
            limiter.hit(key, *budget)
            limiter.prune(budget[1])
        raise LoginFailed(REASON_REJECTED, "Beacon's library")
    # A library elsewhere (a desktop app signing in from afar) limits
    # wrong passwords from outside itself.
    if response.status_code == 429:
        raise LoginFailed(REASON_TOO_MANY_TRIES, "Beacon's library")
    if response.status_code != 200:
        raise LoginFailed(REASON_UNEXPECTED_RESPONSE, f"HTTP {response.status_code}")
    # A login page in front of a library elsewhere answers 200 too.
    try:
        answer = response.json()
    except ValueError as e:
        raise LoginFailed(REASON_UNEXPECTED_RESPONSE, "not the library's answer") from e
    if not isinstance(answer, dict) or not answer.get("password"):
        raise LoginFailed(REASON_UNEXPECTED_RESPONSE, "not the library's answer")
    # Kept here: /config only sees the generated password, and other devices
    # open the access with the account's.
    if access and not access_key:
        access_key = login_access.store("subsonic", req.url, req.username, req.password, access)
    return {**answer, "access_key": access_key} if access_key else answer


@router.post("/sign-in")
async def sign_in(
    req: SignInRequest, request: Request, session: SessionState = Depends(get_session)
):
    """404 not_own_library for any other server: the login then goes on as
    it always has. Otherwise the library's answer, the generated password
    in it, and the key to the access if one was needed."""
    if req.access and media_login.server_locked():
        raise HTTPException(
            status_code=403, detail="This deployment does not allow an access of one's own"
        )
    # Signed in already, this is another server to link.
    if not session.authenticated:
        await asyncio.to_thread(allowed_servers.check, "subsonic", req.url)
    address = _sign_in_address(req)
    peer = request.client.host if request.client else ""
    client = client_ip(peer, request.headers.get("x-forwarded-for"))
    answer = await asyncio.to_thread(_sign_in, address, req, client)
    logger.info(f"[own-library] {answer.get('username')} signed in")
    return answer


# The setup is asked before anyone is signed in, so it goes only to the
# library start.sh started next to connect, never an address a browser names.
_SETUP_PATHS = {"": "setup", "folders": "setup/folders", "reset": "setup/reset"}
_WRONG_CODES = (10, 300.0)


def _setup_address() -> str:
    """Beacon's own library beside connect, if it runs. The setup carries a
    new password, which goes nowhere else. BEACON_OWN_LIBRARY (start.sh)
    comes first: without it nothing is asked, so no other server can hold
    up the login page."""
    address = media_login.own_library_url()
    return address if address and _is_own_library(address) else ""


def _setup_state() -> str:
    address = _setup_address()
    if not address:
        return ""
    try:
        response = http_client.get(f"{address}/library/v1/setup", timeout=10)
        state = response.json().get("state", "") if response.status_code == 200 else ""
    except Exception as e:
        logger.debug(f"[own-library] no setup state from {address}: {e}")
        return ""
    return state if state in ("first", "reset") else ""


@router.get("/setup")
async def setup_state():
    """{"state": "first" | "reset" | ""}: what the login page offers."""
    return {"state": await asyncio.to_thread(_setup_state)}


def _setup(path: str, body: bytes, client: str):
    address = _setup_address()
    if not address:
        raise HTTPException(status_code=404, detail=NOT_OWN_LIBRARY)
    key = f"setup:{client}"
    # Counted before it is asked, in one step with the check: the library
    # holds a wrong code a second, and a burst would otherwise all be on its
    # way before the first counts. Taken back for anything but a wrong code.
    if not limiter.hit(key, *_WRONG_CODES):
        logger.warning(f"[own-library] setup refused, too many wrong codes from {client}")
        raise HTTPException(status_code=429, detail="rate_limited")
    limiter.prune(_WRONG_CODES[1])
    try:
        response = http_client.post(
            f"{address}/library/v1/{path}",
            content=body,
            headers={"Content-Type": "application/json", "X-Real-IP": client},
            timeout=15,
        )
    except Exception as e:
        limiter.take_back(key)
        logger.warning(f"[own-library] setup at {address} failed: {e}")
        raise HTTPException(status_code=502, detail=UNREACHABLE) from e
    if response.status_code == 200:
        # Whoever has the right code is not guessing it.
        limiter.forget(key)
    elif response.status_code != 403:
        # The library refuses a wrong code, and only that, with 403.
        limiter.take_back(key)
    if response.status_code >= 500 or response.status_code == 404:
        raise HTTPException(status_code=502, detail=UNREACHABLE)
    if response.status_code >= 400:
        raise HTTPException(status_code=response.status_code, detail=_error_key(response))
    return response.json()


@router.post("/setup")
@router.post("/setup/{step}")
async def setup(request: Request, step: str = ""):
    path = _SETUP_PATHS.get(step)
    if path is None:
        raise HTTPException(status_code=404, detail="not_found")
    body = await request.body()
    if len(body) > _MAX_BODY:
        raise HTTPException(status_code=413, detail="too_large")
    peer = request.client.host if request.client else ""
    client = client_ip(peer, request.headers.get("x-forwarded-for"))
    answer = await asyncio.to_thread(_setup, path, body, client)
    if step != "folders":
        logger.info(f"[own-library] {answer.get('username')} set up ({step or 'first'})")
    return answer


@router.post("/duplicates/{group_id}/resolve")
async def resolve_duplicates(
    group_id: str, request: Request, session: SessionState = Depends(require_authenticated_session)
):
    """Passed on like the rest; then the plays connect keeps of the moved
    copies become plays of the kept one."""
    return await _decided(f"duplicates/{group_id}/resolve", request, session)


@router.post("/duplicates/keep")
async def keep_one_of(
    request: Request, session: SessionState = Depends(require_authenticated_session)
):
    """One of two songs is kept that no search found: carried the same way."""
    return await _decided("duplicates/keep", request, session)


@router.post("/missing/{song_id}/successor")
async def take_over_missing(
    song_id: str, request: Request, session: SessionState = Depends(require_authenticated_session)
):
    """A missing song's history handed to a new file: kept by the library
    as a resolved duplicate is, so its plays here are carried the same way."""
    return await _decided(f"missing/{song_id}/successor", request, session)


@router.get("/duplicates")
async def list_duplicates(
    request: Request, session: SessionState = Depends(require_authenticated_session)
):
    """Passed on; first catches up on decisions whose plays were not carried
    (connect stopped, or the library's answer was lost)."""
    await _carry_plays(session)
    return await own_library_api("duplicates", request, session)


async def _decided(path: str, request: Request, session: SessionState):
    """Passes a decision on, and carries its plays once it is over, however it
    ended: not while the library says that it waits or is still at it, which
    is asked every second."""
    pending = False
    try:
        answer = await own_library_api(path, request, session)
        pending = answer.status_code == 200 and _is_pending(answer.body)
        return answer
    finally:
        if not pending:
            await _carry_plays(session)


def _is_pending(body: bytes) -> bool:
    answer = json.loads(body)
    return isinstance(answer, dict) and "pending" in answer


async def _carry_plays(session: SessionState) -> None:
    """Carries the plays of every decision the library still holds, and
    acknowledges each once done, so none is lost and none is left half-way.
    One that fails waits for the next pass without holding up the rest.
    Plays are kept per account by the server's address: the own library is
    signed in to at one address only (media_login.own_library_url()), the
    same for every session."""
    try:
        media = _library(session)
        answer = await asyncio.to_thread(media.own_library_request, "GET", "duplicates/resolutions")
        if answer.status_code != 200:
            raise RuntimeError(f"the library answered {answer.status_code}")
        decisions = answer.json()
    except Exception as e:
        logger.warning(f"[own-library] resolved duplicates not looked up: {e}")
        return
    for decision in decisions:
        try:
            await asyncio.to_thread(
                play_history.carry_songs,
                session.account_server_type,
                session.account_server_url,
                decision["moved"],
                decision,
            )
            done = await asyncio.to_thread(
                media.own_library_request, "DELETE", f"duplicates/resolutions/{decision['id']}"
            )
            # 404: another session acknowledged it first.
            if done.status_code not in (200, 404):
                raise RuntimeError(f"the library answered {done.status_code}")
        except Exception as e:
            # Tried again at the next decision or listing.
            logger.warning(
                f"[own-library] plays of a resolved duplicate not carried yet: {decision.get('id')}: {e}"
            )


class MoveInChoice(BaseModel):
    """What to bring along: the library's MoveInChoice, and what Beacon
    itself keeps (core/move_in_beacon.py)."""

    favourites: bool = True
    ratings: bool = True
    # The play counts, and Beacon's own history with them.
    plays: bool = True
    bookmarks: bool = True
    queue: bool = True
    radioStations: bool = True
    # By their id on that server; None for all.
    playlists: list[str] | None = None
    # With lyrics timing and Milkdrop presets.
    settings: bool = True
    castRules: bool = True


class MoveInRequest(BaseModel):
    # The linked server's key (/linked-servers).
    server: str
    # A Navidrome's account password, for its smart playlists' rules.
    password: str = ""
    # For the move itself; a check shows everything.
    take: MoveInChoice = Field(default_factory=MoveInChoice)


# Reading a large server and matching it takes minutes, past what nginx
# and a proxy in front (Cloudflare: 100 seconds) wait for one answer: the
# work runs on its own, one job per session, and the page asks how far it
# is. A check keeps what it read, so confirming sends exactly what was shown
# without reading the server again.
_jobs: dict[str, dict] = {}
_tasks: set[asyncio.Task] = set()
# How long a finished job is kept: a check's read stays confirmable, a done
# move stays showable to a dialog opened again. Then forgotten, so a check
# never confirmed (or a session gone) leaves nothing behind.
_MOVE_IN_KEPT_SECONDS = 15 * 60
# Reading the server is given up after this, so a server that never answers
# does not hold the session's one job forever.
_MOVE_IN_READ_SECONDS = 10 * 60
# The library matches and writes a whole account's marks at once.
_MOVE_IN_SECONDS = 300
_RUNNING = ("reading", "matching", "moving")

MOVE_IN_UNREADABLE = "move_in_unreadable"
MOVE_IN_NOT_LINKED = "move_in_not_linked"
MOVE_IN_RUNNING = "move_in_running"
MOVE_IN_FAILED = "move_in_failed"
# Confirmed without a check of that server still kept: what comes along has
# to be shown again first.
MOVE_IN_CHECK_AGAIN = "move_in_check_again"


def _forget_old_jobs() -> None:
    now = time.monotonic()
    for key in [
        k
        for k, job in _jobs.items()
        if job["state"] not in _RUNNING and now - job["finished"] >= _MOVE_IN_KEPT_SECONDS
    ]:
        del _jobs[key]


async def _read(session: SessionState, req: MoveInRequest) -> tuple[dict, move_in_beacon.Held]:
    try:
        linked = linked_client(session.media, req.server) if req.server else None
    except UnknownServer:
        linked = None
    if linked is None:
        raise HTTPException(status_code=404, detail=MOVE_IN_NOT_LINKED)

    async def read() -> tuple[dict, move_in_beacon.Held]:
        held = await move_in_beacon.find(session, linked, req.server)
        username = getattr(linked, "username", "")
        payload = await move_in.read(linked, username, req.password, also=held.songs)
        moved_in = getattr(getattr(linked, "link", None), "moved_in", 0)
        return {**payload, "server": req.server, "movedBefore": moved_in > 0}, held

    try:
        return await asyncio.wait_for(read(), _MOVE_IN_READ_SECONDS)
    except move_in.WrongPassword as e:
        raise HTTPException(status_code=403, detail="navidrome_password_rejected") from e
    except Exception as e:
        logger.warning(f"[own-library] moving in: {req.server} not read: {e!r}")
        raise HTTPException(status_code=502, detail=MOVE_IN_UNREADABLE) from e


async def _ask_library(media, path: str, payload: dict) -> dict:
    try:
        response = await asyncio.to_thread(
            media.own_library_request,
            "POST",
            path,
            json.dumps(payload).encode(),
            None,
            _MOVE_IN_SECONDS,
        )
    except Exception as e:
        logger.warning(f"[own-library] moving in: the library failed: {e}")
        raise HTTPException(status_code=502, detail=UNREACHABLE) from e
    if response.status_code != 200:
        raise HTTPException(status_code=response.status_code, detail=_error_key(response))
    return response.json()


async def _run_move_in(session: SessionState, job: dict, req: MoveInRequest) -> None:
    media = _library(session)
    try:
        if job["state"] == "reading":
            job["payload"], held = await _read(session, req)
            job["held"] = held
            job["state"] = "matching"
            report = await _ask_library(media, "account/move-in/check", job["payload"])
            await move_in_beacon.matched(held, report.pop("songIds", None) or {})
            job["report"] = {**report, "beacon": held.report()}
            job["state"] = "checked"
        else:
            take = req.take.model_dump(exclude={"settings", "castRules"})
            report = await _ask_library(media, "account/move-in", {**job["payload"], "take": take})
            # Only for what follows: too much for a page asking every second.
            song_ids = report.pop("songIds", None) or {}
            here = report.pop("songsHere", None) or {}
            taken = await move_in_beacon.take(
                session,
                job["held"],
                song_ids,
                here,
                move_in_beacon.Choice(req.take.plays, req.take.settings, req.take.castRules),
            )
            job["report"] = {**report, "beacon": taken}
            await _note_moved(session, req.server)
            job.update(state="done", payload=None, held=None)
    except HTTPException as e:
        job.update(state="failed", failure=e.detail, payload=None, held=None)
    except Exception:
        logger.exception("[own-library] moving in failed")
        job.update(state="failed", failure=MOVE_IN_FAILED, payload=None, held=None)
    job["finished"] = time.monotonic()


async def _note_moved(session: SessionState, server: str) -> None:
    """Kept with the linked server, for the app and for a move from before
    the library itself kept what came. The move is done either way. Before
    the job says done, so the server list the app fetches then has it."""
    try:
        account = linked_servers.account_of(session)
        if account is not None:
            at = int(time.time() * 1000)
            await asyncio.to_thread(linked_servers.mark_moved_in, account, server, at)
    except Exception as e:
        logger.warning(f"[own-library] moving in: {server} not marked as moved: {e}")


def _start_move_in(session: SessionState, req: MoveInRequest, fresh: bool) -> dict:
    _library(session)
    _forget_old_jobs()
    held = _jobs.get(session.session_id)
    if held and held["state"] in _RUNNING:
        raise HTTPException(status_code=409, detail=MOVE_IN_RUNNING)
    payload = beacon = None
    if not fresh:
        checked = held and held["state"] == "checked" and held["server"] == req.server
        if not checked:
            raise HTTPException(status_code=409, detail=MOVE_IN_CHECK_AGAIN)
        payload, beacon = held["payload"], held["held"]
    job = {
        "state": "reading" if fresh else "moving",
        "server": req.server,
        "report": None,
        "failure": "",
        "payload": payload,
        # What Beacon keeps for the account on the old server.
        "held": beacon,
        "finished": 0.0,
    }
    _jobs[session.session_id] = job
    task = asyncio.create_task(_run_move_in(session, job, req))
    _tasks.add(task)
    task.add_done_callback(_tasks.discard)
    return _job_answer(job)


# "failure", not "error": the app takes any answer holding an "error" as a
# refusal (fetchConnect, for playback's errors answered with 200).
def _job_answer(job: dict | None) -> dict:
    if job is None:
        return {"state": "idle", "server": "", "report": None, "failure": ""}
    return {k: job[k] for k in ("state", "server", "report", "failure")}


@router.post("/move-in/check")
async def move_in_check(
    req: MoveInRequest, session: SessionState = Depends(require_authenticated_session)
):
    """Starts reading the server afresh and asking the library what of it is
    new."""
    return _start_move_in(session, req, fresh=True)


@router.post("/move-in")
async def move_in_do(
    req: MoveInRequest, session: SessionState = Depends(require_authenticated_session)
):
    """Starts adding what is wanted (`take`) of what the session's last check
    of that server read, while it is kept."""
    return _start_move_in(session, req, fresh=False)


@router.get("/move-in/state")
async def move_in_state(session: SessionState = Depends(require_authenticated_session)):
    """How far the session's check or move is; "idle" before the first."""
    _library(session)
    _forget_old_jobs()
    return _job_answer(_jobs.get(session.session_id))


def _seconds_for(request: Request, path: str) -> float:
    """Reading or planning tags opens every file of an album, which takes
    its time over a network share. As long as nginx waits (ng.conf.template);
    what can take longer still is answered in parts (library's patient.go),
    which is every call that has a name."""
    tagging = request.method == "POST" and path.startswith("tagging/")
    return 300 if tagging or "call" in request.query_params else 15


@router.api_route("/{path:path}", methods=["GET", "POST", "PATCH", "DELETE"])
async def own_library_api(
    path: str, request: Request, session: SessionState = Depends(require_authenticated_session)
):
    media = _library(session)
    if not _API_PATH.match(path):
        raise HTTPException(status_code=404, detail="not_found")
    body = await request.body()
    if len(body) > _MAX_BODY:
        raise HTTPException(status_code=413, detail="too_large")
    try:
        response = await asyncio.to_thread(
            media.own_library_request,
            request.method,
            path,
            body,
            dict(request.query_params),
            _seconds_for(request, path),
        )
    except Exception as e:
        logger.warning(f"[own-library] {request.method} /{path} failed: {e}")
        raise HTTPException(status_code=502, detail=UNREACHABLE) from e
    if response.status_code == 401:
        # The session's credential no longer works there: the library's
        # problem, not this session's.
        raise HTTPException(status_code=502, detail=LIBRARY_LOGIN)
    if response.status_code >= 500:
        raise HTTPException(status_code=502, detail=UNREACHABLE)
    if response.status_code >= 400:
        # The library's key ({"error": ...}) as connect's detail, and its
        # reason where it gives one (rules a smart playlist cannot run):
        # the frontend words the key and shows the reason after it.
        reason = _error_reason(response)
        if reason:
            return JSONResponse(
                status_code=response.status_code,
                content={"detail": _error_key(response), "reason": reason},
            )
        raise HTTPException(status_code=response.status_code, detail=_error_key(response))
    return Response(
        content=response.content,
        status_code=response.status_code,
        media_type=response.headers.get("content-type", "application/json"),
    )


def _error_reason(response) -> str:
    try:
        answer = response.json()
    except ValueError:
        return ""
    reason = answer.get("detail") if isinstance(answer, dict) else None
    return reason if isinstance(reason, str) else ""


def _error_key(response) -> str:
    try:
        answer = response.json()
    except ValueError:
        answer = None
    key = answer.get("error") if isinstance(answer, dict) else None
    return key if isinstance(key, str) and key else f"http_{response.status_code}"
