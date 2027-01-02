"""core/mix_cast.py — casting with transitions on.

Without transitions a speaker is handed one song at a time, and every song
change is a new dispatch (core/queue_advance.py's advance_or_end()). With them
the speaker is handed one stream for the whole run - a mix
(core/mix_engine.py) - and a song change happens inside it, sample-exact,
without the speaker being told anything.

What that changes for the session:

- **The clock counts stream time.** A device reports how long it has been
  playing its stream, which in a mix spans many songs. The clock is
  calibrated against that exactly as for a single song; the timeline
  turns it into the song and position (core/session.py's
  compute_position()).
- **Song changes are followed, not dispatched.** follow() waits for the
  next change on the timeline and moves current_track/queue_index along
  when the listener actually hears it, and marks the end when the mix runs
  out.
- **Anything done by hand is a new mix** (a seek, a skip, picking a song, a
  resume): the speaker holds seconds of the old run, so a change made
  inside it would be heard that much later. That is also what a pause and
  resume do, which keeps a speaker that dropped its connection while
  paused from mattering. The one exception is a song picked by hand that is
  to fade in (`skip_seconds`, fade_to()): a crossfade needs both songs in
  one stream, so it is heard that much later, and picking again cuts to it.

A **preview** (core/preview.py) plays the same way: a mix of excerpts
whose list is fixed, over a queue it leaves alone. While one runs
(session.state.preview), every new run is one of it, follow() does not
move queue_index, and its end puts the queue's song back, paused, where the
preview interrupted it.

Every handler that existed before keeps its own path unchanged while
session.state.mix is None.
"""

import asyncio
import logging
from collections.abc import AsyncIterator, Awaitable, Callable
from dataclasses import replace
from itertools import pairwise
from typing import Literal

from pydantic import BaseModel, Field

from delivery import BaseDelivery, DeliveryManager
from delivery.errors import delivery_error_response
from media.base import Track

from . import import_songs, lookups_allowed, preview, previews, replay_gain, song_ahead
from .cast_position import start_position_sync
from .equalizer import Band
from .local_mixes import SongEntry
from .mix_engine import MixEngine, MixItem, item_gain, song_label
from .mix_timeline import SAMPLE_RATE
from .queue_advance import maybe_autoplay_topup, next_queued, resolve_track
from .session import SessionState, build_status_dict, compute_position, settled_items
from .state import (
    CastListen,
    active_deliveries,
    playable_codecs,
    plays_continuous_flac,
    stream_url,
)
from .streamer import (
    LOOKAHEAD_SECONDS,
    REASON_DEVICE_FORMATS,
    OutputFormat,
    resolve_mix_format,
)
from .transition_planner import Settings

logger = logging.getLogger("connect.mix")

# The longest follow() sleeps in one go, so a resync correcting the clock
# meanwhile is picked up within this long (POSITION_RESYNC_INTERVAL's 8s).
_FOLLOW_MAX_SLEEP = 8.0
# How often follow() looks again while there is no change ahead yet.
_FOLLOW_IDLE_SLEEP = 1.0


class TransitionSettings(BaseModel):
    mode: Literal["off", "gapless", "crossfade"] = "off"
    crossfade_seconds: float = 4.0
    # A phrase's worth: 4, 8 or 16 bars, as a DJ counts them.
    beatmix_bars: Literal[4, 8, 16] = 8
    # Seconds a song picked by hand fades in over; None cuts to it.
    skip_seconds: float | None = Field(default=None, ge=1, le=30)
    # Mixed in on the beat instead, where the two songs allow it.
    skip_beatmix: bool = False


class SongHint(BaseModel):
    """What the frontend knows about a song that connect would otherwise
    have to guess: its ReplayGain, and where it sits on its album."""

    gain: float = 1.0
    # The song has no ReplayGain of its own: `gain` is the preamp alone,
    # and connect measures the song (core/loudness.py).
    measure: bool = False
    album_id: str | None = None
    disc: int | None = None
    track: int | None = None
    bpm: float | None = None


