"""Tests for main.py's startup logging, log-record filtering, the asyncio
exception handler, and the periodic device-rediscovery task. See
test_shutdown.py for the lifespan's shutdown-side behavior (stopping active
deliveries)."""

import asyncio
import logging
import os
import shutil
import subprocess
import sys
from pathlib import Path
from unittest.mock import patch

import pytest
from fastapi import Request
from fastapi.testclient import TestClient
from starlette.routing import Route

import main
from core import auth
from main import (
    _asyncio_exception_handler,
    _ColorLevelFormatter,
    _periodic_discovery,
    _ShortNameFilter,
)

# ── _ShortNameFilter ─────────────────────────────────────────────────────────


def _filtered_name(logger_name: str) -> str:
    record = logging.LogRecord(logger_name, logging.INFO, __file__, 1, "msg", None, None)
    _ShortNameFilter().filter(record)
    return record.name


def test_short_name_filter_strips_connect_prefix():
    assert _filtered_name("connect.playback") == "playback"


def test_short_name_filter_renames_bare_connect_to_main():
    assert _filtered_name("connect") == "main"


def test_short_name_filter_strips_pychromecast_prefix():
    assert _filtered_name("pychromecast.socket_client") == "socket_client"


def test_short_name_filter_renames_uvicorn_error_to_uvicorn():
    assert _filtered_name("uvicorn.error") == "uvicorn"


def test_short_name_filter_leaves_other_names_untouched():
    assert _filtered_name("delivery") == "delivery"


def test_short_name_filter_drops_uvicorns_own_invalid_request_line():
    """core/http_diagnostics.py logs the same event with its sender."""
    invalid = logging.LogRecord(
        "uvicorn.error", logging.WARNING, __file__, 1, "Invalid HTTP request received.", None, None
    )
    other = logging.LogRecord(
        "uvicorn.error", logging.WARNING, __file__, 1, "Something else.", None, None
    )
    assert _ShortNameFilter().filter(invalid) is False
    assert _ShortNameFilter().filter(other) is True


def test_the_log_formatter_masks_credentials_in_the_message_and_its_traceback():
    try:
        raise RuntimeError("failed for url http://nav/rest/x?t=tok3n")
    except RuntimeError:
        record = logging.LogRecord(
            "connect.streamer",
            logging.WARNING,
            __file__,
            1,
            "fetch http://nav/rest/x?u=admin&p=passw0rd",
            None,
            sys.exc_info(),
        )

    line = _ColorLevelFormatter("%(message)s", use_color=False).format(record)

    assert "passw0rd" not in line
    assert "admin" not in line
    assert "tok3n" not in line


# ── _asyncio_exception_handler ───────────────────────────────────────────────


def test_asyncio_exception_handler_quiets_pyatv_session_noise(caplog):
    loop = object()  # never touched on this path
    with caplog.at_level(logging.DEBUG, logger="connect"):
        _asyncio_exception_handler(loop, {"message": "Unclosed client session"})

    assert "harmless" in caplog.text


def test_asyncio_exception_handler_delegates_everything_else():
    calls = []

    class _FakeLoop:
        def default_exception_handler(self, context):
            calls.append(context)

    context = {"message": "a real error", "exception": RuntimeError("boom")}
    _asyncio_exception_handler(_FakeLoop(), context)

    assert calls == [context]


# ── _periodic_discovery ──────────────────────────────────────────────────────


async def test_periodic_discovery_scans_at_once_then_after_each_interval():
    with (
        patch("main.asyncio.sleep", side_effect=[None, asyncio.CancelledError()]) as sleep,
        patch("main.discover_all") as discover_all,
    ):
        task = asyncio.create_task(_periodic_discovery())
        try:
            await task
        except asyncio.CancelledError:
            pass

    # At the start, so the first speaker list after an update is ready, and
    # once more after the interval.
    assert discover_all.call_count == 2
    sleep.assert_called_with(main._DISCOVERY_INTERVAL)


