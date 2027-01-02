"""routes/device_link.py - a paired desktop app or a listener's own app talking
to this server.

/device-link/ is reachable without a session or CONNECT_TOKEN so that a
reverse proxy can let exactly this prefix past its login, the way it does for
/party/. Everything under it stands on the device key alone, and a key only
ever speaks for the account that made it - except /pair, where a desktop app
signed in to the library beside this connect gets its key for that sign-in. /device-keys, where a signed-in
listener makes one, deliberately stays outside that prefix.

The routes under /device-link/v1/ are the public interface for listeners' own
apps and may only grow (docs/help/faq/apps-and-api.md). The others are private
to the desktop app and change with it.
"""

import asyncio
import hashlib
import json
import logging
import re
from collections import Counter
from typing import Annotated, Literal

from fastapi import APIRouter, Depends, Header, HTTPException, Query, Request, Response
from fastapi.responses import StreamingResponse
from pydantic import BaseModel, Field, StringConstraints, ValidationError

from core import (
    account_settings,
    allowed_servers,
    api_keys,
    app_library,
    audiomuse,
    device_keys,
    external_source,
    linked_servers,
    lookups_allowed,
    lyrics_offsets,
    lyrics_shared,
    lyrics_sheets,
    mdns,
    media_login,
    milkdrop_presets,
    now_playing,
    play_history,
    server_link,
    shared_claims,
)
from core.account_settings import LINKED_FIELDS
from core.auth import require_token
from core.device_keys import KeyOwner
from core.party import RateLimiter
from core.server_link import INVALID_KEY_DETAIL, KEY_HEADER
from core.session import SessionState, require_authenticated_session, session_account
from core.trusted_proxies import client_ip
from lyrics.lookup import lyrics_for_apps
from lyrics.shared import CONNECT_VERSION
from media import http_client
from media.base import UnknownServer
from media.linked_bridge import LinkedServerFailed
from media.login_errors import REASON_FORBIDDEN, REASON_REJECTED, classify_login_error
from media.subsonic import SubsonicClient
from routes import device_link_schema as schema
from routes import lyrics_offsets as offset_routes
from routes import lyrics_sheets as sheet_routes
from routes import player_desktop, player_server
from routes.coverart import cover_image
from routes.lyrics_offsets import OffsetsPatch
from routes.lyrics_sheets import SheetsPatch, SongIdQuery
from routes.milkdrop_presets import PRESET_ID_PATTERN, PresetRow
from routes.now_playing import NowPlayingReport, accept
from routes.play_history import (
    ImportRequest,
    Listen,
    Milestones,
    Period,
    local_import_status,
    local_start_import,
    local_upload_export,
)
from routes.player_commands import LIBRARY_COMMANDS, TRANSPORT_COMMANDS
from routes.radio import radio_favicon

logger = logging.getLogger("connect.device_link")

router = APIRouter(prefix="/device-link")
v1_router = APIRouter(prefix="/device-link/v1")
keys_router = APIRouter(prefix="/device-keys", dependencies=[Depends(require_token)])

limiter = RateLimiter()
_open_streams: Counter[str] = Counter()
_openapi_document: dict | None = None
# Keys are too long to guess; this keeps a broken client or a scanner from
# turning into a database read per request.
_KEY_FAILURES_PER_IP = (10, 300.0)

# Generous for a display refreshing every second; the bound is against a
# loop nobody meant to write.
_V1_REQUESTS_PER_KEY = (120, 60.0)
# Images count apart: a media browser opening a list asks for every cover in
# it at once.
_V1_IMAGES_PER_KEY = (600, 60.0)

_MAX_STREAMS_PER_KEY = 3
# When another stream ends cannot be known; this keeps a client from hammering.
_STREAM_RETRY_SECONDS = 15
# Asked rather than subscribed to: playing can start in any of an account's
# sessions, including one that does not exist yet when the stream opens.
_NOW_PLAYING_POLL_SECONDS = 1.0
# Well inside the 60 seconds after which nginx gives up on a silent stream.
_KEEPALIVE_SECONDS = 15.0

_PUBLIC_PREFIX = "/device-link/v1/"
_PREFLIGHT_MAX_AGE_SECONDS = 600

_MAX_BATCH = 500
# A batch of ordinary rows is a few hundred KB.
_MAX_LISTENS_BODY = 4 * 1024 * 1024
_MAX_SETTINGS_BODY = 64 * 1024
_MAX_MILESTONES_BODY = 1024
_MAX_OFFSETS_BODY = 256 * 1024
_MAX_SHEETS_BODY = 256 * 1024
# A batch of core/server_link.py's _PRESET_BATCH_SIZE presets at their
# largest, as far as the Docker image's nginx lets through anyway.
_MAX_PRESETS_BODY = 4 * 1024 * 1024
_MAX_REPORT_BODY = 16 * 1024
_MAX_COMMAND_BODY = 8 * 1024
_MAX_SOURCES_BODY = 64 * 1024


class IncomingListen(Listen):
    id: str = Field(pattern=r"^[0-9a-f]{32}$")
    ts: int = Field(ge=0)


class ListenBatch(BaseModel):
    listens: list[IncomingListen] = Field(max_length=_MAX_BATCH)
    backfill: bool = False


_SpeakerType = Literal["sonos", "airplay", "chromecast", "dlna"]
_SpeakerName = Annotated[str, StringConstraints(min_length=1, max_length=200)]
_MAX_CLAIMS_BODY = 32 * 1024


class SpeakerRef(BaseModel):
    type: _SpeakerType
    name: _SpeakerName


class ClaimSet(BaseModel):
    host: Annotated[str, StringConstraints(max_length=64)] = ""
    claims: list[SpeakerRef] = Field(max_length=shared_claims.MAX_CLAIMS)


class SettingsPatch(BaseModel):
    settings: dict


class NewKey(BaseModel):
    label: Annotated[str, StringConstraints(strip_whitespace=True, min_length=1, max_length=100)]
    scopes: list[str] = Field(min_length=1, max_length=10)


