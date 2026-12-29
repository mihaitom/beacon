"""media/linked_bridge.py - Subsonic calls that concern a linked server.

A request is for a linked server if one of its ids says so
(media/server_ids.py) or, for a list, its `server` parameter. It goes there
with that server's login and without the prefixes, and every id in the
answer gets one.

What passes is listed here, in both directions: the request the browser sent
carries the main server's login, and the answer is from a server the
installation knows nothing about.
"""

import asyncio
import logging
import re

import httpx
from fastapi import Request
from fastapi.responses import JSONResponse, Response, StreamingResponse
from starlette.datastructures import QueryParams

from . import apply_image_cache_control, server_ids
from .base import UnknownServer, linked_client, subsonic_envelope, subsonic_error
from .login_errors import (
    REASON_ACCESS_REJECTED,
    REASON_CERTIFICATE_EXPIRED,
    REASON_CERTIFICATE_REJECTED,
    REASON_CERTIFICATE_REQUIRED,
    REASON_LOGIN_PAGE,
    REASON_REJECTED,
    REASON_TIMEOUT,
    REASON_TOO_MANY_TRIES,
    TOO_MANY_TRIES_TEXT,
    SubsonicError,
    classify_login_error,
    json_answer,
)

logger = logging.getLogger("connect.linked")

#: Names the server in a call without an id, such as a list.
SERVER_PARAM = "server"

#: Calls a linked server answers. Anything else is the main server's alone.
ENDPOINTS = frozenset(
    {
        "createPlaylist",
        "deletePlaylist",
        "getAlbum",
        "getAlbumList2",
        "getArtist",
        "getArtistInfo2",
        "getArtists",
        "getCoverArt",
        "getLyricsBySongId",
        "getMusicFolders",
        "getPlaylist",
        "getPlaylists",
        "getScanStatus",
        "getSimilarSongs2",
        "getSong",
        "getStarred2",
        "ping",
        "scrobble",
        "search3",
        "setRating",
        "star",
        "startScan",
        "stream",
        "unstar",
        "updatePlaylist",
    }
)
#: Known calls a linked server is deliberately not asked. Stations, the queue
#: and the account are the main server's.
MAIN_ONLY = frozenset(
    {
        "createInternetRadioStation",
        "deleteInternetRadioStation",
        "getInternetRadioStations",
        "getOpenSubsonicExtensions",
        "getPlayQueue",
        "getPlayQueueByIndex",
        "getUser",
        "savePlayQueue",
        "savePlayQueueByIndex",
        "updateInternetRadioStation",
    }
)
_BINARY = {"getCoverArt", "stream"}
# How long check() waits. Playback may be waiting for the answer.
CHECK_SECONDS = 5
# Subsonic's codes for a login it does not take.
_LOGIN_REFUSED = (40, 44)
# What signing in again in Settings can put right.
_SIGN_IN_REASONS = {
    REASON_REJECTED,
    REASON_LOGIN_PAGE,
    REASON_ACCESS_REJECTED,
    REASON_CERTIFICATE_REQUIRED,
    REASON_CERTIFICATE_REJECTED,
    REASON_CERTIFICATE_EXPIRED,
}
# Enough of an error to find its code in.
_ERROR_BYTES = 2048

ID_PARAMS = frozenset(
    {
        "albumId",
        "artistId",
        "current",
        "id",
        "musicFolderId",
        "playlistId",
        "songId",
        "songIdToAdd",
        # startScan's `libraryId:folderPath`
        "target",
    }
)
_OTHER_PARAMS = frozenset(
    {
        "albumCount",
        "albumOffset",
        "artistCount",
        "artistOffset",
        "comment",
        "count",
        "fullScan",
        "name",
        "offset",
        "public",
        "query",
        "rating",
        "size",
        "songCount",
        "songIndexToRemove",
        "songOffset",
        "submission",
        "time",
        "type",
    }
)
_ANSWER_IDS = frozenset({"albumId", "artistId", "coverArt", "id", "parent"})

_REQUEST_HEADERS = ("accept", "if-modified-since", "if-none-match", "if-range", "range")
_ANSWER_HEADERS = (
    "accept-ranges",
    "cache-control",
    "content-length",
    "content-range",
    "etag",
    "last-modified",
)
# Served from Beacon's own origin, so never a page or a script.
_ANSWER_TYPES = ("audio/", "video/", "image/", "application/octet-stream", "application/ogg")

Params = list[tuple[str, str]]

_client: httpx.AsyncClient | None = None


def _get_client() -> httpx.AsyncClient:
    """Only ever talks to the servers' gates on this machine
    (core/media_gate.py), which have the limits and the certificates. Apart
    from the main server's pool, so a slow linked one does not fill that."""
    global _client
    if _client is None:
        _client = httpx.AsyncClient(
            follow_redirects=True,
            timeout=70,
            limits=httpx.Limits(max_connections=200, max_keepalive_connections=50),
            trust_env=False,
        )
    return _client


