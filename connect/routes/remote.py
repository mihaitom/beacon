"""routes/remote.py — Remote Control: lets a phone on the LAN control this
Beacon instance's own local playback.

Two trust boundaries, two dependencies:
- `require_token` (core/auth.py's CONNECT_TOKEN) gates the control plane
  (/enable, /disable, /status, /keepalive) and the renderer-relay endpoints
  (/agent-events, /state POST, /query-response) — all machine-to-machine,
  called only by Electron's own renderer.
- `require_remote_password` (below) gates everything a phone talks to —
  a *different*, human-typed-into-an-untrusted-device credential (see
  core/remote.py's module docstring). Nothing here ever accepts
  X-Connect-Token as an alternative to it.

Command/query relay: the renderer is the only thing that can actually control
local playback (all of it lives in the Pinia stores — connect has no IPC into
Electron's renderer process), so every phone-issued command/query is relayed
via RemoteState's two EventBuses exactly like an SSE status push, just with
the roles reversed — see core/remote.py's RemoteState docstring.
"""

import asyncio
import hashlib
import json
import logging
import secrets
import sys
import time
import uuid
from collections.abc import Callable
from pathlib import Path

from fastapi import APIRouter, Depends, Header, HTTPException, Query, Request
from fastapi.responses import (
    FileResponse,
    JSONResponse,
    RedirectResponse,
    Response,
    StreamingResponse,
)
from pydantic import BaseModel

from core import fanart, mdns
from core.auth import require_token
from core.party import party
from core.remote import remote
from core.session import (
    SessionState,
    registry,
    require_authenticated_session,
    still_signed_in,
)
from core.state import PORT, get_local_ip
from routes.coverart import cover_image
from routes.radio import radio_favicon as _fetch_radio_favicon
from routes.waveform import get_waveform as _fetch_waveform

logger = logging.getLogger("connect.remote")
router = APIRouter(prefix="/remote")

# What only the app's own signed-in window may ask.
_RENDERER = [Depends(require_token), Depends(require_authenticated_session)]

# How long a phone-issued data query (tracks/playlists/radio-stations) waits
# for the renderer to answer via POST /query-response before giving up.
QUERY_TIMEOUT = 8.0

# AudioMuse-AI puts a mix together out of the whole library, which takes it
# seconds on a small machine.
SONIC_QUERY_TIMEOUT = 30.0

# Commands get their own, much longer budget. A query is a library lookup
# the renderer answers in milliseconds, but a command is only acked once
# it has actually *finished*, and several of them wait on a real device
# handshake first: cast-to-many (and play-song while casting) runs through
# playback.applyTargets(), i.e. a UPnP/Chromecast/AirPlay connect, which
# routinely takes longer than a library query ever would. Timing those out
# at QUERY_TIMEOUT would be the worst of both worlds — the phone gets a
# 504 and re-enables its buttons for a command that in fact succeeded, so
# the next tap fires it a second time, which is exactly the double action
# acking was introduced to prevent.
COMMAND_TIMEOUT = 45.0


def static_dir() -> Path:
    # PyInstaller (onedir or onefile) sets sys._MEIPASS to the bundle's
    # resource directory — packaging/connect-server.spec bundles static/
    # there (see its `datas`). In dev, this file lives at connect/routes/
    # remote.py, so parent.parent is connect/ itself.
    base = (
        Path(sys._MEIPASS)
        if getattr(sys, "frozen", False)
        else Path(__file__).resolve().parent.parent
    )
    return base / "static" / "remote"


def require_remote_password(
    x_remote_password: str | None = Header(default=None),
    password: str | None = Query(default=None),
) -> None:
    """FastAPI dependency for every phone-facing endpoint below. 404s
    (not 401) while the phone remote is off: a disabled feature should be
    unreachable, not merely unauthenticated. EventSource can't set custom
    headers, hence the ?password= fallback - same reasoning as
    core/auth.py's require_token ?token= fallback."""
    if not (remote.enabled and remote.password):
        raise HTTPException(status_code=404)
    provided = x_remote_password or password
    # Bytes, not str: compare_digest raises on a non-ASCII str.
    if provided and secrets.compare_digest(provided.encode(), remote.password.encode()):
        return
    raise HTTPException(status_code=401, detail="Unauthorized")


# ── Control plane (renderer -> connect, CONNECT_TOKEN) ──────────────────────


