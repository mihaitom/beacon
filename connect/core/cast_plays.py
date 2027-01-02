"""core/cast_plays.py - counting what a cast plays.

A cast goes on while the phone that started it is locked, so no window can be
relied on to notice that a song counts as played. connect does it here, for
every cast: one look a second at where each of them stands. What plays on a
device itself is still counted there (checkScrobbleThreshold() in
stores/playback/transport.ts), by the same rule.
"""

import asyncio
import logging
import time

from media import MediaClient, Track
from media.dispatch import subsonic_call

from . import external_source, play_history, server_link
from .play_history import Account
from .session import SessionState, compute_position, registry, session_account
from .state import CastListen

logger = logging.getLogger("connect.plays")

_INTERVAL_SECONDS = 1.0

# A song counts at half its length, at most four minutes in, as Navidrome and
# Last.fm have it. The same as SCROBBLE_PERCENT and SCROBBLE_MAX_SECONDS in
# the app.
_COUNTS_AT_SHARE = 0.5
_COUNTS_AT_MOST_SECONDS = 240.0

# Keeps the reports under way from being garbage collected.
_reports: set[asyncio.Task] = set()


def _playing_song(session: SessionState) -> Track | None:
    """The queue's song a speaker is playing, paused or not. None for a
    station and for a preview, neither of which is ever a play."""
    st = session.state
    if not st.is_streaming or st.active_delivery is None:
        return None
    if st.radio_info is not None or st.preview is not None:
        return None
    return st.current_track


def is_counted_here(session: SessionState, song_id: str) -> bool:
    """Whether a window reporting `song_id` speaks of the cast, which is
    counted here: one from before connect did that, still open."""
    song = _playing_song(session)
    return song is not None and song.id == song_id


def record(account: Account, listen: dict, now: float | None = None) -> bool:
    """One play into the history, and on to the paired server."""
    recorded = play_history.record(account, listen, now)
    if recorded and server_link.is_linked(account):
        server_link.wake()
    return recorded


async def count_cast_plays() -> None:
    """Background task (main.py's lifespan)."""
    while True:
        await asyncio.sleep(_INTERVAL_SECONDS)
        for session in registry.all():
            try:
                look_at(session)
            except Exception:
                logger.exception("[plays] Looking at a cast failed")


def look_at(session: SessionState) -> asyncio.Task | None:
    """Reports what is due for the song playing now: that it plays, and that
    it counts. Each once per play-through."""
    song = _playing_song(session)
    if song is None or session.state.clock.is_paused:
        return None
    listen: CastListen = session.state.listen
    announce = not listen.announced
    counts_at = min(song.duration * _COUNTS_AT_SHARE, _COUNTS_AT_MOST_SECONDS)
    count = not listen.counted and song.duration > 0 and compute_position(session) >= counts_at
    if not announce and not count:
        return None
    # Before the report is through: the next look must not send a second one.
    listen.announced = True
    listen.counted = listen.counted or count
    task = asyncio.create_task(
        _report(session.media, session_account(session), song, announce, count)
    )
    _reports.add(task)
    task.add_done_callback(_reports.discard)
    return task


async def _report(
    media: MediaClient, account: Account | None, song: Track, announce: bool, count: bool
) -> None:
    if announce:
        await _tell_server(media, song, submission=False)
    if not count:
        return
    now = time.time()
    if account is not None:
        # Before the media server hears of it: Beacon's own library hands some
        # plays on to the history, which only knows a second report by the
        # first one being there.
        listen = await _describe(media, song)
        await asyncio.to_thread(record, account, listen, now)
    await _tell_server(media, song, submission=True)
    logger.info(f"[plays] Counted {song.artist} — {song.title}")


async def _tell_server(media: MediaClient, song: Track, submission: bool) -> None:
    if external_source.is_external_id(song.id):
        return  # no media server knows it
    try:
        await subsonic_call(
            media, "scrobble.view", id=song.id, submission="true" if submission else "false"
        )
    except Exception as e:
        logger.warning(f"[plays] The media server did not take the play of {song.id}: {e!r}")


async def _describe(media: MediaClient, song: Track) -> dict:
    """The song as the history keeps it. A server that is away costs the
    links to artist and album, not the play."""
    found: dict = {}
    if not external_source.is_external_id(song.id):
        try:
            found = (await subsonic_call(media, "getSong.view", id=song.id)).get("song") or {}
        except Exception as e:
            logger.warning(f"[plays] Nothing more known about {song.id}: {e!r}")
    genres = found.get("genres") or [{}]
    return {
        "song_id": song.id,
        "title": song.title,
        "artist": song.artist,
        "artist_id": found.get("artistId") or "",
        "album": song.album or found.get("album") or "",
        "album_id": found.get("albumId") or "",
        "cover_art_id": song.cover_art_id or "",
        "genre": found.get("genre") or genres[0].get("name") or "",
        "duration": song.duration,
    }
