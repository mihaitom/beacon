"""main.py — Beacon Connect: streams Navidrome tracks to Sonos / AirPlay

Startup:
  uv run python main.py
  uvicorn main:app --host 0.0.0.0 --port 7071
"""

import asyncio
import logging
import os
import re
import sys
import traceback
from contextlib import asynccontextmanager
from logging.handlers import RotatingFileHandler

import uvicorn
from dotenv import load_dotenv
from fastapi import FastAPI, Request, Response
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import JSONResponse

# Must run before any core.*/routes.* import below — several of them read
# their config (SERVER_LOCK, ...) from os.environ at
# *module import time*, not lazily. Loading .env after those imports meant
# it was silently ignored — only working when the same variables happened
# to already be set as real shell/process env vars (e.g. via docker-compose,
# or exported manually), never via a plain .env file alone.
load_dotenv()

# Before numpy is first imported, which reads it once. OpenBLAS's own threads
# do not survive the forks connect makes for every ffmpeg: one during a
# matrix product leaves that product, and every later one, waiting for ever
# (docs/investigations/casting/cast-stops-a-minute-before-the-song-ends.md).
# Its threads gain nothing on matrices this small.
os.environ["OPENBLAS_NUM_THREADS"] = "1"

# connect starting itself as a worker (core/sort_worker.py): before the app is
# built, whose log file and settings belong to the one that is running.
if __name__ == "__main__" and sys.argv[1:] == ["--sort-worker"]:
    from core import sort_worker

    sort_worker.run()
    sys.exit()

from core import (
    account_settings,
    api_keys,
    audiomuse,
    auth,
    client_cert,
    data_migration,
    local_mixes,
    mdns,
    media_gate,
    server_link,
    shared_claims,
)
from core.cast_plays import count_cast_plays
from core.client_origin import ClientOriginMiddleware
from core.device_volume import capture_main_loop
from core.ffmpeg import FFMPEG_BIN, ffmpeg_available
from core.http_diagnostics import UVICORN_INVALID_REQUEST_MESSAGE, DiagnosticHTTPProtocol
from core.log_level import TRACE as _TRACE_LEVEL
from core.log_level import apply as _apply_log_level
from core.log_level import initial_level as _initial_log_level
from core.log_level import is_at_least
from core.log_reader import START_MARKER
from core.log_redaction import redact
from core.loop_health import monitor_loop_lag
from core.party import party, reap_stale_party
from core.paths import log_file
from core.queue_advance import keep_songs_ahead
from core.remote import reap_stale_remote, remote
from core.session import reap_stale_sessions, registry
from core.state import PORT, get_local_ip
from core.upnp_events import renew_due_subscriptions
from lights.controller import controller as light_controller
from media import jellyfin_bridge, linked_bridge, plex_bridge
from media.login_errors import LoginFailed
from routes.account_settings import router as account_settings_router
from routes.api_keys import router as api_keys_router
from routes.apple_music import router as apple_music_router
from routes.audiomuse import router as audiomuse_router
from routes.cast_permissions import router as cast_permissions_router
from routes.coverart import router as coverart_router
from routes.debug import router as debug_router
from routes.deezer import router as deezer_router
from routes.device_link import add_public_api_cors
from routes.device_link import keys_router as device_keys_router
from routes.device_link import router as device_link_router
from routes.device_link import v1_router as device_link_v1_router
from routes.devices import router as devices_router
from routes.diagnostics import router as diagnostics_router
from routes.discovery import discover_all
from routes.discovery import router as discovery_router
from routes.downloads import router as downloads_router
from routes.external_source import close as close_external_source_client
from routes.external_source import router as external_source_router
from routes.external_source import ui_router as external_ui_router
from routes.fanart import router as fanart_router
from routes.jellyfin_auth import router as jellyfin_auth_router
from routes.join import router as join_router
from routes.library_artist_picture import router as library_artist_picture_router
from routes.library_audiomuse import router as library_audiomuse_router
from routes.library_import import router as library_import_router
from routes.library_lyrics import router as library_lyrics_router
from routes.library_plays import router as library_plays_router
from routes.library_sort import router as library_sort_router
from routes.library_take_in import router as library_take_in_router
from routes.lights import router as lights_router
from routes.linked_servers import router as linked_servers_router
from routes.listenbrainz import router as listenbrainz_router
from routes.local_mix import router as local_mix_router
from routes.local_stream import reset_hls_encodes
from routes.local_stream import router as local_stream_router
from routes.log_level import router as log_level_router
from routes.login_servers import router as login_servers_router
from routes.loudness import router as loudness_router
from routes.lyrics import router as lyrics_router
from routes.lyrics_offsets import router as lyrics_offsets_router
from routes.lyrics_sheets import router as lyrics_sheets_router
from routes.media_gate import router as media_gate_router
from routes.milkdrop_presets import router as milkdrop_presets_router
from routes.navidrome import router as navidrome_router
from routes.now_playing import router as now_playing_router
from routes.own_library import router as own_library_router
from routes.pairing import reap_stale_pairings
from routes.pairing import router as pairing_router
from routes.party import add_security_headers as add_party_security_headers
from routes.party import host_router as party_host_router
from routes.party import router as party_router
from routes.play_history import router as play_history_router
from routes.playback import router as playback_router
from routes.plex_auth import router as plex_auth_router
from routes.previews import router as previews_router
from routes.proxy import close as close_proxy_client
from routes.proxy import router as proxy_router
from routes.radio import router as radio_router
from routes.recommendations import router as recommendations_router
from routes.remote import router as remote_router
from routes.server_link import router as server_link_router
from routes.stream import router as stream_router
from routes.tagging import router as tagging_router
from routes.take_in import router as take_in_router
from routes.upnp import router as upnp_router
from routes.volume import router as volume_router
from routes.waveform import router as waveform_router


