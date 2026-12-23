"""core/loudness.py - measuring how loud a song is, for the songs that come
without ReplayGain: Deezer previews and songs from an external source.

Measured the way ReplayGain 2.0 scanners do it (ITU-R BS.1770: K-weighted,
gated over 400 ms blocks) and handed back as a ReplayGain track gain
against the same -18 LUFS reference, so a measured song and a tagged one
end up equally loud. Done in numpy rather than with ffmpeg's ebur128
filter, which the bundled ffmpeg does not contain.

Results are kept in memory, by song id: the audio behind a Deezer id or an
external source's `ext:` id (a hash of its address) does not change, and
measuring a whole song means downloading it.
"""

import asyncio
import logging
from collections import OrderedDict
from concurrent.futures import ThreadPoolExecutor

import numpy as np

from media.base import ReplayGain

from . import client_cert, external_source, import_songs, previews
from .ffmpeg import FFMPEG_BIN

logger = logging.getLogger("connect.loudness")

# ReplayGain 2.0's reference loudness, the same one media/jellyfin.py's
# LUFS fallback converts against.
REFERENCE_LUFS = -18.0

# BS.1770's K-weighting filter coefficients are specified at 48 kHz.
_RATE = 48000
_CHANNELS = 2
_FRAME_BYTES = 2 * _CHANNELS
# Energy is gathered per 100 ms; four of them make a 400 ms gating block,
# which steps by 100 ms (75% overlap) exactly as the standard has it.
_STEP = _RATE // 10
_BLOCK_STEPS = 4
_ABSOLUTE_GATE_LUFS = -70.0
_RELATIVE_GATE_LU = -10.0
# The K-weighting filter as an FIR: its impulse response has decayed to
# nothing long before this (the 38 Hz high-pass rings for ~50 ms).
_TAPS = 8192
# Seconds of audio filtered per FFT, a whole number of 100 ms steps.
_CHUNK_FRAMES = _STEP * 100

# See _windows().
_WHOLE_SECONDS = 240.0
_WINDOWS = 12
_WINDOW_SECONDS = 10.0
# Per stretch decoded.
_DECODE_TIMEOUT_SECONDS = 30.0
_CACHE_SIZE = 2000

# Its own thread rather than asyncio.to_thread()'s shared pool: that one
# also runs every blocking speaker call, and while device discovery filled
# it a 1 s measurement took 7 (measured) - long enough for a song to start
# before its level was known.
_executor = ThreadPoolExecutor(max_workers=1, thread_name_prefix="loudness")


async def _in_thread(fn, *args):
    return await asyncio.get_running_loop().run_in_executor(_executor, fn, *args)


_cache: OrderedDict[str, ReplayGain] = OrderedDict()
_pending: dict[str, asyncio.Task] = {}


def _biquad(b: tuple, a: tuple, x: np.ndarray) -> np.ndarray:
    y = np.zeros(len(x))
    x1 = x2 = y1 = y2 = 0.0
    for i, xi in enumerate(x):
        y[i] = b[0] * xi + b[1] * x1 + b[2] * x2 - a[1] * y1 - a[2] * y2
        x2, x1 = x1, xi
        y2, y1 = y1, y[i]
    return y


def _k_weighting(taps: int) -> np.ndarray:
    """Impulse response of BS.1770's two stages at 48 kHz: the high shelf
    that models the head, then the RLB high-pass."""
    impulse = np.zeros(taps)
    impulse[0] = 1.0
    shelf = _biquad(
        (1.53512485958697, -2.69169618940638, 1.19839281085285),
        (1.0, -1.69065929318241, 0.73248077421585),
        impulse,
    )
    return _biquad((1.0, -2.0, 1.0), (1.0, -1.99004745483398, 0.99007225036621), shelf)


