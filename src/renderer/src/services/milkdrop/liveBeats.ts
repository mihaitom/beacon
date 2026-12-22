/** The beat found while the music plays, from the samples Milkdrop draws -
 * for where connect's analysis of the song (songBeats.ts) has nothing:
 * radio, the party guest page, a song still being analysed. Onsets give
 * the tempo, and the beats then fall on its grid, so a bass note between
 * two kicks does not flash. Where no tempo stands out the strong onsets
 * themselves are the beats. Store-free, for the guest page.
 *
 * Measured against connect's analysis: see
 * docs/investigations/visualizer/live-beats-from-the-samples.md. */

import type { BeatNow } from './beatSignal'

const WINDOW = 1024
/** Onsets are kept on a fixed grid of steps, whatever the frame rate. */
const STEPS_PER_SECOND = 60
const HISTORY = 6 * STEPS_PER_SECOND
// The kick, and what a snare or hi-hat adds, which counts half.
const LOW_HZ = [40, 150] as const
const HIGH_HZ = [1500, 6000] as const
const HIGH_WEIGHT = 0.5
// Energies are measured against their own mean over ~3 s, so a quiet song
// counts like a loud one.
const MEAN_KEEP = 0.995
const MEAN_FLOOR = 100
// The most a bin holds of the 8-bit samples' own noise (+-1), which would
// otherwise be the loudest thing in a silence.
const NOISE_PER_BIN = 40

const TEMPO_EVERY = STEPS_PER_SECOND / 2
const TEMPO_FROM = 3.5 * STEPS_PER_SECOND
// Beat lengths looked at: 63-180 BPM.
const MIN_PERIOD = Math.floor(0.33 * STEPS_PER_SECOND)
const MAX_PERIOD = Math.floor(0.95 * STEPS_PER_SECOND)
const LIKELY_PERIOD = 0.5 * STEPS_PER_SECOND
const TEMPO_SPREAD_OCTAVES = 0.9
// How far the last tempo is preferred, so it does not jump to its double.
const TEMPO_STICKS = 0.5
const PHASE_HALF_LIFE = 6 * STEPS_PER_SECOND
// The onsets on the grid against those anywhere: below, no beat to follow.
const GRID_SHARPNESS = 2.2
// An onset is seen this many steps after its sound, so the grid runs ahead.
const LAG_STEPS = 1.8
// The grid flashes on while one of the last beats was still played.
const HOLD_BEATS = 4
const HOLD_SHARE = 0.3
const MIN_ONSET = 0.08
const PEAK_KEEP = 0.995
const LONE_ONSET_SHARE = 0.5
const LONE_ONSET_GAP = 0.25 * STEPS_PER_SECOND

const HANN = Float32Array.from(
  { length: WINDOW },
  (_, i) => 0.5 - 0.5 * Math.cos((2 * Math.PI * (i + 0.5)) / WINDOW),
)
const COS = Float32Array.from({ length: WINDOW / 2 }, (_, i) =>
  Math.cos((2 * Math.PI * i) / WINDOW),
)
const SIN = Float32Array.from({ length: WINDOW / 2 }, (_, i) =>
  Math.sin((2 * Math.PI * i) / WINDOW),
)
const REVERSED = Uint16Array.from({ length: WINDOW }, (_, i) => {
  let reversed = 0
  for (let bit = 1; bit < WINDOW; bit <<= 1) reversed = (reversed << 1) | (i & bit ? 1 : 0)
  return reversed
})

/** One band's energy, and how much it rose over the last few steps. */
class Band {
  private mean = 0
  private readonly recent = new Float32Array(5)
  private started = false

  rise(energy: number): number {
    this.mean = this.started ? this.mean * MEAN_KEEP + energy * (1 - MEAN_KEEP) : energy
    const level = Math.log1p(energy / Math.max(this.mean, MEAN_FLOOR))
    if (!this.started) this.recent.fill(level)
    this.started = true
    this.recent.copyWithin(1, 0)
    this.recent[0] = level
    return Math.max(0, level - Math.min(this.recent[2]!, this.recent[3]!, this.recent[4]!))
  }
}

