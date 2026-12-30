// The jumps name a system by its number in the preset's table: when the
// table changes order, a jump would quietly land on another system. Runs
// the preset's own equations and reads the caption it arrives at.
import { afterEach, describe, expect, it, vi } from 'vitest'
import attractors from '@/assets/milkdrop/presets/beacon-strange-attractors.json'
import { showBeat } from '../beatSignal'
import { ATTRACTOR_DESTINATIONS, jumpToSystem } from '../attractorJumps'

type Vars = Record<string, number | number[]>

function running(): (frames: number) => Vars {
  const preset = attractors.preset as { init_eqs_str: string; frame_eqs_str: string }
  const init = new Function('a', preset.init_eqs_str) as (a: Vars) => void
  const frame = new Function('a', preset.frame_eqs_str) as (a: Vars) => void
  const levels = { bass: 1, mid: 1, treb: 1, bass_att: 1, mid_att: 1, treb_att: 1 }
  const screen = { time: 0, pixelsx: 1920, pixelsy: 1080 }
  // Butterchurn's memory every equation shares (1M floats there; the
  // preset's lines end below 256k).
  const a: Vars = { ...levels, ...screen, gmegabuf: Array.from({ length: 262144 }, () => 0) }
  init(a)
  return (frames) => {
    for (let i = 0; i < frames; i++) frame(a)
    return a
  }
}

const caption = (a: Vars) => attractors.captions[(a.q32 as number) - 1]!.text

describe('Strange Attractors jumps', () => {
  afterEach(() => {
    delete (globalThis as { beaconAttractorPick?: unknown }).beaconAttractorPick
  })

  it.each(ATTRACTOR_DESTINATIONS.map((to) => [to.label, to]))(
    'lands "%s" on the system captioned the same',
    (label, to) => {
      const run = running()
      run(3)
      jumpToSystem(to)
      expect(caption(run(1))).toBe(label)
    },
  )

  it('flies over, lets the old figure go and draws the new one in full', () => {
    const run = running()
    run(3)
    jumpToSystem(ATTRACTOR_DESTINATIONS[4]!)
    const a = run(1)
    expect(a.fly).toBeGreaterThan(0)
    expect(a.built).toBeLessThan(10)
    run(1200)
    expect(caption(a)).toBe('Rössler attractor')
    expect(a.fly).toBe(0)
    expect(a.ofade).toBe(0)
    expect(a.built).toBeGreaterThanOrEqual(4096)
  })
})

describe('Strange Attractors where the drums break in', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    showBeat(null)
  })

  /** How far the figure spreads on the screen, on average. */
  function spread(a: Vars): number {
    const G = a.gmegabuf as number[]
    const points = G[200000]!
    let sum = 0
    for (let i = 0; i < points; i++)
      sum += Math.hypot((G[200003 + i * 6]! - 0.5) * 1.78, G[200004 + i * 6]! - 0.5)
    return sum / points
  }

  // How far it spreads depends on where it is seen from, so it is held
  // against one of the same system, at the same frame, that nothing happens to.
  it.each(ATTRACTOR_DESTINATIONS.map((to, i) => [to.label, i]))(
    'draws the %s together before it and bursts it open on the first hit',
    (_label, system) => {
      vi.spyOn(Math, 'random').mockReturnValue((system + 0.5) / 9)
      const run = running()
      const calm = running()
      const against = (frames: number, beat: Parameters<typeof showBeat>[0]) => {
        showBeat(beat)
        const here = spread(run(frames))
        showBeat({ index: 1, strength: 0 })
        return here / spread(calm(frames))
      }
      const hushed = (left: number) =>
        against(20, { index: 1, strength: 0, hush: { since: 20 - left, left } })
      expect(hushed(5)).toBeCloseTo(1)
      expect(hushed(0.1)).toBeLessThan(0.7)
      const entry = { index: 1, strength: 0, entry: 1 }
      const burst = Array.from({ length: 40 }, () => against(1, entry))
      expect(Math.max(...burst)).toBeGreaterThan(1.2)
      const after = run(300)
      expect(after.size).toBeCloseTo(1)
      expect(after.burst).toBeLessThan(0.01)
    },
  )
})