@router.post("/enable", dependencies=_RENDERER)
async def enable_remote():
    password, pin = remote.enable()
    return {"password": password, "pin": pin, "lan_ip": get_local_ip(), "port": PORT}


@router.post("/disable", dependencies=_RENDERER)
async def disable_remote():
    remote.disable()
    return {"success": True}


@router.get("/status", dependencies=_RENDERER)
async def remote_status():
    # Never re-serves `password` — only /enable's direct response does, so a
    # renderer that lost its copy (e.g. app restarted) can't silently pull it
    # back out of /status; see stores/remoteControl.ts's own comment on why
    # it treats that as "needs to regenerate", not "fetch and continue".
    return {
        "enabled": remote.enabled,
        "pin": remote.pin if remote.enabled else None,
        "lan_ip": get_local_ip(),
        "port": PORT,
        # So a renderer that just started knows what to put on its button
        # without waiting for a phone to connect or drop off.
        "phone_count": remote.phone_count,
        # The renderer keeps its relay running while this is on, phones or
        # not — see stores/remoteControl.ts. A device key's player
        # (routes/player_desktop.py) goes through the same relay.
        "integration": await asyncio.to_thread(mdns.steered_from_outside),
    }


@router.post("/keepalive", dependencies=_RENDERER)
async def remote_keepalive():
    remote.touch_keepalive()
    return {"success": True}


# ── Renderer-facing relay (renderer <-> connect, CONNECT_TOKEN) ─────────────


class StateSnapshotRequest(BaseModel):
    snapshot: dict


class QueryResponseRequest(BaseModel):
    request_id: str
    data: dict


@router.post("/state", dependencies=_RENDERER)
async def push_state(
    req: StateSnapshotRequest, session: SessionState = Depends(require_authenticated_session)
):
    remote.snapshot = req.snapshot
    remote.session_id = session.session_id
    remote.snapshot_at = time.time()
    await remote.event_bus.broadcast(req.snapshot)
    await party.receive_snapshot(req.snapshot, session.session_id)
    return {"success": True}


@router.post("/query-response", dependencies=_RENDERER)
async def query_response(req: QueryResponseRequest):
    remote.resolve_pending(req.request_id, req.data)
    return {"success": True}


@router.get("/agent-events", dependencies=_RENDERER)
async def agent_events(still_in: Callable[[], bool] = Depends(still_signed_in)):
    """The renderer's single long-lived SSE subscription — carries both
    playback commands and data-query requests issued by phones. Flips
    renderer_connected for the duration of the connection so phone-facing
    endpoints can fail fast (503) instead of hanging when nothing is
    listening (e.g. Beacon quit but connect is still running in dev)."""
    queue = remote.command_bus.subscribe()
    remote.renderer_connections += 1
    remote.renderer_connected = True

    async def generator():
        try:
            yield "retry: 2000\n\n"
            while still_in():
                try:
                    payload = await asyncio.wait_for(queue.get(), timeout=15.0)
                    if not still_in():
                        return
                    yield f"data: {json.dumps(payload)}\n\n"
                except TimeoutError:
                    yield ": heartbeat\n\n"
        finally:
            remote.command_bus.unsubscribe(queue)
            # Only once no other connection is left - see
            # renderer_connections' own comment.
            remote.renderer_connections -= 1
            remote.renderer_connected = remote.renderer_connections > 0

    return StreamingResponse(
        generator(),
        media_type="text/event-stream",
        headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"},
    )


# ── Phone-facing: pairing ────────────────────────────────────────────────


class LoginRequest(BaseModel):
    pin: str


@router.post("/login")
async def remote_login(req: LoginRequest, request: Request):
    if not remote.enabled or not remote.pin:
        raise HTTPException(status_code=404)

    ip = request.client.host if request.client else "unknown"
    if remote.is_locked_out(ip):
        raise HTTPException(status_code=429, detail="Too many attempts — try again later")

    if not secrets.compare_digest(req.pin, remote.pin):
        remote.record_failed_attempt(ip)
        raise HTTPException(status_code=401, detail="Incorrect PIN")

    remote.clear_attempts(ip)
    return {"password": remote.password}


# ── Phone-facing: state + commands (require_remote_password) ───────────────


class CommandRequest(BaseModel):
    type: str
    payload: dict = {}


