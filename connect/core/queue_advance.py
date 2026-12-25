"""core/queue_advance.py — moving a cast along its queue from inside connect.

What happens when a song ends with no window around to pick the next one:
the next queue entry is resolved, dispatched to the same target, and the
queue topped up by Autoplay when it would run out. routes/stream.py calls
advance_or_end() when a track finishes; core/mix_cast.py resolves its
next songs through the same helpers.
"""

import asyncio
import logging

from media.base import Track

from . import equalizer, loudness, replay_gain, server_away, song_ahead
from .cast_position import start_position_sync
from .session import SessionState, build_status_dict, registry
from .state import (
    AppState,
    audio_capability_limits,
    conversion_target,
    playable_codecs,
    stream_url,
)
from .streamer import resolve_output_format

# routes/stream.py's logger: a song ending and the next one starting read
# as one story in the log.
logger = logging.getLogger("connect.stream")

# How long a song without ReplayGain may hold up its own start while its
# loudness is measured - a whole song takes about a second.
_MEASURE_TIMEOUT_SECONDS = 5.0


async def _measure_loudness(track: Track) -> None:
    try:
        await asyncio.wait_for(loudness.measure(track.id), _MEASURE_TIMEOUT_SECONDS)
    except TimeoutError:
        logger.info(f"[loudness] {track.id} not measured in time, starting without")


# How hard to try resolving the next queued track before concluding there
# is nothing to play — see resolve_track(). Short and few: this runs under
# play_lock, so the total is bounded well below the buffer a casting device
# is holding at that point.
_TRACK_LOOKUP_ATTEMPTS = 3
_TRACK_LOOKUP_RETRY_SECONDS = 1.0


async def dispatch_queued_track(session: SessionState, target, track) -> bool:
    """Server-side track dispatch for advance_or_end()'s queue auto-advance
    below and routes/stream.py's skips — the same device-call + state/background-task bookkeeping
    routes/playback.py's /play handler does, minus the claim/target-
    resolution logic that doesn't apply here: `target` is already owned by
    this session, continuing the exact cast /play started (see
    AppState.queue's comment). With `track`'s own ReplayGain (see
    core/replay_gain.py), not the previous song's: this is how a whole
    queue plays while the phone that started it is asleep.

    Returns False (leaving session.state.is_streaming off) on delivery
    failure, so the caller falls back to the normal "nothing more to play"
    broadcast instead of leaving state stuck mid-transition."""
    st = session.state
    if replay_gain.needs_measuring(st, track):
        await _measure_loudness(track)
    gain = replay_gain.gain_for(st, track)
    track_url = await song_ahead.source_url(session, track.id)
    max_rate, max_depth, max_channels = audio_capability_limits(target)
    output_format = await resolve_output_format(
        track_url,
        gain=gain,
        equalized=equalizer.any_active(st.equalizers, target),
        max_sample_rate=max_rate,
        max_bit_depth=max_depth,
        max_channels=max_channels,
        device_codecs=playable_codecs(target, st.device_formats),
        convert_to=conversion_target(target, st.device_formats),
    )
    url = stream_url(session.session_id, output_format.content_type)

    st.current_track = track
    st.current_track_gain = gain
    st.current_output_format = output_format
    st.is_streaming = True
    st.clock.start(0.0)
    st.track_ended = False

    # internal=True: fetched directly by the cast device, not the browser —
    # see MediaClient.get_cover_art_url's docstring.
    album_art_url = session.media.get_cover_art_url(track.cover_art_id, internal=True)
    try:
        await target.play(
            url,
            track.title,
            track.artist,
            album_art_url,
            float(track.duration),
            track.album,
            output_format.content_type,
        )
    except Exception:
        logger.exception("[stream] Auto-advance delivery error")
        st.is_streaming = False
        return False

    st.song_starts += 1
    start_position_sync(session, target)
    await session.event_bus.broadcast(build_status_dict(session))
    return True


# Ceiling on the over-fetch below. Mirrors stores/playback.ts's
# autoplayCandidateCount() — the two implementations of the same top-up have
# to agree on how many songs a top-up adds.
_AUTOPLAY_CANDIDATE_CAP = 100

# How far back from the end a seed is looked for when the last song has no
# similar songs to offer. Mirrors stores/playback.ts's
# AUTOPLAY_SEED_ATTEMPTS — same reasoning, same number.
_AUTOPLAY_SEED_ATTEMPTS = 3


