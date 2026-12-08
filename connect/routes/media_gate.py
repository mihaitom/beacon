"""routes/media_gate.py - connect's own way to a media server behind a login
page, and single covers of it for speakers (see core/media_gate.py).

Neither asks for Beacon's token: ffmpeg and a speaker could not send it. The
unguessable part of the address is what lets them in.
"""

import logging

import httpx
from fastapi import APIRouter, Request, Response
from fastapi.responses import JSONResponse, StreamingResponse

from core import media_gate
from media.login_errors import classify_login_error

logger = logging.getLogger("connect.media_gate")
router = APIRouter()

_LOOPBACK = ("127.0.0.1", "::1", "::ffff:127.0.0.1")
_METHODS = ["GET", "POST", "PUT", "DELETE", "PATCH", "HEAD"]
_COVER_HEADERS = {"accept", "if-none-match", "if-modified-since"}
_COVER_ANSWER = {"content-type", "content-length", "content-encoding", "etag", "last-modified"}


async def _pass_on(
    gate: media_gate.Gate, method: str, target: str, headers: list[tuple[str, str]], body: bytes
) -> httpx.Response | Response:
    try:
        return await gate.request(method, target, headers, body)
    except Exception as e:
        reason = classify_login_error(e)
        logger.warning(f"[media-gate] {method} {gate.origin} failed: {e!r}")
        return JSONResponse(
            {"error": reason},
            status_code=504 if reason == "timeout" else 502,
            headers={media_gate.REASON_HEADER: reason},
        )


def _streamed(upstream: httpx.Response, headers: list[tuple[str, str]]) -> StreamingResponse:
    async def chunks():
        try:
            # Raw: still compressed the way the headers say.
            async for chunk in upstream.aiter_raw():
                yield chunk
        finally:
            await upstream.aclose()

    response = StreamingResponse(chunks(), status_code=upstream.status_code)
    response.raw_headers = [(k.lower().encode("latin-1"), v.encode("latin-1")) for k, v in headers]
    return response


@router.api_route(media_gate.GATE_PATH + "/{secret}/{path:path}", methods=_METHODS)
async def through_the_gate(secret: str, path: str, request: Request):
    gate = await media_gate.enter(secret)
    if gate is None or request.client is None or request.client.host not in _LOOPBACK:
        return Response(status_code=404)
    # As it was sent: an id with an encoded slash must not turn into a path.
    raw = request.scope["raw_path"].decode("latin-1").split("?", 1)[0]
    target = raw[len(f"{media_gate.GATE_PATH}/{secret}") :]
    query = request.scope["query_string"].decode("latin-1")
    if query:
        target += f"?{query}"
    upstream = await _pass_on(
        gate, request.method, target, list(request.headers.items()), await request.body()
    )
    if isinstance(upstream, Response):
        return upstream
    return _streamed(upstream, gate.response_headers(upstream))


@router.api_route(media_gate.COVER_PATH + "/{token}", methods=["GET", "HEAD"])
async def cover(token: str, request: Request):
    known = media_gate.cover_by_token(token)
    if known is None:
        return Response(status_code=404)
    gate, target = known
    headers = [(k, v) for k, v in request.headers.items() if k.lower() in _COVER_HEADERS]
    upstream = await _pass_on(gate, request.method, target, headers, b"")
    if isinstance(upstream, Response):
        return upstream
    kind = upstream.headers.get("content-type", "").lower()
    # A picture or nothing: an error text could say more than the cover.
    if upstream.status_code != 304 and not (
        upstream.status_code == 200 and kind.startswith("image/")
    ):
        await upstream.aclose()
        return Response(status_code=404)
    answer = [(k, v) for k, v in upstream.headers.items() if k.lower() in _COVER_ANSWER]
    return _streamed(upstream, [*answer, ("cache-control", "public, max-age=86400")])