async def _require_key(
    request: Request, x_beacon_device_key: str | None = Header(default=None, max_length=200)
) -> KeyOwner:
    peer = request.client.host if request.client else ""
    ip = client_ip(peer, request.headers.get("x-forwarded-for"))
    failures = f"key-fail:{ip}"
    if limiter.exceeded(failures, *_KEY_FAILURES_PER_IP):
        raise HTTPException(
            status_code=429,
            detail="Too many attempts - try again later",
            headers={"Retry-After": str(int(_KEY_FAILURES_PER_IP[1]))},
        )
    # One dead key an app keeps retrying is one failure, and not looked up
    # again: counting every try shut out all other apps behind the address.
    presented = hashlib.sha256((x_beacon_device_key or "").encode()).hexdigest()
    dead_key = f"dead-key:{ip}:{presented}"
    owner = None
    if x_beacon_device_key and not limiter.exceeded(dead_key, 1, _KEY_FAILURES_PER_IP[1]):
        owner = await asyncio.to_thread(device_keys.resolve, x_beacon_device_key)
    if owner is None:
        if limiter.hit(dead_key, 1, _KEY_FAILURES_PER_IP[1]):
            limiter.hit(failures, *_KEY_FAILURES_PER_IP)
        limiter.prune(_KEY_FAILURES_PER_IP[1])
        raise HTTPException(status_code=401, detail=INVALID_KEY_DETAIL)
    # A key goes with the server its account is on. Not counted: it is no
    # guess, and would shut out the other keys behind the same address.
    if not await asyncio.to_thread(
        allowed_servers.is_allowed, owner.account.server_type, owner.account.server_url
    ):
        raise HTTPException(status_code=401, detail=INVALID_KEY_DETAIL)
    return owner


def _within(bucket: str, budget: tuple[int, float]):
    async def caller(owner: KeyOwner = Depends(_require_key)) -> KeyOwner:
        if not limiter.hit(f"{bucket}:{owner.key_id}", *budget):
            raise HTTPException(
                status_code=429,
                detail="Too many requests",
                headers={"Retry-After": str(int(budget[1]))},
            )
        return owner

    return caller


_public_caller = _within("v1", _V1_REQUESTS_PER_KEY)
_image_caller = _within("v1-images", _V1_IMAGES_PER_KEY)


def _with_scope(scope: str, caller=_require_key):
    async def check(owner: KeyOwner = Depends(caller)) -> KeyOwner:
        if scope not in owner.scopes:
            raise HTTPException(status_code=403, detail="This key may not do that")
        return owner

    return check


_syncing = Depends(_with_scope(device_keys.SYNC))


def _reading(scope: str):
    return Depends(_with_scope(scope, _public_caller))


def _picturing(scope: str):
    return Depends(_with_scope(scope, _image_caller))


async def add_public_api_cors(request: Request, call_next):
    """Lets a page on any origin use /device-link/v1/. Safe as `*`: nothing
    there reads a cookie, only the key a page was given and sends itself.

    A middleware rather than an entry in CORSMiddleware's list, which goes
    by origin and not by path: the routes outside v1 keep their allow list.
    A preflight carries no key, so it is answered before anything checks one."""
    if not request.url.path.startswith(_PUBLIC_PREFIX):
        return await call_next(request)
    if request.method == "OPTIONS" and "access-control-request-method" in request.headers:
        return Response(
            status_code=204,
            headers={
                "Access-Control-Allow-Origin": "*",
                "Access-Control-Allow-Methods": "GET, POST",
                "Access-Control-Allow-Headers": f"{KEY_HEADER}, Content-Type",
                "Access-Control-Max-Age": str(_PREFLIGHT_MAX_AGE_SECONDS),
            },
        )
    response = await call_next(request)
    response.headers["Access-Control-Allow-Origin"] = "*"
    response.headers["Access-Control-Expose-Headers"] = "Retry-After"
    return response


async def _parsed(request: Request, model: type[BaseModel], limit: int):
    """The body, read only after the key has passed and only up to `limit`.
    A body declared as a handler parameter would be read before either."""
    body = bytearray()
    async for chunk in request.stream():
        body += chunk
        if len(body) > limit:
            raise HTTPException(status_code=413, detail="Request too large")
    try:
        return model.model_validate_json(bytes(body))
    except ValidationError as e:
        raise HTTPException(status_code=422, detail="Invalid request") from e


@router.get("/info")
def get_info(owner: KeyOwner = Depends(_require_key)) -> dict:
    return {
        "device_link": 1,
        "username": owner.account.username,
        "scopes": sorted(owner.scopes),
    }


class PairBySignIn(BaseModel):
    # The Subsonic token login of a sign-in to the library beside this
    # connect, as the desktop app holds it: never the account password.
    u: str = Field(min_length=1, max_length=200)
    t: str = Field(min_length=1, max_length=64)
    s: str = Field(min_length=1, max_length=64)
    label: Annotated[str, StringConstraints(strip_whitespace=True, min_length=1, max_length=100)]


# Wrong logins before this stops asking the library, as for the sign-in
# (routes/own_library.py): per address, and per account for a guesser
# that changes address.
_PAIR_FAILURES_PER_ADDRESS = (10, 300.0)
_PAIR_FAILURES_PER_ACCOUNT = (10, 300.0)


def _library_sign_in_owner(req: PairBySignIn, client: str) -> tuple[str, bool] | None:
    """The account a sign-in to the library beside belongs to, and whether
    it is an administrator. None for a login the library refuses. The
    library's /account takes sign-in passwords only, so an app password
    (Amperfy's, say) cannot make itself a key."""
    response = http_client.get(
        f"{media_login.own_library_url()}/library/v1/account",
        params={"u": req.u, "t": req.t, "s": req.s, "v": "1.16.1", "c": "beacon"},
        # For the library's log only: asked from loopback, it counts no
        # wrong logins itself, so the limits in pair_by_sign_in are the ones.
        headers={"X-Real-IP": client},
        timeout=10,
    )
    if response.status_code == 429:
        raise HTTPException(status_code=429, detail="Too many attempts - try again later")
    if response.status_code in (401, 403):
        return None
    response.raise_for_status()
    answer = response.json()
    return str(answer["username"]), bool(answer.get("admin"))


# A sign-in and a label are a few hundred bytes.
_MAX_PAIR_BODY = 4 * 1024