async def close() -> None:
    global _client
    if _client is not None:
        await _client.aclose()
        _client = None


class MixedServers(ValueError):
    """One call with ids of several servers, which none of them can answer."""

    def __init__(self):
        super().__init__("These items are on different media servers")


class LinkedServerFailed(Exception):
    def __init__(self, reason: str):
        super().__init__(f"Linked media server: {reason}")
        self.reason = reason


def server_for(params: Params) -> str:
    """The key of the server a call is for, "" for the main one."""
    keys = {value for name, value in params if name == SERVER_PARAM and value}
    keys |= {server_ids.server_of(value) for name, value in params if name in ID_PARAMS and value}
    if len(keys) > 1:
        raise MixedServers
    return keys.pop() if keys else ""


def _for_server(params: Params) -> Params:
    passed = []
    for name, value in params:
        if name in ID_PARAMS:
            own_id = server_ids.split(value)[1]
            if name == "musicFolderId" and own_id == server_ids.WHOLE_SERVER:
                continue
            if name == "target" and own_id.startswith(server_ids.WHOLE_SERVER):
                continue
            passed.append((name, own_id))
        elif name in _OTHER_PARAMS:
            passed.append((name, value))
    return passed


def with_prefixes(key: str, answer):
    """`answer` with every id in it naming its server."""
    if isinstance(answer, list):
        return [with_prefixes(key, item) for item in answer]
    if not isinstance(answer, dict):
        return answer
    return {
        name: server_ids.join(key, value)
        if name in _ANSWER_IDS and isinstance(value, str | int) and value != ""
        else with_prefixes(key, value)
        for name, value in answer.items()
    }


def _held_off(link) -> str:
    """The state while the server checks no login (REASON_TOO_MANY_TRIES).
    One already known to be wrong stays so: it is what caused this."""
    return "sign_in" if link is not None and link.state == "sign_in" else "unreachable"


def _note(media, error: Exception | None) -> None:
    """What Settings says about the server."""
    link = getattr(media, "link", None)
    if link is None:
        return
    if error is None:
        link.state = "ok"
        return
    reason = classify_login_error(error)
    if reason in _SIGN_IN_REASONS:
        link.state = "sign_in"
    elif reason == REASON_TOO_MANY_TRIES:
        link.state = _held_off(link)
    elif isinstance(error, httpx.TransportError) or _status(error) >= 500:
        link.state = "unreachable"


def _status(error: Exception) -> int:
    return error.response.status_code if isinstance(error, httpx.HTTPStatusError) else 0


def note_file(media, answer: httpx.Response, start: bytes = b"") -> None:
    """The same from a stream or a cover, which say less: a server up and
    running answers 500 for one damaged file, and Jellyfin hands out both
    without looking at the login. `start` is the beginning of the body."""
    link = getattr(media, "link", None)
    if link is None:
        return
    status = answer.status_code
    refused = re.search(rb"""["']?code["']?\s*[:=]\s*["']?(\d+)""", start)
    # Beacon's own gate (core/media_gate.py) answers 502 and says why.
    reason = answer.headers.get("x-beacon-gate-reason", "")
    if status < 300 and refused and TOO_MANY_TRIES_TEXT.encode() in start:
        link.state = _held_off(link)
    elif (
        status == 401
        or reason in _SIGN_IN_REASONS
        or (status < 300 and refused and int(refused[1]) in _LOGIN_REFUSED)
    ):
        link.state = "sign_in"
    elif status in (502, 503, 504):
        link.state = "unreachable"
    elif status < 500 and link.state == "unreachable":
        link.state = "ok"


async def check(media, key: str) -> str:
    """Asks the linked server whether it is there and takes the login. The
    answer is its state, or "unknown" for one that is not linked (any more)."""
    try:
        linked = linked_client(media, key)
    except UnknownServer:
        return "unknown"
    state = "ok"
    try:
        async with asyncio.timeout(CHECK_SECONDS):
            await asyncio.to_thread(linked.ping)
    except Exception as e:
        reason = classify_login_error(e)
        state = "sign_in" if reason in _SIGN_IN_REASONS else "unreachable"
        if reason == REASON_TOO_MANY_TRIES:
            state = _held_off(getattr(linked, "link", None))
    link = getattr(linked, "link", None)
    if link is not None:
        link.state = state
    return state


async def _ask(media, endpoint: str, params: Params) -> dict:
    from .dispatch import bridge_for

    bridge = bridge_for(media)
    if bridge is not None:
        return await bridge.call(f"{endpoint}.view", QueryParams(params), media)
    response = await _get_client().get(
        f"{media.internal_url}/rest/{endpoint}.view",
        params=[*params, *media._auth_params().items()],
    )
    response.raise_for_status()
    data = json_answer(response)
    answer = data.get("subsonic-response") if isinstance(data, dict) else None
    if not isinstance(answer, dict):
        raise SubsonicError(None, "not a Subsonic response")
    if answer.get("status") != "ok":
        error = answer.get("error") or {}
        raise SubsonicError(error.get("code"), error.get("message", ""))
    return {k: v for k, v in answer.items() if k not in ("status", "version")}


