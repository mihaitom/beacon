"""core/song_ahead.py - the next song of a cast, fetched while this one plays.

A media server that restarts for an update is gone for some seconds. The song
playing rides that out on ffmpeg's lead and its reconnects; the next one could
not even be looked up. With its file and its details already here, a cast goes
on through an outage of minutes.

Only ever a whole file: until one is there, everything reads from the media
server as it would without this. core/queue_advance.py decides which song.
"""

import asyncio
import logging
import tempfile
import time
from dataclasses import dataclass, field
from typing import Any

import httpx

from media import server_ids
from media.base import Track

from . import client_cert, media_login

logger = logging.getLogger("connect.stream")

# Hours-long mixes are not worth the disk.
_MAX_BYTES = 300 * 1024 * 1024
_RETRY_SECONDS = 30.0


@dataclass
class HeldSong:
    track: Track
    # Closed, and deleted once nothing refers to it any more.
    file: Any


@dataclass
class SongsAhead:
    """What one session holds: the song playing, if it was fetched ahead, and
    the next one."""

    held: dict[str, HeldSong] = field(default_factory=dict)
    fetching: str | None = None
    task: asyncio.Task | None = None
    # The last fetch that failed: which song, and when.
    failed: tuple[str, float] | None = None
    # Never tried again, or a long mix would be fetched in part over and over.
    too_large: set[str] = field(default_factory=set)


class _TooLargeError(Exception):
    pass


def held_track(session, song_id: str) -> Track | None:
    held = session.songs_ahead.held.get(song_id)
    return held.track if held else None


async def source_url(session, song_id: str) -> str:
    """Where ffmpeg reads the song from: the file held here, else the media
    server."""
    if held := session.songs_ahead.held.get(song_id):
        return held.file.name
    # to_thread: instant for Subsonic and Jellyfin, a network lookup for Plex.
    return await asyncio.to_thread(session.media.get_stream_url, song_id)


def keep(session, current: str | None, following: str | None) -> None:
    """Holds on to these two songs, drops all others, and starts fetching
    `following` if it is not here yet."""
    ahead = session.songs_ahead
    for song_id in ahead.held.keys() - {current, following}:
        del ahead.held[song_id]
    if ahead.task is not None and ahead.fetching != following:
        ahead.task.cancel()
        ahead.task = None
    if following is None or following in ahead.held or following in ahead.too_large:
        return
    if ahead.task is not None:
        return
    failed_id, failed_at = ahead.failed or (None, 0.0)
    if failed_id == following and time.monotonic() - failed_at < _RETRY_SECONDS:
        return
    # Beacon's own library restarts together with connect.
    if not server_ids.server_of(following) and media_login.is_own_library_url(
        session.account_server_url
    ):
        return
    ahead.fetching = following
    ahead.task = asyncio.create_task(_fetch(session, following))


async def _fetch(session, song_id: str) -> None:
    ahead = session.songs_ahead
    try:
        track = await asyncio.to_thread(session.media.get_track, song_id)
        url = await asyncio.to_thread(session.media.get_stream_url, song_id)
        ahead.held[song_id] = HeldSong(track, await _download(url))
        logger.debug(f"[ahead] {track.artist} — {track.title} is here")
    except _TooLargeError:
        logger.info(f"[ahead] {song_id} is too large to fetch ahead")
        ahead.too_large.add(song_id)
    except Exception as e:
        # Its type alone: httpx puts the address, login included, in the text.
        logger.info(f"[ahead] Fetching {song_id} ahead failed: {type(e).__name__}")
        ahead.failed = (song_id, time.monotonic())
    # Not in a finally: a cancelled fetch has been replaced already.
    ahead.task = None


async def _download(url: str) -> Any:
    # delete_on_close=False: ffmpeg opens it by name, which Windows refuses
    # while it is open here.
    file = tempfile.NamedTemporaryFile(prefix="beacon-song-", delete_on_close=False)  # noqa: SIM115
    try:
        async with (
            httpx.AsyncClient(
                follow_redirects=True, timeout=15, verify=client_cert.ssl_context()
            ) as client,
            client.stream("GET", url) as response,
        ):
            response.raise_for_status()
            # Subsonic reports an error as a 200 with a document in it.
            kind = response.headers.get("content-type", "")
            if kind.startswith("text/") or "json" in kind or "xml" in kind:
                raise ValueError("not audio")
            if int(response.headers.get("content-length", 0)) > _MAX_BYTES:
                raise _TooLargeError
            size = 0
            async for chunk in response.aiter_bytes():
                size += len(chunk)
                if size > _MAX_BYTES:
                    raise _TooLargeError
                file.write(chunk)
        if not size:
            raise ValueError("empty")
    finally:
        file.close()
    return file