def transitions_on(settings: TransitionSettings | None) -> bool:
    return settings is not None and settings.mode != "off"


def planner_settings(settings: TransitionSettings | None) -> Settings:
    if settings is None or settings.mode == "off":
        return Settings("gapless")
    return Settings(settings.mode, settings.crossfade_seconds, settings.beatmix_bars)


def mix_item(
    session: SessionState, track: Track, queue_index: int, gain: float | None = None
) -> MixItem:
    """`gain` is for a song whose gain is already known (the one /play
    started, or the one a preview interrupted); without it the song's own
    is worked out. A hint from the app wins over both."""
    hint = session.state.song_hints.get(track.id, {})
    measure = False
    if gain is None or "gain" in hint:
        gain = replay_gain.base_gain(session.state, track)
        measure = replay_gain.needs_measuring(session.state, track)
    return MixItem(
        song_id=track.id,
        queue_index=queue_index,
        gain=gain,
        measure=measure,
        duration=float(track.duration or 0),
        album_id=hint.get("album_id"),
        disc=hint.get("disc"),
        track=hint.get("track"),
        bpm=hint.get("bpm"),
        payload=track,
        label=song_label(track.artist, track.title),
        artist=track.artist,
        title=track.title,
        album=track.album or None,
    )


def locate(queue: list[str], item: MixItem) -> int | None:
    """Where `item` sits in `queue` now. Its own index if the queue still
    has it there; otherwise the nearest place it appears, since a song
    queued twice is two different places and the closer one is the one
    playing."""
    i = item.queue_index
    if i is not None and 0 <= i < len(queue) and queue[i] == item.song_id:
        return i
    places = [j for j, song_id in enumerate(queue) if song_id == item.song_id]
    if not places:
        return None
    return min(places, key=lambda j: abs(j - (i or 0)))


async def next_item(session: SessionState, current: MixItem) -> MixItem | None:
    """The song after `current`, by the session's queue as it is now."""
    st = session.state
    if st.repeat_mode == "one":
        return current
    here = locate(st.queue, current)
    following = (here if here is not None else st.queue_index) + 1
    if following >= len(st.queue) and st.repeat_mode == "all" and st.queue:
        following = 0
    if following >= len(st.queue):
        await maybe_autoplay_topup(session)
    if following >= len(st.queue):
        return None
    found = await next_queued(session, following, "Mix")
    if found is None:
        return None
    index, track = found
    return mix_item(session, track, index)


async def _source_url(session: SessionState, item: MixItem) -> str | None:
    if previews.is_preview_id(item.song_id):
        return await previews.stream_url(item.song_id)
    if import_songs.is_import_id(item.song_id):
        return import_songs.stream_url(session.media, item.song_id)
    return await song_ahead.source_url(session, item.song_id)


def source_url_fn(session: SessionState) -> Callable[[MixItem], Awaitable[str | None]]:
    """The mix engine's url_fn for this session's media server."""

    async def url_fn(item: MixItem) -> str | None:
        return await _source_url(session, item)

    return url_fn


def new_mix(session: SessionState, first: MixItem, position: float) -> MixEngine:
    """A run from `first` at `position` - of the preview while one plays, so
    that a resume or a reconnect stays in it, else of the queue."""

    url_fn = source_url_fn(session)
    running = session.state.preview
    if running is not None:
        return MixEngine(
            first,
            position,
            url_fn,
            running.songs.next_item,
            lead_seconds=LOOKAHEAD_SECONDS,
            settings=preview.SETTINGS,
        )

    async def next_fn(current: MixItem) -> MixItem | None:
        return await next_item(session, current)

    return MixEngine(
        first,
        position,
        url_fn,
        next_fn,
        lead_seconds=LOOKAHEAD_SECONDS,
        settings=planner_settings(session.state.transitions),
        vocals_fn=lookups_allowed.vocals_fn(session),
    )


