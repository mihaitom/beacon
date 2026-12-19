"""routes/library_take_in.py - a linked server's files, for the library.

  GET /library-take-in/song?user=&server=&id=     the song's original file
  GET /library-take-in/cover?user=&server=&id=    the picture behind a cover id

Beacon's own library downloads songs from a server an administrator linked
(core/take_in.py, library/internal/takein): it asks for each file here,
since connect holds the linked server's login.
The account is the library's own of that name, whose linked servers are
looked up as for any of its sessions; no session needs to be open.

Behind the library's own token, as /library-plays: the route hands out
files with anybody's login. Whether the server still hands this account its
files is asked again for every song: a song asked for before downloads were
switched off there is refused. A yes is held a minute; a no is not, since
the library takes a refusal as final. What the library makes of an
answer: 403 the server does not hand the file out, 404 no such song or
server, 503 try again later, anything else a failure.
"""

import asyncio
import logging
import re
import time

import httpx
from fastapi import APIRouter, Header, HTTPException, Query
from fastapi.responses import StreamingResponse

from core import linked_servers, media_login, take_in
from media import linked_bridge
from media.login_errors import SubsonicError

from .library_plays import check_library_token

logger = logging.getLogger("connect.library_take_in")

router = APIRouter(prefix="/library-take-in")

# What a file may be: never a page, whatever a server sends.
_SONG_TYPES = ("audio/", "video/", "application/octet-stream", "application/ogg")
# Pictures the library takes as a cover; SVG, which can carry script, is none.
# image/jpg is no registered type, but older servers send it.
_COVER_TYPES = ("image/jpeg", "image/jpg", "image/png", "image/gif", "image/webp")
# A cover as large as is useful in a folder; Plex has one size anyway.
_COVER_SIZE = 1200
# Subsonic's "not authorized" and "not found", answered as a document
# where a file was asked for.
_NOT_AUTHORIZED, _NOT_FOUND = 50, 70
# Enough of an error document to find its code in.
_ERROR_BYTES = 2048
# How long a server's yes to handing out files holds: a download asks for song
# after song.
_ALLOWED_SECONDS = 60
_allowed: dict[tuple[str, str], float] = {}


def _linked(user: str, key: str):
    """The client of the account's linked server `key`, built afresh."""
    own = media_login.own_library_url()
    account = ("subsonic", own, user)
    server = next((s for s in linked_servers.stored_for(account) if s.key == key), None)
    if server is None or not linked_servers._address_allowed(server.url):
        raise HTTPException(status_code=404, detail="unknown_server")
    return linked_servers.build(server)


async def _check_allowed(user: str, key: str, linked) -> None:
    now = time.monotonic()
    for held in [k for k, at in _allowed.items() if now - at > _ALLOWED_SECONDS]:
        del _allowed[held]
    if (user, key) in _allowed:
        return
    try:
        allowed = await take_in.may_download(linked)
    except Exception as e:
        logger.warning(f"[take-in] whether {key} hands out files is not known: {e!r}")
        raise HTTPException(status_code=502, detail="server") from e
    if not allowed:
        raise HTTPException(status_code=403, detail="refused")
    _allowed[(user, key)] = now


def _code_in(start: bytes) -> int | None:
    found = re.search(rb"""["']?code["']?\s*[:=]\s*["']?(\d+)""", start)
    return int(found[1]) if found else None


def _is_one_of(kind: str, kinds: tuple[str, ...]) -> bool:
    """A type named in `kinds`, or one under a family ending in "/" there;
    parameters (charset=...) aside."""
    media_type = kind.split(";", 1)[0].strip()
    return any(media_type.startswith(k) if k.endswith("/") else media_type == k for k in kinds)