class _ShortNameFilter(logging.Filter):
    """Strip the redundant "connect."/"pychromecast." prefix from logger
    names (and rename the bare "connect" root logger to "main"), so log
    lines read e.g. "lyrics" / "socket_client" instead of "connect.lyrics" /
    "pychromecast.socket_client" — shorter and lines up with the other
    loggers (delivery, sonos, pyatv, ...). pychromecast logs its own
    connection/reconnection events under several dotted submodule names
    (controllers, socket_client, discovery, ...), all noisier than our own
    loggers even at INFO — this only fixes their alignment, not their
    verbosity, since they're genuinely informative (e.g. a cast device
    dropping off Wi-Fi and reconnecting).
    """

    def filter(self, record: logging.LogRecord) -> bool:
        if record.name.startswith("connect."):
            record.name = record.name.removeprefix("connect.")
        elif record.name == "connect":
            record.name = "main"
        elif record.name.startswith("pychromecast."):
            record.name = record.name.removeprefix("pychromecast.")
        elif record.name == "uvicorn.error":
            if record.getMessage() == UVICORN_INVALID_REQUEST_MESSAGE:
                # core/http_diagnostics.py logs the same event with the sender.
                return False
            # "uvicorn.error" is just uvicorn's logger for general
            # startup/shutdown messages (not actual errors) — rename to
            # avoid the misleading "error" in the name.
            record.name = "uvicorn"
        return True


_LEVEL_COLORS = {
    _TRACE_LEVEL: "\033[90m",  # gray — the third-party SOAP/HTTP noise TRACE turns on
    logging.DEBUG: "\033[34m",  # blue
    logging.INFO: "\033[32m",  # green
    logging.WARNING: "\033[38;5;208m",  # orange
    logging.ERROR: "\033[31m",  # red
    logging.CRITICAL: "\033[1;31m",  # bold red
}
_COLOR_RESET = "\033[0m"
# Always on: `docker logs`/piped output isn't a real terminal (isatty() would
# say False), but the raw ANSI codes still render fine wherever the log is
# actually viewed. Opt out via NO_COLOR (https://no-color.org/).
_USE_COLOR = not os.getenv("NO_COLOR")


class _ColorLevelFormatter(logging.Formatter):
    """Colors just the level name by log level — the rest of the line keeps
    the terminal's default color. Every line, traceback included, leaves
    with its credentials masked (core/log_redaction.py).
    """

    def __init__(self, format=None, datefmt=None, use_color: bool = True, **kwargs):
        super().__init__(fmt=format, datefmt=datefmt, **kwargs)
        self._use_color = use_color

    def format(self, record: logging.LogRecord) -> str:
        original = record.levelname
        padded = f"{original:<7}"
        color = _LEVEL_COLORS.get(record.levelno) if self._use_color else None
        record.levelname = f"{color}{padded}{_COLOR_RESET}" if color else padded
        try:
            return redact(super().format(record))
        finally:
            record.levelname = original