@router.post("/pair")
async def pair_by_sign_in(request: Request) -> dict:
    """A desktop app that has just signed in to the library beside this
    connect asks for its key here, instead of someone making one in the
    browser and copying it over: the sign-in already proved the account's
    password. Only for that library, since a password for a Navidrome,
    Jellyfin or Plex taken here would let guessing past a forward auth
    that lets /device-link/ through. 404 elsewhere, as on an older server."""
    if not media_login.own_library_url():
        raise HTTPException(status_code=404, detail="No library beside this Beacon")
    peer = request.client.host if request.client else ""
    client = client_ip(peer, request.headers.get("x-forwarded-for"))
    too_many = HTTPException(status_code=429, detail="Too many attempts - try again later")
    # The address before the body is read, the account once it names one.
    if limiter.exceeded(f"pair:{client}", *_PAIR_FAILURES_PER_ADDRESS):
        raise too_many
    req = await _parsed(request, PairBySignIn, _MAX_PAIR_BODY)
    buckets = (
        (f"pair:{client}", _PAIR_FAILURES_PER_ADDRESS),
        (f"pair-user:{req.u.casefold()}", _PAIR_FAILURES_PER_ACCOUNT),
    )
    if any(limiter.exceeded(key, *budget) for key, budget in buckets):
        raise too_many
    try:
        owner = await asyncio.to_thread(_library_sign_in_owner, req, client)
    except HTTPException:
        raise
    except Exception as e:
        logger.warning(f"[device-keys] The library did not answer for a pairing: {e}")
        raise HTTPException(status_code=502, detail="own_library_unreachable") from e
    if owner is None:
        for key, budget in buckets:
            limiter.hit(key, *budget)
            limiter.prune(budget[1])
        raise HTTPException(status_code=401, detail=server_link.SIGN_IN_REFUSED_DETAIL)
    username, is_admin = owner
    # Filed where a browser signed in to this library files the account,
    # or the desktop's plays and settings would not meet the browser's.
    library = media_login.own_library_url()
    account = play_history.Account("subsonic", library, username)
    scopes = {device_keys.SYNC}
    if is_admin:
        scopes.add(device_keys.SOURCES)
    try:
        made = await asyncio.to_thread(
            device_keys.create,
            account,
            req.label,
            ("subsonic", library, username),
            scopes=scopes,
        )
    except device_keys.TooManyKeys as e:
        raise HTTPException(status_code=409, detail="Too many device keys") from e
    logger.info(f"[device-keys] {username} paired a desktop app by its sign-in: {req.label}")
    return {"key": made["key"]}


@router.delete("/self")
def revoke_own_key(owner: KeyOwner = Depends(_require_key)) -> dict:
    """A desktop app giving back a key it got from /pair and cannot use,
    so it does not sit on the server unused."""
    device_keys.revoke(owner.account, owner.key_id)
    return {"status": "ok"}


_REFUSALS = {
    401: {"description": "Wrong or revoked key"},
    403: {"description": "This key does not have the right for this route"},
    429: {"description": "Too many requests or open streams"},
}


@v1_router.get("/openapi.json", include_in_schema=False)
def get_openapi_document() -> dict:
    """Without a key: an assistant has to be able to read this before anyone
    hands it one. It holds no data, only the shape of the routes."""
    global _openapi_document
    if _openapi_document is None:
        _openapi_document = schema.document(v1_router.routes)
    return _openapi_document


@v1_router.get(
    "/me",
    response_model=schema.Me,
    responses=_REFUSALS,
    description="Who this key belongs to and what it may do. Works with any key.",
)
def get_me(owner: KeyOwner = Depends(_public_caller)) -> dict:
    return {
        "username": owner.account.username,
        "scopes": sorted(owner.scopes),
        "beacon_version": CONNECT_VERSION,
        # AVAILABLE: this is a desktop app.
        "player": "desktop" if server_link.AVAILABLE else "server",
        "api_version": schema.API_VERSION,
    }


@v1_router.get(
    "/history",
    response_model=schema.HistoryPage,
    responses={
        **_REFUSALS,
        410: {"description": "The cursor has expired: forget what you have, start without one"},
    },
    description=(
        "Plays in the order they arrived, not the order they were played: a desktop app that "
        "was offline delivers plays days old. Keep `next_cursor` and ask with it later for what "
        "is new. To show plays by date, sort by `ts` yourself."
    ),
)
def get_history(
    owner: KeyOwner = _reading(device_keys.HISTORY),
    cursor: str | None = Query(default=None, pattern=r"^\d{1,18}\.\d{1,18}$"),
    since: int | None = Query(default=None, ge=0),
    until: int | None = Query(default=None, ge=0),
    limit: int = Query(default=100, ge=1, le=_MAX_BATCH),
) -> dict:
    try:
        return play_history.history_page(owner.account, cursor, since, until, limit)
    except play_history.StaleCursor as e:
        raise HTTPException(status_code=410, detail="cursor_expired") from e


def _public_top(top: dict) -> dict:
    """A list of fields of its own: the Stats page's chart entries may change
    with the page, this may not."""
    return {
        "songs": [
            {
                "title": item["label"],
                "artist": item["sublabel"],
                "album_id": item["album_id"],
                "plays": item["value"],
            }
            for item in top["songs"]
        ],
        "artists": [
            {"name": item["label"], "artist_id": item["artist_id"], "plays": item["value"]}
            for item in top["artists"]
        ],
        "albums": [
            {
                "title": item["label"],
                "artist": item["sublabel"],
                "album_id": item["album_id"],
                "plays": item["value"],
            }
            for item in top["albums"]
        ],
        "genres": [{"name": item["label"], "plays": item["value"]} for item in top["genres"]],
    }


@v1_router.get(
    "/stats",
    response_model=schema.Stats,
    responses=_REFUSALS,
    description=(
        "Totals and top lists. There is no current streak, since a day depends on the "
        "listener's time zone: work it out from `timestamps`."
    ),
)
def get_stats(owner: KeyOwner = _reading(device_keys.STATS)) -> dict:
    summary = play_history.summary(owner.account)
    return {
        "total": summary["total"],
        "live_since": summary["live_since"],
        "top": _public_top(summary["top"]),
        "milestones": play_history.milestones(owner.account),
        "timestamps": summary["timestamps"],
    }