def _candidate_count(st) -> int:
    """How many candidates to ask for to end up with autoplay_batch_size new
    ones.

    The similar-songs pool keeps returning tracks that are already queued, so
    asking for exactly the batch size adds however few of them happen to be
    new — measured 2026-09-07 against Navidrome with AudioMuse, on a 40-song
    queue: 10 asked for, 10 returned, 5 new. Worst case every queued song
    comes back as a candidate, so batch size plus queue length is what makes
    the batch fillable. See stores/playback.ts's autoplayCandidateCount() for
    the frontend half of this, and _AUTOPLAY_CANDIDATE_CAP for the ceiling.
    """
    return min(st.autoplay_batch_size + len(st.queue), _AUTOPLAY_CANDIDATE_CAP)


async def maybe_autoplay_topup(session: SessionState) -> None:
    """Backend-side fallback for Autoplay — appends similar songs straight
    onto session.state.queue/original_queue, the same way stores/
    playback.ts's own maybeAutoplay() (the *primary* implementation) does
    on the frontend via addToQueue(). This one only matters when no
    frontend client is around to run that: the frontend's own top-up fires
    proactively on every song change and normally keeps the queue topped
    up well before advance_or_end() below ever finds it actually empty —
    exactly why AppState.queue exists server-side at all (see its own
    comment: casting has to keep going even with the renderer that
    dispatched it asleep/suspended, e.g. a locked phone screen).

    Silent no-op, not an error, whenever: the setting's off; repeat is
    already keeping the queue from running out on its own; or the
    connected media server has no similar-songs capability (Plex — see
    SubsonicClient.get_similar_songs2's comment on why that's a hasattr()
    duck-type check here rather than a Protocol method every adapter must
    implement)."""
    st = session.state
    if not st.autoplay_enabled or st.repeat_mode != "off":
        return
    if not hasattr(session.media, "get_similar_songs2") or not st.queue:
        return
    # The last song is the seed, but not the only candidate: some tracks
    # have no similar songs at all (~3% of a real Jellyfin library, where a
    # genre tag is one semicolon-joined string shared with nobody), and a
    # single dead seed would end playback here even though its neighbour
    # would have carried on fine. Frontend half: maybeAutoplay()'s own seed
    # loop in stores/playback.ts.
    for seed_id in reversed(st.queue[-_AUTOPLAY_SEED_ATTEMPTS:]):
        try:
            similar = await asyncio.to_thread(
                session.media.get_similar_songs2, seed_id, _candidate_count(st)
            )
        except Exception as e:
            # A failed lookup is a failure to ask, not an answer — stop
            # rather than spending the remaining seeds on the same outage.
            logger.warning(f"[stream] Autoplay top-up failed: {e}")
            return
        # By id, not just "new objects" — a small library's similar-songs
        # pool otherwise keeps circling back to whatever's already just been
        # played, same reasoning as stores/playback.ts's maybeAutoplay().
        existing_ids = set(st.queue)
        fresh_ids = [t.id for t in similar if t.id not in existing_ids][: st.autoplay_batch_size]
        if fresh_ids:
            st.queue.extend(fresh_ids)
            st.original_queue.extend(fresh_ids)
            logger.info(f"[stream] Autoplay topped up the queue with {len(fresh_ids)} song(s)")
            return


async def resolve_track(session: SessionState, track_id: str, context: str):
    """Look a queued track up, tolerating a brief media-server hiccup.

    Auto-advance used to give up on the first failure, which meant a
    transient error — a DNS lookup for the media server failing for a
    moment, observed on beacon-dev 2026-08-22 — ended playback outright
    with a full queue still waiting. "The next track cannot be resolved
    right now" and "there is nothing left to play" are very different
    things, and only the second one should stop the music.

    Deliberately a small, bounded number of attempts: this runs while
    holding session.play_lock, and a genuinely unavailable media server
    must not stall every other playback handler behind it.
    """
    for attempt in range(_TRACK_LOOKUP_ATTEMPTS):
        try:
            return await asyncio.to_thread(session.media.get_track, track_id)
        except Exception as e:
            last = attempt == _TRACK_LOOKUP_ATTEMPTS - 1
            logger.warning(
                f"[stream] {context}: track {track_id} not found "
                f"(attempt {attempt + 1}/{_TRACK_LOOKUP_ATTEMPTS}): {e}"
            )
            if not last:
                await asyncio.sleep(_TRACK_LOOKUP_RETRY_SECONDS)
    return None