_LOG_FORMAT = "%(asctime)s %(levelname)s %(name)-9s %(message)s"
_LOG_DATEFMT = "%H:%M:%S"
_root_handler = logging.StreamHandler()
_root_handler.setFormatter(
    _ColorLevelFormatter(_LOG_FORMAT, datefmt=_LOG_DATEFMT, use_color=_USE_COLOR)
)
_root_handler.addFilter(_ShortNameFilter())

# The same lines, kept in the data folder as well: `docker logs` goes with
# the container, so the log of a problem was gone by the time the fix for
# it had been deployed. Two files of 10 MB at most, and dated, since one
# spans days.
_LOG_FILE_MAX_BYTES = 10 * 1024 * 1024
_LOG_FILE_BACKUPS = 1


def _log_file_handler() -> logging.Handler | None:
    path = log_file()
    try:
        os.makedirs(os.path.dirname(path), exist_ok=True)
        handler = RotatingFileHandler(
            path,
            maxBytes=_LOG_FILE_MAX_BYTES,
            backupCount=_LOG_FILE_BACKUPS,
            encoding="utf-8",
        )
    except OSError as e:
        # A read-only data folder is no reason not to start.
        print(f"Could not open the log file {path}: {e}", flush=True)
        return None
    handler.setFormatter(
        _ColorLevelFormatter(_LOG_FORMAT, datefmt="%Y-%m-%d %H:%M:%S", use_color=False)
    )
    handler.addFilter(_ShortNameFilter())
    return handler


_file_handler = _log_file_handler()
logging.basicConfig(
    level=logging.INFO,
    handlers=[_root_handler] + ([_file_handler] if _file_handler else []),
)
logger = logging.getLogger("connect")
# First, so the log view can mark where connect started again.
logger.info(START_MARKER)

# Before anything below reads a file.
try:
    data_migration.run()
except data_migration.MigrationFailed as e:
    logger.critical(f"The data directory could not be moved to its new layout: {e}")
    logger.critical("Nothing is lost: the files are where they were. Connect stops here.")
    raise SystemExit(1) from e
# What features Beacon dropped left behind (Last.fm's key and name).
api_keys.forget_retired()
account_settings.forget_retired()
# Settings that were environment variables once (FANART_API_KEY, AUDIOMUSE_*).
api_keys.adopt_environment()
audiomuse.adopt_environment()

# The level Settings' log-level dropdown last persisted, falling back to
# the LOG_LEVEL env var only when nothing's been persisted yet — see
# core/log_level.py. Also decides, once, whether routes/debug.py's
# diagnostic router gets registered at all (see near the bottom of this
# file) — Debug or louder, same as delivery/manager.py's Sonos device-filter
# bypass, rather than that router's own separate flag from before this
# setting could gate it too.
_INITIAL_LOG_LEVEL = _initial_log_level()

# Reformat uvicorn's own loggers (startup/error/access) to match the format
# used above, so every log line — ours and uvicorn's — looks the same.
# uvicorn.access logs every incoming request — noisy enough that it's only
# ever turned on at TRACE (see core/log_level.py's apply()), same as the
# other third-party libraries.
UVICORN_LOG_CONFIG = {
    "version": 1,
    "disable_existing_loggers": False,
    "formatters": {
        "default": {
            "()": _ColorLevelFormatter,
            "format": _LOG_FORMAT,
            "datefmt": _LOG_DATEFMT,
            "use_color": _USE_COLOR,
        },
        "access": {
            "()": _ColorLevelFormatter,
            "format": _LOG_FORMAT,
            "datefmt": _LOG_DATEFMT,
            "use_color": _USE_COLOR,
        },
    },
    "filters": {
        "short_name": {"()": _ShortNameFilter},
    },
    "handlers": {
        "default": {
            "class": "logging.StreamHandler",
            "formatter": "default",
            "filters": ["short_name"],
            "stream": "ext://sys.stdout",
        },
        "access": {
            "class": "logging.StreamHandler",
            "formatter": "access",
            "filters": ["short_name"],
            "stream": "ext://sys.stdout",
        },
    },
    "loggers": {
        "uvicorn": {"handlers": ["default"], "level": "INFO", "propagate": False},
        "uvicorn.error": {"level": "INFO"},
        "uvicorn.access": {
            "handlers": ["access"],
            "level": "INFO" if _INITIAL_LOG_LEVEL == "TRACE" else "WARNING",
            "propagate": False,
        },
    },
}
# uvicorn's loggers stop at their own handlers, so the file is added to them
# too - a request's traceback is what a log file is kept for.
if _file_handler is not None:
    UVICORN_LOG_CONFIG["handlers"]["file"] = {"()": lambda: _file_handler}
    for _name in ("uvicorn", "uvicorn.access"):
        UVICORN_LOG_CONFIG["loggers"][_name]["handlers"].append("file")