@router.get("/state", dependencies=[Depends(require_remote_password)])
async def get_state():
    return remote.snapshot


async def _broadcast_phone_count() -> None:
    """Tells the renderer how many phones currently hold an event stream."""
    await remote.command_bus.broadcast({"kind": "phones", "count": remote.phone_count})


@router.get("/events")
async def phone_events(_: None = Depends(require_remote_password)):
    queue = remote.event_bus.subscribe()

    # How many phones are on the line, told to the desktop as it changes.
    # An open stream is the only sign of a phone this backend has: the QR
    # code carries the password itself, so a scan never touches
    # /remote/login and there is no pairing round trip to notice either.
    #
    # The desktop shows the count on its Remote Control button and closes
    # its pairing dialog when the number goes up. Nothing depends on it, so
    # a dropped message costs a stale badge until the next change.
    #
    # Sent here rather than from inside the generator below, which would
    # read as "after the first snapshot went out" but does not: the code
    # after a yield does not run until the *next* value is pulled, so it
    # would arrive one event late, or not at all for a phone that connects
    # and then goes quiet.
    await _broadcast_phone_count()

    async def generator():
        try:
            yield "retry: 2000\n\n"
            yield f"data: {json.dumps(remote.snapshot)}\n\n"
            while True:
                try:
                    payload = await asyncio.wait_for(queue.get(), timeout=15.0)
                    yield f"data: {json.dumps(payload)}\n\n"
                except TimeoutError:
                    yield ": heartbeat\n\n"
        finally:
            remote.event_bus.unsubscribe(queue)
            await _broadcast_phone_count()

    return StreamingResponse(
        generator(),
        media_type="text/event-stream",
        headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"},
    )


@router.post("/command", dependencies=[Depends(require_remote_password)])
async def send_command(req: CommandRequest):
    """Blocks until the renderer has actually applied the command (or timed
    out) instead of the previous fire-and-forget 202 — a phone tapping
    "Next" twice in a row had no way to know the first tap had landed
    before firing the second. Reuses the exact same pending-Future
    machinery relay_query() already relies on below (and the *same*
    /query-response endpoint the renderer answers it through — the future
    doesn't care whether the data it's resolved with came from a query or
    a command, so there was no reason to duplicate the relay for this)."""
    await relay_command(req.type, req.payload)
    return JSONResponse({"success": True}, status_code=200)


async def relay_command(command_type: str, payload: dict) -> None:
    """Hands one command to the renderer and waits until it has been
    applied; raises the HTTP error a caller should answer with otherwise."""
    if not remote.renderer_connected:
        raise HTTPException(status_code=503, detail="Beacon is not connected")
    request_id = uuid.uuid4().hex
    future = remote.new_pending(request_id)
    await remote.command_bus.broadcast(
        {"kind": "command", "request_id": request_id, "type": command_type, "payload": payload}
    )
    try:
        result = await asyncio.wait_for(future, timeout=COMMAND_TIMEOUT)
    except TimeoutError:
        raise HTTPException(status_code=504, detail="Beacon did not respond in time")
    finally:
        remote.drop_pending(request_id)
    if isinstance(result, dict) and result.get("error"):
        raise HTTPException(status_code=502, detail=str(result["error"]))


async def relay_query(query_type: str, payload: dict, timeout: float = QUERY_TIMEOUT) -> dict:
    if not remote.renderer_connected:
        raise HTTPException(status_code=503, detail="Beacon is not connected")
    request_id = uuid.uuid4().hex
    future = remote.new_pending(request_id)
    await remote.command_bus.broadcast(
        {"kind": "query", "request_id": request_id, "type": query_type, "payload": payload}
    )
    try:
        return await asyncio.wait_for(future, timeout=timeout)
    except TimeoutError:
        raise HTTPException(status_code=504, detail="Beacon did not respond in time")
    finally:
        remote.drop_pending(request_id)