async def test_periodic_discovery_scans_before_it_first_waits():
    order: list[str] = []

    async def _sleep(_seconds):
        order.append("sleep")
        raise asyncio.CancelledError

    async def _discover():
        order.append("scan")

    with (
        patch("main.asyncio.sleep", side_effect=_sleep),
        patch("main.discover_all", side_effect=_discover),
    ):
        try:
            await _periodic_discovery()
        except asyncio.CancelledError:
            pass

    assert order == ["scan", "sleep"]


async def test_periodic_discovery_survives_a_failed_scan_and_keeps_looping(caplog):
    call_count = 0

    async def _fake_discover_all():
        nonlocal call_count
        call_count += 1
        if call_count == 1:
            raise RuntimeError("network unreachable")

    with (
        patch("main.asyncio.sleep", side_effect=[None, asyncio.CancelledError()]),
        patch("main.discover_all", side_effect=_fake_discover_all),
        caplog.at_level(logging.ERROR, logger="connect"),
    ):
        task = asyncio.create_task(_periodic_discovery())
        try:
            await task
        except asyncio.CancelledError:
            pass

    assert call_count == 2  # the failed scan didn't stop the loop from trying again
    assert "Periodic scan failed" in caplog.text


# ── lifespan startup logging ─────────────────────────────────────────────────
# Real startup/shutdown runs on TestClient's own __enter__/__exit__ (ASGI
# lifespan protocol) — see test_shutdown.py for the identical technique.


def test_lifespan_warns_when_ffmpeg_is_missing(caplog):
    with (
        patch.object(shutil, "which", return_value=None),
        caplog.at_level(logging.ERROR, logger="connect"),
        TestClient(main.app),
    ):
        pass

    assert "ffmpeg" in caplog.text.lower()
    assert "NOT FOUND" in caplog.text


# ── debug_router registration gate ───────────────────────────────────────────
# A startup-time-only check (see main.py's own comment on why) — only
# reachable by actually re-executing the module, unlike everything else in
# this file. Reloaded back to normal in `finally` regardless of outcome:
# every other test file's own `from main import app` already holds its own
# reference to the *original* app object from first import, so this only
# risks main.app itself and process-wide logger levels, both restored below.
#
# Verified by actually requesting a /debug route rather than inspecting
# app.routes: on this FastAPI version, include_router() registers a lazy
# _IncludedRouter wrapper (no .path of its own, and no eagerly-flattened
# child APIRoute entries) rather than the plain APIRoute list older
# versions exposed, so a `getattr(r, "path", ...)` scan over app.routes
# silently matches nothing at all — for *any* router, gated or not. Going
# through TestClient instead exercises the same resolution FastAPI itself
# uses to serve a real request, so it isn't fooled by that.


def test_debug_router_registered_only_at_debug_log_level_or_louder(monkeypatch, tmp_path):
    import importlib

    monkeypatch.setenv("LOG_LEVEL", "DEBUG")
    try:
        importlib.reload(main)
        with TestClient(main.app) as client:
            resp = client.get("/debug/test-tone.wav")
        assert resp.status_code == 200
    finally:
        monkeypatch.delenv("LOG_LEVEL", raising=False)
        importlib.reload(main)  # restore the normal (non-debug) app for every later test


def test_debug_router_absent_at_the_default_info_level(monkeypatch, tmp_path):
    import importlib

    monkeypatch.delenv("LOG_LEVEL", raising=False)
    try:
        importlib.reload(main)
        with TestClient(main.app) as client:
            resp = client.get("/debug/test-tone.wav")
        # Not 404: with debug_router absent, the request falls through to
        # proxy_router's own catch-all `/{path:path}` (registered right
        # after it for exactly this reason — see main.py's comment above
        # the include_router calls), which requires a token and rejects
        # first on that, before ever getting far enough to 404.
        assert resp.status_code == 401
    finally:
        importlib.reload(main)