# Applies _INITIAL_LOG_LEVEL to our own logger tree (connect → also covers
# children connect.streamer / connect.playback / ...) and, only at TRACE,
# the third-party libraries (SoCo, pyatv, httpx/httpcore) and uvicorn.access
# — see core/log_level.py. persist=False: this value just came from disk
# (or the LOG_LEVEL env var fallback) — writing it straight back would be a
# no-op at best and could stomp a deliberate LOG_LEVEL override with a
# stale persisted INFO at worst. routes/log_level.py's POST persists for
# real, once the user actually changes it from Settings.
_apply_log_level(_INITIAL_LOG_LEVEL, persist=False)


def _asyncio_exception_handler(loop, context):
    """Quiet down pyatv's "Unclosed client session"/"Unclosed connector"
    noise (logged by asyncio's default handler as an ERROR with a multi-line
    object repr) into a single readable debug line. Everything else still
    goes through the default handler."""
    message = context.get("message", "")
    if message in ("Unclosed client session", "Unclosed connector"):
        logger.debug(f"asyncio: {message} (stale pyatv session, harmless)")
        return
    loop.default_exception_handler(context)


_DISCOVERY_INTERVAL = 60 * 60  # rescan for new Sonos/AirPlay/Chromecast devices hourly

# UPnP event subscriptions are leases — see core/upnp_events.py. Checked far
# more often than they expire so one slow pass can't let a lease lapse; a
# lapsed subscription is silent, and silence here reads exactly like "the
# device reported no problems".
_SUBSCRIPTION_RENEWAL_INTERVAL = 60


async def _renew_upnp_subscriptions() -> None:
    while True:
        await asyncio.sleep(_SUBSCRIPTION_RENEWAL_INTERVAL)
        try:
            await renew_due_subscriptions()
        except Exception:
            logger.exception("[upnp] Subscription renewal pass failed")


async def _periodic_discovery() -> None:
    # The first scan right at the start: otherwise the first speaker list
    # anyone opens waits for a whole scan, 12s measured after an update.
    while True:
        try:
            await discover_all()
        except Exception:
            logger.exception("[discover] Periodic scan failed")
        await asyncio.sleep(_DISCOVERY_INTERVAL)


_INTERNAL_ADDRESS = "enter the internal address on the login page, under Advanced"
# Read no more, with what to do instead.
_RETIRED_SETTINGS = {
    "NAVIDROME_INTERNAL_URL": _INTERNAL_ADDRESS,
    "JELLYFIN_INTERNAL_URL": _INTERNAL_ADDRESS,
    "LASTFM_API_KEY": "Beacon no longer uses Last.fm, the line can go",
}


def _warn_about_retired_settings() -> None:
    for name, instead in _RETIRED_SETTINGS.items():
        if os.getenv(name):
            logger.warning(f"⚠️  {name} is no longer read: {instead}")