def list_payload(
    search: str,
    offset: int,
    limit: int,
    sort: str | None,
    direction: str,
    favorites: bool,
    filters: str,
    locale: str,
) -> dict:
    """What the three library lists hand the desktop.

    Without `sort` it is a search, the way the party guests and integrations
    ask (in the library's own order). With it - empty meaning the order the
    desktop last browsed by - it is the remote's library being browsed:
    sorted, filtered and cut into sections the way the phone shell's library
    does, labelled in the phone's `locale`. `filters` is the filter menu's
    picks as JSON, `{"genre": ["Rock"], ...}`.
    """
    payload: dict = {"search": search, "offset": offset, "limit": limit}
    if sort is None:
        return payload
    try:
        picked = json.loads(filters) if filters else {}
    except json.JSONDecodeError:
        raise HTTPException(status_code=400, detail="filters is not valid JSON")
    if not isinstance(picked, dict):
        raise HTTPException(status_code=400, detail="filters must be an object")
    payload.update(
        {
            "browse": True,
            "sort": {"key": sort, "direction": direction} if sort else None,
            "favorites": favorites,
            "filters": picked,
            "locale": locale,
        }
    )
    return payload


@router.get("/songs", dependencies=[Depends(require_remote_password)])
async def list_songs(
    search: str = "",
    offset: int = 0,
    limit: int = 50,
    sort: str | None = None,
    direction: str = "",
    favorites: bool = False,
    filters: str = "",
    locale: str = "",
):
    return await relay_query(
        "songs-request",
        list_payload(search, offset, limit, sort, direction, favorites, filters, locale),
    )


@router.get("/albums", dependencies=[Depends(require_remote_password)])
async def list_albums(
    search: str = "",
    offset: int = 0,
    limit: int = 50,
    sort: str | None = None,
    direction: str = "",
    favorites: bool = False,
    filters: str = "",
    locale: str = "",
):
    """The albums half of the phone's library view — same shape and same
    paging as /songs above, answered by the desktop out of its own already-
    loaded catalog (see resolveRemoteQuery's albums-request)."""
    return await relay_query(
        "albums-request",
        list_payload(search, offset, limit, sort, direction, favorites, filters, locale),
    )


@router.get("/search", dependencies=[Depends(require_remote_password)])
async def search_library(q: str = "", kind: str = "", offset: int = 0, limit: int = 50):
    """The remote's search page: artists, albums, songs, playlists and
    stations at once, best fit first - or, with `kind`, every match of that
    one kind, paged like the library lists."""
    payload: dict = {"q": q}
    if kind:
        payload.update({"kind": kind, "offset": offset, "limit": limit})
    return await relay_query("search-request", payload)


@router.get("/albums/{album_id}", dependencies=[Depends(require_remote_password)])
async def get_album(album_id: str):
    """The phone's album page: the album and its tracks in album order,
    answered by the desktop like an artist's page."""
    return await relay_query("album-request", {"albumId": album_id})


@router.get("/home", dependencies=[Depends(require_remote_password)])
async def get_home():
    """The phone's Home page: recent, newest, top, rediscover and discover
    shelves in one answer, the same lists the app's own Home builds."""
    return await relay_query("home-request", {})


@router.get("/home/rediscover", dependencies=[Depends(require_remote_password)])
async def get_rediscover():
    """A fresh draw for Home's Rediscover shelf."""
    return await relay_query("rediscover-request", {})


@router.get("/home/sonic", dependencies=[Depends(require_remote_password)])
async def get_sonic_home():
    """The moods and themes AudioMuse-AI has mixes for, empty without it."""
    return await relay_query("sonic-home-request", {}, SONIC_QUERY_TIMEOUT)


@router.get("/home/sounds-like-you", dependencies=[Depends(require_remote_password)])
async def get_sounds_like_you():
    """A fresh draw of Home's "Sounds like you", empty without AudioMuse-AI."""
    return await relay_query("sounds-like-you-request", {}, SONIC_QUERY_TIMEOUT)


@router.get("/song-info", dependencies=[Depends(require_remote_password)])
async def get_song_info(song: str, locale: str = ""):
    """What the app's info dialog shows of a song, labelled in `locale`."""
    return await relay_query("song-info-request", {"songId": song, "locale": locale})


@router.get("/song-artists", dependencies=[Depends(require_remote_password)])
async def get_song_artists(song: str):
    """Every artist a song credits, where the library has a page for them."""
    return await relay_query("song-artists-request", {"songId": song})


@router.get("/backdrop", dependencies=[Depends(require_remote_password)])
async def get_backdrop(song: str = ""):
    """Now Playing's artist background for one song, answered by the desktop
    out of Fanart.tv (see routes/fanart.py). Empty when the artist has none
    or Fanart.tv is switched off."""
    return await relay_query("backdrop-request", {"songId": song})


