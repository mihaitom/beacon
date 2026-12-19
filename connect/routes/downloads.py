"""routes/downloads.py - music saved to the listener's own device.

  GET  /downloads/sources   which of the account's servers hand out files
  POST /downloads           what to save: an artist, albums or songs
  GET  /downloads/{id}      the file: one song as it is, several as a ZIP

Two steps, so that a refusal reaches the app as an answer it can word: the
file itself is fetched by the browser's own download, which shows nothing
but a failure. Any server of the account, the main one included, as long as
it lets the account download (core/take_in.py's may_download). Always the
original files, never a transcode.

Not to be confused with routes/take_in.py, which brings an added server's
files into Beacon's own library.
"""

import logging
import re
import secrets
import time
from dataclasses import dataclass
from urllib.parse import quote

from fastapi import APIRouter, Depends, HTTPException, Response
from fastapi.responses import StreamingResponse
from pydantic import BaseModel, Field

from core import take_in, zip_stream
from core.auth import require_token
from core.session import SessionState, require_authenticated_session
from media import server_ids
from media.base import UnknownServer, linked_client

from .library_take_in import length_of, open_song
from .proxy import get_client

logger = logging.getLogger("connect.downloads")

router = APIRouter(prefix="/downloads", dependencies=[Depends(require_token)])

_EXTERNAL = "ext:"
# How long an id can be fetched. More than once: some browsers ask again
# after the listener confirmed the download.
_KEPT_SECONDS = 600
_MAX_KEPT = 100
# Most file systems end at 255 bytes; this leaves room for the number and
# the ending.
_NAME_BYTES = 180
_NOT_IN_NAMES = re.compile(r'[<>:"/\\|?*\x00-\x1f\x7f]')


@dataclass
class File:
    server: str
    item: str
    path: str


@dataclass
class Download:
    session: str
    name: str
    files: list[File]
    until: float


_downloads: dict[str, Download] = {}


class DownloadRequest(BaseModel):
    #: What the ZIP is called, without its ending.
    name: str = Field(default="", max_length=500)
    artists: list[str] = Field(default_factory=list, max_length=100)
    albums: list[str] = Field(default_factory=list, max_length=500)
    songs: list[str] = Field(default_factory=list, max_length=take_in.MAX_SONGS)


def file_name(text: str) -> str:
    """`text` as a file or folder may be called on any system."""
    cleaned = _NOT_IN_NAMES.sub("_", text).strip()
    cut = cleaned.encode("utf-8", "ignore")[:_NAME_BYTES].decode("utf-8", "ignore")
    # Windows drops dots and spaces at the end, and ".." is no name.
    return cut.strip().rstrip(". ") or "_"


def _ending(song: dict) -> str:
    suffix = re.sub(r"[^A-Za-z0-9]", "", song["suffix"])
    return f".{suffix}" if suffix else ""


def song_name(song: dict) -> str:
    """A song on its own: `Artist - Title.flac`."""
    return file_name(" - ".join(p for p in (song["artist"], song["title"]) if p)) + _ending(song)


def _album_path(song: dict, discs: bool) -> str:
    """A song among its album: `Album (Year)/1-02 Title.flac`."""
    number = f"{song['track']:02d} " if song["track"] else ""
    if number and discs:
        number = f"{song['disc'] or 1}-{number}"
    year = f" ({song['year']})" if song["year"] else ""
    folder = file_name((song["album"] or song["albumArtist"]) + year)
    return f"{folder}/{number}{file_name(song['title'])}{_ending(song)}"


def _each_once(path: str, taken: set[str]) -> str:
    """`path`, numbered if it is taken; upper and lower case are the same
    file on Windows and macOS."""
    stem, dot, ending = path.rpartition(".")
    if not dot or "/" in ending:
        stem, dot, ending = path, "", ""
    candidate, n = path, 2
    while candidate.casefold() in taken:
        candidate, n = f"{stem} ({n}){dot}{ending}", n + 1
    taken.add(candidate.casefold())
    return candidate


def _by_server(req: DownloadRequest) -> dict[str, tuple[list[str], list[str], list[str]]]:
    """The servers' own ids of what was asked for, for each server."""
    asked: dict[str, tuple[list[str], list[str], list[str]]] = {}
    for kind, ids in enumerate((req.artists, req.albums, req.songs)):
        for item_id in ids:
            if item_id.startswith(_EXTERNAL):
                raise HTTPException(status_code=400, detail="downloads_not_allowed")
            server, item = server_ids.split(item_id)
            asked.setdefault(server, ([], [], []))[kind].append(item)
    return asked


