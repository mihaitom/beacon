// What the preset's own equations make of the beat: which strokes stand on the
// page, when it empties, and that the paper never turns fast enough to flash.
import { afterEach, describe, expect, it } from 'vitest'
import inkAndPaper from '@/assets/milkdrop/presets/beacon-ink-and-paper.json'
import { showBeat, type BeatNow } from '../beatSignal'
import { showLyric } from '../lyricPicture'

const FPS = 60

function page() {
  const preset = inkAndPaper.preset as { init_eqs_str: string; frame_eqs_str: string }
  const init = new Function('a', preset.init_eqs_str) as (a: Record<string, number>) => void
  const frame = new Function('a', preset.frame_eqs_str) as (a: Record<string, number>) => void
  const a: Record<string, number> = { bass: 0, bass_att: 1, fps: FPS, time: 0 }
  init(a)
  let index = 0
  const run = (seconds: number, beat: Partial<BeatNow> = {}) => {
    for (let i = 0; i < Math.round(seconds * FPS); i++) {
      a.time! += 1 / FPS
      showBeat({ index, strength: 0, ...beat })
      frame(a)
    }
  }
  const hit = (beat: Partial<BeatNow> = {}) => {
    index++
    showBeat({ index, strength: 0.5, ...beat })
    frame(a)
  }
  const see = () => ({ strokes: a.q6!, sheet: a.q8!, paper: a.q4!, left: a.q14!, splashes: a.q16! })
  return { run, hit, see }
}

const sing = (chorus: boolean) => showLyric({ here: 0, gone: -1, singing: true, chorus })

describe('Ink & Paper', () => {
  afterEach(() => {
    showBeat(null)
    showLyric(null)
  })

  it('paints a stroke for every beat, and lets them stand as long as it goes on', () => {
    const { run, hit, see } = page()
    for (let i = 0; i < 4; i++) {
      hit()
      run(1.5)
    }
    expect(see()).toMatchObject({ strokes: 4, left: 1 })
  })

  it('never brings back strokes that were drying', () => {
    const { run, hit, see } = page()
    for (let i = 0; i < 4; i++) hit()
    const { sheet } = see()
    run(6.5)
    expect(see().left).toBeGreaterThan(0)
    expect(see().left).toBeLessThan(0.8)
    hit()
    expect(see()).toMatchObject({ strokes: 1, sheet: sheet + 1, left: 1 })
  })

  it('leaves the strokes alone through a fill', () => {
    const { run, hit, see } = page()
    for (let i = 0; i < 4; i++) hit()
    run(4)
    expect(see().left).toBe(1)
    hit()
    expect(see()).toMatchObject({ strokes: 5, left: 1 })
  })

  it('goes on drying through a stray beat in a rest', () => {
    const { run, hit, see } = page()
    for (let i = 0; i < 4; i++) hit()
    run(1, { rest: true })
    const { left } = see()
    hit({ rest: true })
    run(2.5, { rest: true })
    expect(left).toBeLessThan(0.8)
    expect(see()).toMatchObject({ strokes: 4, left: 0 })
  })

  it('empties the page in a breakdown and piles up paint before the drums return', () => {
    const { run, hit, see } = page()
    for (let i = 0; i < 4; i++) hit()
    run(3.2, { hush: { since: 1, left: 10 } })
    expect(see()).toMatchObject({ left: 0, splashes: 0 })
    for (let i = 0; i < 3; i++) hit({ strength: 0, hush: { since: 10, left: 2 } })
    expect(see().splashes).toBe(3)
    hit({ entry: 1 })
    expect(see()).toMatchObject({ splashes: 0, left: 1 })
  })

  it('has white paper for the chorus', () => {
    const { run, see } = page()
    sing(false)
    run(1)
    expect(see().paper).toBe(0)
    sing(true)
    run(1)
    expect(see().paper).toBe(1)
  })

  it('never turns the paper twice within 0.3 seconds', () => {
    const { run, see } = page()
    const turns: number[] = []
    let paper = see().paper
    for (let i = 0; i < 4 * FPS; i++) {
      // Everything that turns it, far faster than any song would.
      sing(i % 7 < 3)
      run(1 / FPS, { entry: 1 + (i % 5) })
      if (paper !== undefined && see().paper !== paper) turns.push(i / FPS)
      paper = see().paper
    }
    expect(turns.length).toBeGreaterThan(3)
    const apart = turns.slice(1).map((at, i) => at - turns[i]!)
    expect(Math.min(...apart)).toBeGreaterThanOrEqual(0.3 - 1e-9)
  })
})
