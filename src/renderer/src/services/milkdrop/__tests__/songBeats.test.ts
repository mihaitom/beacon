import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import fractalZoom from '@/assets/milkdrop/presets/beacon-fractal-zoom.json'
import inkAndPaper from '@/assets/milkdrop/presets/beacon-ink-and-paper.json'
import milkyWay from '@/assets/milkdrop/presets/beacon-milky-way.json'
import coverStage from '@/assets/milkdrop/presets/beacon-cover-stage.json'
import coverGlow from '@/assets/milkdrop/presets/beacon-cover-glow.json'
import type { SongAnalysis, SongAnalysisReply } from '@/services/connect/lights'
import { showBeat } from '../beatSignal'
import { showLyric } from '../lyricPicture'
import { restsIn, SongBeats } from '../songBeats'

const getSongAnalysis = vi.hoisted(() => vi.fn<(songId: string) => Promise<SongAnalysisReply>>())
vi.mock('@/services/connect/lights', () => ({ getSongAnalysis }))

function analysis(times: number[], hits: number[] | null): SongAnalysisReply {
  const song: SongAnalysis = {
    energy_rate: 4,
    energy: [1],
    beats: times.length ? { times, downbeat: 0, period: 0.5 } : null,
    hits,
    heard_from: 0.5,
    rest_rate: 4,
    lull: null,
    swell: null,
  }
  return { status: 'ready', ...song }
}

async function settle(): Promise<void> {
  await vi.advanceTimersByTimeAsync(0)
}

