"""ReplayGain for the songs connect moves on to by itself.

The app works out the gain for the song it starts (/play's `gain`). The
songs after it are started by connect - auto-advance, a party skip, a jump
from an app with no window open - and those need their own, worked out the
same way as the app's services/replayGain.ts does it.

A song that comes without ReplayGain - a Deezer preview, a song from an
external source - is measured instead (core/loudness.py). Its gain is then
two parts: the setting's own (the preamp) and the measured one, which is
added once the measurement is in.
"""

from typing import Literal

from media.base import ReplayGain, Track

from . import loudness

ReplayGainMode = Literal["off", "song", "album"]


def _factor(db: float) -> float | None:
    try:
        return 10 ** (db / 20)
    except OverflowError:
        return None


def multiplier(replay_gain: ReplayGain | None, mode: str, preamp_db: float = 0.0) -> float:
    """Linear amplitude multiplier (1 = no change) for a song under `mode`,
    raised by `preamp_db`. Falls back to the other of song/album gain when
    the preferred one is missing, and is held below the song's peak so it
    can't be pushed into clipping - all exactly as services/replayGain.ts
    does it."""
    if mode not in ("song", "album") or replay_gain is None:
        return 1.0
    rg = replay_gain
    if mode == "song":
        gain = rg.track_gain if rg.track_gain is not None else rg.album_gain
        peak = rg.track_peak if rg.track_peak is not None else rg.album_peak
    else:
        gain = rg.album_gain if rg.album_gain is not None else rg.track_gain
        peak = rg.album_peak if rg.album_peak is not None else rg.track_peak
    if gain is None:
        return 1.0
    factor = _factor(gain + preamp_db)
    if factor is None:
        return 1.0
    return min(factor, 1 / peak) if peak else factor


def with_loudness(gain: float, measured: ReplayGain | None) -> float:
    """`gain` - the preamp alone, for a song that had to be measured - with
    the measured loudness added, held below the measured peak."""
    if measured is None or measured.track_gain is None:
        return gain
    factor = _factor(measured.track_gain)
    if factor is None:
        return gain
    combined = gain * factor
    return min(combined, 1 / measured.track_peak) if measured.track_peak else combined


def needs_measuring(state, track: Track) -> bool:
    """Whether `track`'s gain waits on a measurement of its loudness: the
    app says so in its hint, or connect sees for itself a song without
    ReplayGain of the kind it measures."""
    hint = state.song_hints.get(track.id)
    if hint is not None:
        return bool(hint.get("measure"))
    return (
        state.replay_gain_mode in ("song", "album")
        and track.replay_gain is None
        and loudness.measurable(track.id)
    )


def base_gain(state, track: Track) -> float:
    """The gain for `track` before any measured loudness: the app's own
    number when it sent one for this song (see core/mix_cast.py's
    SongHint), otherwise worked out from the song's ReplayGain under the
    session's setting - the preamp alone for a song still to be measured."""
    hint = state.song_hints.get(track.id)
    if hint is not None and "gain" in hint:
        return hint["gain"]
    preamp = state.replay_gain_preamp
    if needs_measuring(state, track):
        return _factor(preamp) or 1.0
    return multiplier(track.replay_gain, state.replay_gain_mode, preamp)


def gain_for(state, track: Track) -> float:
    """The gain for `track` in this session, with its measured loudness
    where it has been measured already."""
    gain = base_gain(state, track)
    if needs_measuring(state, track):
        return with_loudness(gain, loudness.cached(track.id))
    return gain