@asynccontextmanager
async def lifespan(_: FastAPI):
    asyncio.get_event_loop().set_exception_handler(_asyncio_exception_handler)
    # A Chromecast reports its volume from pychromecast's own thread — see
    # core/device_volume.py's report_volume_from_thread(), which needs a
    # loop to hand the reading back to.
    capture_main_loop()
    local_ip = get_local_ip()
    logger.info(f"🎵 Stream: http://{local_ip}:{PORT}/stream")
    logger.info(f"🔌 API:    http://{local_ip}:{PORT}/")

    if ffmpeg_available():
        logger.info(f"✅ ffmpeg found ({FFMPEG_BIN})")
    else:
        logger.error(f"❌ ffmpeg NOT FOUND at '{FFMPEG_BIN}' — streaming will fail!")
    client_cert.check_at_startup()
    _warn_about_retired_settings()

    logger.info("⏳ Waiting for /config (media server credentials)")

    discovery_task = asyncio.create_task(_periodic_discovery())
    reaper_task = asyncio.create_task(reap_stale_sessions())
    remote_reaper_task = asyncio.create_task(reap_stale_remote())
    party_reaper_task = asyncio.create_task(reap_stale_party())
    pairing_reaper_task = asyncio.create_task(reap_stale_pairings())
    loop_lag_task = asyncio.create_task(monitor_loop_lag())
    songs_ahead_task = asyncio.create_task(keep_songs_ahead())
    cast_plays_task = asyncio.create_task(count_cast_plays())
    upnp_renewal_task = asyncio.create_task(_renew_upnp_subscriptions())
    mdns_task = asyncio.create_task(mdns.keep_announced())
    server_link_task = asyncio.create_task(server_link.run())
    shared_claims_task = asyncio.create_task(shared_claims.run())
    light_controller.start()
    background_tasks = (
        discovery_task,
        reaper_task,
        remote_reaper_task,
        party_reaper_task,
        pairing_reaper_task,
        loop_lag_task,
        songs_ahead_task,
        cast_plays_task,
        upnp_renewal_task,
        mdns_task,
        server_link_task,
        shared_claims_task,
    )
    try:
        yield
    finally:
        for task in background_tasks:
            task.cancel()
        # Actually letting each task run its own cancellation (rather than
        # just requesting it and moving on) matters here: an event loop that
        # closes with a task still merely *scheduled* to cancel — not yet
        # actually cancelled — logs "Task was destroyed but it is pending!"
        # on exit, on every plain Ctrl+C. return_exceptions=True is what
        # keeps that CancelledError from propagating out of gather() itself
        # once each task raises it, same as the finally block already does
        # per-delivery below for its own exceptions.
        await asyncio.gather(*background_tasks, return_exceptions=True)
        # A killed process (dev-mode Ctrl+C, packaged app quitting) can't run
        # the Electron before-quit round-trip that normally disables Remote
        # Control (see App.vue) — disable it here too so a still-running
        # `connect` from a previous launch (the dev flow) never inherits a
        # stale enabled state for the next one.
        remote.disable()
        party.disable()
        await light_controller.stop()
        await mdns.shutdown()
        await close_proxy_client()
        await close_external_source_client()
        await jellyfin_bridge.close()
        await linked_bridge.close()
        await media_gate.close()
        await plex_bridge.close()
        reset_hls_encodes()
        local_mixes.stop_all()
        # Stop actively-casting devices before the process actually exits —
        # Sonos/Chromecast/DLNA/AirPlay have no way to know this backend
        # died, so they'd otherwise just keep playing whatever they were
        # last streamed, regardless of *why* this process is shutting down
        # (dev-mode Ctrl+C, the packaged Electron app quitting, a manual
        # restart, ...). More reliable than only asking a still-connected
        # frontend to call /stop itself first (see the Electron main
        # process's requestQuit(), which does that for the normal "app
        # window closes" case) — this backstops every shutdown path
        # uniformly, including ones where nothing is left to ask.
        for session in registry.all():
            if session.state.active_delivery:
                try:
                    await session.state.active_delivery.stop()
                except Exception:
                    logger.exception(
                        f"[shutdown] Failed to stop delivery for session {session.session_id}"
                    )


