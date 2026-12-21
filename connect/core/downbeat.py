"""core/downbeat.py — which of a song's beats is the "one" of its bar, and
which of its bars starts a phrase.

4/4 assumed, so it is one of four. The kick alone does not tell: in most pop
it plays on the third beat as hard as on the first, in dance music on all
four. What happens on the one is that things change - the bass goes to its
next note, the chords and the sound with it. So every beat is looked at for
five things, each compared with the song's other beats, and the one is
where they add up to the most:

- the kick, by how far the bass level jumps;
- how much the bass note differs from the one before, over a beat and over
  two;
- how much the chords do, over two beats;
- how much the whole spectrum does.

All count the same. Against the bars people marked in 115 well-known songs
this is right in 87 % of the stretches a transition looks at, the kick alone
in 58 % (docs/investigations/transitions/finding-the-one.md).

Phrases are found the same way one level up: most songs are built in fours
of bars, and a verse or chorus starts on one of them. Where a single section
starts is hard to tell from the sound; which bar of every four is the one
sections start on was right for 93 % of 56 songs' first minutes
(docs/investigations/transitions/phrases.md).
"""

from itertools import pairwise

import numpy as np

_RATE = 11025
_HOP = 256
# Chords and the spectrum, and the bass, whose notes lie a few Hz apart.
_WINDOW, _BASS_WINDOW = 2048, 4096
_CHORD_HZ = (130.0, 2000.0)
_BASS_HZ = (38.0, 170.0)
_BANDS = 24
# Frames transformed at a time, so a whole song does not take its spectrum's
# hundreds of MB at once.
_CHUNK = 512
# Kept clear of the beat itself on either side, where both notes sound.
_EDGE_BEATS = 0.05
# One huge hit is not a pattern: a beat counts at most as this percentile.
_CAP_PERCENTILE = 98
# The notes and chords of nearly every real song vary by more than this from
# beat to beat; where they do not (drums alone), what is left is noise.
_LEAST_SPREAD = 0.02
# Classes this far apart (in the features' standard deviations, summed) were
# told apart right in 94 % of the stretches.
_SURE_MARGIN = 2.0
# Bars looked at for the phrases: two phrases at the least, and not the ones
# at either end, with nothing whole on their other side.
_MIN_PHRASE_BARS = 12
_END_BARS = 2
# Below this margin the bars are too alike to say. Above it, moving the bass
# swap onto the phrase made 18 of 76 mixes better and none worse.
_PHRASE_MARGIN = 0.3


def find_downbeat(samples: np.ndarray, beats: np.ndarray, punch: np.ndarray) -> tuple[int, float]:
    """(which of the first four of `beats` starts a bar, how sure: 0..1).
    `beats` in seconds into `samples` (11025 Hz), `punch` the kick's strength
    on each."""
    if len(beats) < 8:
        return 0, 0.0
    features = np.column_stack([punch, *_changes(samples, beats)])
    features = np.minimum(features, np.percentile(features, _CAP_PERCENTILE, axis=0))
    spread = features.std(axis=0)
    # Only for the cosines: the kick and the spectrum have scales of their own.
    spread[1:4] = np.maximum(spread[1:4], _LEAST_SPREAD)
    features = (features - features.mean(axis=0)) / np.where(spread > 0, spread, 1.0)
    score = np.array([features[j::4].mean(axis=0).sum() for j in range(4)])
    second, first = np.sort(score)[-2:]
    return int(np.argmax(score)), float(np.clip((first - second) / _SURE_MARGIN, 0.0, 1.0))


def find_phrase(samples: np.ndarray, bars: np.ndarray) -> int | None:
    """Which of the first four of `bars` (their starts, in seconds into
    `samples`) starts a phrase of four; None where nothing says so."""
    if len(bars) < _MIN_PHRASE_BARS:
        return None
    bar = float(np.median(np.diff(bars)))
    sound = _sound(_spectrogram(samples, _WINDOW, _bands()))
    edge = _EDGE_BEATS * bar / 4
    change = np.abs(
        _means(sound, bars + edge, bars + bar) - _means(sound, bars - bar, bars - edge)
    ).mean(axis=1)
    looked_at = np.arange(_END_BARS, len(bars) - _END_BARS)
    change = np.minimum(change, np.percentile(change[looked_at], _CAP_PERCENTILE))
    spread = change[looked_at].std()
    if spread <= 0:
        return None
    score = np.array([change[looked_at[looked_at % 4 == j]].mean() for j in range(4)])
    second, first = np.sort(score)[-2:]
    return int(np.argmax(score)) if (first - second) / spread >= _PHRASE_MARGIN else None