describe('SongBeats', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    getSongAnalysis.mockReset()
  })
  afterEach(() => vi.useRealTimers())

  it('gives the analysed beat at the position, with its strength', async () => {
    getSongAnalysis.mockResolvedValue(analysis([1, 1.5, 2], [1, 0.8, 0.9]))
    const beats = new SongBeats()
    beats.follow('a')
    await settle()
    expect(getSongAnalysis).toHaveBeenCalledWith('a')
    expect(beats.at(0, 1.6, false)).toEqual({ index: 1, strength: 0.8 })
    expect(beats.at(0, 2.1, false)).toEqual({ index: 2, strength: 0.9 })
  })

  it('counts a beat not heard (a breakdown) as none', async () => {
    getSongAnalysis.mockResolvedValue(analysis([1, 1.5, 2], [1, 0.2, 1]))
    const beats = new SongBeats()
    beats.follow('a')
    await settle()
    expect(beats.at(0, 1.6, false)).toEqual({ index: 1, strength: 0 })
  })

  it('counts the hits the drums come in with, off the beat, and only then', async () => {
    const song = { ...analysis([1, 1.5, 2, 2.5, 3], null), drum_entries: [[1.2, 1.6, 1.9, 2.3]] }
    getSongAnalysis.mockResolvedValue(song)
    const beats = new SongBeats()
    beats.follow('a')
    await settle()
    const counted = [1.1, 1.25, 1.65, 2, 2.35, 2.7].map((t) => beats.at(0, t, false)!.entry)
    expect(counted).toEqual([undefined, 1, 2, 3, 4, undefined])
  })

  it('says how far into the hush before them it is', async () => {
    const song = { ...analysis([1, 2, 30, 31], null), drum_entries: [[30, 30.4, 30.8, 31.2]] }
    const hushAt = async (reply: SongAnalysisReply, position: number) => {
      getSongAnalysis.mockResolvedValue(reply)
      const beats = new SongBeats()
      beats.follow('a')
      await settle()
      return beats.at(0, position, false)!.hush
    }
    const known = { ...song, drum_hushes: [10] }
    expect(await hushAt(known, 9)).toBeUndefined()
    expect(await hushAt(known, 26)).toEqual({ since: 16, left: 4 })
    expect(await hushAt(known, 30.1)).toBeUndefined()
    // From a connect that does not say when it began.
    expect(await hushAt(song, 17)).toBeUndefined()
    expect(await hushAt(song, 26)).toEqual({ since: 8, left: 4 })
  })

  it('says when the beat rests for long, not for a fill', async () => {
    getSongAnalysis.mockResolvedValue(analysis([1, 3.5, 4, 8, 12, 12.5], [1, 1, 1, 0.2, 1, 1]))
    const beats = new SongBeats()
    beats.follow('a')
    await settle()
    const rests = [3, 4.1, 6, 11.9, 12.1].map((t) => beats.at(0, t, false)!.rest)
    expect(rests).toEqual([undefined, undefined, true, true, undefined])
  })

  it('takes single beats within a rest for strays, but not a passage', () => {
    const heard = (times: number[]) =>
      restsIn(
        times,
        times.map(() => 1),
        0.5,
      )
    expect(heard([1, 9, 11, 20])).toEqual([[2.5, 20]])
    expect(heard([1, 9, 10, 11, 12, 13, 14, 20])).toEqual([
      [2.5, 9],
      [15.5, 20],
    ])
  })

  it('lists each beat between two positions once, past the last one analysed too', async () => {
    getSongAnalysis.mockResolvedValue(analysis([1, 1.5, 2.1], null))
    const beats = new SongBeats()
    expect(beats.between(0, 5)).toEqual([])
    beats.follow('a')
    await settle()
    const found = beats.between(1.2, 3.3)
    expect(found).toHaveLength(4)
    for (const [i, time] of [1.5, 2.1, 2.6, 3.1].entries()) expect(found[i]).toBeCloseTo(time)
  })

  it('runs on between the positions the app reports', async () => {
    getSongAnalysis.mockResolvedValue(analysis([1, 1.5, 2], null))
    const beats = new SongBeats()
    beats.follow('a')
    await settle()
    expect(beats.at(1000, 1.4, true)!.index).toBe(0)
    // 200 ms on with no new position: past the beat at 1.5.
    expect(beats.at(1200, 1.4, true)!.index).toBe(1)
  })

  it('does not play a beat twice when the position is corrected back over it', async () => {
    getSongAnalysis.mockResolvedValue(analysis([1, 1.5, 2], null))
    const beats = new SongBeats()
    beats.follow('a')
    await settle()
    expect(beats.at(0, 1.52, true)!.index).toBe(1)
    expect(beats.at(16, 1.45, true)!.index).toBe(1)
    // A seek back is one.
    expect(beats.at(32, 1.1, true)!.index).toBe(0)
  })

  it('asks again while connect is still analysing', async () => {
    getSongAnalysis
      .mockResolvedValueOnce({ status: 'pending' })
      .mockResolvedValue(analysis([1, 1.5], null))
    const beats = new SongBeats()
    beats.follow('a')
    await settle()
    expect(beats.at(0, 1.2, false)).toBeNull()
    await vi.advanceTimersByTimeAsync(1000)
    expect(beats.at(0, 1.2, false)).toEqual({ index: 0, strength: 1 })
  })

  it('has nothing for a song without a beat, or one it could not analyse', async () => {
    getSongAnalysis.mockResolvedValueOnce(analysis([], null))
    const beats = new SongBeats()
    beats.follow('a')
    await settle()
    expect(beats.at(0, 1, false)).toBeNull()
    getSongAnalysis.mockRejectedValueOnce(new Error('offline'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    beats.follow('b')
    await settle()
    expect(beats.at(0, 1, false)).toBeNull()
  })

  it('drops a song left before its beats arrived', async () => {
    let answer: (reply: SongAnalysisReply) => void = () => {}
    getSongAnalysis.mockImplementationOnce(() => new Promise((resolve) => (answer = resolve)))
    getSongAnalysis.mockResolvedValue({ status: 'pending' })
    const beats = new SongBeats()
    beats.follow('a')
    beats.follow('b')
    answer(analysis([1, 1.5], null))
    await settle()
    expect(beats.at(0, 1.2, false)).toBeNull()
  })
})

type Vars = Record<string, number>
type Equations = { init_eqs_str: string; frame_eqs_str: string }