@v1_router.get(
    "/now-playing",
    response_model=schema.NowPlaying,
    responses=_REFUSALS,
    description=(
        "What this account is listening to, on a speaker or on one of its own devices. Carry "
        "`position` forward from `at` instead of asking every second."
    ),
)
async def get_now_playing(owner: KeyOwner = _reading(device_keys.NOW_PLAYING)) -> dict:
    return now_playing.current(owner.account)


def _event(state: dict) -> str:
    return f"data: {json.dumps(state)}\n\n"


async def _now_playing_events(presented_key: str, owner: KeyOwner):
    """The key is looked up again at every keepalive, so that revoking ends an
    open stream and a stream counts as the device being in use."""
    yield "retry: 2000\n\n"
    shown = now_playing.current(owner.account)
    yield _event(shown)
    quiet = 0.0
    while True:
        await asyncio.sleep(_NOW_PLAYING_POLL_SECONDS)
        quiet += _NOW_PLAYING_POLL_SECONDS
        latest = now_playing.current(owner.account)
        if now_playing.differs(shown, latest):
            shown = latest
            yield _event(latest)
        if quiet >= _KEEPALIVE_SECONDS:
            quiet = 0.0
            still = await asyncio.to_thread(device_keys.resolve, presented_key)
            if still is None or device_keys.NOW_PLAYING not in still.scopes:
                return
            yield ": keepalive\n\n"


class _CountedStream(StreamingResponse):
    """Holds one of its key's places for as long as it is being answered. Not
    the generator's `finally`: a client gone before the first byte never
    starts the generator, and the place would stay taken."""

    def __init__(self, key_id: str, content, **kwargs):
        super().__init__(content, **kwargs)
        self._key_id = key_id

    async def __call__(self, scope, receive, send) -> None:
        try:
            await super().__call__(scope, receive, send)
        finally:
            _open_streams[self._key_id] -= 1
            if _open_streams[self._key_id] <= 0:
                del _open_streams[self._key_id]


def _take_stream_place(owner: KeyOwner) -> None:
    """Released by _CountedStream. With no await between the check and the
    count, concurrent opens cannot all pass."""
    if _open_streams[owner.key_id] >= _MAX_STREAMS_PER_KEY:
        raise HTTPException(
            status_code=429,
            detail="Too many open streams",
            headers={"Retry-After": str(_STREAM_RETRY_SECONDS)},
        )
    _open_streams[owner.key_id] += 1


@v1_router.get(
    "/now-playing/events",
    response_model=None,
    responses={
        **_REFUSALS,
        200: {
            "description": "Each `data:` line holds the same JSON as /now-playing",
            "content": {"text/event-stream": {"schema": {"type": "string"}}},
        },
    },
    description=(
        "Server-sent events: the state at the start, then on a new song, pause, resume, seek or "
        "stop. Lines starting with `:` are keepalives. Ends when the key is revoked. A browser's "
        "EventSource cannot send the key header: read the stream with fetch instead."
    ),
)
async def get_now_playing_events(
    owner: KeyOwner = _reading(device_keys.NOW_PLAYING),
    x_beacon_device_key: str = Header(max_length=200),
) -> StreamingResponse:
    _take_stream_place(owner)
    return _CountedStream(
        owner.key_id,
        _now_playing_events(x_beacon_device_key, owner),
        media_type="text/event-stream",
        headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"},
    )


@v1_router.get(
    "/now-playing/cover",
    response_model=None,
    responses={
        **_REFUSALS,
        200: {
            "description": "The image",
            "content": {"image/*": {"schema": {"type": "string", "format": "binary"}}},
        },
        404: {"description": "Radio, nothing playing, or a song without a cover"},
    },
    description=(
        "The cover of the song playing now. The address stays the same from song to song: "
        "fetch it again when the song changes."
    ),
)
async def get_now_playing_cover(
    owner: KeyOwner = _picturing(device_keys.NOW_PLAYING),
) -> Response:
    found = now_playing.cover_of(owner.account)
    if found is None:
        raise HTTPException(status_code=404, detail="No cover for what is playing")
    response = await cover_image(*found)
    # The same address shows the next song's cover in three minutes.
    response.headers["Cache-Control"] = "no-store"
    return response


@v1_router.get(
    "/now-playing/lyrics",
    response_model=schema.Lyrics,
    responses={**_REFUSALS, 404: {"description": "Radio, or nothing playing"}},
    description=(
        "The lyrics of the song playing now. A line is reached at `position - offset >= time`. "
        "There is no search."
    ),
)
async def get_now_playing_lyrics(owner: KeyOwner = _reading(device_keys.LYRICS)) -> dict:
    """Only for what is playing: a free search would turn a key into a way to
    query the lyrics providers, and each lookup tells them what somebody
    listens to. The correction stays apart from `lines` so that an app can
    show the times as the sheet has them."""
    song = now_playing.current(owner.account).get("song")
    if song is None:
        raise HTTPException(status_code=404, detail="No song is playing")
    sheet = await asyncio.to_thread(lyrics_shared.sheet_to_show, owner.account, song["id"])
    try:
        sources = await asyncio.to_thread(lookups_allowed.lyric_sources, owner.settings_identity)
        found = await lyrics_for_apps(sheet, song, sources)
    except Exception as e:
        logger.warning(f"[device-link] Lyrics lookup failed: {e}")
        found = None
    shown = found.get("sheet") if found else None
    offset = await asyncio.to_thread(
        lyrics_shared.offset_for, owner.account, song["id"], shown, sheet
    )
    return {
        "song_id": song["id"],
        "synced": bool(found and found["synced"]),
        "lines": [
            {"time": line["time"], "text": line["text"]}
            for line in (found or {"lines": []})["lines"]
        ],
        "offset": offset,
    }


# ── the player ───────────────────────────────────────────────────────────


def _player():
    """The desktop app steers its window, a server the account's casts."""
    return player_desktop if server_link.AVAILABLE else player_server


_PLAYER_REFUSALS = {
    **_REFUSALS,
    409: {"description": "Nothing to steer right now, or `media_login_rejected` (see /library)"},
}


