// How one scene of the Fractal Zoom gives way to the next. A Mandelbrot
// scene going on into another ends on its minibrot, framed as the next
// scene opens on the whole set, and cuts there. Into every other scene the
// zoom dives: the next one comes up in the middle, over the last picture
// carried along. Runs the preset's own equations through the cut and checks
// that the frames on either side of it show the same points - whatever the
// shader does with them, a cut between two different views would show.
import { describe, expect, it } from 'vitest'
import fractalZoom from '@/assets/milkdrop/presets/beacon-fractal-zoom.json'

type Vars = Record<string, number>

const preset = fractalZoom.preset as { init_eqs_str: string; frame_eqs_str: string }
const MANDELBROT_SCENES = [0, 1, 2, 3, 4]
const RABBIT = 5
const BURNING_SHIP = 14

function zoom(scene: number, next: number, depth: number): () => Vars {
  const init = new Function('a', preset.init_eqs_str) as (a: Vars) => void
  const frame = new Function('a', preset.frame_eqs_str) as (a: Vars) => void
  // Loud, so the zoom moves at its fastest.
  const a: Vars = { bass: 1, mid: 1, treb: 1, bass_att: 2.5, mid_att: 2.5, treb_att: 2.5 }
  init(a)
  Object.assign(a, { sc: scene, nx: next, D: depth, fade: 1, e: 2.5 })
  return () => {
    frame(a)
    return { ...a }
  }
}

type C = [number, number]
const mul = ([a, b]: C, [c, d]: C): C => [a * c - b * d, a * d + b * c]
const turn = ([x, y]: C, angle: number): C => mul([x, y], [Math.cos(angle), Math.sin(angle)])

/** Where screen point `s` sits in the frame's own plane, as an offset
 * from its target - the shader's p. */
function offsetAt(q: Vars, s: C): C {
  const [x, y] = turn(s, q.q4!)
  return [q.q1! + x * q.q3!, q.q2! + y * q.q3!]
}

/** The point of the whole set screen point `s` shows: through the
 * minibrot before the cut, the set itself after it. */
function wholeSetBefore(q: Vars, s: C): C {
  return mul(offsetAt(q, s), [q.q27!, q.q28!])
}
function wholeSetAfter(q: Vars, s: C): C {
  const [x, y] = offsetAt(q, s)
  // A Julia scene's centre is a point of the plane itself.
  return q.q5 === 1 ? [x, y] : [q.q23! + x, q.q24! + y]
}

function runToCut(step: () => Vars): { before: Vars; after: Vars } {
  let before = step()
  for (let i = 0; i < 2000; i++) {
    const after = step()
    if (after.cut) return { before, after }
    before = after
  }
  throw new Error('No cut')
}

describe('Fractal Zoom seams', () => {
  const SEAMS = MANDELBROT_SCENES.map((scene) => [scene, (scene + 1) % MANDELBROT_SCENES.length])

  it.each(SEAMS)('scene %i goes on into scene %i through its minibrot', (scene, next) => {
    const step = zoom(scene, next, 30)
    let lowest = 1
    let earlier = step()
    let before = step()
    let after = step()
    for (let i = 0; i < 20000 && !after.cut; i++) {
      ;[earlier, before, after] = [before, after, step()]
      lowest = Math.min(lowest, after.fade!)
    }
    expect(after.sc).toBe(next)
    // Straight on, no fade to black.
    expect(lowest).toBe(1)
    // Blended all but the last frame's step over into the whole set.
    expect(before.q26).toBeGreaterThan(0.99)
    for (const s of [
      [0, 0],
      [0.5, 0.3],
      [-0.8, -0.45],
    ] as C[]) {
      const [x0, y0] = wholeSetBefore(earlier, s)
      const [x1, y1] = wholeSetBefore(before, s)
      const [x2, y2] = wholeSetAfter(after, s)
      // The cut moves the picture no further than a frame of zoom does.
      const frameStep = Math.hypot(x1 - x0, y1 - y0)
      expect(frameStep).toBeGreaterThan(0)
      expect(Math.hypot(x2 - x1, y2 - y1)).toBeLessThan(frameStep * 1.5)
    }
  })

  it.each([
    ['a Mandelbrot scene into a Julia set', 4, RABBIT, 35],
    ['a Mandelbrot scene into the Burning Ship', 4, BURNING_SHIP, 35],
    ['a Julia set into a Mandelbrot scene', RABBIT, 0, 25],
  ])('dives from %s without going dark', (_, scene, next, depth) => {
    const step = zoom(scene, next, depth)
    let q = step()
    while (!q.cut) {
      // Not through the minibrot, which would open on the whole set.
      expect(q.q26).toBe(0)
      expect(q.q30).toBe(0)
      q = step()
    }
    expect(q.sc).toBe(next)
    // The first frame is the last picture, where it was: the two views have
    // nothing to do with each other.
    expect([q.q30, q.q13, q.q15, q.q16]).toEqual([1, 1, 0, 0])
    // Further out than the scene opens, so it has room to come up from.
    expect(q.D).toBeLessThan(0)
    let left = q.q30!
    let frames = 0
    while (left > 0) {
      const { D } = q
      q = step()
      // q17 tells the shader how much of the old picture went since then.
      if (q.q30! > 0) expect(q.q17).toBeCloseTo(left - q.q30!, 9)
      expect(q.q30).toBeLessThan(left)
      expect(q.D).toBeGreaterThan(D!)
      expect(q.fade).toBe(1)
      left = q.q30!
      frames++
    }
    expect(q.sc).toBe(next)
    // Long enough to be seen, at 60 steps a second.
    expect(frames).toBeGreaterThan(45)
  })

  it('goes on from a Mandelbrot scene into another one often', () => {
    let through = 0
    for (let i = 0; i < 400; i++) {
      if (MANDELBROT_SCENES.includes(runToCut(zoom(RABBIT, 4, 25.9)).after.nx!)) through++
    }
    expect(through).toBeGreaterThan(120)
  })

  it('picks the scene after next at each cut', () => {
    const { after } = runToCut(zoom(4, 0, 37))
    expect(after.nx).not.toBe(after.sc)
    expect(after.nx).toBeGreaterThanOrEqual(0)
    expect(after.nx).toBeLessThan(19)
  })
})
