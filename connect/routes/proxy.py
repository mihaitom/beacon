"""routes/proxy.py — transparent proxy for Navidrome/Jellyfin/Plex API calls

Proxied paths:
  /rest/{path}   → Subsonic API (session.media.internal_url/rest/{path}) for a
                   Subsonic session, or media/jellyfin_bridge.py /
                   media/plex_bridge.py for a Jellyfin/Plex one — see
                   proxy_subsonic. session.media.internal_url is whatever
                   URL was submitted at login, optionally overridden by
                   NAVIDROME_INTERNAL_URL (Subsonic only — see
                   routes/devices.py's configure()).
  /auth/{path}   → Navidrome Auth (NAVIDROME_INTERNAL_URL/auth/{path}) — dead
                   code path, nothing in this frontend calls it, kept for
                   completeness/third-party API consumers.
  /{path}        → Navidrome REST API (NAVIDROME_INTERNAL_URL/api/{path}) —
                   same, unused by this frontend

The Docker image's nginx serves all three under /api/ only and strips the
prefix before forwarding here; the bare /rest/ is kept for the own library.
"""

import os
from http.cookiejar import CookieJar, DefaultCookiePolicy
from urllib.parse import parse_qsl

import httpx
from fastapi import APIRouter, Depends, Request
from fastapi.responses import JSONResponse, StreamingResponse
from starlette.requests import ClientDisconnect

from core import client_cert, external_source
from core.auth import require_token
from core.session import SessionState, get_session
from media import apply_image_cache_control, external_bridge, linked_bridge
from media.base import subsonic_error
from media.dispatch import bridge_for

router = APIRouter(dependencies=[Depends(require_token)])

_NAVIDROME_INTERNAL_URL = os.getenv("NAVIDROME_INTERNAL_URL", "").rstrip("/")

# What the media server gets of the browser's headers. A list of what may
# pass, because everything else is Beacon's business or the listener's:
# Beacon's own token, cookies, what a forward auth in front adds. Navidrome
# trusting one of the latter (ND_EXTAUTH_TRUSTEDSOURCES) signed every request
# in as whoever was browsing, whatever Subsonic login it carried. And from
# X-Forwarded-Host/-Proto it builds its public image links, which then point
# at Beacon, where nothing serves them.
#
# user-agent is how Navidrome tells players apart, each with its own settings
# ("Report Real Path", transcoding). x-nd-authorization is the login for its
# native API, for the two routes at the bottom.
_REQ_HEADERS = {
    "accept",
    "accept-language",
    "content-type",
    "if-modified-since",
    "if-none-match",
    "if-range",
    "range",
    "user-agent",
    "x-forwarded-for",
    "x-nd-authorization",
    "x-real-ip",
}
# The player's id, which Navidrome trusts before the user agent.
_PLAYER_COOKIE_PREFIX = "nd-player-"
# connect's own (core/auth.py, core/session.py), in the query where a URL has
# to work without headers: streams and covers.
_CONNECT_PARAMS = {"token", "session", linked_bridge.SERVER_PARAM}
# date: uvicorn writes its own, so forwarding the media server's leaves two
# in the response. A reverse proxy in front of this drops one and logs a
# warning for every single proxied request (1.4MB of nginx error.log in two
# days, found 2026-09-15).
_SKIP_RESP = {"transfer-encoding", "connection", "content-encoding", "date"}

_ALL_METHODS = ["GET", "POST", "PUT", "DELETE", "PATCH", "HEAD"]

# Shared across every proxied request — created lazily (see get_client())
# and closed once at app shutdown (see close(), called from main.py's
# lifespan). This used to be a fresh httpx.AsyncClient per request, which
# meant no connection reuse at all: every single proxied Subsonic/Navidrome
# API call (getAlbum, getCoverArt, ...) paid for a brand new TCP (+TLS, if
# Navidrome is behind https) handshake on top of its own request latency —
# on the single most frequently hit route in this backend, since literally
# every Navidrome API call goes through here. Reusing one client (and its
# connection pool) across requests is httpx's own documented recommendation
# for exactly this reason, and is what a browser or any other real HTTP
# client already does via keep-alive.
_client: httpx.AsyncClient | None = None

# httpx's defaults (100 connections, but only 20 kept alive, expiring after
# 5s) are too tight for what this route actually sees. A library view
# scrolling past hundreds of covers opens far more than 20 at once, so the
# surplus is closed the moment each request finishes and has to be
# re-established — DNS lookup and TLS handshake included — for the next one.
# Sustained scrolling turns that into continuous connection churn, which on
# beacon-dev 2026-08-22 was enough to overrun the host's DNS stub until it
# answered EAI_AGAIN (see
# docs/investigations/streaming/slow-media-lookup-freezes-streaming.md). Keeping
# many more alive, for much longer than the gap between two scroll bursts, is
# what makes the pool actually behave like a pool under this workload.
_LIMITS = httpx.Limits(max_connections=100, max_keepalive_connections=100, keepalive_expiry=120.0)