def mix_output_format(session: SessionState, target, source: OutputFormat | None) -> OutputFormat:
    st = session.state
    flac = plays_continuous_flac(target, st.device_formats)
    fmt = resolve_mix_format(
        source,
        device_codecs=playable_codecs(target, st.device_formats),
        continuous_flac=flac,
    )
    if flac or not plays_continuous_flac(target) or REASON_DEVICE_FORMATS in fmt.other_reasons:
        return fmt
    return replace(fmt, other_reasons=(*fmt.other_reasons, REASON_DEVICE_FORMATS))


async def mix_audio(
    mix: MixEngine,
    start_time: float,
    fmt: OutputFormat,
    curve: Callable[[], list[Band]] | None = None,
) -> AsyncIterator[bytes]:
    """One device's stream of the mix from `start_time` on - what
    routes/stream.py's audio_stream() serves instead of a single song.
    `curve` answers that device's equalizer curve, asked anew as the mix is
    fed to its encoder, so a change is heard without a restart."""
    connection = await mix.connect(start_time, fmt.ffmpeg_args, curve=curve)
    try:
        async for chunk in connection.chunks():
            yield chunk
    finally:
        connection.close()


# ── Following the mix ──────────────────────────────────────────────────────


async def follow(session: SessionState, mix: MixEngine) -> None:
    """Moves the session along with the mix: the song the device starts
    playing becomes current_track when it is heard, and the mix's end ends
    playback. Runs for as long as `mix` is the session's mix."""
    st = session.state
    applied = 0
    while st.mix is mix and not mix.stopped:
        change = mix.timeline.next_change(applied)
        if change is None or st.clock.is_paused or not st.is_streaming:
            await asyncio.sleep(_FOLLOW_IDLE_SLEEP)
            continue
        # Timed on elapsed(), the clock the status reads the position from -
        # not seconds_until(), which skips the blend-in of a fresh resync
        # (see _OFFSET_SLEW_SECONDS). Not a moment early either: before the
        # change the timeline still answers with the outgoing song, and the
        # status would pair the new song with where the old one stood.
        remaining = st.clock.seconds_until_elapsed(change.stream_time)
        if remaining > 0:
            await asyncio.sleep(min(remaining, _FOLLOW_MAX_SLEEP))
            continue
        async with session.play_lock:
            if st.mix is not mix:
                return
            applied = change.frame
            if change.song_id is None and st.preview is not None:
                logger.info("[mix] The preview ran out — back to the queue")
                await end_preview(session, silence=False)
                return
            if change.song_id is None and await _play_on(session, mix):
                return
            if change.song_id is None:
                logger.info("[mix] The mix ran out — marking playback complete")
                st.is_streaming = False
                st.track_ended = True
                await session.event_bus.broadcast(build_status_dict(session))
                return
            item: MixItem = change.payload
            st.current_track = item.payload
            st.current_track_gain = item_gain(item)
            st.begin_song()
            # Another song may have been picked since: the queue stands there.
            if not mix.pick_ahead(change.stream_time):
                mix.picked = None
                _follow_queue(session, item)
            track = item.payload
            logger.info(f"[mix] Now playing {track.artist} — {track.title}")
            await session.event_bus.broadcast(build_status_dict(session))


async def _play_on(session: SessionState, mix: MixEngine) -> bool:
    """What the queue goes on with by now, the mix having rendered its end a
    lead before that is heard: a song queued since, or repeat or Autoplay
    switched on. Played by a new run. False when there is nothing.

    Must be called holding session.play_lock."""
    st = session.state
    if mix.gave_up or st.current_track is None:
        return False
    last = mix_item(session, st.current_track, st.queue_index, st.current_track_gain)
    if locate(st.queue, last) is None:
        return False
    item = await next_item(session, last)
    if item is None:
        return False
    await restart(session, item, 0.0, begins=True)
    return True


