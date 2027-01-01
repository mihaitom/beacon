"""core/queue_jump.py - moving a cast to another queue entry from inside
connect: a party's skip vote, or an app steering it with no window open.

Without transitions that is a new dispatch (core/queue_advance.py); in a
mix it is a new run of the mix (core/mix_cast.py).
"""

import logging
import time

from . import mix_cast, queue_advance
from .session import SessionState, build_status_dict

logger = logging.getLogger("connect.stream")


async def advance_now(session: SessionState, song_id: str | None = None) -> bool:
    """Skips the cast to the next queued track from inside connect - what a
    party's skip vote does while the host's window may be asleep. The same
    steps as core/queue_advance.py's advance_or_end(), without waiting for
    the track to end; False when there is nothing to skip to.

    A song waiting to fade in (core/mix_cast.py's fade_to()) is the next one:
    it starts at once.

    With `song_id` only if that is still the song heard: another skip may be
    on its way to the speaker, and this one was not meant for what follows."""
    async with session.play_lock:
        st = session.state
        if song_id is not None and st.current_track is not None and st.current_track.id != song_id:
            return True
        waiting = st.mix is not None and st.mix.picked is not None
        next_index = st.queue_index + (0 if waiting else 1)
        if st.active_delivery and st.is_streaming and next_index >= len(st.queue):
            await queue_advance.maybe_autoplay_topup(session)
        if next_index >= len(st.queue) and st.repeat_mode == "all":
            next_index = 0
        return await _jump_locked(session, next_index, "Party skip")


async def jump_to(session: SessionState, index: int, context: str) -> bool:
    """Moves the cast to queue entry `index` from inside connect - an app
    steering it with no window open. False when there is no such entry or
    nothing is casting."""
    async with session.play_lock:
        return await _jump_locked(session, index, context)


async def _jump_locked(session: SessionState, index: int, context: str) -> bool:
    st = session.state
    if not st.active_delivery or not st.is_streaming or st.preview is not None:
        return False  # a preview's songs are its own, not the queue's
    if not 0 <= index < len(st.queue):
        return False
    if st.mix is not None:
        if not await mix_cast.skip_to(session, index):
            return False
        session.play_seq = max(session.play_seq, int(time.time() * 1000))
        logger.info(f"[stream] {context} to queue entry {index} (mix)")
        return True
    found = await queue_advance.next_queued(session, index, context)
    if found is None:
        return False
    index, track = found
    if not await queue_advance.dispatch_queued_track(session, st.active_delivery, track):
        return False
    st.queue_index = index
    # A window that slept through this must not put the old track back.
    session.play_seq = max(session.play_seq, int(time.time() * 1000))
    await session.event_bus.broadcast(build_status_dict(session))
    logger.info(f"[stream] {context} to {track.artist} — {track.title}")
    return True