@router.get("/lyrics", dependencies=[Depends(require_remote_password)])
async def get_lyrics(song: str = ""):
    """The current song's lyrics for the phone's Now Playing panel, loaded
    through the same store the app's own panel uses. `loading` in the answer
    means the phone should ask again shortly."""
    return await relay_query("lyrics-request", {"songId": song})


@router.get("/library-folders", dependencies=[Depends(require_remote_password)])
async def get_library_folders():
    """The server's libraries and which of them the desktop shows, for the
    phone's library picker. Empty, or a single one, means there is nothing
    to pick."""
    return await relay_query("library-folders-request", {})


@router.get("/equalizer", dependencies=[Depends(require_remote_password)])
async def get_equalizer():
    """The equalizer for the speakers being cast to: their curves and the
    presets, as the app's own EqualizerDialog reads them."""
    return await relay_query("equalizer-request", {})


@router.get("/lights", dependencies=[Depends(require_remote_password)])
async def get_lights():
    """The Hue setup for the phone's lights dialog: the bridge, its areas
    and the current setting, answered by the desktop against connect."""
    return await relay_query("lights-request", {})


@router.post("/lights/discover", dependencies=[Depends(require_remote_password)])
async def discover_lights():
    """A fresh search for Hue bridges on the network (connect's own)."""
    return await relay_query("lights-discover-request", {})


class LightsPairRequest(BaseModel):
    host: str


@router.post("/lights/pair", dependencies=[Depends(require_remote_password)])
async def pair_lights(req: LightsPairRequest):
    """Waits for the bridge's button and pairs it, like the app's own
    dialog. The command budget is what covers the wait (COMMAND_TIMEOUT)."""
    await relay_command("lights-pair", {"host": req.host})
    return {"success": True}


class LightsUpdateRequest(BaseModel):
    update: dict


@router.post("/lights/update", dependencies=[Depends(require_remote_password)])
async def update_lights(req: LightsUpdateRequest):
    """Applies one setting and answers with the resulting state, so the
    phone does not have to ask the bridge again just to see it."""
    return await relay_query("lights-update-request", {"update": req.update})


@router.delete("/lights", dependencies=[Depends(require_remote_password)])
async def forget_lights():
    await relay_command("lights-forget", {})
    return {"success": True}


@router.get("/discover", dependencies=[Depends(require_remote_password)])
async def get_discover():
    """A fresh draw for Home's Discover shelf, so its shuffle button does
    not replace the shelves around it."""
    return await relay_query("discover-request", {})


@router.get("/artists", dependencies=[Depends(require_remote_password)])
async def list_artists(
    search: str = "",
    offset: int = 0,
    limit: int = 50,
    sort: str | None = None,
    direction: str = "",
    favorites: bool = False,
    filters: str = "",
    locale: str = "",
):
    """The artists half of the phone's library view, paged like /albums."""
    return await relay_query(
        "artists-request",
        list_payload(search, offset, limit, sort, direction, favorites, filters, locale),
    )


@router.get("/artists/{artist_id}", dependencies=[Depends(require_remote_password)])
async def get_artist(artist_id: str):
    """The phone's artist page: the artist, their most played songs and
    their albums, answered by the desktop like a playlist is."""
    return await relay_query("artist-request", {"artistId": artist_id})


@router.get("/playlists", dependencies=[Depends(require_remote_password)])
async def list_playlists():
    return await relay_query("playlists-request", {})


@router.get("/playlist-choices", dependencies=[Depends(require_remote_password)])
async def list_playlist_choices(song: str):
    """The playlists "Add to playlist" offers for this song."""
    return await relay_query("playlist-choices-request", {"songId": song})


@router.get("/playlists/{playlist_id}", dependencies=[Depends(require_remote_password)])
async def get_playlist(playlist_id: str):
    return await relay_query("playlist-request", {"playlistId": playlist_id})


@router.get("/favorites", dependencies=[Depends(require_remote_password)])
async def list_favorites():
    return await relay_query("favorites-request", {})


@router.get("/radio-stations", dependencies=[Depends(require_remote_password)])
async def list_radio_stations():
    return await relay_query("radio-request", {})