@v1_router.get(
    "/player",
    response_model=schema.Player,
    responses=_REFUSALS,
    description=(
        "The player this key steers: on a server the account's casts, on the desktop app its "
        "window. Carry `position` forward from `at` instead of asking every second."
    ),
)
async def get_player(owner: KeyOwner = _reading(device_keys.CONTROL)) -> dict:
    return _player().state(owner)


def _player_paused(state: dict) -> bool:
    return state["state"] != "playing"


async def _player_events(presented_key: str, owner: KeyOwner):
    """As _now_playing_events(): asked once a second, the key looked up again
    at every keepalive."""
    yield "retry: 2000\n\n"
    shown = _player().state(owner)
    yield _event(shown)
    quiet = 0.0
    while True:
        await asyncio.sleep(_NOW_PLAYING_POLL_SECONDS)
        quiet += _NOW_PLAYING_POLL_SECONDS
        latest = _player().state(owner)
        if now_playing.differs(shown, latest, paused=_player_paused):
            shown = latest
            yield _event(latest)
        if quiet >= _KEEPALIVE_SECONDS:
            quiet = 0.0
            still = await asyncio.to_thread(device_keys.resolve, presented_key)
            if still is None or device_keys.CONTROL not in still.scopes:
                return
            yield ": keepalive\n\n"


@v1_router.get(
    "/player/events",
    response_model=None,
    responses={
        **_REFUSALS,
        200: {
            "description": "Each `data:` line holds the same JSON as /player",
            "content": {"text/event-stream": {"schema": {"type": "string"}}},
        },
    },
    description=(
        "Server-sent events: the state at the start, then on every change but the position "
        "moving on. Lines starting with `:` are keepalives. Ends when the key is revoked."
    ),
)
async def get_player_events(
    owner: KeyOwner = _reading(device_keys.CONTROL),
    x_beacon_device_key: str = Header(max_length=200),
) -> StreamingResponse:
    _take_stream_place(owner)
    return _CountedStream(
        owner.key_id,
        _player_events(x_beacon_device_key, owner),
        media_type="text/event-stream",
        headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"},
    )


@v1_router.post(
    "/player/commands",
    response_model=schema.Done,
    responses={
        **_PLAYER_REFUSALS,
        422: {"description": "An unknown command, or one missing what it needs"},
        502: {"description": "The speaker or the desktop app did not carry it out"},
        503: {"description": "The desktop app's window is not connected"},
        504: {"description": "The desktop app did not answer in time"},
    },
    description=(
        "One command, answered once it has been carried out. `play_*` and `queue_*` need the "
        "library right."
    ),
)
async def post_player_command(
    request: Request,
    owner: KeyOwner = _reading(device_keys.CONTROL),
    x_beacon_device_key: str = Header(max_length=200),
) -> dict:
    cmd = await _parsed(request, schema.PlayerCommand, _MAX_COMMAND_BODY)
    if cmd.type in LIBRARY_COMMANDS:
        if device_keys.LIBRARY not in owner.scopes:
            raise HTTPException(status_code=403, detail="This key may not do that")
    elif cmd.type not in TRANSPORT_COMMANDS:
        raise HTTPException(status_code=422, detail="Unknown command")
    if server_link.AVAILABLE:
        await player_desktop.command(owner, cmd)
    else:
        # A server starts what it plays itself, with the key's own login.
        library = None
        if cmd.type in LIBRARY_COMMANDS:
            library = await _library_client(owner, x_beacon_device_key)
        try:
            await player_server.command(owner, cmd, library)
        except UnknownServer as e:
            raise HTTPException(status_code=404, detail="No such media server") from e
        except LinkedServerFailed as e:
            raise HTTPException(status_code=502, detail="The media server did not answer") from e
    return {"status": "ok"}


@v1_router.get(
    "/player/devices",
    response_model=schema.DeviceList,
    responses=_PLAYER_REFUSALS,
    description=(
        "The speakers this player can play on, for the `devices` command. `rescan=true` "
        "searches the network again, which takes a few seconds."
    ),
)
async def get_player_devices(
    rescan: bool = False,
    owner: KeyOwner = _reading(device_keys.CONTROL),
    x_beacon_device_key: str = Header(max_length=200),
) -> dict:
    if server_link.AVAILABLE:
        return await player_desktop.devices(owner, rescan)
    # The login only tells whether the account is an admin, which may decide
    # whether it can cast at all; a key without one gets the plain answer.
    library = None
    if device_keys.LIBRARY in owner.scopes:
        try:
            library = await _library_client(owner, x_beacon_device_key)
        except HTTPException:
            library = None
    return await player_server.devices(owner, rescan, library)


@v1_router.get(
    "/player/cover",
    response_model=None,
    responses={
        **_REFUSALS,
        200: {
            "description": "The image",
            "content": {"image/*": {"schema": {"type": "string", "format": "binary"}}},
        },
        404: {"description": "Nothing playing, or nothing to show for it"},
    },
    description=(
        "The cover of the song in the player, or the station's logo. The address stays the "
        "same: fetch it again when the song changes."
    ),
)
async def get_player_cover(
    size: int = Query(default=256, ge=16, le=1024),
    owner: KeyOwner = _picturing(device_keys.CONTROL),
) -> Response:
    response = await _player().cover(owner, size)
    response.headers["Cache-Control"] = "no-store"
    return response


# ── library ──────────────────────────────────────────────────────────────

# Per key, so a Plex client's looked-up music section is not looked up again
# on every request. Keyed by the login too: a new key has a new one.
_library_clients: dict[str, tuple[dict, object]] = {}

_LIBRARY_REFUSALS = {
    **_REFUSALS,
    409: {
        "description": "`media_login_rejected`: the media server no longer accepts the login "
        "this key was made with. Make a new key"
    },
    502: {"description": "The media server could not be reached"},
}


async def _library_client(owner: KeyOwner, presented: str):
    login = await asyncio.to_thread(device_keys.media_login_of, presented)
    if login is None:
        raise HTTPException(status_code=409, detail="media_login_rejected")
    # Looked up each time: the account can change it after making the key.
    internal_url = await asyncio.to_thread(media_login.internal_url_for, *owner.account)
    made_for = {**login, "internal_url": internal_url}
    cached = _library_clients.get(owner.key_id)
    if cached is not None and cached[0] == made_for:
        client = cached[1]
    else:
        client = media_login.client_for(login, internal_url)
        _library_clients[owner.key_id] = (made_for, client)
    # Each time as well: servers come and go while an app keeps its key.
    await asyncio.to_thread(linked_servers.attach, client, owner.account)
    return client


