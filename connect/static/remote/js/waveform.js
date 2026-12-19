// waveform.js — the canvas seek bar on Now Playing, the phone's counterpart
// to the app's own SongWaveform.vue. Same peaks (connect decodes them once
// per track, see core/waveform.py) drawn the same way, so the two screens
// show the same shape for the same song.
//
// What it deliberately does *not* have is the app's loading strip along the
// bottom edge: that describes how far a local audio element has buffered,
// and nothing here is playing the audio — the desktop or a speaker is. A
// strip with nothing behind it would be a line that never moves.

import { fetchWaveform } from './api.js';

// Straight from WaveformBars.vue, so a track looks the same on both: the
// played part in the accent, the rest and the playhead in the text colour.
// A canvas can't read a CSS variable, so they are looked up on each paint
// (js/theme.js sets them); the fallbacks are Beacon's.
const PLAYED_ALPHA = 0.85;
const UNPLAYED_ALPHA = 0.22;
const MARKER_ALPHA = 0.9;

function themeTriplet(canvas, variable, fallback) {
  return getComputedStyle(canvas).getPropertyValue(variable).trim() || fallback;
}
// Fixed bar size in CSS px, the bar count follows the width - also as in
// WaveformBars.vue.
const BAR_WIDTH = 2;
const BAR_GAP = 1;

// A song change grows the bars out of the last song's, and a playhead that
// jumps (the next track, a seek from elsewhere) glides there - both over
// the same 0.6s as WaveformBars.vue. Smaller jumps are ordinary playback.
const TRANSITION_MS = 600;
const GLIDE_MIN_RATIO = 0.02;
// Snapshots built before a drag's seek landed still carry the old
// position; gliding back to it and forward again would look like a bounce.
const AFTER_DRAG_NO_GLIDE_MS = 2000;

function easeInOut(t) {
  return t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;
}

function reducedMotion() {
  return window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false;
}

/** Fits the peaks to `count` bars, each the loudest peak it covers, so a
 * single loud hit isn't lost when there are fewer bars than peaks. */
function resamplePeaks(source, count) {
  const result = [];
  for (let i = 0; i < count; i++) {
    const start = Math.floor((i * source.length) / count);
    const end = Math.max(start + 1, Math.floor(((i + 1) * source.length) / count));
    let loudest = 0;
    for (let j = start; j < end; j++) loudest = Math.max(loudest, source[j]);
    result.push(loudest);
  }
  return result;
}

/** The seek bar as one object: an element to place, and the handful of
 * setters a render() calls on every snapshot.
 *
 * `onPreview` fires all through a drag (the caller shows the time under the
 * finger), `onSeek` once when it ends — one command per drag rather than
 * one per pointer event, the same split SongWaveform.vue makes and for the
 * same reason: a seek round-trips to whatever is actually playing. */