app = FastAPI(
    title="Beacon Connect",
    lifespan=lifespan,
    # Swagger UI / ReDoc / the raw OpenAPI schema are unauthenticated by
    # FastAPI's own design (they live outside any router, so require_token
    # never applies to them) — would be reachable at /api/docs through nginx
    # just like anything else, listing every endpoint and its parameters to
    # anyone who finds the deployment. Always off — no real deployment need
    # for it to ever be reachable.
    docs_url=None,
    openapi_url=None,
    redoc_url=None,
)
# Who is asking, home network or outside, for the cast permission check
# (core/client_origin.py).
app.add_middleware(ClientOriginMiddleware)
# "(?!)" matches nothing.
_ALLOWED_ORIGIN_REGEX = "(?!)" if auth.HOSTED else r"http://localhost(:[0-9]+)?"
# Electron's file:// page and the dev servers on localhost are the only
# cross-origin callers; the Docker build is same-origin behind nginx, and
# /device-link/v1/ answers any origin itself (routes/device_link.py).
_ALLOWED_ORIGINS = [] if auth.HOSTED else ["null"]
app.add_middleware(
    CORSMiddleware,
    # No cookies are ever used for auth here (X-Connect-Token/X-Connect-Session
    # are explicit headers the frontend sets itself, never browser-attached) —
    # allow_credentials=True combined with the "null" origin fallback below
    # would otherwise be a textbook CORS misconfiguration for no actual benefit.
    allow_credentials=False,
    allow_headers=["*"],
    allow_methods=["*"],
    allow_origins=_ALLOWED_ORIGINS,
    allow_origin_regex=_ALLOWED_ORIGIN_REGEX,
    # Response headers are hidden from JS on a CORS response unless
    # explicitly exposed, even though they're already visible in the raw
    # HTTP response — routes/radio.py's X-Has-Transparency is read by
    # services/imageTransparency.ts via response.headers.get(), which would
    # otherwise silently always come back null despite the header actually
    # being there.
    expose_headers=["X-Has-Transparency"],
)


def _cors_headers(request: Request) -> dict[str, str]:
    """The CORS headers CORSMiddleware would have put on this response, for
    the two error paths below that never reach it.

    Both are raised *outside* it: Starlette's add_middleware() inserts at
    the front of the stack, so the middleware registered last (the one
    below) is the outermost one, and anything it answers itself skips every
    middleware within — CORSMiddleware included. A browser then sees a real
    HTTP response with no Access-Control-Allow-Origin on it and reports
    "blocked by CORS policy" instead of the 500/503 that actually happened,
    which is a considerably worse thing to have to debug than the error
    itself. Mirrors the allow_origins/allow_origin_regex pair configured
    above; there is nothing to mirror for credentials, which are off."""
    origin = request.headers.get("origin")
    if not origin:
        return {}
    if origin not in _ALLOWED_ORIGINS and not re.fullmatch(_ALLOWED_ORIGIN_REGEX, origin):
        return {}
    return {"Access-Control-Allow-Origin": origin, "Vary": "Origin"}


@app.middleware("http")
async def _outermost_error_boundary(request: Request, call_next):
    """Turns the two ways a request can end without a route's own answer
    into ordinary HTTP responses, both carrying CORS headers (see
    _cors_headers() for why they have to be added by hand here).

    CancelledError: uvicorn's timeout_graceful_shutdown (see uvicorn.run()
    below) cancels whatever request is still in flight once it expires —
    expected, and exactly what makes quitting mid-request prompt instead of
    waiting the request out. Left to reach uvicorn's own ASGI runner
    uncaught, it gets logged as "Exception in ASGI application" with a full
    traceback, indistinguishable in the logs from a real crash. Added last,
    so this ends up the outermost middleware and catches it before it gets
    that far.

    Anything else: a genuine bug in a route. Starlette's own
    ServerErrorMiddleware would answer it with a 500 too, but from *outside*
    the CORS middleware — so a crash in any route reached from the browser
    surfaced as a misleading CORS error rather than as the 500 it is. Logged
    with its traceback here, since answering it ourselves is what stops
    ServerErrorMiddleware from doing that logging."""
    try:
        return await call_next(request)
    except asyncio.CancelledError:
        logger.debug(f"[shutdown] Request cancelled: {request.method} {request.url.path}")
        # The connection is going away either way, so a 503 nobody will
        # read is as good a response as any.
        return Response(status_code=503, headers=_cors_headers(request))
    except Exception:
        logger.exception(f"Unhandled error in {request.method} {request.url.path}")
        return Response(status_code=500, headers=_cors_headers(request))


@app.exception_handler(LoginFailed)
async def _login_failed(request: Request, exc: LoginFailed):
    return JSONResponse(status_code=exc.status_code, content=exc.body())