def get_client() -> httpx.AsyncClient:
    """The one pooled client for the Subsonic server, shared with
    routes/coverart.py."""
    global _client
    if _client is None:
        _client = httpx.AsyncClient(
            follow_redirects=True,
            timeout=60,
            limits=_LIMITS,
            verify=client_cert.ssl_context(),
            # Keeps no cookies: one browser's player id would go out with
            # the next browser's requests.
            cookies=CookieJar(DefaultCookiePolicy(allowed_domains=[])),
        )
    return _client


async def close() -> None:
    """Closes the shared client — called once from main.py's lifespan on
    app shutdown. A no-op if get_client() was never actually called (e.g.
    a test run that only ever exercises the "not configured" 503 branch
    below, or a deployment that never got a proxied request at all)."""
    global _client
    if _client is not None:
        await _client.aclose()
        _client = None


def _forwarded_headers(request: Request) -> dict[str, str]:
    headers = {k: v for k, v in request.headers.items() if k.lower() in _REQ_HEADERS}
    player = [
        f"{name}={value}"
        for name, value in request.cookies.items()
        if name.startswith(_PLAYER_COOKIE_PREFIX)
    ]
    if player:
        headers["cookie"] = "; ".join(player)
    # No gzip from Navidrome: httpx would decompress but forward the original
    # Content-Length → mismatch. Identity prevents this issue.
    headers["accept-encoding"] = "identity"
    return headers


async def _proxy(request: Request, target: str) -> StreamingResponse | JSONResponse:
    """Forwards `request` to `target` — callers are responsible for deciding
    what `target` is and rejecting an unconfigured/empty one themselves (see
    proxy_subsonic's session-derived internal_url vs proxy_auth/
    proxy_navidrome_api's fixed NAVIDROME_INTERNAL_URL), since "configured"
    means something different for each."""
    client = get_client()
    try:
        req = client.build_request(
            method=request.method,
            url=target,
            # multi_items(), not dict(request.query_params) — Subsonic's
            # list-argument convention is a repeated key (songId=a&songId=b&
            # ...; see e.g. createPlaylist, updatePlaylist's songIdToAdd/
            # songIndexToRemove). dict() on a Starlette QueryParams silently
            # keeps only the *last* value per key, so a multi-song request
            # like "create a playlist from this queue" arrived here fine but
            # left with only its last song by the time it reached Navidrome.
            params=[
                (k, v) for k, v in request.query_params.multi_items() if k not in _CONNECT_PARAMS
            ],
            headers=_forwarded_headers(request),
            content=await request.body(),
        )
        response = await client.send(req, stream=True)
    except ClientDisconnect:
        # Browser aborted the request (navigation, component unmount, flaky
        # network) before we finished reading its body — nothing meaningful
        # to forward, and no one is listening for this response either way.
        # Without this, it surfaces as an unhandled-exception traceback at
        # ERROR level on every occurrence, even though it's an expected,
        # benign network condition, not a real backend fault.
        return JSONResponse({"error": "client disconnected"}, status_code=499)
    except httpx.ConnectError as e:
        return JSONResponse({"error": f"Navidrome not reachable: {e}"}, status_code=502)
    except httpx.TimeoutException as e:
        return JSONResponse({"error": f"Navidrome Timeout: {e}"}, status_code=504)
    except Exception as e:
        # Catch-all — httpx can raise several other exceptions here
        # (RemoteProtocolError, ProtocolError, PoolTimeout,
        # UnsupportedProtocol, ...) that aren't worth enumerating
        # individually. Doesn't close `client` (see get_client()'s
        # comment) — it's the shared, module-level client now, reused by
        # every other in-flight and future request, not something this one
        # failed request owns.
        return JSONResponse({"error": f"Proxy error: {e}"}, status_code=502)

    # If the origin sent a compressed body, httpx already decompressed it, so the
    # original Content-Length no longer matches — drop it. Otherwise (e.g. audio
    # streams), keep it so the browser gets accurate length / Range support.
    skip_resp = set(_SKIP_RESP)
    if "content-encoding" in response.headers:
        skip_resp.add("content-length")

    resp_headers = {k: v for k, v in response.headers.items() if k.lower() not in skip_resp}
    apply_image_cache_control(resp_headers, response.headers.get("content-type"))

    async def streamed():
        # Closes this specific response (releasing its connection back to
        # the shared client's pool for reuse) — not the client itself,
        # which stays open across requests. See get_client()'s comment.
        try:
            async for chunk in response.aiter_bytes():
                yield chunk
        finally:
            await response.aclose()

    return StreamingResponse(
        streamed(),
        status_code=response.status_code,
        headers=resp_headers,
        media_type=response.headers.get("content-type"),
    )


# What the browser may pass on to the external source's app: enough to seek
# and to revalidate, and nothing that identifies the listener to it.
_EXTERNAL_REQ_HEADERS = {"range", "if-range", "if-none-match", "if-modified-since", "accept"}


