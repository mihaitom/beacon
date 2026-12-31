"""delivery/base.py — BaseDelivery abstract class"""

import logging
from abc import ABC, abstractmethod
from collections.abc import Awaitable, Callable
from dataclasses import dataclass

logger = logging.getLogger("delivery")

# The query parameter naming the target on a /stream URL connect fetches
# itself on that target's behalf (AirPlay): every such request comes from
# connect's own address, so the address cannot say which target it is for.
# A parameter rather than a header, because on some paths pyatv fetches the
# URL itself and sends no header of ours.
STREAM_SENDER_PARAM = "sender"


@dataclass(frozen=True)
class PlaybackFailure:
    """What a delivery hands to BaseDelivery.on_playback_error."""

    delivery: "BaseDelivery"
    error: BaseException
    # Whether audio had already reached the device: a track cut off part-way,
    # which the listener can pick up again, rather than one that never began.
    interrupted: bool


class BaseDelivery(ABC):
    # Fixed startup-buffering delay (seconds) between the wall-clock position
    # tracked by the server and what's actually audible on the device. For a
    # protocol that can neither report a position nor have one derived for
    # it — no delivery here is in that position any more (AirPlay was the
    # last, see AirPlayDelivery.get_position()), but the mechanism stays as
    # the honest fallback for one that turns out to be.
    FIXED_OFFSET: float = 0.0

    # True if get_position() answers with something worth calibrating
    # against. Every delivery but AirPlay reads that off the device, which
    # is the real thing; AirPlay's is worked out from what it has pushed
    # and stays an approximation the device never confirms (see
    # AirPlayDelivery.get_position()). Both are better than a constant,
    # which is all this flag claims.
    SUPPORTS_POSITION: bool = False
    # How coarse get_position() is, in seconds: 1.0 where the protocol only
    # tells whole ones, cut off rather than rounded.
    POSITION_STEP: float = 0.0

    # The address this target fetches /stream from, as play() last resolved
    # it - how the stream diagnostics tell apart the connections of several
    # targets cast to at once (core/stream_diagnostics.py). None before the
    # first play(), and for AirPlay, which connect fetches for itself and
    # names in STREAM_SENDER_PARAM instead.
    stream_peer: str | None = None

    # Highest sample rate (Hz) / bit depth this device class is known to
    # accept for a stream-copied or lossless-reencoded source — read by
    # core/state.py's audio_capability_limits() and enforced in
    # core/streamer.py's resolve_output_format(). None means no known
    # limit: a high-res source is left untouched, same as before either
    # attribute existed. See each subclass for where its own number comes
    # from; this base default deliberately assumes nothing; a delivery
    # nobody has ever hit this class of failure with (AirPlay, DLNA, ...)
    # gets whatever the subclass declares, not a guess made here.
    MAX_SAMPLE_RATE_HZ: int | None = None
    MAX_BIT_DEPTH: int | None = None
    # How many channels this device class can actually decode. Same rule and
    # same enforcement as the two above, and it earns its own attribute for
    # the same reason they do: a surround source reaches a stereo-only
    # renderer as silence, not as an error.
    MAX_CHANNELS: int | None = None

    # Which audio codecs this device class actually plays — read by
    # core/state.py's playable_codecs() and enforced in
    # core/streamer.py's resolve_output_format(), which uses it for both
    # halves of the same question: whether a source can be handed over
    # untouched (the copy tier), and which encoder the listener's quality
    # ceiling may use for a device that can't decode the one they picked.
    #
    # Unlike MAX_SAMPLE_RATE_HZ above, there is no "unknown" value here.
    # A rate nobody declared is a rate nothing is judged against and the
    # source is left alone, which is harmless; a *codec* nobody declared
    # would have to mean either "everything" or "nothing", and both are
    # wrong. So this base default is the assumption the streamer made for
    # every target before the attribute existed — mp3/aac/flac/vorbis are
    # exactly what _COPY_MUXER_FOR_CODEC hands over as-is, plus the flac
    # its lossless tier re-encodes into — and each subclass states its own.
    #
    # Only codecs the streamer ever has to decide about are listed: what it
    # can copy, what it re-encodes lossless sources into, and the three
    # lossy encoders a quality ceiling can name. A device playing WMA or
    # AIFF is true and irrelevant — nothing here ever produces one.
    PLAYABLE_CODECS: frozenset[str] = frozenset({"mp3", "aac", "flac", "vorbis"})

    # Whether this kind of device plays a FLAC stream that never ends - what
    # a mix with transitions is (core/mix_engine.py). Declared per class
    # only once measured, so until then a lossless mix goes out lossy
    # (core/streamer.py's resolve_mix_format()).
    CONTINUOUS_FLAC_OK: bool = False

    def __init__(self, target: str):
        self.target = target
        # Called when a delivery discovers by itself that playback has
        # failed, with a PlaybackFailure saying how. The one and only
        # way back into the session from here: a delivery holds no
        # reference to one, and cannot be given one, because core/state.py
        # imports this package and the reverse would be circular.
        #
        # AirPlay needs it most, because of how it plays. Every other target
        # pulls GET /stream for the duration of the track, so a device going
        # away closes that connection and routes/stream.py notices without
        # anything being reported to it. AirPlay is pushed to, and once the
        # push fails there is nothing left holding a connection open for
        # anyone to notice the absence of. Chromecast uses it for one case of
        # its own: a stream refused only after play() stopped waiting for the
        # answer, when no GET /stream is ever opened to notice.
        #
        # Wired up in core/state.py's resolve_target(); left None for a
        # delivery built outside that path (tests, routes/devices.py's
        # one-shot stop), where there is no session to report to anyway.
        self.on_playback_error: Callable[[PlaybackFailure], Awaitable[None]] | None = None

    async def _report_playback_error(self, error: BaseException, interrupted: bool) -> None:
        """Tell the session its playback failed, if anyone is listening.

        No one is whenever this delivery wasn't built through
        core/state.py's resolve_target() — routes/devices.py constructs a
        throwaway instance just to stop a device, and there is no session
        behind that one to report to. A failure in the callback itself is
        logged and swallowed: whoever called this still has its own teardown
        to finish."""
        if self.on_playback_error is None:
            return
        try:
            await self.on_playback_error(PlaybackFailure(self, error, interrupted))
        except Exception:
            logger.exception(
                f"[{type(self).__name__}:{self.target}] Reporting playback error failed"
            )

    async def prepare(self) -> None:
        """Learns what this device can play before a format is chosen for
        it. Nothing for a class whose PLAYABLE_CODECS is a fixed answer;
        DLNA asks the renderer (delivery/dlna.py)."""

    @abstractmethod
    async def play(
        self,
        stream_url: str,
        title: str = "Connect",
        artist: str = "",
        album_art_url: str | None = None,
        duration: float | None = None,
        album: str = "",
        content_type: str = "audio/mpeg",
    ) -> None:
        """Start stream playback. `duration` (seconds) is None for radio/URL
        streams, which have no fixed length. `content_type` is the real
        MIME type of what `stream_url` will actually serve — see
        core/streamer.py's resolve_output_format() — so device-facing
        metadata (DIDL protocolInfo, Cast content_type) matches what's sent
        instead of always claiming audio/mpeg."""

    @abstractmethod
    async def stop(self) -> None:
        """Stop playback."""

    async def pause(self) -> None:
        """Pause playback (optional, default: no-op)."""

    async def resume(self) -> None:
        """Resume playback (optional, default: no-op)."""

    async def get_position(self) -> float | None:
        """Return the device's actual playback position in seconds, or None
        if the protocol doesn't expose one."""
        return None

    async def current_uri(self) -> str | None:
        """What the device says it is currently playing, or None if it can't
        say (no transport to ask, nothing playing, lookup failed).

        Exists so a caller can tell "this device is still playing the stream
        *I* gave it" from "somebody else owns this device now" — which
        matters because a speaker is shared far more widely than this
        process knows about: another session, another Beacon instance on the
        same host, or one on a different machine entirely. Only session
        housekeeping uses it (core/session.py's reap_once); anything the
        user actually asked for stops the device unconditionally."""
        return None

    async def get_volume(self) -> float | None:
        """Return the device's current volume (0-100), or None if the
        protocol doesn't expose one."""
        return None

    async def has_stopped(self) -> bool:
        """Whether the device says it has stopped, as opposed to playing,
        pausing or buffering. False where it cannot say. A stopped one
        reports 0:00 as its position, which looks like a rewind."""
        return False

    async def describe_transport(self) -> str | None:
        """A one-line account of the device's own playback state, for the
        log when its position jumps without anyone asking - or None when
        the protocol has nothing beyond the position to tell."""
        return None

    async def set_volume(self, volume: float) -> None:
        """Set the device's volume (0-100) (optional, default: no-op)."""

    def __repr__(self):
        return f"{self.__class__.__name__}({self.target})"