/** Runs a preset's own equations a frame at a time, at 60 steps a second. */
function run(preset: Equations, bass = 1): () => Vars {
  const init = new Function('a', preset.init_eqs_str) as (a: Vars) => void
  const frame = new Function('a', preset.frame_eqs_str) as (a: Vars) => void
  const a: Vars = { fps: 60, bass, mid: 1, treb: 1, bass_att: 1, mid_att: 1, treb_att: 1, time: 1 }
  init(a)
  return () => {
    a.time = a.time! + 1 / 60
    // Milkdrop's own, set anew before every frame: nothing kept in them lasts.
    Object.assign(a, { cx: 0.5, cy: 0.5, dx: 0, dy: 0, sx: 1, sy: 1, rot: 0, zoom: 1, warp: 0 })
    frame(a)
    return a
  }
}

// What each of Beacon's own presets lights on the beat, 0 for nothing.
const PRESETS: [string, Equations, (a: Vars) => number][] = [
  ['Fractal Zoom', fractalZoom.preset, (a) => a.q10!],
  ['Milky Way', milkyWay.preset, (a) => a.q21!],
  ['Cover Glow', coverGlow.preset, (a) => a.q3!],
  // The ripple and the lift start at the beat's time.
  ['Cover Stage', coverStage.preset, (a) => Math.max(0, 1 - a.q4! * 2.2)],
]

describe.each(PRESETS)('%s on the analysed beat', (_, preset, lit) => {
  afterEach(() => showBeat(null))

  it('lights up on a beat heard, once', () => {
    const step = run(preset)
    showBeat({ index: 4, strength: 1 })
    const levels = Array.from({ length: 40 }, () => lit(step()))
    const peak = Math.max(...levels)
    expect(peak).toBeGreaterThan(0.2)
    // The same beat frame after frame: dying away, not lit again.
    expect(levels.at(-1)!).toBeLessThan(peak * 0.2)
  })

  it('takes nothing from the bass while it has the analysed beats', () => {
    const step = run(preset, 2)
    showBeat({ index: 4, strength: 0 })
    const levels = Array.from({ length: 10 }, () => lit(step()))
    expect(Math.max(...levels)).toBe(0)
  })

  it('goes by the bass without them', () => {
    const loud = run(preset, 2)
    expect(Math.max(...Array.from({ length: 10 }, () => lit(loud())))).toBeGreaterThan(0.2)
    const quiet = run(preset, 1)
    expect(Math.max(...Array.from({ length: 10 }, () => lit(quiet())))).toBe(0)
  })
})

describe('the Fractal Zoom on the analysed beat', () => {
  afterEach(() => showBeat(null))

  it('flashes as strongly as the beat is heard', () => {
    const step = run(fractalZoom.preset)
    showBeat({ index: 4, strength: 0.8 })
    expect(step().q10).toBeCloseTo(0.8)
    showBeat({ index: 5, strength: 1 })
    expect(step().q10).toBe(1)
  })
})

describe('the Fractal Zoom where the drums break in', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    showBeat(null)
  })

  /** How far it zooms in over a hush's seconds. */
  function hush(step: () => Vars, from: number, until: number): number {
    const before = step().D!
    let a = step()
    for (let left = from; left > until; left -= 1 / 60) {
      showBeat({ index: 1, strength: 0, hush: { since: 20 - left, left } })
      a = step()
    }
    return a.D! - before
  }

  it('drains and slows, draws back, and shoots into the deep with the first hit', () => {
    vi.spyOn(Math, 'random').mockReturnValue(0)
    const step = run(fractalZoom.preset)
    step().D = 9
    hush(step, 12, 6)
    expect(step().q10).toBeLessThan(-0.5)
    const crawl = hush(step, 6, 4)
    expect(crawl).toBeGreaterThan(0)
    expect(hush(step, 4, 0)).toBeLessThan(-0.4)
    const from = step().D!
    showBeat({ index: 1, strength: 0, entry: 1 })
    expect(step().q10).toBeGreaterThan(0.8)
    for (let i = 0; i < 119; i++) step()
    expect(step().D! - from).toBeGreaterThan(crawl + 1.5)
  })

  it('does not draw back to before the fractal began', () => {
    vi.spyOn(Math, 'random').mockReturnValue(0)
    const step = run(fractalZoom.preset)
    step().D = 0.6
    hush(step, 4, 0)
    expect(step().D).toBeGreaterThan(0.4)
  })
})

