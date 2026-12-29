"""media/http_client.py — one pooled HTTP client for every media-server call.

The adapters in this package used to reach for `httpx.get()`/`httpx.post()`,
the module-level convenience functions. Each of those builds a client, opens
a connection, does a DNS lookup and a TLS handshake, makes one request, and
throws the whole thing away. Browsing a large library turns that into
thousands of connection setups: measured on beacon-dev 2026-08-22, enough of
a burst to overrun the host's DNS stub until it started answering `EAI_AGAIN`,
which then took out a cast session (see
docs/investigations/streaming/slow-media-lookup-freezes-streaming.md).

routes/proxy.py already learned this lesson and keeps a long-lived
`httpx.AsyncClient`; this is the same thing for the synchronous side. It is
also what the Electron-only app this backend grew out of never had to think
about: its renderer talked to the media server through the browser, which
pools connections and caches DNS on its own.

Auth never lives on the client — every adapter passes credentials per request
(Subsonic as query params, Jellyfin and Plex as headers) — so one client can
serve every session and every configured server at once. httpx keeps a
separate connection pool per host internally, and `httpx.Client` is safe to
share across threads, which matters because these calls run inside
`asyncio.to_thread()`.
"""

import atexit
import threading

import httpx

from core import client_cert, redirects

# Generous enough for a library view loading many covers at once, bounded so
# a runaway caller cannot exhaust the media server's own connection limit.
# keepalive_expiry outlives the gaps between requests while someone scrolls,
# which is the whole point of pooling here.
_LIMITS = httpx.Limits(max_connections=32, max_keepalive_connections=16, keepalive_expiry=60.0)

_client: httpx.Client | None = None
# For answers that are handed on as they are (core/redirects.py).
_strict: httpx.Client | None = None
_lock = threading.Lock()


def client() -> httpx.Client:
    """The shared client, created on first use.

    Lazy rather than created at import time so importing this package (tests
    included) never opens sockets or resolves anything by itself.
    """
    global _client
    if _client is None:
        with _lock:
            if _client is None:
                _client = httpx.Client(
                    limits=_LIMITS, follow_redirects=True, verify=client_cert.ssl_context()
                )
    return _client


def strict_client() -> httpx.Client:
    """Like client(), but not led to other hosts: for an answer that goes
    back to whoever asked."""
    global _strict
    if _strict is None:
        with _lock:
            if _strict is None:
                _strict = httpx.Client(
                    limits=_LIMITS,
                    follow_redirects=True,
                    event_hooks={"response": [redirects.check]},
                    verify=client_cert.ssl_context(),
                )
    return _strict


def get(url: str, **kwargs) -> httpx.Response:
    return client().get(url, **kwargs)


def post(url: str, **kwargs) -> httpx.Response:
    return client().post(url, **kwargs)


def close() -> None:
    """Drop the pool. Registered with atexit so a packaged app shutting down
    doesn't leave sockets open; also lets tests reset between cases."""
    global _client, _strict
    with _lock:
        for one in (_client, _strict):
            if one is not None:
                one.close()
        _client = _strict = None


atexit.register(close)