def heard_item(session: SessionState, stream_time: float) -> tuple[MixItem, float] | None:
    """The song and position at `stream_time` of the running mix, or None
    when there is none (the mix has ended there, or there is no mix)."""
    mix = session.state.mix
    if mix is None:
        return None
    heard = mix.timeline.at(round(max(stream_time, 0.0) * SAMPLE_RATE))
    if heard is None or heard.song_id is None:
        return None
    return heard.entry.payload, heard.position


def resume_item(session: SessionState) -> tuple[MixItem, float] | None:
    """Where a new run picks up what stopped: at the song picked by hand if
    one was still to fade in, else where the listener was."""
    st = session.state
    if st.mix is not None and st.mix.picked is not None:
        return st.mix.picked, st.mix.picked.start
    return heard_item(session, st.clock.resume_offset)


# ── Starting a run ─────────────────────────────────────────────────────────


async def restart(
    session: SessionState, item: MixItem, position: float, begins: bool = False
) -> dict | None:
    """A new mix from `item` at `position`, dispatched to the session's
    devices - what a seek, a skip or a resume is with transitions on.
    Returns an error body if the device refused, None when it plays. Refused,
    the session is paused there, for /resume to try again.

    `begins`: the song starts, even if it is the one that played. Another song
    always does.

    Must be called holding session.play_lock."""
    st = session.state
    target = st.active_delivery
    old = st.mix
    mix = new_mix(session, item, position)
    fmt = mix_output_format(session, target, st.current_output_format)
    st.mix = mix
    if begins or st.current_track is None or st.current_track.id != item.payload.id:
        st.begin_song()
    st.current_track = item.payload
    st.current_track_gain = item_gain(item)
    _follow_queue(session, item)
    st.current_output_format = fmt
    st.is_streaming = True
    st.track_ended = False
    st.clock.start(0.0)
    mix.start()
    if old is not None:
        old.stop()
    if target is not None:
        track: Track = item.payload
        # The device leaves what /play last gave it, so the same /play again
        # is no repeat.
        st.last_dispatch_key = None
        try:
            await target.play(*dispatch_args(session, track, fmt))
        except Exception as e:
            logger.exception("[mix] Delivery error")
            error = delivery_error_response(e, target)
            mix.stop()
            _load_paused(session, item, position)
            await session.event_bus.broadcast(build_status_dict(session, delivery_error=error))
            return error
        start_position_sync(session, target)
    asyncio.create_task(follow(session, mix))
    logger.info(f"[mix] ▶ {item.name} from {position:.1f}s")
    await session.event_bus.broadcast(build_status_dict(session))
    return None


def _load_paused(session: SessionState, item: MixItem, position: float) -> None:
    """A run for the next /resume to start. A mix's clock counts stream time,
    frozen at the run's start."""
    st = session.state
    st.mix = new_mix(session, item, position)
    st.clock.start(0.0)
    st.clock.pause(0.0)


def can_fade(session: SessionState, target: BaseDelivery | DeliveryManager | None) -> bool:
    """Whether what is playing on `target` is a run a picked song could fade
    into."""
    st = session.state
    return (
        st.mix is not None
        and st.preview is None
        and st.radio_info is None
        and st.is_streaming
        and not st.clock.is_paused
        and target is not None
        and _devices(target) == _devices(st.active_delivery)
    )


def _devices(target: BaseDelivery | DeliveryManager | None) -> set[tuple[type, str]]:
    return {(type(d), d.target) for d in active_deliveries(target)}


def fade_to(session: SessionState, item: MixItem) -> bool:
    """Has a song picked by hand fade in within the running stream, which is
    heard a lead later (MixEngine.fade_to()). Until then the old song stays
    the current one - follow() moves on when the ear does - and only the
    queue stands at the picked one. False when it has to be a new run, as
    for the song heard: picking that is starting it over.

    Must be called holding session.play_lock, the queue already set."""
    st = session.state
    seconds = st.transitions.skip_seconds if st.transitions is not None else None
    if seconds is None or st.mix is None:
        return False
    if st.current_track is not None and st.current_track.id == item.song_id:
        return False
    if st.mix.settings != planner_settings(st.transitions):
        return False  # a run keeps the settings it started with
    if not st.mix.fade_to(item, seconds, st.clock.elapsed(), st.transitions.skip_beatmix):
        return False
    _follow_queue(session, item)
    logger.info(f"[mix] {item.name} picked, fading in")
    return True