async def _library_media(
    owner: KeyOwner = _reading(device_keys.LIBRARY),
    x_beacon_device_key: str = Header(max_length=200),
):
    return await _library_client(owner, x_beacon_device_key)


async def _library_images(
    owner: KeyOwner = _picturing(device_keys.LIBRARY),
    x_beacon_device_key: str = Header(max_length=200),
):
    return await _library_client(owner, x_beacon_device_key)


async def _asked(lookup):
    """A refused login is the key's to fix, unless it is a linked server's;
    anything else is the server's."""
    try:
        return await lookup
    except UnknownServer as e:
        raise HTTPException(status_code=404, detail="No such media server") from e
    except Exception as e:
        if classify_login_error(e) in (REASON_REJECTED, REASON_FORBIDDEN):
            raise HTTPException(status_code=409, detail="media_login_rejected") from e
        logger.warning(f"[device-link] Library lookup failed: {e}")
        raise HTTPException(status_code=502, detail="The media server did not answer") from e


@v1_router.get(
    "/library/songs",
    response_model=schema.SongList,
    responses=_LIBRARY_REFUSALS,
    description="Songs matching `search`.",
)
async def get_library_songs(
    search: str = Query(min_length=1, max_length=200),
    offset: int = Query(default=0, ge=0),
    limit: int = Query(default=50, ge=1, le=_MAX_BATCH),
    media=Depends(_library_media),
) -> dict:
    return await _asked(app_library.songs(media, search, offset, limit))


@v1_router.get(
    "/library/albums",
    response_model=schema.AlbumList,
    responses=_LIBRARY_REFUSALS,
    description="Albums matching `search`, or every album by name without one. Page with "
    "`offset` until fewer than `limit` come back.",
)
async def get_library_albums(
    search: str = Query(default="", max_length=200),
    offset: int = Query(default=0, ge=0),
    limit: int = Query(default=50, ge=1, le=_MAX_BATCH),
    media=Depends(_library_media),
) -> dict:
    return await _asked(app_library.albums(media, search, offset, limit))


@v1_router.get(
    "/library/albums/{album_id}",
    response_model=schema.AlbumWithSongs,
    responses={**_LIBRARY_REFUSALS, 404: {"description": "No such album"}},
    description="An album and its songs, in order.",
)
async def get_library_album(album_id: str, media=Depends(_library_media)) -> dict:
    found = await _asked(app_library.album(media, album_id))
    if found is None:
        raise HTTPException(status_code=404, detail="No such album")
    return found


@v1_router.get(
    "/library/playlists",
    response_model=schema.PlaylistList,
    responses=_LIBRARY_REFUSALS,
    description="The playlists this account can see.",
)
async def get_library_playlists(media=Depends(_library_media)) -> dict:
    return await _asked(app_library.playlists(media))


@v1_router.get(
    "/library/playlists/{playlist_id}",
    response_model=schema.PlaylistWithSongs,
    responses={**_LIBRARY_REFUSALS, 404: {"description": "No such playlist"}},
    description="A playlist and its songs, in order.",
)
async def get_library_playlist(playlist_id: str, media=Depends(_library_media)) -> dict:
    found = await _asked(app_library.playlist(media, playlist_id))
    if found is None:
        raise HTTPException(status_code=404, detail="No such playlist")
    return found


@v1_router.get(
    "/library/radio-stations",
    response_model=schema.StationList,
    responses=_LIBRARY_REFUSALS,
    description="The radio stations kept on the media server, or on Beacon for one without.",
)
async def get_library_radio_stations(media=Depends(_library_media)) -> dict:
    return await _asked(app_library.radio_stations(media))


@v1_router.get(
    "/library/radio-stations/{station_id}/logo",
    response_model=None,
    responses={
        **_LIBRARY_REFUSALS,
        200: {
            "description": "The image",
            "content": {"image/*": {"schema": {"type": "string", "format": "binary"}}},
        },
        404: {"description": "No such station, or no logo found for it"},
    },
    description="The station's logo, found from its home page, at least `size` pixels when "
    "the station has one that large.",
)
async def get_library_station_logo(
    station_id: str,
    size: int = Query(default=128, ge=16, le=512),
    media=Depends(_library_images),
) -> Response:
    stations = (await _asked(app_library.radio_stations(media)))["items"]
    station = next((s for s in stations if s["id"] == station_id), None)
    if station is None or not station["home_page_url"]:
        raise HTTPException(status_code=404, detail="No logo for this station")
    return await radio_favicon(url=station["home_page_url"], min_size=size, hint="")


@v1_router.get(
    "/library/cover/{cover_art_id}",
    response_model=None,
    responses={
        **_LIBRARY_REFUSALS,
        200: {
            "description": "The image",
            "content": {"image/*": {"schema": {"type": "string", "format": "binary"}}},
        },
        404: {"description": "No such cover"},
    },
    description="A cover by the `cover_art_id` of a song, album or playlist above.",
)
async def get_library_cover(cover_art_id: str, media=Depends(_library_images)) -> Response:
    return await cover_image(media, cover_art_id)


@router.put("/now-playing")
async def put_now_playing(request: Request, owner: KeyOwner = _syncing) -> dict:
    report = await _parsed(request, NowPlayingReport, _MAX_REPORT_BODY)
    wanted = await asyncio.to_thread(
        accept, owner.account, f"key:{owner.key_id}", report.model_dump()
    )
    return {"wanted": wanted}


@router.delete("/now-playing")
def delete_now_playing(owner: KeyOwner = _syncing) -> dict:
    now_playing.forget_report(f"key:{owner.key_id}")
    return {"status": "ok"}


# Speakers a desktop app plays on, and the server's (core/shared_claims.py).


@router.put("/claims")
async def put_claims(request: Request, owner: KeyOwner = _syncing) -> dict:
    claim_set = await _parsed(request, ClaimSet, _MAX_CLAIMS_BODY)
    shared_claims.receive(owner, claim_set.host, [c.model_dump() for c in claim_set.claims])
    return {"status": "ok"}