async def _from_external_source(request: Request, path: str, item_id: str):
    """Audio or cover of a song from the external source, fetched from the
    user's app (core/external_source.py)."""
    try:
        if path.removesuffix(".view") == "getCoverArt":
            url = external_source.get_cover_art_url(item_id)
        else:
            url = external_source.get_stream_url(item_id)
    except KeyError:
        url = None
    if not url:
        return JSONResponse({"error": "Unknown external song"}, status_code=404)
    headers = {k: v for k, v in request.headers.items() if k.lower() in _EXTERNAL_REQ_HEADERS}
    headers["accept-encoding"] = "identity"
    try:
        # No redirects: the address was checked against the app's own, a
        # redirect would lead past that check.
        response = await get_client().send(
            get_client().build_request(request.method, url, headers=headers),
            stream=True,
            follow_redirects=False,
        )
    except httpx.TimeoutException as e:
        return JSONResponse({"error": f"External source timeout: {e}"}, status_code=504)
    except Exception as e:
        return JSONResponse({"error": f"External source not reachable: {e}"}, status_code=502)

    skip = _SKIP_RESP | {"set-cookie"}
    resp_headers = {k: v for k, v in response.headers.items() if k.lower() not in skip}

    async def streamed():
        try:
            async for chunk in response.aiter_bytes():
                yield chunk
        finally:
            await response.aclose()

    return StreamingResponse(
        streamed(),
        status_code=response.status_code,
        headers=resp_headers,
        media_type=response.headers.get("content-type"),
    )


async def _all_params(request: Request) -> list[tuple[str, str]]:
    """The request's parameters, those of a form included: a long list of
    ids is sent as one."""
    params = request.query_params.multi_items()
    content_type = request.headers.get("content-type", "")
    if request.method == "POST" and content_type.startswith("application/x-www-form-urlencoded"):
        params += parse_qsl((await request.body()).decode("utf-8", "replace"))
    return params


@router.api_route("/rest/{path:path}", methods=_ALL_METHODS)
async def proxy_subsonic(path: str, request: Request, session: SessionState = Depends(get_session)):
    # get_session (not require_authenticated_session): nothing calls this
    # for an unconfigured session in practice (stores/auth.ts's
    # _authenticate() relies entirely on /config's own server-side
    # media.ping() check now, no separate client-side pre-flight — see its
    # comment) — kept as get_session anyway so a stray pre-/config request
    # 503s cleanly below instead of 401ing confusingly.
    item_id = external_bridge.external_id(path, request)
    if item_id:
        return external_bridge.answer(path, item_id) or await _from_external_source(
            request, path, item_id
        )
    request = external_bridge.without_external_ids(path, request)
    try:
        params = await _all_params(request)
        server = linked_bridge.server_for(params)
    except ClientDisconnect:
        return JSONResponse({"error": "client disconnected"}, status_code=499)
    except linked_bridge.MixedServers as e:
        return subsonic_error(10, str(e))
    if server:
        return await linked_bridge.handle(path, request, params, server, session.media)
    bridge = bridge_for(session.media)
    if bridge is not None:
        return await bridge.handle(path, request, session.media)
    # Session-derived, not the fixed NAVIDROME_INTERNAL_URL env var: this is
    # whatever URL was actually submitted at login (session.media.base_url),
    # with NAVIDROME_INTERNAL_URL only ever applying as an *optional* override
    # on top of it (see routes/devices.py's configure() — SubsonicClient
    # itself falls back to base_url when no override was given). Using the
    # env var directly here, independently of the session, used to mean
    # browsing/streaming/cover-art traffic silently went wherever
    # NAVIDROME_INTERNAL_URL pointed regardless of which server the user
    # actually authenticated against — correct only by coincidence when the
    # two happened to be the same value.
    internal_url = session.media.internal_url
    if not internal_url:
        return JSONResponse(
            {"error": "No media server configured for this session — call /config first"},
            status_code=503,
        )
    return await _proxy(request, f"{internal_url}/rest/{path}")


@router.api_route("/auth/{path:path}", methods=_ALL_METHODS)
async def proxy_auth(path: str, request: Request):
    if not _NAVIDROME_INTERNAL_URL:
        return JSONResponse({"error": "NAVIDROME_INTERNAL_URL not configured"}, status_code=503)
    return await _proxy(request, f"{_NAVIDROME_INTERNAL_URL}/auth/{path}")


# Catch-all: nginx strips "/api/" before forwarding, so, for example,
# "/api/album" is sent to the backend as "/album" → forward it here to navidrome/api/album.
# Register LAST so that specific Connect routes take precedence.
@router.api_route("/{path:path}", methods=_ALL_METHODS)
async def proxy_navidrome_api(path: str, request: Request):
    if not _NAVIDROME_INTERNAL_URL:
        return JSONResponse({"error": "NAVIDROME_INTERNAL_URL not configured"}, status_code=503)
    return await _proxy(request, f"{_NAVIDROME_INTERNAL_URL}/api/{path}")