export class LiveBeats {
  private readonly real = new Float32Array(WINDOW)
  private readonly imag = new Float32Array(WINDOW)
  private low = new Band()
  private high = new Band()
  private lowEnergy = 0
  private highEnergy = 0
  private readonly onsets = new Float32Array(HISTORY)
  private readonly smooth = new Float32Array(HISTORY)
  private step = -1
  private startedAt = 0
  private peak = 0
  private mean = 0
  private period = 0
  private phase = 0
  private onGrid = false
  private lastBeat = -Infinity
  private index = 0

  /** The last beat by `now` (ms). `samples` ends with the newest one, null
   * where they have not changed since the last call. */
  at(now: number, samples: Uint8Array | null, sampleRate: number): BeatNow {
    if (samples) this.measure(samples, sampleRate)
    let target = Math.floor(((now - this.startedAt) / 1000) * STEPS_PER_SECOND)
    // The first call, or a gap (paused, another tab): what was heard
    // before it says nothing about the beat now.
    if (this.step < 0 || target < this.step || target - this.step > STEPS_PER_SECOND) {
      this.restart(now)
      target = 0
    }
    while (this.step < target) this.advance()
    return { index: this.index, strength: 1 }
  }

  private restart(now: number): void {
    this.startedAt = now
    this.step = -1
    this.low = new Band()
    this.high = new Band()
    this.peak = this.mean = this.period = 0
    this.onGrid = false
    this.lastBeat = -Infinity
  }

  private measure(samples: Uint8Array, sampleRate: number): void {
    const { real, imag } = this
    const from = samples.length - WINDOW
    for (let i = 0; i < WINDOW; i++) {
      real[REVERSED[i]!] = ((samples[from + i] ?? 128) - 128) * HANN[i]!
    }
    imag.fill(0)
    for (let size = 2; size <= WINDOW; size <<= 1) {
      const half = size >> 1
      const stride = WINDOW / size
      for (let k = 0; k < half; k++) {
        const c = COS[k * stride]!
        const s = -SIN[k * stride]!
        for (let i = k; i < WINDOW; i += size) {
          const j = i + half
          const re = real[j]! * c - imag[j]! * s
          const im = real[j]! * s + imag[j]! * c
          real[j] = real[i]! - re
          imag[j] = imag[i]! - im
          real[i]! += re
          imag[i]! += im
        }
      }
    }
    this.lowEnergy = this.energy(LOW_HZ, sampleRate)
    this.highEnergy = this.energy(HIGH_HZ, sampleRate)
  }

  private energy([from, to]: readonly [number, number], sampleRate: number): number {
    const binHz = sampleRate / WINDOW
    const last = Math.min(WINDOW / 2 - 1, Math.round(to / binHz))
    const first = Math.max(1, Math.round(from / binHz))
    let sum = 0
    for (let bin = first; bin <= last; bin++) sum += Math.hypot(this.real[bin]!, this.imag[bin]!)
    return Math.max(0, sum - NOISE_PER_BIN * (last - first + 1))
  }

  private onset(step: number): number {
    return step < 0 || step <= this.step - HISTORY ? 0 : this.onsets[step % HISTORY]!
  }

  private advance(): void {
    const step = ++this.step
    const onset = this.low.rise(this.lowEnergy) + HIGH_WEIGHT * this.high.rise(this.highEnergy)
    this.onsets[step % HISTORY] = onset
    if (step > 0) {
      this.smooth[(step - 1) % HISTORY] =
        0.25 * this.onset(step - 2) + 0.5 * this.onset(step - 1) + 0.25 * onset
    }
    this.peak *= PEAK_KEEP
    this.mean = this.mean * 0.99 + onset * 0.01
    if (step > TEMPO_FROM && step % TEMPO_EVERY === 0) this.findGrid()

    if (this.onGrid ? this.gridBeat(step) : this.loneOnset(step, onset)) {
      this.lastBeat = step
      this.index++
    }
    this.peak = Math.max(this.peak, onset)
  }