async def _read(session: SessionState, req: DownloadRequest) -> list[tuple[str, dict]]:
    songs: list[tuple[str, dict]] = []
    for server, ids in _by_server(req).items():
        try:
            media = linked_client(session.media, server)
        except UnknownServer as e:
            raise HTTPException(status_code=404, detail="unknown_server") from e
        try:
            if not await take_in.may_download(media):
                raise HTTPException(status_code=403, detail="downloads_not_allowed")
            songs += [(server, song) for song in await take_in.read(media, *ids)]
        except take_in.TooMany as e:
            raise HTTPException(status_code=413, detail="too_many_songs") from e
        except HTTPException:
            raise
        except Exception as e:
            logger.warning(f"[download] {server or 'the main server'} not read: {e!r}")
            raise HTTPException(status_code=502, detail="server_unreadable") from e
    if not songs:
        raise HTTPException(status_code=404, detail="nothing_found")
    return songs


def _files(songs: list[tuple[str, dict]], in_albums: bool) -> list[File]:
    with_discs = {(server, s["album"]) for server, s in songs if s["disc"] > 1}
    taken: set[str] = set()
    files = []
    for server, song in songs:
        path = (
            _album_path(song, (server, song["album"]) in with_discs)
            if in_albums
            else song_name(song)
        )
        files.append(File(server, song["ref"], _each_once(path, taken)))
    return files


def _forget_old() -> None:
    now = time.monotonic()
    for held in [k for k, d in _downloads.items() if d.until < now]:
        del _downloads[held]
    while len(_downloads) >= _MAX_KEPT:
        del _downloads[next(iter(_downloads))]


@router.get("/sources")
async def sources(session: SessionState = Depends(require_authenticated_session)):
    """For each server of the account, the main one under "", whether it
    hands it its files: downloading is offered only for those."""
    return {"servers": await take_in.sources(session.media)}


@router.post("")
async def prepare(
    req: DownloadRequest, session: SessionState = Depends(require_authenticated_session)
):
    songs = await _read(session, req)
    single = len(songs) == 1
    files = _files(songs, in_albums=not single and bool(req.artists or req.albums))
    name = files[0].path if single else f"{file_name(req.name or 'Beacon')}.zip"
    _forget_old()
    download = secrets.token_urlsafe(16)
    _downloads[download] = Download(
        session.session_id, name, files, time.monotonic() + _KEPT_SECONDS
    )
    logger.info(f"[download] {len(files)} songs to a device")
    return {"download": download, "songs": len(files)}


async def _open(session: SessionState, file: File):
    media = linked_client(session.media, file.server)
    if file.server:
        return await open_song(media, file.item)
    # The main server as routes/proxy.py reaches it.
    return await open_song(media, file.item, get_client(), follow_redirects=True)


async def _bytes_of(upstream):
    try:
        async for chunk in upstream.aiter_bytes():
            yield chunk
    finally:
        await upstream.aclose()


async def _opened(session: SessionState, files: list[File]):
    """The files one after the other, each opened when its turn comes. One
    the server does not hand out is left out, and named in a text file at
    the end; one that breaks off ends the download, as a failed one."""
    missing = []
    for file in files:
        try:
            upstream = await _open(session, file)
        except (HTTPException, UnknownServer) as e:
            logger.warning(f"[download] {file.item} left out: {getattr(e, 'detail', e)}")
            missing.append(file.path)
            continue
        length = length_of(upstream)
        yield file.path, int(length) if length else None, _bytes_of(upstream)
    if missing:
        listed = "\n".join(missing).encode()

        async def once():
            yield listed

        yield "not-downloaded.txt", len(listed), once()


@router.get("/{download}")
async def fetch(download: str, session: SessionState = Depends(require_authenticated_session)):
    _forget_old()
    wanted = _downloads.get(download)
    # The browser went here by a link: "no content" leaves it on the app's
    # page, where an error would replace it.
    nothing = Response(status_code=204)
    if wanted is None or wanted.session != session.session_id:
        return nothing
    headers = {
        "content-disposition": f"attachment; filename*=UTF-8''{quote(wanted.name, safe='')}",
        "cache-control": "no-store",
        "x-content-type-options": "nosniff",
    }
    if len(wanted.files) > 1:
        return StreamingResponse(
            zip_stream.stream(_opened(session, wanted.files)),
            headers=headers,
            media_type="application/zip",
        )
    try:
        upstream = await _open(session, wanted.files[0])
    except (HTTPException, UnknownServer) as e:
        logger.warning(f"[download] not fetched: {getattr(e, 'detail', e)}")
        return nothing
    length = length_of(upstream)
    if length is not None:
        headers["content-length"] = length
    return StreamingResponse(
        _bytes_of(upstream), headers=headers, media_type=upstream.headers["content-type"]
    )