def dispatch_args(
    session: SessionState, track: Track, fmt: OutputFormat
) -> tuple[str, str, str, str | None, float | None, str, str]:
    """What target.play() is handed for a mix. The title is the first
    song's; the length is unknown (None), since the stream goes on."""
    return (
        stream_url(session.stream_key, fmt.content_type),
        track.title,
        track.artist,
        session.media.get_cover_art_url(track.cover_art_id, internal=True),
        None,
        track.album,
        fmt.content_type,
    )


async def resume(session: SessionState) -> dict:
    """/resume with transitions on: a new mix from where the pause was."""
    at = resume_item(session)
    if at is None:
        return {"paused": False}
    item, position = at
    error = await restart(session, item, position)
    return error or {"paused": False}


async def seek(session: SessionState, position: float) -> dict:
    """/seek with transitions on: a new mix from the same song, elsewhere.
    Nothing in a preview, which is excerpts, nor once another song is picked:
    this one is on its way out."""
    st = session.state
    if st.preview is not None or (st.mix is not None and st.mix.picked is not None):
        return {"position": compute_position(session)}
    at = heard_item(
        session, st.clock.elapsed() if not st.clock.is_paused else st.clock.resume_offset
    )
    if at is None:
        return {"position": position}
    item, _ = at
    position = max(0.0, min(position, item.duration or position))
    if st.clock.is_paused:
        # Paused stays paused: the new run starts with the next /resume.
        old = st.mix
        _load_paused(session, item, position)
        if old is not None:
            old.stop()
        await session.event_bus.broadcast(build_status_dict(session))
        return {"position": position}
    error = await restart(session, item, position)
    return error or {"position": position}


async def skip_to(session: SessionState, queue_index: int) -> bool:
    """A skip from inside connect with transitions on: a new mix from that
    song, heard at once. Only a song picked from its menu is mixed in."""
    found = await next_queued(session, queue_index, "Party skip")
    if found is None:
        return False
    queue_index, track = found
    item = mix_item(session, track, queue_index)
    return await restart(session, item, 0.0, begins=True) is None


def heard_index(session: SessionState) -> int | None:
    """Where in the queue the song heard is. Not queue_index while another
    one waits to fade in, which that stands at already; None if the song is
    not in the queue any more."""
    st = session.state
    if st.mix is None or st.mix.picked is None or st.current_track is None:
        return st.queue_index
    return locate(st.queue, MixItem(st.current_track.id, max(st.queue_index - 1, 0)))


def settled_places(session: SessionState) -> tuple[int, list[int]]:
    """The queue positions of the song heard and of those after it that can no
    longer change. Asked of the mix: queue_index moves on only once follow() wakes up, and the next
    song is not always one further (see MixEngine.settled())."""
    st = session.state

    def find(item: MixItem, start: int) -> int | None:
        places = range(start, len(st.queue))
        return next((p for p in places if st.queue[p] == item.song_id), None)

    playing, settled = st.queue_index, []
    items = settled_items(session)
    if not items:
        return playing, settled
    start = st.queue_index
    if (heard := find(items[0], start)) is not None:
        playing = heard
        start = heard + 1
    for before, item in pairwise(items):
        # Under repeat-one it is the same one again. One not found ahead is
        # where the queue starts over.
        if item is not before and (place := find(item, start)) is not None:
            settled.append(place)
            start = place + 1
    return playing, settled


def settled_range(session: SessionState) -> tuple[int, int]:
    """The queue positions of the song heard and of the last one settled; the
    same one while nothing after it is."""
    playing, settled = settled_places(session)
    return playing, max([playing, *settled])


def queue_changed(session: SessionState) -> None:
    # A preview's list is its own; the queue is for after it.
    if session.state.mix is not None and session.state.preview is None:
        session.state.mix.queue_changed()