class _Meter:
    """Feeds decoded PCM through the K-weighting and gathers the energy of
    every 100 ms step, plus the sample peak."""

    def __init__(self) -> None:
        self._fft_size = 1 << int(np.ceil(np.log2(_CHUNK_FRAMES + _TAPS - 1)))
        self._kernel = np.fft.rfft(_k_weighting(_TAPS), self._fft_size)
        self._tail = np.zeros((_TAPS - 1, _CHANNELS))
        self._pending = np.zeros((0, _CHANNELS), dtype=np.float32)
        # A pipe read ends wherever it ends, frames cut in half included.
        self._partial = b""
        self.steps: list[np.ndarray] = []
        self.peak = 0.0

    def feed(self, pcm: bytes) -> None:
        pcm = self._partial + pcm
        usable = len(pcm) - len(pcm) % _FRAME_BYTES
        self._partial = pcm[usable:]
        x = np.frombuffer(memoryview(pcm)[:usable], dtype="<i2").reshape(-1, _CHANNELS)
        x = x.astype(np.float32) / 32768.0
        if x.size:
            self.peak = max(self.peak, float(np.abs(x).max()))
        self._pending = np.concatenate([self._pending, x])
        while len(self._pending) >= _CHUNK_FRAMES:
            self._filter(self._pending[:_CHUNK_FRAMES])
            self._pending = self._pending[_CHUNK_FRAMES:]

    def finish(self) -> None:
        whole = len(self._pending) - len(self._pending) % _STEP
        if whole:
            self._filter(self._pending[:whole])
        self._pending = self._pending[:0]

    def _filter(self, x: np.ndarray) -> None:
        n = len(x)
        y = np.fft.irfft(np.fft.rfft(x, self._fft_size, axis=0) * self._kernel[:, None], axis=0)
        y = y[: n + _TAPS - 1]
        y[: _TAPS - 1] += self._tail
        self._tail = y[n:].copy()
        # Per step, the mean square of each channel, summed over channels
        # (both weighted 1 in BS.1770).
        energy = (y[:n] ** 2).reshape(-1, _STEP, _CHANNELS).mean(axis=1).sum(axis=1)
        self.steps.append(energy)


def integrated_loudness(steps: np.ndarray) -> float | None:
    """BS.1770's gated loudness in LUFS from the energy of each 100 ms
    step, or None for a song too short or too quiet to have any."""
    if len(steps) < _BLOCK_STEPS:
        return None
    blocks = np.convolve(steps, np.ones(_BLOCK_STEPS) / _BLOCK_STEPS, mode="valid")
    with np.errstate(divide="ignore"):
        loudness = -0.691 + 10 * np.log10(blocks)
    above = blocks[loudness > _ABSOLUTE_GATE_LUFS]
    if not len(above):
        return None
    relative = -0.691 + 10 * np.log10(above.mean()) + _RELATIVE_GATE_LU
    gated = blocks[loudness > max(relative, _ABSOLUTE_GATE_LUFS)]
    return float(-0.691 + 10 * np.log10(gated.mean()))


def _decode_cmd(url: str, start: float, length: float) -> list[str]:
    return [
        FFMPEG_BIN,
        "-hide_banner",
        "-loglevel",
        "error",
        *client_cert.ffmpeg_args(url),
        # Before -i: ffmpeg seeks in the input (a range request over http)
        # rather than decoding its way there.
        "-ss",
        f"{start:.3f}",
        "-t",
        f"{length:.3f}",
        "-i",
        url,
        "-vn",
        # A mono file is measured as both channels, about 3 dB louder than
        # BS.1770 counts it - rare enough in music to leave.
        "-ac",
        str(_CHANNELS),
        "-ar",
        str(_RATE),
        "-f",
        "s16le",
        "pipe:1",
    ]


def _windows(duration: float) -> list[tuple[float, float]]:
    """(start, length) of the stretches measured. A song up to
    _WHOLE_SECONDS long is decoded whole. A longer one - a DJ set from an
    external source runs over an hour, 12 s of decoding measured for 49
    minutes - is measured from _WINDOWS stretches spread evenly over it,
    which costs the same however long it is. Without a known length, its
    first _WHOLE_SECONDS."""
    if duration <= _WHOLE_SECONDS:
        # Not cut at `duration`: the length a source states can be short.
        return [(0.0, _WHOLE_SECONDS)]
    spacing = (duration - _WINDOW_SECONDS) / _WINDOWS
    return [(spacing * (i + 0.5), _WINDOW_SECONDS) for i in range(_WINDOWS)]