@router.post("/claims/taken")
async def post_claims_taken(request: Request, owner: KeyOwner = _syncing) -> dict:
    speaker = await _parsed(request, SpeakerRef, _MAX_CLAIMS_BODY)
    await shared_claims.taken_by(owner, speaker.type, speaker.name)
    return {"status": "ok"}


async def _claims_events(presented_key: str, owner: KeyOwner):
    """The server's claims and other desktops', whenever they change, and
    takeovers of this desktop's speakers. The key is looked up again at
    every keepalive, as on the other streams."""
    yield "retry: 2000\n\n"
    shown = shared_claims.snapshot_for(owner)
    yield _event({"claims": shown})
    quiet = 0.0
    while True:
        await asyncio.sleep(_NOW_PLAYING_POLL_SECONDS)
        quiet += _NOW_PLAYING_POLL_SECONDS
        for notice in shared_claims.take_notices(owner):
            yield _event({"taken": notice})
        latest = shared_claims.snapshot_for(owner)
        if latest != shown:
            shown = latest
            yield _event({"claims": latest})
        if quiet >= _KEEPALIVE_SECONDS:
            quiet = 0.0
            still = await asyncio.to_thread(device_keys.resolve, presented_key)
            if still is None or device_keys.SYNC not in still.scopes:
                return
            yield ": keepalive\n\n"


@router.get("/claims/events", response_model=None)
async def get_claims_events(
    owner: KeyOwner = _syncing,
    x_beacon_device_key: str = Header(max_length=200),
) -> StreamingResponse:
    _take_stream_place(owner)
    return _CountedStream(
        owner.key_id,
        _claims_events(x_beacon_device_key, owner),
        media_type="text/event-stream",
        headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"},
    )


@router.post("/listens")
async def post_listens(request: Request, owner: KeyOwner = _syncing) -> dict:
    batch = await _parsed(request, ListenBatch, _MAX_LISTENS_BODY)
    stored = await asyncio.to_thread(
        play_history.receive_listens,
        owner.account,
        [entry.model_dump() for entry in batch.listens],
        batch.backfill,
    )
    return {"stored": stored}


# A paired desktop's imports, which run here: it shows this server's log.


@router.get("/import")
async def get_import(owner: KeyOwner = _syncing) -> dict:
    return await local_import_status(owner.account)


@router.post("/import")
async def start_import(req: ImportRequest, owner: KeyOwner = _syncing) -> dict:
    return await local_start_import(owner.account, req)


@router.post("/import/listenbrainz-export")
async def upload_listenbrainz_export(request: Request, owner: KeyOwner = _syncing) -> dict:
    return await local_upload_export(owner.account, request)


@router.get("/summary")
def get_summary(owner: KeyOwner = _syncing) -> dict:
    return {
        **play_history.summary(owner.account),
        "milestones": play_history.milestones(owner.account),
    }


@router.get("/charts")
def get_charts(period: Period = "all_time", owner: KeyOwner = _syncing) -> dict:
    """The Stats charts over one window, for a paired desktop. Like the other
    routes outside v1 this one is private to the desktop app."""
    return play_history.period_charts(owner.account, period)


@router.get("/plays")
def get_plays(
    since: int = Query(ge=0),
    until: int = Query(ge=0),
    owner: KeyOwner = _syncing,
) -> dict:
    """One day's plays for a paired desktop's Stats page. Private to the
    desktop app like /charts; an app of one's own has /v1/history."""
    if until <= since:
        raise HTTPException(status_code=422, detail="until has to come after since")
    return play_history.plays_between(owner.account, since, until)


@router.put("/milestones")
async def put_milestones(request: Request, owner: KeyOwner = _syncing) -> dict:
    seen = await _parsed(request, Milestones, _MAX_MILESTONES_BODY)
    await asyncio.to_thread(play_history.save_milestones, owner.account, seen.model_dump())
    return {"status": "ok"}


@router.get("/settings")
def get_settings(owner: KeyOwner = _syncing) -> dict:
    if owner.settings_identity is None:
        return {}
    stored = account_settings.load(*owner.settings_identity)
    return {k: v for k, v in stored.items() if k in LINKED_FIELDS}


@router.patch("/settings")
async def patch_settings(request: Request, owner: KeyOwner = _syncing) -> dict:
    patch = await _parsed(request, SettingsPatch, _MAX_SETTINGS_BODY)
    # An unknown field is a newer desktop's, and stays there.
    known = {k: v for k, v in patch.settings.items() if k in LINKED_FIELDS}
    if owner.settings_identity is not None and known:
        await asyncio.to_thread(account_settings.save, *owner.settings_identity, known)
    return {"status": "ok"}


@router.get("/api-keys")
def get_api_keys(owner: KeyOwner = _syncing) -> dict:
    """The installation's keys, for a device they were confirmed for when its
    key was made. They end up in a file on that computer, hence one by one."""
    if device_keys.API_KEYS not in owner.scopes:
        return {"keys": {}}
    return {
        "keys": {service: api_keys.get(service) for service in api_keys.SERVICES},
        "urls": {"audiomuse": audiomuse.base_url()},
    }


class SourcesPatch(BaseModel):
    sources: list[dict] = Field(max_length=external_source.MAX_SOURCES * 2)
    removed: dict[str, float] = Field(default_factory=dict, max_length=200)


def _sources_for(owner: KeyOwner) -> dict:
    return external_source.for_link(device_keys.SOURCE_TOKENS in owner.scopes)


@router.get("/external-sources")
def get_external_sources(owner: KeyOwner = _syncing) -> dict:
    """The installation's sources: the same for every account, as their tabs
    are. Tokens only for a device they were confirmed for, like the API keys."""
    return _sources_for(owner)


@router.patch("/external-sources")
async def patch_external_sources(request: Request, owner: KeyOwner = _syncing) -> dict:
    """A desktop setting up this server's sources, which only an admin may
    do here (routes/external_source.py); the key remembers who made it."""
    if device_keys.SOURCES not in owner.scopes:
        raise HTTPException(status_code=403, detail="Server administrator rights required")
    patch = await _parsed(request, SourcesPatch, _MAX_SOURCES_BODY)
    await asyncio.to_thread(external_source.merge_from_desktop, patch.sources, patch.removed)
    return await asyncio.to_thread(_sources_for, owner)