async def ask(linked, endpoint: str, params: Params) -> dict:
    """A server's own answer, ids as it gives them: for connect's own
    reading (core/move_in.py), not for the browser's requests, which go
    through call() and its list of what passes. The main server may be asked
    too (routes/downloads.py)."""
    from .dispatch import bridge_for

    if not hasattr(linked, "link") and bridge_for(linked) is None:
        # The main server is not behind a gate that has its certificates, as
        # the pool here expects; its own client knows them.
        return await asyncio.to_thread(linked._get, f"{endpoint}.view", **dict(params))
    return await _ask(linked, endpoint, params)


async def call(media, key: str, endpoint: str, params: Params) -> dict:
    """The answer of the linked server `key` of `media`, prefixes included."""
    linked = linked_client(media, key)
    endpoint = endpoint.removesuffix(".view")
    if endpoint not in ENDPOINTS - _BINARY:
        raise SubsonicError(70, f"{endpoint} is not available for a linked server")
    try:
        answer = await _ask(linked, endpoint, _for_server(params))
    except Exception as e:
        _note(linked, e)
        if isinstance(e, SubsonicError) and e.code not in (None, *_LOGIN_REFUSED):
            raise
        logger.warning(f"[linked] {endpoint} on {key} failed: {e}")
        raise LinkedServerFailed(classify_login_error(e)) from e
    _note(linked, None)
    return with_prefixes(key, answer)


async def _stream(media, key: str, endpoint: str, params: Params, request: Request) -> Response:
    linked = linked_client(media, key)
    item_id = server_ids.split(dict(params).get("id", ""))[1]
    if not item_id:
        return Response(status_code=404)
    if endpoint == "stream":
        url = await asyncio.to_thread(linked.get_stream_url, item_id)
    else:
        size = dict(params).get("size", "")
        url = linked.get_cover_art_url(
            item_id, internal=True, size=int(size) if size.isdigit() else 300
        )
    if not url:
        return Response(status_code=404)
    headers = {k: v for k, v in request.headers.items() if k.lower() in _REQUEST_HEADERS}
    headers["accept-encoding"] = "identity"
    if hasattr(linked, "auth_headers"):
        headers.update(linked.auth_headers())
    client = _get_client()
    upstream = await client.send(
        client.build_request("HEAD" if request.method == "HEAD" else "GET", url, headers=headers),
        stream=True,
    )
    kind = upstream.headers.get("content-type", "").lower()
    if upstream.status_code not in (304, 416) and not (
        upstream.status_code < 300 and kind.startswith(_ANSWER_TYPES)
    ):
        status = upstream.status_code
        try:
            start = await anext(upstream.aiter_bytes(_ERROR_BYTES), b"")
        except httpx.HTTPError:
            start = b""
        finally:
            await upstream.aclose()
        note_file(linked, upstream, start)
        return Response(status_code=404 if status < 500 and status != 401 else 502)
    note_file(linked, upstream)

    async def chunks():
        try:
            async for chunk in upstream.aiter_bytes():
                yield chunk
        finally:
            await upstream.aclose()

    answer = {k: upstream.headers[k] for k in _ANSWER_HEADERS if k in upstream.headers}
    # Plex gets the length of its covers wrong, see bridge.py.
    if "content-encoding" in upstream.headers or endpoint == "getCoverArt":
        answer.pop("content-length", None)
    apply_image_cache_control(answer, kind)
    answer["x-content-type-options"] = "nosniff"
    return StreamingResponse(
        chunks(), status_code=upstream.status_code, headers=answer, media_type=kind or None
    )


async def handle(path: str, request: Request, params: Params, key: str, media) -> Response:
    """A /rest request for a linked server. Never answers 401: the app would
    take it for the end of its own session."""
    endpoint = path.removesuffix(".view")
    try:
        if endpoint in _BINARY:
            return await _stream(media, key, endpoint, params, request)
        return subsonic_envelope(await call(media, key, endpoint, params))
    except UnknownServer as e:
        if endpoint in _BINARY:
            return Response(status_code=404)
        return subsonic_error(70, str(e))
    except SubsonicError as e:
        return subsonic_error(e.code or 0, e.message)
    except Exception as e:
        # Not the error's own text, which can hold an address with a login.
        reason = e.reason if isinstance(e, LinkedServerFailed) else classify_login_error(e)
        if not isinstance(e, LinkedServerFailed):
            logger.warning(f"[linked] {endpoint} on {key} failed: {e}")
        return JSONResponse(
            {"error": f"Linked media server: {reason}"},
            status_code=504 if reason == REASON_TIMEOUT else 502,
        )
