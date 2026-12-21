import { describe, expect, it } from 'vitest'
import { BeatSource, LiveBeats } from '../liveBeats'

const RATE = 44100
const WINDOW = 1024

/** A song as 8-bit samples: a kick at each of `kicks`, a bass note at each
 * of `notes` (seconds). */
function song(seconds: number, kicks: number[], notes: number[] = [], level = 1): Uint8Array {
  const out = new Float32Array(seconds * RATE)
  const add = (at: number, hz: number, decay: number, gain: number) => {
    const from = Math.round(at * RATE)
    for (let i = 0; i < 0.3 * RATE && from + i < out.length; i++) {
      out[from + i]! += gain * Math.exp(-i / RATE / decay) * Math.sin((2 * Math.PI * hz * i) / RATE)
    }
  }
  kicks.forEach((at) => add(at, 60, 0.08, 0.7))
  notes.forEach((at) => add(at, 90, 0.08, 0.35))
  return Uint8Array.from(out, (v) => 128 + Math.round(127 * v * level))
}

function every(period: number, from: number, to: number): number[] {
  return Array.from({ length: Math.ceil((to - from) / period) }, (_, i) => from + i * period)
}

/** When (seconds) the beats came, drawn at `fps`, samples `rate` a second. */
function beatsOf(samples: Uint8Array, fps = 60, samplesPerSecond = fps): number[] {
  const live = new LiveBeats()
  const found: number[] = []
  let last: number | null = null
  let sent = -1
  for (let frame = 0; ; frame++) {
    const t = frame / fps
    const end = Math.floor((Math.floor(t * samplesPerSecond) / samplesPerSecond) * RATE) + WINDOW
    if (end > samples.length) return found
    const { index } = live.at(
      5000 + t * 1000,
      end === sent ? null : samples.subarray(end - WINDOW, end),
      RATE,
    )
    sent = end
    if (last !== null && index !== last) found.push(t + WINDOW / RATE)
    last = index
  }
}

/** How many of `beats` have one found near them, and how many found have none. */
function compare(found: number[], beats: number[]): { hit: number; extra: number } {
  const near = (a: number, b: number[]) => b.some((x) => Math.abs(x - a) < 0.07)
  return {
    hit: beats.filter((b) => near(b, found)).length / beats.length,
    extra: found.filter((f) => !near(f, beats)).length,
  }
}

describe('LiveBeats', () => {
  it.each([
    ['local, 60 frames', 60, 60],
    ['cast, 43 frames of samples', 60, 43],
    ['a slow device', 30, 30],
  ])('finds the beat: %s', (_, fps, samplesPerSecond) => {
    const kicks = every(0.5, 0.3, 20)
    const found = beatsOf(song(20, kicks), fps, samplesPerSecond)
    const settled = compare(
      found.filter((t) => t > 5 && t < 19.6),
      kicks.filter((t) => t > 5 && t < 19.6),
    )
    expect(settled.hit).toBeGreaterThan(0.95)
    expect(settled.extra).toBe(0)
  })

  it('leaves out the bass notes between the beats', () => {
    const kicks = every(0.6, 0.3, 20)
    const notes = every(1.2, 0.75, 20)
    const found = beatsOf(song(20, kicks, notes)).filter((t) => t > 6 && t < 19.6)
    const settled = compare(
      found,
      kicks.filter((t) => t > 6 && t < 19.6),
    )
    expect(settled.hit).toBeGreaterThan(0.95)
    expect(settled.extra).toBe(0)
  })

  it('rests once the drums stop, and picks up again with them', () => {
    const kicks = [...every(0.5, 0.3, 10), ...every(0.5, 18.3, 26)]
    const found = beatsOf(song(26, kicks))
    // It holds on for a few beats, for a gap in a pattern.
    expect(found.filter((t) => t > 12.5 && t < 18.2)).toEqual([])
    expect(found.filter((t) => t > 18.2).length).toBeGreaterThan(10)
  })

  it('hears a quiet song as well as a loud one', () => {
    const kicks = every(0.5, 0.3, 15)
    const found = beatsOf(song(15, kicks, [], 0.1)).filter((t) => t > 5)
    expect(
      compare(
        found,
        kicks.filter((t) => t > 5 && t < 14.8),
      ).hit,
    ).toBeGreaterThan(0.95)
  })

  it('finds no beat in silence or its noise', () => {
    expect(beatsOf(new Uint8Array(8 * RATE).fill(128))).toEqual([])
    let seed = 1
    const noise = Uint8Array.from({ length: 8 * RATE }, () => {
      seed = (seed * 16807) % 2147483647
      return 127 + (seed % 3)
    })
    expect(beatsOf(noise)).toEqual([])
  })

  it('starts over after a pause instead of catching up on its beats', () => {
    const samples = song(8, every(0.5, 0.3, 8))
    const live = new LiveBeats()
    let index = 0
    for (let t = 0; t < 7; t += 1 / 60) {
      const from = Math.floor(t * RATE)
      index = live.at(t * 1000, samples.subarray(from, from + WINDOW), RATE).index
    }
    expect(index).toBeGreaterThan(5)
    expect(live.at(60_000, new Uint8Array(WINDOW).fill(128), RATE).index).toBe(index)
  })
})

describe('BeatSource', () => {
  const quiet = new Uint8Array(WINDOW).fill(128)

  it('goes by the analysed beat while there is one', () => {
    const source = new BeatSource()
    source.at({ index: 7, strength: 1 }, 0, quiet, RATE)
    expect(source.at({ index: 8, strength: 0.6 }, 16, quiet, RATE)).toEqual({
      index: 8,
      strength: 0.6,
    })
  })

  it('does not flash for changing from one to the other', () => {
    const source = new BeatSource()
    source.at(null, 0, quiet, RATE)
    expect(source.at({ index: 40, strength: 1 }, 16, quiet, RATE)).toEqual({
      index: 40,
      strength: 0,
    })
    expect(source.at(null, 32, quiet, RATE).strength).toBe(0)
  })
})