def _follow_queue(session: SessionState, item: MixItem) -> None:
    """Moves queue_index to the song now heard - or, in a preview, which
    excerpt it is: the queue stays where the preview interrupted it."""
    st = session.state
    if st.preview is not None:
        st.preview.index = item.queue_index or 0
        return
    index = locate(st.queue, item)
    if index is not None:
        st.queue_index = index


# ── Previews ───────────────────────────────────────────────────────────────


async def start_preview(session: SessionState, entries: list[SongEntry], index: int) -> dict | None:
    """Previews `entries` on the session's speakers from entries[index] - a
    new run of excerpts (core/preview.py). A preview already playing is
    replaced but keeps what it interrupted. Returns an error body if the
    device refused, None when it plays.

    Must be called holding session.play_lock."""
    st = session.state
    if st.active_delivery is None:
        return {"error": "Not casting"}

    async def url_fn(item: MixItem) -> str | None:
        return await _source_url(session, item)

    async def item_fn(entry: SongEntry) -> MixItem:
        track = await resolve_track(session, entry.id, "Preview")
        if track is None:
            raise LookupError(f"Song {entry.id} not found")
        return MixItem(
            song_id=track.id,
            queue_index=entry.queue_index,
            gain=entry.gain,
            measure=entry.measure,
            duration=float(track.duration or entry.duration),
            album_id=entry.album_id,
            disc=entry.disc,
            track=entry.track,
            bpm=entry.bpm,
            payload=track,
            label=song_label(track.artist, track.title),
        )

    songs = preview.PreviewSongs(entries, url_fn, item_fn=item_fn)
    try:
        first = await songs.item(index)
    except LookupError as e:
        return {"error": str(e)}
    if first is None:
        return {"error": "No such song"}
    if st.preview is None:
        track, gain, position = st.current_track, st.current_track_gain, compute_position(session)
        if st.mix is not None and st.mix.picked is not None:
            # The queue has left the song still heard.
            picked = st.mix.picked
            track, gain, position = picked.payload, item_gain(picked), picked.start
        st.preview = preview.CastPreview(
            songs=songs,
            index=index,
            resume_track=track,
            resume_gain=gain,
            resume_format=st.current_output_format,
            resume_position=position,
            resume_mixed=st.mix is not None,
            resume_listen=st.listen if track is st.current_track else CastListen(),
        )
    else:
        st.preview.songs, st.preview.index = songs, index
    if st.radio_info is not None:
        session.stop_radio_metadata_watch()
        await session.stop_radio_relay()
        st.radio_info = None
    error = await restart(session, first, first.start)
    if error is not None:
        await end_preview(session, silence=False)
    return error


async def end_preview(session: SessionState, silence: bool) -> None:
    """Ends the preview: the queue's song is back where the preview
    interrupted it, paused - the same state a paused /play leaves, which
    /resume dispatches from. `silence`: the speaker is still playing the
    preview and has to be stopped; at its natural end it already has.

    Must be called holding session.play_lock."""
    st = session.state
    running, st.preview = st.preview, None
    if running is None:
        return
    target = st.active_delivery
    if silence and target is not None:
        try:
            await target.pause()
        except Exception:
            logger.exception("[mix] Pausing the preview failed")
    old = st.mix
    track = running.resume_track
    st.current_track = track
    st.listen = running.resume_listen
    st.current_track_gain = running.resume_gain
    st.current_output_format = running.resume_format
    st.track_ended = False
    st.is_streaming = track is not None
    position = running.resume_position
    if track is not None and running.resume_mixed:
        item = mix_item(session, track, st.queue_index, running.resume_gain)
        _load_paused(session, item, position)
        asyncio.create_task(follow(session, st.mix))
    else:
        st.mix = None
        st.clock.start(position)
        st.clock.pause(position)
    if old is not None:
        old.stop()
    await session.event_bus.broadcast(build_status_dict(session))