app.include_router(stream_router)
# After stream_router, which owns /stream/{session_id} — a different
# segment count, so the two never compete, but keeping them adjacent
# makes that obvious rather than something to re-derive.
app.include_router(local_stream_router)
app.include_router(local_mix_router)
app.include_router(playback_router)
app.include_router(devices_router)
app.include_router(jellyfin_auth_router)
app.include_router(plex_auth_router)
app.include_router(discovery_router)
app.include_router(volume_router)
app.include_router(join_router)
app.include_router(login_servers_router)
app.include_router(log_level_router)
app.include_router(diagnostics_router)
app.include_router(lights_router)
app.include_router(linked_servers_router)
app.include_router(account_settings_router)
app.include_router(cast_permissions_router)
app.include_router(api_keys_router)
app.include_router(audiomuse_router)
app.include_router(pairing_router)
app.include_router(lyrics_router)
app.include_router(lyrics_offsets_router)
app.include_router(lyrics_sheets_router)
app.include_router(milkdrop_presets_router)
app.include_router(now_playing_router)
app.include_router(waveform_router)
app.include_router(loudness_router)
app.include_router(radio_router)
app.include_router(recommendations_router)
app.include_router(fanart_router)
app.include_router(navidrome_router)
# Before own_library_router: its last route passes every other path on.
app.include_router(tagging_router)
app.include_router(take_in_router)
app.include_router(downloads_router)
app.include_router(own_library_router)
app.include_router(library_plays_router)
app.include_router(library_audiomuse_router)
app.include_router(library_lyrics_router)
app.include_router(library_artist_picture_router)
app.include_router(library_import_router)
app.include_router(library_sort_router)
app.include_router(library_take_in_router)
app.include_router(listenbrainz_router)
app.include_router(play_history_router)
app.include_router(device_keys_router)
app.include_router(device_link_router)
app.include_router(device_link_v1_router)
app.include_router(server_link_router)
app.include_router(deezer_router)
app.include_router(apple_music_router)
app.include_router(previews_router)
app.include_router(external_source_router)
app.include_router(external_ui_router)
app.include_router(coverart_router)
app.include_router(upnp_router)
app.include_router(media_gate_router)
# Diagnostic-only (routes/debug.py) — registered at Debug log level or
# louder (see _INITIAL_LOG_LEVEL's own comment), not something a real
# deployment running at its default Info needs exposed. A startup-time
# check only: switching the level up from Settings mid-session doesn't
# retroactively register it, same as it wouldn't un-register on switching
# back down — a niche-enough tool (visualizer-timing calibration) that
# needing an actual restart for this specifically is an acceptable
# trade for not having to make route registration itself dynamic.
# Registered before proxy_router deliberately: that one ends in a catch-all
# `/{path:path}` route requiring require_token, which would otherwise
# shadow /debug/* — Starlette matches routes in registration order, first
# match wins.
if is_at_least("DEBUG"):
    app.include_router(debug_router)
# Same ordering reason as debug_router above: /remote/* (including its own
# /remote/app/{path:path} static-file catch-all) must be registered before
# proxy_router's broader /{path:path}.
app.include_router(remote_router)
app.include_router(party_host_router)
app.include_router(party_router)
app.include_router(proxy_router)
# Outside the error boundary, so that a 500 from v1 reaches a page as a 500.
app.middleware("http")(add_public_api_cors)
# Last, so it is the outermost middleware: it has to see the answers the
# error boundary and CORSMiddleware produce in order to correct them.
app.middleware("http")(add_party_security_headers)


if __name__ == "__main__":
    try:
        # Pass the app object directly — string-based import ("main:app") breaks
        # in PyInstaller bundles because the module loader works differently.
        #
        # timeout_graceful_shutdown matters specifically for casting: a device
        # streaming audio holds an HTTP connection open for as long as the
        # track plays, and uvicorn's own default is to wait for every open
        # connection to close by itself before ever running the lifespan
        # shutdown above — the one that actually calls active_delivery.stop()
        # to tell the device to stop. Without a limit, quitting mid-cast (e.g.
        # the packaged Electron app's requestQuit()) waited out the rest of
        # whatever was playing before the backend process actually exited.
        uvicorn.run(
            app,
            host="0.0.0.0",
            port=PORT,
            log_config=UVICORN_LOG_CONFIG,
            http=DiagnosticHTTPProtocol,
            reload=False,
            timeout_graceful_shutdown=3,
        )
    except Exception:
        traceback.print_exc()