export function createWaveform({ onPreview, onSeek }) {
  const canvas = document.createElement('canvas');
  canvas.className = 'waveform';

  let peaks = [];
  let position = 0;
  let duration = 0;
  let disabled = false;
  let dragging = false;
  // Which track's peaks are loaded or on their way, so the snapshots
  // arriving several times a second don't re-request the same ones.
  let loadedId = null;

  // What the last paint showed, so a transition can start from it.
  let drawnBars = [];
  let drawnRatio = -1;
  let morphFrom = null;
  let morphStart = 0;
  let glide = null;
  let draggedAt = -Infinity;
  let frame = 0;

  function transitioning() {
    return morphFrom !== null || glide !== null;
  }

  function ensureFrame() {
    if (frame || !transitioning()) return;
    frame = requestAnimationFrame(() => {
      frame = 0;
      paint();
      ensureFrame();
    });
  }

  function playheadRatio(now) {
    const target = duration > 0 ? Math.min(1, position / duration) : 0;
    const jumped = Math.abs(target - (glide ? glide.to : drawnRatio)) > GLIDE_MIN_RATIO;
    if (
      jumped &&
      !dragging &&
      drawnRatio >= 0 &&
      now - draggedAt > AFTER_DRAG_NO_GLIDE_MS &&
      !reducedMotion()
    ) {
      glide = { from: drawnRatio, to: target, start: now };
    }
    let ratio = target;
    if (glide && !dragging) {
      const t = Math.min(1, (now - glide.start) / TRANSITION_MS);
      // Playback keeps moving during the glide, so it heads for the live
      // position rather than the one it started towards.
      glide.to = target;
      ratio = glide.from + (target - glide.from) * easeInOut(t);
      if (t >= 1) glide = null;
    } else {
      glide = null;
    }
    drawnRatio = ratio;
    return ratio;
  }

  function barHeights(count, now) {
    const target = peaks.length ? resamplePeaks(peaks, count) : Array.from({ length: count }, () => 0);
    if (!morphFrom) return target;
    const t = Math.min(1, (now - morphStart) / TRANSITION_MS);
    if (t >= 1 || morphFrom.length !== count) {
      morphFrom = null;
      return target;
    }
    const k = easeInOut(t);
    return target.map((peak, i) => morphFrom[i] + (peak - morphFrom[i]) * k);
  }

  /** Starts the bars on their way from what is on screen to the current
   * peaks, the sinking while a new song loads and the growing once it has. */
  function morph() {
    if (drawnBars.length && !reducedMotion()) {
      morphFrom = drawnBars;
      morphStart = performance.now();
    }
    paint();
    ensureFrame();
  }

  function resize() {
    const rect = canvas.getBoundingClientRect();
    const ratio = window.devicePixelRatio || 1;
    canvas.width = Math.max(1, Math.round(rect.width * ratio));
    canvas.height = Math.max(1, Math.round(rect.height * ratio));
    paint();
  }

  function paint() {
    const now = performance.now();
    const ctx = canvas.getContext('2d');
    const { width, height } = canvas;
    if (!ctx || width <= 0 || height <= 0) return;
    ctx.clearRect(0, 0, width, height);
    const accent = themeTriplet(canvas, '--accent-rgb', '245, 169, 78');
    const ink = themeTriplet(canvas, '--text-rgb', '255, 255, 255');
    const playedColor = `rgba(${accent}, ${PLAYED_ALPHA})`;
    const unplayedColor = `rgba(${ink}, ${UNPLAYED_ALPHA})`;
    const markerColor = `rgba(${ink}, ${MARKER_ALPHA})`;

    // Clamped, so a position that lands a hair past duration (rounding,
    // mostly) reads as fully played instead of drawing off the edge.
    const playedX = Math.min(width, playheadRatio(now) * width);

    const ratio = window.devicePixelRatio || 1;
    const barWidth = BAR_WIDTH * ratio;
    const gap = BAR_GAP * ratio;
    const barCount = Math.max(1, Math.floor((width + gap) / (barWidth + gap)));
    const bars = barHeights(barCount, now);
    drawnBars = bars;

    // Only once the last song's bars have sunk, so they don't vanish at
    // the moment the next one starts.
    if (peaks.length === 0 && !morphFrom) {
      // A real track whose peaks have not arrived yet - a flat line in the
      // same two colours, so the bar still reads as a seek bar rather than
      // as empty space. Radio never gets here; it swaps the whole row out.
      const y = height / 2 - 1;
      ctx.fillStyle = unplayedColor;
      ctx.fillRect(0, y, width, 2);
      ctx.fillStyle = playedColor;
      ctx.fillRect(0, y, playedX, 2);
    } else {
      // The leftover from flooring goes into the gaps, so the bars span the
      // full width and line up with the playhead.
      const step = barCount > 1 ? (width - barWidth) / (barCount - 1) : 0;
      const paintBars = (color, isPlayed) => {
        ctx.fillStyle = color;
        ctx.beginPath();
        bars.forEach((peak, i) => {
          const x = i * step;
          if (x + barWidth / 2 < playedX !== isPlayed) return;
          // Only the upper half: the bars grow up from the bottom edge
          // rather than mirroring around a centre line.
          const barHeight = Math.max(barWidth, peak * height * 0.9);
          ctx.roundRect(x, height - barHeight, barWidth, barHeight, barWidth / 2);
        });
        ctx.fill();
      };
      paintBars(unplayedColor, false);
      paintBars(playedColor, true);
    }

    ctx.fillStyle = markerColor;
    ctx.fillRect(Math.min(width - 1.5, playedX), 0, 1.5, height);
  }

  function positionFromEvent(event) {
    const rect = canvas.getBoundingClientRect();
    const ratio = rect.width > 0 ? (event.clientX - rect.left) / rect.width : 0;
    return Math.min(duration, Math.max(0, ratio * duration));
  }

  canvas.addEventListener('pointerdown', (event) => {
    if (disabled || duration <= 0) return;
    dragging = true;
    canvas.setPointerCapture(event.pointerId);
    position = positionFromEvent(event);
    onPreview?.(position);
    paint();
  });
  canvas.addEventListener('pointermove', (event) => {
    if (!dragging) return;
    position = positionFromEvent(event);
    onPreview?.(position);
    paint();
  });
  canvas.addEventListener('pointerup', (event) => {
    if (!dragging) return;
    dragging = false;
    draggedAt = performance.now();
    onSeek?.(positionFromEvent(event));
  });

  // The element has no intrinsic width of its own to observe before it is
  // in the document, so this only ever fires once it has been placed.
  const observer = new ResizeObserver(resize);
  observer.observe(canvas);

  return {
    element: canvas,
    /** Whether a drag is in progress - the caller stops applying incoming
     * positions while it is, the same guard the old slider needed. */
    get dragging() {
      return dragging;
    },
    setDisabled(next) {
      disabled = next;
      canvas.classList.toggle('waveform--disabled', next);
    },
    /** Position and length from the snapshot. Ignored mid-drag, which is
     * the caller's job to check, not this one's - it still needs to be
     * able to paint the position the finger is at. */
    setProgress(nextPosition, nextDuration) {
      position = nextPosition;
      duration = nextDuration;
      paint();
      ensureFrame();
    },
    /** Peaks for whichever track is playing, fetched once each. A null id
     * (radio, or nothing loaded) clears them rather than leaving the
     * previous track's shape under a new one. */
    async load(songId, sessionId) {
      if (songId === loadedId) return;
      loadedId = songId;
      peaks = [];
      morph();
      if (!songId) return;
      try {
        const result = await fetchWaveform(songId, sessionId);
        // The track can change while this is in flight; the previous one's
        // shape under the new one's name would be worse than none.
        if (loadedId !== songId) return;
        peaks = result.peaks ?? [];
      } catch {
        // Leaves the flat line above, which is still a usable seek bar.
        // Not retried: unlike the app's own copy, this screen gets a fresh
        // snapshot several times a second and the next track change asks
        // again anyway.
      }
      morph();
    },
    destroy() {
      cancelAnimationFrame(frame);
      observer.disconnect();
    },
  };
}