async def next_queued(session: SessionState, index: int, context: str) -> tuple[int, Track] | None:
    """The queue's song at `index`, or the next one after it whose server is
    there (core/server_away.py). One fetched ahead needs no server."""
    st = session.state
    if index < len(st.queue) and (track := song_ahead.held_track(session, st.queue[index])):
        return index, track
    return await server_away.next_track(
        session,
        st.queue,
        index,
        st.repeat_mode == "all",
        lambda song_id: resolve_track(session, song_id, context),
    )


async def advance_or_end(session: SessionState, my_generation: int) -> None:
    """What happens when a track finishes — called by routes/stream.py's
    _fire_track_end(). Must be called while holding session.play_lock (see
    _fire_track_end()), same as every other handler that mutates this state
    (/play, /stop, /seek, ...).

    Auto-advances to the next queued track (see _following_index()) while a
    cast target is still active — see AppState.queue's comment — so casting
    keeps going, repeat included, even if the renderer that originally
    dispatched this session is asleep/suspended. Tries
    maybe_autoplay_topup() first when the queue would otherwise run out,
    so Autoplay keeps it going server-side too — see that function's own
    docstring. Falls back to the "mark ended" broadcast once the queue
    (topped up or not) is still exhausted, the next track can't be
    resolved, or dispatch fails.
    """
    st = session.state
    if not (
        st.is_streaming and not st.clock.is_paused and st.clock.play_generation == my_generation
    ):
        return

    next_index = _following_index(st)
    if next_index >= len(st.queue) and st.active_delivery:
        await maybe_autoplay_topup(session)
        next_index = _following_index(st)  # re-check — the top-up may have extended it

    if next_index < len(st.queue) and st.active_delivery:
        if st.repeat_mode == "one" and st.current_track is not None:
            found = (next_index, st.current_track)
        else:
            # to_thread, like every other session.media call around here:
            # these adapters are synchronous HTTP clients, so calling one
            # directly blocks the whole event loop — and with it every open
            # /stream socket — for as long as the request takes. Usually
            # milliseconds and invisible; measured on beacon-dev 2026-08-22
            # at 4.71s when DNS for the media server went sour, which is
            # well into "the device runs out of buffered audio" territory.
            found = await next_queued(session, next_index, "Auto-advance")
        if found is not None:
            next_index, next_track = found
            dispatched = await dispatch_queued_track(session, st.active_delivery, next_track)
            if dispatched:
                st.queue_index = next_index
                logger.info(f"[stream] Auto-advanced to {next_track.artist} — {next_track.title}")
                return

    logger.info("[stream] Track finished — marking stream complete")
    st.is_streaming = False
    st.track_ended = True
    await session.event_bus.broadcast(build_status_dict(session))


# How often the songs held ahead are compared with the queue. Polled rather than
# hooked into every place that changes a queue: a few seconds do not matter.
_AHEAD_INTERVAL_SECONDS = 5.0


def keep_next_song_ahead(session: SessionState) -> None:
    """Has the next song of a running cast fetched, and lets go of everything
    once nothing is cast any more."""
    st = session.state
    current = following = None
    if st.is_streaming and st.active_delivery and st.current_track and st.radio_info is None:
        current = st.current_track.id
        index = _following_index(st)
        if index < len(st.queue):
            following = st.queue[index]
    song_ahead.keep(session, current, following)


async def keep_songs_ahead() -> None:
    """Background task (main.py's lifespan)."""
    while True:
        await asyncio.sleep(_AHEAD_INTERVAL_SECONDS)
        for session in registry.all():
            try:
                keep_next_song_ahead(session)
            except Exception:
                logger.exception("[ahead] Looking for the next song failed")


def _following_index(st: AppState) -> int:
    """Where the queue goes once the current track has played through:
    the same entry again under repeat-one, the start again past the end
    under repeat-all, the next entry otherwise. Past the end means nothing
    is left. The renderer does the same in advanceOnSongEnd() (repeat-one)
    and nextIndex() (the wrap); a skip is never this, since it leaves a
    repeat-one song."""
    if st.repeat_mode == "one" and 0 <= st.queue_index < len(st.queue):
        return st.queue_index
    following = st.queue_index + 1
    if following >= len(st.queue) and st.repeat_mode == "all" and st.queue:
        return 0
    return following