@router.get("/devices", dependencies=[Depends(require_remote_password)])
async def list_devices(rescan: bool = False):
    """Opening the sheet asks for the cached list; the sheet's own rescan
    button asks for a fresh sweep, which takes seconds and is why it is not
    what an open costs."""
    return await relay_query("devices-request", {"rescan": rescan})


@router.get("/device-volume", dependencies=[Depends(require_remote_password)])
async def get_device_volume(type: str, name: str):
    return await relay_query("device-volume-request", {"deviceType": type, "name": name})


# ── Phone-facing: media (cover art / radio favicons) ────────────────────────
# Neither of these go through the renderer/agent relay — they're pure image
# fetches connect can serve directly, same as the desktop's own
# coverArtUrl()/radioFaviconUrl() do (services/subsonic/client.ts,
# services/connect/radio.ts). Deliberately NOT just handing the phone those
# same URLs though: both embed the real CONNECT_TOKEN as a query param
# (unavoidable there — an <img src> can't send a custom header, and
# core/auth.py's require_token needs it somewhere), which is fine for
# Beacon's own browser context but would hand the phone full API access if
# reused here — the same trust-boundary violation require_remote_password
# exists to prevent in the first place (see this module's own docstring).
# These two give the phone an equivalent that only ever needs its own
# password.


def _window_session() -> SessionState:
    """The session of the window the phone steers. The phone itself is not
    signed in and is not told anything it could sign in with."""
    session = registry.get(remote.session_id) if remote.session_id else None
    if session is None or not session.authenticated:
        raise HTTPException(status_code=503, detail="Beacon is not connected")
    return session


@router.get("/cover-art", dependencies=[Depends(require_remote_password)])
async def remote_cover_art(
    id: str,
    size: int = Query(300, ge=1, le=1200),
    session: SessionState = Depends(_window_session),
):
    """The image itself, not a redirect to the media server: that URL
    carries the server's own credentials, which a phone has no business
    holding either (see cover_image)."""
    return await cover_image(session.media, id, size)


@router.get("/fanart", dependencies=[Depends(require_remote_password)])
async def remote_fanart(url: str = Query(...), w: int | None = None):
    """A Fanart.tv image under the phone's own auth, the counterpart of
    /fanart/image for the app. The URL is Fanart.tv's own; core.fanart
    refuses anything else, and the bytes come from its disk cache where
    possible. The app's own route carries CONNECT_TOKEN in the URL, which a
    phone must never receive (see cover-art above)."""
    data = await fanart.image(url, w)
    if data is None:
        raise HTTPException(status_code=404, detail="Image not available")
    return Response(
        content=data,
        media_type=fanart.media_type(data),
        headers={"Cache-Control": "public, max-age=2592000"},
    )


@router.get("/radio-favicon", dependencies=[Depends(require_remote_password)])
async def remote_radio_favicon(url: str = "", min_size: int = 0, hint: str = ""):
    """Thin re-export of routes/radio.py's /radio-favicon under the phone's
    own auth — that function's body never actually touches CONNECT_TOKEN
    itself (it's plain URL validation + fetch-and-relay of a third-party
    image), so there's nothing to duplicate here beyond the dependency.

    Every parameter that function takes has to be named explicitly, and
    that is not a style choice: calling an endpoint function directly
    leaves anything left out at its *declared default*, which for these is
    a FastAPI Query() object rather than the string the body expects. An
    unnamed `hint` reached _resolve_favicon() as one of those and died on
    .lower(), so every logo the phone asked for came back 404 and rendered
    as a fallback icon.

    `url` is optional for the same reason it is optional there: a station
    played straight out of the discover dialog carries Radio Browser's own
    favicon URL as `hint` and no homepage at all, and that alone is enough
    to resolve a logo."""
    return await _fetch_radio_favicon(url=url, min_size=min_size, hint=hint)


@router.get("/waveform", dependencies=[Depends(require_remote_password)])
async def remote_waveform(id: str, session: SessionState = Depends(_window_session)):
    """Thin re-export of routes/waveform.py under the phone's own auth, so
    its Now Playing screen can draw the same waveform seek bar the app has
    (SongWaveform.vue) instead of a plain slider.

    Answered here rather than by asking the desktop (the way /songs and
    /playlists are): the peaks are connect's own work already — it decodes
    them off the media server itself (core/waveform.py) — so a round trip
    through the renderer would only add a hop to data this process is
    holding anyway.

    Named parameters for the same reason remote_radio_favicon above spells
    its own out; `id` rather than a path segment so it reads like the
    /cover-art next to it, which the phone asks in the same shape."""
    return await _fetch_waveform(track_id=id, session=session)