@pytest.mark.parametrize("origin", ["null", "http://localhost:5173"])
def test_only_the_desktop_app_answers_other_origins(monkeypatch, origin):
    import importlib

    def allowed() -> str | None:
        with TestClient(main.app) as client:
            answer = client.get("/health", headers={"Origin": origin})
        return answer.headers.get("access-control-allow-origin")

    monkeypatch.setattr(auth, "HOSTED", True)
    try:
        importlib.reload(main)
        assert allowed() is None
    finally:
        monkeypatch.undo()
        importlib.reload(main)
    assert allowed() == origin


# ── CORS headers on errors raised outside the CORS middleware ────────────────


async def _boom(_request):
    raise RuntimeError("route blew up")


def test_unhandled_route_error_still_carries_cors_headers(client):
    """Starlette's add_middleware() inserts at the front, so the error
    boundary registered last sits *outside* CORSMiddleware. Without adding
    the headers by hand there, a crashed route reached the browser with no
    Access-Control-Allow-Origin on it and was reported as "blocked by CORS
    policy" — sending whoever debugged it after a CORS misconfiguration
    that isn't there, instead of the 500 that actually happened."""
    # Inserted at the front, not appended: proxy_router's catch-all
    # `/{path:path}` is registered near the end and would otherwise answer
    # this path first (see main.py's own comment above the include_router
    # calls).
    # client.app, not main.app: the reload tests above rebind main.app to a
    # freshly imported instance, while this fixture's client keeps serving
    # the one it was created with.
    app = client.app
    app.router.routes.insert(0, Route("/_test-boom", _boom, methods=["GET"]))
    try:
        resp = client.get("/_test-boom", headers={"Origin": "http://localhost:5173"})
    finally:
        app.router.routes = [
            r for r in app.router.routes if getattr(r, "path", None) != "/_test-boom"
        ]
    assert resp.status_code == 500
    assert resp.headers["access-control-allow-origin"] == "http://localhost:5173"


def test_error_response_offers_no_cors_headers_to_a_disallowed_origin():
    """The hand-added headers must mirror the configured policy, not hand
    out an allowance the CORS middleware itself would have refused."""
    request = Request({"type": "http", "headers": [(b"origin", b"https://evil.example")]})
    assert main._cors_headers(request) == {}


def test_error_response_has_no_cors_headers_without_an_origin():
    """A non-browser caller (curl, the phone remote) sends no Origin, and a
    response to one has no business carrying an allowance."""
    request = Request({"type": "http", "headers": []})
    assert main._cors_headers(request) == {}


def test_retired_settings_are_named_in_the_log(monkeypatch, caplog):
    monkeypatch.setenv("NAVIDROME_INTERNAL_URL", "http://inside:4533")
    monkeypatch.setenv("LASTFM_API_KEY", "key")
    monkeypatch.delenv("JELLYFIN_INTERNAL_URL", raising=False)
    with caplog.at_level("WARNING"):
        main._warn_about_retired_settings()
    warned = [r.getMessage() for r in caplog.records]
    assert len(warned) == 2
    assert "NAVIDROME_INTERNAL_URL" in warned[0] and "login page" in warned[0]
    assert "LASTFM_API_KEY" in warned[1] and "Last.fm" in warned[1]


# ── numpy's threads ──────────────────────────────────────────────────────────


@pytest.mark.skipif(sys.platform != "linux", reason="looks the symbol up the Linux way")
def test_numpy_multiplies_matrices_on_the_calling_thread_alone():
    # In a process of its own: numpy reads the setting on its first import,
    # which here happened long ago. Asked of OpenBLAS itself, so an import of
    # numpy moved ahead of the setting fails this too.
    ask = (
        "import ctypes, main, numpy as np\n"
        "blas = ctypes.CDLL(np._core._multiarray_umath.__file__)\n"
        "print(blas.scipy_openblas_get_num_threads64_())"
    )
    asked = subprocess.run(
        [sys.executable, "-c", ask],
        check=False,
        cwd=Path(main.__file__).parent,
        env={k: v for k, v in os.environ.items() if k != "OPENBLAS_NUM_THREADS"},
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert asked.stdout.split()[-1:] == ["1"], asked.stderr
