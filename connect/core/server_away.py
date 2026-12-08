"""core/server_away.py - a queue going past a linked server that is off.

Songs of several servers share a queue, and one server being off is no
reason for the others' songs to wait. A song that fails for any other reason
is not skipped here: the main server being off takes everything with it, and
a single broken file is for the player to deal with.
"""

import asyncio
import logging
from collections.abc import Awaitable, Callable

from core.session import SessionState, build_status_dict
from media import linked_bridge, server_ids
from media.base import Track

logger = logging.getLogger("connect.linked")


async def is_away(session: SessionState, song_id: str) -> bool:
    """Whether the song is on a linked server that does not answer, or no
    longer takes the login. Asks the server, and tells the app if so."""
    key = server_ids.server_of(song_id)
    if not key:
        return False
    state = await linked_bridge.check(session.media, key)
    if state == "ok":
        return False
    logger.info(f"[linked] Skipping the songs of {key}: {state}")
    skipped = {"key": key, "state": state}
    await session.event_bus.broadcast(build_status_dict(session, skipped_server=skipped))
    return True


async def next_track(
    session: SessionState,
    queue: list[str],
    index: int,
    repeat_all: bool,
    lookup: Callable[[str], Awaitable[Track | None]],
) -> tuple[int, Track] | None:
    """The first song from `index` on that is not on a server that is away,
    and where it is. None if there is none, or if the lookup of a song fails
    although its server is there."""
    order = [*range(index, len(queue)), *(range(index) if repeat_all else ())]
    away: set[str] = set()
    for i in order:
        key = server_ids.server_of(queue[i])
        if key in away:
            continue
        if key:
            # Once and not as often as `lookup` tries: a server that is off
            # takes seconds each time, and playback waits.
            try:
                return i, await asyncio.to_thread(session.media.get_track, queue[i])
            except Exception as e:
                logger.info(f"[linked] Looking up {queue[i]} failed: {e}")
            if await is_away(session, queue[i]):
                away.add(key)
                continue
        track = await lookup(queue[i])
        return None if track is None else (i, track)
    return None