describe('Cover Glow where the drums break in', () => {
  afterEach(() => showBeat(null))

  it('goes low in the hush, and is back with a puff of smoke on the first hit', () => {
    const step = run(coverGlow.preset)
    const wait = (frames: number) => {
      for (let i = 1; i < frames; i++) step()
      return step()
    }
    expect(step()).toMatchObject({ q10: 1, q11: 0 })
    showBeat({ index: 1, strength: 0, hush: { since: 5, left: 10 } })
    expect(wait(300).q10).toBeCloseTo(0.2)
    showBeat({ index: 1, strength: 0, entry: 1 })
    expect(step().q11).toBe(1)
    expect(wait(30).q10).toBeGreaterThan(0.95)
    expect(wait(200).q11).toBeLessThan(0.01)
  })
})

describe('Cover Stage where the drums break in', () => {
  afterEach(() => showBeat(null))

  it('closes in and sinks the cover, and has the lighthouse shine at the viewer on the hit', () => {
    const step = run(coverStage.preset)
    const hush = (from: number, until: number) => {
      let a = step()
      for (let left = from; left > until; left -= 1 / 60) {
        showBeat({ index: 1, strength: 0, hush: { since: 20 - left, left } })
        a = step()
      }
      return a
    }
    // How far the lamp points away from the viewer, 0 to 1.
    const away = (a: Vars) => (1 - Math.cos(a.q11!)) / 2
    expect(step()).toMatchObject({ q17: 0, q18: 0 })
    const { q17: dark, q18: high } = { ...hush(12, 4) }
    expect(dark).toBeGreaterThan(0.9)
    expect(high).toBeGreaterThan(-0.2)
    const turned: number[] = []
    for (let left = 4; left > 0.5; left -= 0.5) turned.push(away(hush(left, left - 0.5)))
    // Past the viewer at least once on the way.
    expect(Math.max(...turned)).toBeGreaterThan(0.6)
    expect(hush(0.5, 0).q18).toBeLessThan(-0.5)
    showBeat({ index: 1, strength: 0, entry: 1 })
    const hit = step()
    expect(away(hit)).toBeLessThan(0.01)
    expect(hit.q20).toBeGreaterThan(0.9)
    for (let i = 0; i < 300; i++) step()
    const after = step()
    expect(after.q17).toBeCloseTo(0)
    expect(after.q18).toBeCloseTo(0)
    expect(after.q20).toBeLessThan(0.01)
  })
})

describe('Ink & Paper where nobody sings', () => {
  afterEach(() => showBeat(null))

  it('paints a stroke for every beat, and turns to a new sheet when one is full', () => {
    const step = run(inkAndPaper.preset)
    const sheets = new Set<number>()
    const papers = new Set<number>()
    for (let index = 0; index < 70; index++) {
      const strokes = step().q6!
      showBeat({ index, strength: 1 })
      const a = step()
      expect(a.q6).not.toBe(strokes)
      sheets.add(a.q8!)
      papers.add(a.q4!)
    }
    expect(sheets.size).toBeGreaterThan(2)
    expect(papers).toEqual(new Set([0, 1]))
  })
})