def _bands() -> np.ndarray:
    """Spectrum bins into bands, a column each."""
    edges = np.unique(np.geomspace(2, _WINDOW // 2, _BANDS + 1).astype(int))
    bands = np.zeros((_WINDOW // 2 + 1, len(edges) - 1))
    for band, (low, high) in enumerate(pairwise(edges)):
        bands[low:high, band] = 1.0
    return bands


def _sound(bands: np.ndarray) -> np.ndarray:
    return np.log1p(100 * bands * 4 / _WINDOW)


def _changes(samples: np.ndarray, beats: np.ndarray) -> list[np.ndarray]:
    hz = np.fft.rfftfreq(_WINDOW, 1 / _RATE)
    chroma = np.zeros((len(hz), 12))
    tonal = np.flatnonzero((hz > _CHORD_HZ[0]) & (hz < _CHORD_HZ[1]))
    chroma[tonal, np.round(12 * np.log2(hz[tonal] / 440)).astype(int) % 12] = 1.0
    spectrum = _spectrogram(samples, _WINDOW, np.hstack([chroma, _bands()]))
    chords = spectrum[:, :12]
    sound = _sound(spectrum[:, 12:])

    hz = np.fft.rfftfreq(_BASS_WINDOW, 1 / _RATE)
    notes = np.flatnonzero((hz > _BASS_HZ[0]) & (hz < _BASS_HZ[1]))
    bass = _spectrogram(samples, _BASS_WINDOW, np.eye(len(hz))[:, notes])

    period = float(np.median(np.diff(beats)))

    def around(frames: np.ndarray, length: float) -> tuple[np.ndarray, np.ndarray]:
        """The mean of `frames` over `length` beats before each beat, and
        after it."""
        return (
            _means(frames, beats - length * period, beats - _EDGE_BEATS * period),
            _means(frames, beats + _EDGE_BEATS * period, beats + length * period),
        )

    before, after = around(sound, 1)
    return [
        _unlike(*around(bass, 1)),
        _unlike(*around(bass, 2)),
        _unlike(*around(chords, 2)),
        np.abs(after - before).mean(axis=1),
    ]


def _spectrogram(samples: np.ndarray, window: int, into: np.ndarray) -> np.ndarray:
    """Magnitudes summed `into` (bins x columns), a row per hop, each
    centred on its hop."""
    padded = np.pad(samples, window // 2)
    frames = np.lib.stride_tricks.sliding_window_view(padded, window)[::_HOP]
    shape = np.hanning(window)
    rows = [
        np.abs(np.fft.rfft(frames[i : i + _CHUNK] * shape, axis=1)) @ into
        for i in range(0, len(frames), _CHUNK)
    ]
    return np.concatenate(rows)


def _means(frames: np.ndarray, start: np.ndarray, end: np.ndarray) -> np.ndarray:
    total = np.vstack([np.zeros(frames.shape[1]), np.cumsum(frames, axis=0)])
    a = np.clip(np.round(start * _RATE / _HOP).astype(int), 0, len(frames) - 1)
    b = np.clip(np.round(end * _RATE / _HOP).astype(int), a + 1, len(frames))
    return (total[b] - total[a]) / (b - a)[:, None]


def _unlike(a: np.ndarray, b: np.ndarray) -> np.ndarray:
    """1 minus the cosine between the rows of `a` and `b`: what plays, not
    how loud."""
    norms = np.linalg.norm(a, axis=1) * np.linalg.norm(b, axis=1)
    return 1.0 - (a * b).sum(axis=1) / np.maximum(norms, 1e-9)
