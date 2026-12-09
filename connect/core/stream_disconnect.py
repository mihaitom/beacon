"""core/stream_disconnect.py — telling a cast device that dropped its stream
from one that is only reconnecting.

routes/stream.py calls capture_disconnect_snapshot() when a GET /stream
connection is cancelled and hands it to mark_disconnected_if_not_reconnected(),
which marks the session interrupted only if nothing reconnects in time.
resume_after_interruption() is the way back, when someone asks for it.
"""

import asyncio
import logging
import time
from dataclasses import dataclass

from . import mix_cast
from .cast_position import start_position_sync
from .loop_health import peak_lag
from .session import (
    SessionState,
    build_status_dict,
    current_reconnect_args,
    mark_interrupted,
)
from .state import StreamConnection

# routes/stream.py's logger: the drop belongs to that connection's story.
logger = logging.getLogger("connect.stream")


# How long to wait, after a device closes its GET /stream connection mid-
# track, for a fresh connection to pick the same track back up before
# concluding it isn't going to — see
# mark_disconnected_if_not_reconnected()'s own docstring. Long enough that
# an ordinary quick reconnect blip (buffer management, a momentary WiFi
# hiccup, a Sonos re-doing SSDP discovery before it re-requests the stream —
# "easily a second or more" on its own per resync_position_once()'s
# comment) doesn't falsely trip this; short enough that a genuinely dead
# stream doesn't sit is_streaming=True for long once nothing's actually
# flowing. 5s (the original value) turned out too tight in practice —
# observed live 2026-08-22 firing on reconnects that either hadn't finished
# yet or would have landed a few seconds later. A false trip is no longer
# the permanent, self-worsening problem it used to be (routes/stream.py's
# _on_first_audio() revives is_streaming once real audio actually
# resumes), so erring wide here costs a few extra seconds of "not
# streaming" being displayed at worst, not a stuck session.
STREAM_DISCONNECT_GRACE_SECONDS = 10.0


@dataclass(frozen=True)
class DisconnectSnapshot:
    """What one /stream connection looked like the instant it was cancelled.

    Diagnostic instrumentation for the recurring, non-reproducible cast
    drops (beacon-dev 2026-08-22 02:06 — one log line and no way to tell
    what had actually gone wrong; the same track replayed cleanly hours
    later). Every field separates one candidate explanation from another,
    so the *next* occurrence is evidence rather than another guess:

    - `blocked_for` — how long the connection sat inside a single handoff.
      A large value means the device had stopped reading well before it
      dropped (its buffer was full, i.e. TCP backpressure was doing the
      throttling), rather than the connection dying while audio flowed.
    - `bytes_delivered` over `wall` — this connection's real production
      rate. With pacing working (core/streamer.py's _READRATE_ARGS) wall
      time tracks the played position closely; a large gap means pacing
      has regressed again.
    - `loop_lag_*` — worst event-loop stall recently (core/loop_health.py).
      Non-trivial values mean *this process* starved the socket and the
      device dropped as a consequence, which is an entirely different bug
      from a flaky speaker or network.

    Captured at cancellation but deliberately *not* logged there — see
    capture_disconnect_snapshot() for why.
    """

    label: str
    duration: int
    position: float
    blocked_for: float
    bytes_delivered: int
    wall: float
    loop_lag_30s: float
    loop_lag_120s: float

    def describe(self) -> str:
        return (
            f"{self.label} ({self.duration}s) | position={self.position:.1f}s "
            f"blocked_for={self.blocked_for:.2f}s "
            f"delivered={self.bytes_delivered}B over wall={self.wall:.1f}s "
            f"loop_lag_30s={self.loop_lag_30s:.2f}s "
            f"loop_lag_120s={self.loop_lag_120s:.2f}s"
        )


def capture_disconnect_snapshot(
    session: SessionState, track, conn: StreamConnection
) -> DisconnectSnapshot:
    """Freeze the numbers above at the moment of cancellation.

    They have to be read here rather than after the grace period, because
    every one of them is about the instant the connection died — but they
    must not be *logged* here: at this point it is genuinely unknowable
    whether this was a device dropping out or one of our own /pause,
    /stop, /seek or /play handlers closing the connection on purpose. The
    connection count still includes this connection (its `finally` hasn't
    run yet) and clock.is_paused may not be set yet either, so an
    immediate log line reads "device dropped" for an ordinary pause —
    observed doing exactly that on beacon-dev 2026-08-22 09:31, which
    would bury the rare real event this exists to catch.

    mark_disconnected_if_not_reconnected() already answers that question
    correctly, just ten seconds later, so the snapshot rides along and is
    logged only once that call has concluded it really was a drop.
    """
    now = time.monotonic()
    return DisconnectSnapshot(
        label=f"{track.artist} — {track.title}",
        duration=track.duration,
        position=session.state.clock.elapsed(),
        blocked_for=now - conn.last_handoff,
        bytes_delivered=conn.bytes_delivered,
        wall=now - conn.first_byte_at if conn.first_byte_at is not None else 0.0,
        loop_lag_30s=peak_lag(30.0),
        loop_lag_120s=peak_lag(120.0),
    )


