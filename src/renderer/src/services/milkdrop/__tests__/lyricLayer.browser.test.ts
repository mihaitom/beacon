// The layer draws with the renderer's own WebGL context (see lyricLayer.ts):
// only a real one shows whether that puts words on the screen, and whether
// they stay in the preset's image once they are sung.
import { describe, expect, it } from 'vitest'
import { butterchurn } from '@/services/milkdrop/butterchurn'
import { LyricLayer, balancedRows } from '../lyricLayer'

// Black, and keeps whatever is drawn into it.
const BLACK = {
  baseVals: { decay: 1, wave_a: 0, mv_a: 0, ob_size: 0, ib_size: 0 },
  shapes: [],
  waves: [],
  init_eqs_str: '',
  frame_eqs_str: '',
  pixel_eqs_str: '',
  warp: 'shader_body { ret = texture(sampler_main, uv).rgb; }',
  comp: 'shader_body { ret = texture(sampler_main, uv).rgb; }',
}

// Draws every frame afresh, as Strange Attractors does.
const FORGETS = { ...BLACK, warp: 'shader_body { ret = vec3(0.0); }' }

function setup(preset = BLACK) {
  const canvas = document.createElement('canvas')
  canvas.width = 320
  canvas.height = 180
  const visualizer = butterchurn.createVisualizer(new OfflineAudioContext(2, 1, 44100), canvas, {
    width: 320,
    height: 180,
    pixelRatio: 1,
  })
  visualizer.loadPreset(preset, 0)
  const layer = new LyricLayer()
  let now = 0
  const frame = (line: { key: string; text: string } | null, ms = 16) => {
    now += ms
    visualizer.render({ elapsedTime: ms / 1000 })
    layer.draw(visualizer, line, now)
  }
  frame(null)
  /** Bright pixels on screen, and how high and wide they reach. */
  const bright = () => {
    const copy = document.createElement('canvas')
    copy.width = 320
    copy.height = 180
    const context = copy.getContext('2d')!
    context.drawImage(canvas, 0, 0)
    const { data } = context.getImageData(0, 0, 320, 180)
    let count = 0
    let rowSum = 0
    for (let i = 0; i < data.length; i += 4) {
      if (data[i]! < 90) continue
      count++
      rowSum += Math.floor(i / 4 / 320)
    }
    return { count, row: rowSum / count }
  }
  return { frame, bright, layer, visualizer }
}

const LINE = { key: 'a:1', text: 'Hello from the other side' }

describe('LyricLayer', () => {
  it('shows a line in the middle for as long as it is sung', () => {
    const { frame, bright } = setup()
    expect(bright().count).toBe(0)
    for (let i = 0; i < 120; i++) frame(LINE)
    const early = bright()
    expect(early.count).toBeGreaterThan(100)
    expect(Math.abs(early.row - 90)).toBeLessThan(15)
    for (let i = 0; i < 120; i++) frame(LINE)
    expect(bright().count).toBeGreaterThan(100)
  })

  it('burns a line into the preset image once it is over, the right way up', () => {
    const { frame, bright } = setup()
    // A faint row over a heavy one, so upside down would not match.
    const line = { key: 'a:1', text: '.............................. MMMMMMMMMMMMMMMM' }
    for (let i = 0; i < 120; i++) frame(line)
    const sung = bright()
    for (let i = 0; i < 4; i++) frame(null)
    const burned = bright()
    expect(burned.count).toBeGreaterThan(100)
    expect(Math.abs(burned.row - sung.row)).toBeLessThan(3)
    expect(Math.abs(sung.row - 90)).toBeGreaterThan(3)
  })

  it('leaves a trace in the preset image while the line is sung', () => {
    const { frame, bright, layer, visualizer } = setup()
    for (let i = 0; i < 120; i++) frame(LINE)
    layer.clear()
    visualizer.render()
    expect(bright().count).toBeGreaterThan(100)
  })

  it('takes a line off that nothing follows, and does not bring it back', () => {
    const { frame, bright } = setup(FORGETS)
    for (let i = 0; i < 50; i++) frame(LINE, 100)
    expect(bright().count).toBeGreaterThan(100)
    for (let i = 0; i < 80; i++) frame(LINE, 100)
    expect(bright().count).toBe(0)
  })

  it('leaves nothing behind when it is cleared', () => {
    const { frame, bright, layer, visualizer } = setup(FORGETS)
    for (let i = 0; i < 120; i++) frame(LINE)
    layer.clear()
    visualizer.render()
    expect(bright().count).toBe(0)
  })
})

describe('balancedRows', () => {
  const length = (text: string) => text.length

  it('keeps a short line whole and splits a long one evenly', () => {
    expect(balancedRows('one two', 20, length)).toEqual(['one two'])
    expect(balancedRows('aaaa bbbb cccc dddd', 16, length)).toEqual(['aaaa bbbb', 'cccc dddd'])
  })
})