@router.get("/linked-servers")
def get_linked_servers(owner: KeyOwner = _syncing) -> dict:
    """Which media servers the account has linked here, without what signs
    in to them: the desktop asks for that itself."""
    return {"servers": linked_servers.shared_list(owner.account)}


@router.get("/lyrics-offsets")
def get_lyrics_offsets(owner: KeyOwner = _syncing) -> dict:
    return offset_routes.answer(owner.account)


@router.patch("/lyrics-offsets")
async def patch_lyrics_offsets(request: Request, owner: KeyOwner = _syncing) -> dict:
    patch = await _parsed(request, OffsetsPatch, _MAX_OFFSETS_BODY)
    await asyncio.to_thread(lyrics_offsets.save, owner.account, patch.offsets, patch.made_for())
    return {"status": "ok"}


@router.get("/lyrics-sheets")
def get_lyrics_sheet(song_id: SongIdQuery, owner: KeyOwner = _syncing) -> dict:
    return sheet_routes.answer(owner.account, song_id)


@router.patch("/lyrics-sheets")
async def patch_lyrics_sheets(request: Request, owner: KeyOwner = _syncing) -> dict:
    patch = await _parsed(request, SheetsPatch, _MAX_SHEETS_BODY)
    await asyncio.to_thread(lyrics_sheets.save, owner.account, patch.rows())
    return {"status": "ok"}


_PRESET_ID = re.compile(PRESET_ID_PATTERN)


class PresetsPatch(BaseModel):
    presets: list[PresetRow] = Field(max_length=10)


@router.get("/milkdrop-presets")
def get_milkdrop_presets(owner: KeyOwner = _syncing) -> dict:
    """Every preset with its stamp, deleted ones included, without the
    contents - the desktop asks for those it lacks by id."""
    return {"presets": milkdrop_presets.index(owner.account)}


@router.get("/milkdrop-presets/rows")
def get_milkdrop_preset_rows(ids: str = "", owner: KeyOwner = _syncing) -> dict:
    wanted = [pid for pid in ids.split(",") if pid][:10]
    if any(not _PRESET_ID.fullmatch(pid) for pid in wanted):
        raise HTTPException(status_code=422, detail="Invalid request")
    return {"presets": milkdrop_presets.rows(owner.account, wanted)}


@router.patch("/milkdrop-presets")
async def patch_milkdrop_presets(request: Request, owner: KeyOwner = _syncing) -> dict:
    patch = await _parsed(request, PresetsPatch, _MAX_PRESETS_BODY)
    rows = [row.model_dump() for row in patch.presets]
    await asyncio.to_thread(milkdrop_presets.merge, owner.account, rows)
    return {"status": "ok"}


def _require_account(session: SessionState):
    account = session_account(session)
    if account is None:
        raise HTTPException(status_code=409, detail="This account has no play history")
    return account


@keys_router.get("")
def list_device_keys(session: SessionState = Depends(require_authenticated_session)) -> dict:
    return {"keys": device_keys.list_keys(_require_account(session))}


@keys_router.post("")
async def create_device_key(
    new_key: NewKey, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    account = _require_account(session)
    scopes = set(new_key.scopes)
    # AVAILABLE means this is a desktop app, which pairs with a server itself.
    if server_link.AVAILABLE and device_keys.SERVER_ONLY_SCOPES & scopes:
        raise HTTPException(status_code=422, detail="Invalid scopes")
    # Not the client's to ask for: a key made by an admin may set up the
    # sources from the desktop, as the admin may here.
    scopes.discard(device_keys.SOURCES)
    if device_keys.SYNC in scopes and session.account_is_admin:
        scopes.add(device_keys.SOURCES)
    login = media_login.capture(session.media)
    library_password = None
    if device_keys.LIBRARY in scopes and _is_own_library(session.media):
        # The session's own password goes when that browser logs out; the
        # key needs one that lasts as long as the key does.
        try:
            library_password, login["credential"] = await asyncio.to_thread(
                session.media.own_library_app_password, f"Beacon key: {new_key.label}"
            )
        except Exception as e:
            logger.warning(f"[device-keys] The own library made no password for the key: {e}")
            raise HTTPException(status_code=502, detail="own_library_unreachable") from e
    try:
        made = await asyncio.to_thread(
            device_keys.create,
            account,
            new_key.label,
            device_keys.settings_identity_of(session),
            scopes=scopes,
            login=login,
            session_id=session.session_id,
            library_password_id=library_password,
        )
    except (device_keys.InvalidScopes, device_keys.TooManyKeys) as e:
        if library_password:
            await _revoke_library_password(session.media, library_password)
        if isinstance(e, device_keys.InvalidScopes):
            raise HTTPException(status_code=422, detail="Invalid scopes") from e
        raise HTTPException(status_code=409, detail="Too many device keys") from e
    await mdns.sync()
    return made


def _is_own_library(media) -> bool:
    return isinstance(media, SubsonicClient) and media.server_software == "beacon"


async def _revoke_library_password(media, password_id: str) -> None:
    """Best effort: one left behind is listed in the account's settings,
    where it can be revoked by hand."""
    try:
        await asyncio.to_thread(
            media.own_library_request, "DELETE", f"account/passwords/{password_id}"
        )
    except Exception as e:
        logger.warning(f"[device-keys] The key's own library password stays: {e}")


@keys_router.delete("/{key_id}")
async def delete_device_key(
    key_id: str, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    account = _require_account(session)
    library_password = await asyncio.to_thread(device_keys.library_password_of, account, key_id)
    revoked = await asyncio.to_thread(device_keys.revoke, account, key_id)
    if not revoked:
        raise HTTPException(status_code=404, detail="No such key")
    if library_password and _is_own_library(session.media):
        await _revoke_library_password(session.media, library_password)
    # Its decrypted login goes with it. Music it started plays on, as any
    # cast does after its window closed.
    _library_clients.pop(key_id, None)
    player_server.forget_key(key_id)
    shared_claims.forget(key_id)
    await mdns.sync()
    return {"status": "ok"}