  private gridBeat(step: number): boolean {
    const beat = Math.floor((step + LAG_STEPS - this.phase) / this.period)
    if (beat <= Math.floor((step - 1 + LAG_STEPS - this.phase) / this.period)) return false
    // A grid just corrected may cross its line twice.
    if (step - this.lastBeat <= 0.55 * this.period) return false
    const needed = Math.max(HOLD_SHARE * this.peak, MIN_ONSET)
    for (let back = 1; back <= HOLD_BEATS; back++) {
      const at = Math.round(this.phase + (beat - back) * this.period)
      for (let near = at - 3; near <= at + 3; near++) {
        if (near <= step && this.onset(near) > needed) return true
      }
    }
    return false
  }

  private loneOnset(step: number, onset: number): boolean {
    return (
      onset > Math.max(LONE_ONSET_SHARE * this.peak, 2 * this.mean, MIN_ONSET) &&
      step - this.lastBeat > LONE_ONSET_GAP
    )
  }

  /** The beat's length by autocorrelation, then its exact length and phase
   * by which grid the onsets pile up on. */
  private findGrid(): void {
    // The newest smoothed step is the one before this one.
    const newest = this.step - 1
    const length = Math.min(HISTORY - 1, newest + 1)
    const past = (back: number) => this.smooth[(newest - back) % HISTORY]!
    let mean = 0
    for (let i = 0; i < length; i++) mean += past(i)
    mean /= length
    const values = new Float32Array(length)
    for (let i = 0; i < length; i++) values[i] = past(i) - mean

    const repeats = (lag: number) => {
      lag = Math.min(lag, length - 1)
      let sum = 0
      for (let i = lag; i < length; i++) sum += values[i]! * values[i - lag]!
      return sum / (length - lag)
    }
    let around = MIN_PERIOD
    let best = -Infinity
    for (let lag = MIN_PERIOD; lag < MAX_PERIOD; lag++) {
      const octaves = Math.log2(lag / LIKELY_PERIOD) / TEMPO_SPREAD_OCTAVES
      let score = repeats(lag) + 0.5 * repeats(2 * lag) + 0.25 * repeats(4 * lag)
      score *= Math.exp(-0.5 * octaves ** 2)
      if (this.period) {
        score *= 1 + TEMPO_STICKS * Math.exp(-0.5 * ((lag - this.period) / 1.5) ** 2)
      }
      if (score > best) {
        best = score
        around = lag
      }
    }

    let sharpness = 0
    for (let tenth = -10; tenth <= 10; tenth++) {
      const period = around + tenth / 10
      let highest = 0
      let highestAt = 0
      let total = 0
      const phases = Math.ceil(period)
      for (let phase = 0; phase < phases; phase++) {
        let sum = 0
        let weights = 0
        for (let back = phase; Math.round(back) < length; back += period) {
          const weight = 0.5 ** ((back - phase) / PHASE_HALF_LIFE)
          sum += (values[Math.round(back)]! + mean) * weight
          weights += weight
        }
        const level = sum / weights
        total += level
        if (level > highest) {
          highest = level
          highestAt = phase
        }
      }
      const sharp = highest / (total / phases + 1e-9)
      if (sharp > sharpness) {
        sharpness = sharp
        this.period = period
        this.phase = newest - highestAt
      }
    }
    this.onGrid = sharpness > GRID_SHARPNESS
  }
}

/** What a preset is told each frame: the song's analysed beat, or the one
 * heard live while there is none. */
export class BeatSource {
  private readonly live = new LiveBeats()
  private wasAnalysed: boolean | null = null

  at(
    analysed: BeatNow | null,
    now: number,
    samples: Uint8Array | null,
    sampleRate: number,
  ): BeatNow {
    // Listening along either way, so it knows the tempo when it is needed.
    const beat = this.live.at(now, samples, sampleRate)
    const isAnalysed = analysed !== null
    const changed = isAnalysed !== this.wasAnalysed
    this.wasAnalysed = isAnalysed
    // The two count differently: without this every change would flash.
    if (changed) return { index: (analysed ?? beat).index, strength: 0 }
    return analysed ?? beat
  }
}