# ── Phone-facing: static web client ──────────────────────────────────────
# Only gated on the feature being enabled — not on the password — so the
# app shell can load before pairing happens (the shell itself then prompts
# for the PIN/handles the QR deep-link and only starts calling the
# password-gated endpoints above once it has one).


@router.get("/app")
async def redirect_remote_app_to_trailing_slash():
    # Without the trailing slash, every relative asset reference in
    # index.html (app.css, app.js, and app.js's own relative imports like
    # ./js/api.js) resolves against /remote/ instead of /remote/app/ — the
    # classic "directory URL needs a trailing slash" issue any static file
    # server (nginx, Apache, ...) handles the same way. Without this, those
    # requests land on /remote/app.js etc., which fall through to
    # proxy_router's CONNECT_TOKEN-gated catch-all and 401 — the phone never
    # gets a working app shell at all, just a blank page (everything in
    # index.html starts class="hidden" until app.js itself removes it).
    if not remote.enabled:
        raise HTTPException(status_code=404)
    return RedirectResponse(url="/remote/app/", status_code=308)


# The remote app's files are served under plain, unhashed names — there is
# no bundler stamping a content hash into them the way the main app's assets
# get one. A browser handed no Cache-Control for those falls back on its own
# heuristic freshness (commonly a tenth of the file's age), so a shell file
# last changed a week ago is treated as good for most of a day and simply
# not asked for again. That is what leaves a phone showing the layout from
# before the last change with no way to force it: reloading revalidates
# nothing while the browser still considers what it holds fresh, and the
# service worker's own network-first fetch (static/remote/sw.js) goes
# through that same cache, so it re-stores the stale copy rather than
# replacing it.
#
# ng.conf.template makes exactly this call, with exactly this reasoning, for
# the main app's own un-hashed index.html. These files never got it.
#
# "no-cache" is "ask every time", not "keep nothing" — and the ask is
# answered with a 304 for anything unchanged (see app_file_response), so a
# revalidated shell costs a round trip per file instead of its bytes.
_APP_CACHE_CONTROL = "no-cache"


def app_file_response(path: Path, if_none_match: str | None) -> Response:
    """One shell file, revalidated rather than assumed fresh.

    The conditional handling is spelled out here because FileResponse does
    not do it — only StaticFiles implements is_not_modified, and this route
    cannot be a StaticFiles mount: it is password-gated and falls back to
    index.html for the hash router's own sub-paths. Without it, "no-cache"
    would mean re-downloading the entire shell, 400KB of icon font
    included, on every single visit.

    The ETag is built the way FileResponse builds its own (mtime and size,
    hashed), so nothing changes about what a client stores — only that this
    end now recognises it coming back."""
    stat = path.stat()
    etag_base = f"{stat.st_mtime}-{stat.st_size}"
    etag = f'"{hashlib.md5(etag_base.encode(), usedforsecurity=False).hexdigest()}"'
    headers = {"Cache-Control": _APP_CACHE_CONTROL, "ETag": etag}
    # A client may echo several, comma-separated, per RFC 9110 — and "*"
    # matches whatever is there.
    offered = [tag.strip() for tag in (if_none_match or "").split(",")]
    if etag in offered or "*" in offered:
        return Response(status_code=304, headers=headers)
    return FileResponse(path, headers=headers)


@router.get("/app/{path:path}")
async def serve_remote_app(
    path: str = "index.html",
    if_none_match: str | None = Header(default=None),
):
    if not remote.enabled:
        raise HTTPException(status_code=404)

    root = static_dir()
    requested = (root / path).resolve()
    # Guard against path traversal escaping the root (e.g. `../../etc/passwd`)
    # before ever touching the filesystem with it.
    if root not in requested.parents and requested != root:
        raise HTTPException(status_code=404)

    if requested.is_file():
        return app_file_response(requested, if_none_match)
    # SPA fallback — the hash-router handles the actual sub-path client-side.
    index = root / "index.html"
    if index.is_file():
        return app_file_response(index, if_none_match)
    raise HTTPException(status_code=404)