async def mark_disconnected_if_not_reconnected(
    session: SessionState,
    my_generation: int,
    snapshot: DisconnectSnapshot | None = None,
) -> None:
    """A device closing its GET /stream connection mid-track is usually just
    a brief reconnect blip — it typically reopens the same URL again within
    a second or two, and is_streaming should stay True through that gap so
    the position-resync loop and every client watching this session don't
    flicker to "stopped" for a connection that's about to resume completely
    normally. That's the whole reason routes/stream.py's
    stream_with_completion()'s CancelledError handler doesn't clear
    is_streaming itself.

    But if nothing reopens it at all — observed live 2026-08-21: a Sonos
    speaker dropping mid-track (13 minutes into a 76-minute compilation)
    and never reconnecting — is_streaming stayed True forever, and the
    position-resync loop (core/cast_position.py) kept polling the now-silent
    device, which correctly reports position 0 once its transport has
    nothing left to play. Nothing told the resync loop that "streaming"
    wasn't actually true anymore, so it misread that persisting, ever-
    growing gap as one genuine external rewind after another (the same
    ambiguity resync_position_once()'s own near-track-end guard already
    covers, just from a different cause — a stream that plain died instead
    of one that finished on schedule): position_offset ratcheted more
    negative every single 8s resync tick, indefinitely, while the frontend
    looped near 0:00 with no audio.

    Runs as an independent task (see stream_with_completion()'s call site)
    so the CancelledError that spawned it doesn't get to cancel this too.
    Checks active_stream_connections (a *live count*, not a single "most
    recent connection" marker) rather than anything identifying this one
    connection specifically — multi-target casting can have more than one
    GET /stream connection open for the same session at once (e.g.
    Chromecast + DLNA), each dropping and reconnecting independently, so
    "did *a* connection reappear" is the wrong question; "is *anything*
    still connected" is what actually matters for a session-wide flag like
    is_streaming. A no-op once another connection is (still or again) open,
    a new /play/seek/resume has superseded this track, the track finished
    normally, or the track is legitimately paused — a device that drops its
    HTTP connection on pause rather than idling the open socket (some DLNA
    renderers do this) isn't dead, it's just paused, and isn't expected to
    reconnect until /resume asks it to.

    `snapshot` is the caller's frozen view of the connection at the instant
    it was cancelled (see capture_disconnect_snapshot()). It is logged only
    on the branch below that has actually concluded this was a real drop,
    which is the whole reason it is carried here instead of being logged at
    the cancellation site.
    """
    await asyncio.sleep(STREAM_DISCONNECT_GRACE_SECONDS)
    st = session.state
    if (
        st.clock.play_generation == my_generation
        and st.active_stream_connections == 0
        and st.is_streaming
        and not st.clock.is_paused
    ):
        detail = f" | {snapshot.describe()}" if snapshot else ""
        # error, not warning: playback the user asked for has stopped and
        # nothing about it was requested. Recovery below may well paper over
        # it, which is exactly why the log must still say plainly that it
        # happened - a silent auto-recovery would hide the one event worth
        # investigating.
        logger.error(
            f"[stream] Cast device dropped its connection and did not come back "
            f"within {STREAM_DISCONNECT_GRACE_SECONDS:.0f}s{detail}"
        )
        # Everything this conclusion implies — freezing the position, the
        # clock and the interrupted broadcast, in that order and for the
        # reasons spelled out there — lives in core/session.py, because
        # delivery/airplay.py reaches the same conclusion by an entirely
        # different route and must not reimplement it.
        await mark_interrupted(session)


async def resume_after_interruption(session: SessionState) -> bool:
    """Re-dispatch the current track to the same target, from where the
    clock got to.

    The device stopped without anything asking it to, and beacon's only
    reaction so far was to mark the session not-streaming and go quiet - the
    music simply ended and stayed ended. Whatever makes these speakers stop
    has resisted a full day of investigation (see
    docs/investigations/casting/mid-track-drop/symptom-and-ruled-out-theories.md; the cause
    is outside this codebase), so the useful thing left to do is to stop
    letting it end the session.

    Called only when someone asks for it - the toast the interrupted
    broadcast raises in the frontend. Returns True if a fresh stream was
    dispatched.

    Resumes from the position the clock was frozen at when the drop was
    declared (mark_disconnected_if_not_reconnected() pauses it there, the
    same way /pause does) rather than wherever elapsed() has drifted to by
    now - elapsed() has no notion of is_streaming and keeps advancing with
    real time regardless, so reading it fresh here would seek an interruption
    resumed minutes later past the track's own end, same class of bug
    seek_to()'s and resume()'s own comments describe for a fresh stream's
    start_position. clock.resume() is the same path a real /resume takes:
    it un-pauses, bumps play_generation (which is what retires the resync
    task belonging to the connection that just died), and re-zeroes
    track_start_position - all three needed for the reconnect below to
    calibrate correctly, not just the position number itself.
    """
    st = session.state
    if not st.active_delivery or st.current_track is None:
        return False

    if st.mix is not None:
        at = mix_cast.heard_item(session, st.clock.resume_offset)
        if at is None:
            return False
        logger.info(f"[stream] Resuming the mix after an interruption from {at[1]:.1f}s")
        return await mix_cast.restart(session, *at) is None

    if st.clock.is_paused:
        st.clock.resume()
    else:
        # Defensive fallback - shouldn't be reachable since the only path
        # that sets interrupted=True (above) always pauses the clock first,
        # but a duration clamp here costs nothing and keeps this function
        # safe to call against whatever state it's actually handed.
        position = min(st.clock.elapsed(), float(st.current_track.duration))
        st.clock.seek_to(position)
    position = st.clock.resume_offset
    logger.info(f"[stream] Resuming after an interruption from {position:.1f}s")
    try:
        await st.active_delivery.play(*current_reconnect_args(session))
    except Exception:
        logger.exception("[stream] Resume-after-interruption failed")
        return False

    start_position_sync(session, st.active_delivery)
    st.is_streaming = True
    await session.event_bus.broadcast(build_status_dict(session))
    return True