describe('Ink & Paper in a breakdown', () => {
  afterEach(() => showBeat(null))
  const wait = (step: () => Vars, frames: number) => {
    let a = step()
    for (let i = 1; i < frames; i++) a = step()
    return a
  }
  const painted = () => {
    const step = run(inkAndPaper.preset)
    for (const index of [1, 2, 3]) {
      showBeat({ index, strength: 1 })
      wait(step, 30)
    }
    return step
  }

  it('dries up, whatever soft beats there are, and starts anew with the drums', () => {
    const step = painted()
    expect(step()).toMatchObject({ q6: 3, q13: 0, q14: 1 })
    for (let i = 0; i < 10; i++) {
      showBeat({ index: 4 + i, strength: 0.6, hush: { since: i / 2, left: 20 - i / 2 } })
      wait(step, 30)
    }
    expect(step()).toMatchObject({ q6: 3, q13: 1, q14: 0, q16: 0 })
    showBeat({ index: 14, strength: 0, entry: 1 })
    expect(step()).toMatchObject({ q6: 0, q13: 0, q14: 1 })
  })

  it('throws a splash on every beat of the last seconds, all gone with the first hit', () => {
    const step = painted()
    const splashes = [5, 4.5, 3.9, 3.4, 2.9].map((left, i) => {
      showBeat({ index: 10 + i, strength: 0, hush: { since: 20 - left, left } })
      return wait(step, 30).q16
    })
    expect(splashes).toEqual([0, 0, 1, 2, 3])
    showBeat({ index: 14, strength: 0, entry: 1 })
    expect(step()).toMatchObject({ q15: 0, q16: 0 })
  })

  it('dries up without an analysis too, and paints on with the next beat', () => {
    const step = painted()
    const { q8: sheet } = step()
    expect(wait(step, 540).q14).toBe(0)
    showBeat({ index: 4, strength: 1 })
    expect(step()).toMatchObject({ q6: 1, q8: sheet! + 1, q14: 1 })
  })
})

describe('Ink & Paper from one song to the next', () => {
  afterEach(() => vi.restoreAllMocks())

  it('does not always begin with the same strokes', () => {
    const first = (roll: number) => {
      vi.spyOn(Math, 'random').mockReturnValue(roll)
      return run(inkAndPaper.preset)().q8
    }
    expect(first(0.1)).not.toBe(first(0.6))
  })
})

describe('Ink & Paper turning its paper over', () => {
  // The sheet it begins with is drawn by lot, and with it the paper's colour.
  beforeEach(() => void vi.spyOn(Math, 'random').mockReturnValue(0))
  afterEach(() => {
    vi.restoreAllMocks()
    showBeat(null)
    showLyric(null)
  })

  const sing = (chorus: boolean) =>
    showLyric({ here: 1, gone: -1, singing: true, chorus, line: null, before: null })

  /** The frames the paper turns at, a beat every `every` frames. */
  function turns(
    step: () => Vars,
    frames: number,
    every: number,
    each: (frame: number) => void = () => {},
  ): number[] {
    let paper = step().q4
    const found: number[] = []
    for (let i = 0; i < frames; i++) {
      each(i)
      showBeat({ index: 1000 + Math.floor(i / every), strength: 1 })
      const now = step().q4
      if (now !== paper) found.push(i)
      paper = now
    }
    return found
  }

  it('does so once as the chorus begins, and once after it', () => {
    const step = run(inkAndPaper.preset)
    const chorus = (frame: number) => sing(frame >= 300 && frame < 600)
    expect(turns(step, 900, 30, chorus)).toEqual([300, 600])
  })

  it('stays as it is when the beat only comes back after a pause', () => {
    const step = run(inkAndPaper.preset)
    sing(false)
    turns(step, 60, 30)
    showBeat({ index: 1, strength: 0 })
    for (let i = 0; i < 600; i++) step()
    expect(turns(step, 300, 30)).toEqual([])
  })

  it('turns on each hit of the drums coming in, and is back after the last', () => {
    const step = run(inkAndPaper.preset)
    sing(false)
    for (let i = 0; i < 60; i++) step()
    const before = step().q4!
    const papers = [1, 2, 3, 4].map((entry) => {
      showBeat({ index: 7, strength: 0, entry })
      for (let i = 0; i < 20; i++) step()
      return step().q4
    })
    expect(papers).toEqual([1 - before, before, 1 - before, before])
    // The beat that follows does not set off another round.
    expect(turns(step, 300, 30)).toEqual([])
  })

  it('never turns fast enough to be dangerous, however wild the song', () => {
    const step = run(inkAndPaper.preset, 3)
    const found = turns(step, 3600, 3, (frame) => sing(Math.floor(frame / 10) % 2 === 0))
    expect(found.length).toBeGreaterThan(3)
    for (let i = 1; i < found.length; i++) expect(found[i]! - found[i - 1]!).toBeGreaterThan(17)
  })
})