async def _open(
    url: str,
    headers: dict,
    kinds: tuple[str, ...],
    client: httpx.AsyncClient | None = None,
    follow_redirects: bool = False,
) -> httpx.Response:
    """The server's answer, once it is known to be a file of `kinds`; the
    caller reads and closes it. HTTPException for anything else."""
    # The linked servers' pool: only ever the gates on this machine, and a
    # timeout per read, never for the whole file. No redirect followed: the
    # login headers would go along to wherever it points.
    client = client or linked_bridge._get_client()
    try:
        upstream = await client.send(
            client.build_request("GET", url, headers={**headers, "accept-encoding": "identity"}),
            stream=True,
            follow_redirects=follow_redirects,
        )
    except httpx.HTTPError as e:
        logger.warning(f"[take-in] the linked server cannot be reached: {e!r}")
        raise HTTPException(status_code=502, detail="unreachable") from e
    kind = upstream.headers.get("content-type", "").lower()
    if upstream.status_code != 200 or not _is_one_of(kind, kinds):
        try:
            start = await anext(upstream.aiter_bytes(_ERROR_BYTES), b"")
        except httpx.HTTPError:
            start = b""
        finally:
            await upstream.aclose()
        code = _code_in(start) if upstream.status_code == 200 else None
        if upstream.status_code == 403 or code == _NOT_AUTHORIZED:
            raise HTTPException(status_code=403, detail="refused")
        if upstream.status_code == 404 or code == _NOT_FOUND:
            raise HTTPException(status_code=404, detail="not_found")
        logger.warning(f"[take-in] the server answered {upstream.status_code} {kind}")
        raise HTTPException(status_code=502, detail="server")
    return upstream


def length_of(upstream: httpx.Response) -> str | None:
    """The file's length as announced; not a compressed answer's, whose
    bytes go on unpacked."""
    if "content-encoding" in upstream.headers:
        return None
    return upstream.headers.get("content-length")


async def _pass_on(url: str, headers: dict, kinds: tuple[str, ...], keep_length: bool):
    upstream = await _open(url, headers, kinds)

    async def chunks():
        try:
            async for chunk in upstream.aiter_bytes():
                yield chunk
        finally:
            await upstream.aclose()

    answer = {"x-content-type-options": "nosniff"}
    # The length, which the library checks the bytes it got against.
    length = length_of(upstream)
    if keep_length and length is not None:
        answer["content-length"] = length
    return StreamingResponse(
        chunks(), headers=answer, media_type=upstream.headers["content-type"].lower()
    )


def _auth(linked) -> dict:
    return linked.auth_headers() if hasattr(linked, "auth_headers") else {}


async def _song_url(linked, item: str) -> str:
    try:
        url = await asyncio.to_thread(linked.get_download_url, item)
    except (SubsonicError, RuntimeError) as e:
        # Plex looks the file up first.
        raise HTTPException(status_code=404, detail="not_found") from e
    except httpx.HTTPStatusError as e:
        status = e.response.status_code
        if status == 404:
            raise HTTPException(status_code=404, detail="not_found") from e
        if status in (401, 403):
            raise HTTPException(status_code=403, detail="refused") from e
        raise HTTPException(status_code=502, detail="server") from e
    except httpx.HTTPError as e:
        logger.warning(f"[take-in] the server cannot be reached: {e!r}")
        raise HTTPException(status_code=502, detail="unreachable") from e
    return url


async def open_song(
    media, item: str, client: httpx.AsyncClient | None = None, follow_redirects: bool = False
) -> httpx.Response:
    """A song's original file on the server of `media`, as _open() has it."""
    url = await _song_url(media, item)
    return await _open(url, _auth(media), _SONG_TYPES, client, follow_redirects)


@router.get("/song")
async def song(
    user: str = Query(min_length=1, max_length=200),
    server: str = Query(min_length=1, max_length=64),
    item: str = Query(alias="id", min_length=1, max_length=500),
    x_library_token: str | None = Header(default=None),
):
    check_library_token(x_library_token)
    linked = _linked(user, server)
    await _check_allowed(user, server, linked)
    url = await _song_url(linked, item)
    return await _pass_on(url, _auth(linked), _SONG_TYPES, keep_length=True)


@router.get("/cover")
async def cover(
    user: str = Query(min_length=1, max_length=200),
    server: str = Query(min_length=1, max_length=64),
    item: str = Query(alias="id", min_length=1, max_length=500),
    x_library_token: str | None = Header(default=None),
):
    check_library_token(x_library_token)
    linked = _linked(user, server)
    await _check_allowed(user, server, linked)
    url = linked.get_cover_art_url(item, internal=True, size=_COVER_SIZE)
    if not url:
        raise HTTPException(status_code=404, detail="not_found")
    # Plex gets the length of its covers wrong (see media/bridge.py).
    return await _pass_on(url, _auth(linked), _COVER_TYPES, keep_length=False)