async def _decode_into(meter: "_Meter", url: str, start: float, length: float) -> bool:
    proc = await asyncio.create_subprocess_exec(
        *_decode_cmd(url, start, length),
        stdin=asyncio.subprocess.DEVNULL,
        stdout=asyncio.subprocess.PIPE,
        stderr=asyncio.subprocess.DEVNULL,
    )
    assert proc.stdout is not None
    try:
        while chunk := await proc.stdout.read(1 << 20):
            # Off the event loop: the mix engine renders on it.
            await _in_thread(meter.feed, chunk)
        await proc.wait()
    finally:
        if proc.returncode is None:
            proc.kill()
            await proc.wait()
    meter.finish()
    return proc.returncode == 0


async def _measure(song_id: str, url: str, duration: float = 0.0) -> ReplayGain | None:
    steps: list[np.ndarray] = []
    peak = 0.0
    try:
        for start, length in _windows(duration):
            # A meter per stretch: the filter must not run on across a jump.
            meter = _Meter()
            ok = await asyncio.wait_for(
                _decode_into(meter, url, start, length), _DECODE_TIMEOUT_SECONDS
            )
            if not ok:
                logger.info(f"[loudness] Could not decode {song_id}")
                return None
            steps.extend(meter.steps)
            peak = max(peak, meter.peak)
    except FileNotFoundError:
        logger.warning("[loudness] ffmpeg not found")
        return None
    except TimeoutError:
        logger.warning(f"[loudness] Decoding {song_id} timed out")
        return None
    lufs = integrated_loudness(np.concatenate(steps)) if steps else None
    if lufs is None:
        return None
    gain = ReplayGain(track_gain=round(REFERENCE_LUFS - lufs, 2), track_peak=round(peak, 6))
    logger.debug(f"[loudness] {song_id}: {lufs:.1f} LUFS, gain {gain.track_gain:+.1f} dB")
    return gain


async def _duration(song_id: str) -> float:
    """Seconds, 0 when unknown. A Deezer preview is short enough either way."""
    if not external_source.is_external_id(song_id):
        return 0.0
    try:
        track = await _in_thread(external_source.get_track, song_id)
    except KeyError:
        return 0.0
    return float(track.duration or 0)


def measurable(song_id: str | None) -> bool:
    """Whether `song_id` is one of the songs measured here."""
    return (
        previews.is_preview_id(song_id)
        or external_source.is_external_id(song_id)
        or import_songs.is_import_id(song_id)
    )


async def _source_url(song_id: str) -> str | None:
    if previews.is_preview_id(song_id):
        return await previews.stream_url(song_id)
    if import_songs.is_import_id(song_id):
        # Only a session knows it, and that is asked where it plays.
        return None
    try:
        return await _in_thread(external_source.get_stream_url, song_id)
    except KeyError:
        return None


def cached(song_id: str) -> ReplayGain | None:
    """The measurement of `song_id` if there is one already."""
    gain = _cache.get(song_id)
    if gain is not None:
        _cache.move_to_end(song_id)
    return gain


async def measure(song_id: str, url: str | None = None) -> ReplayGain | None:
    """`song_id`'s loudness as a ReplayGain track gain and peak, measured
    once and remembered; None when it cannot be. `url` saves looking up the
    audio again where the caller has it. Two callers asking at once share
    one measurement."""
    if not measurable(song_id):
        return None
    hit = cached(song_id)
    if hit is not None:
        return hit
    task = _pending.get(song_id)
    if task is None:

        async def run() -> ReplayGain | None:
            source = url or await _source_url(song_id)
            if not source:
                return None
            return await _measure(song_id, source, await _duration(song_id))

        task = asyncio.create_task(run())
        _pending[song_id] = task
        task.add_done_callback(lambda _t: _pending.pop(song_id, None))
    gain = await asyncio.shield(task)
    if gain is not None:
        _cache[song_id] = gain
        _cache.move_to_end(song_id)
        while len(_cache) > _CACHE_SIZE:
            _cache.popitem(last=False)
    return gain
