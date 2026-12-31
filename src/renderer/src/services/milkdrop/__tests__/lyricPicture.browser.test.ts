// A preset of Beacon's own draws the lyrics from a texture and a timing it
// is handed (see lyricPicture.ts): only a real renderer shows whether its
// shader compiles with them and they turn up on the screen.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { butterchurn } from '@/services/milkdrop/butterchurn'
import { loadPresetFile } from '@/services/milkdrop/presets'
import { LineLayer, showLines } from '../lineLayer'
import { Kind, logoSheet } from '../lyricLettering'
import { LyricPicture, lyricShape, showLyric } from '../lyricPicture'

const WIDTH = 256
const HEIGHT = 144

function shaderErrors(sources: Record<'warp' | 'comp', { frag: string }>): string[] {
  const gl = document.createElement('canvas').getContext('webgl2')!
  return [sources.warp.frag, sources.comp.frag].flatMap((source) => {
    const shader = gl.createShader(gl.FRAGMENT_SHADER)!
    gl.shaderSource(shader, source)
    gl.compileShader(shader)
    return gl.getShaderParameter(shader, gl.COMPILE_STATUS)
      ? []
      : [gl.getShaderInfoLog(shader) || 'did not compile']
  })
}

// Only a browser can measure the drawings' lines.
describe('logoSheet', () => {
  it('has the drawing for a word of the title beside logo and title', () => {
    const context = document.createElement('canvas').getContext('2d')!
    const logo = { width: 637, height: 298 }
    for (const sheet of [lyricShape('lettering', 1600, 900), lyricShape('lettering', 900, 1600)]) {
      const { marks, drawn } = logoSheet(
        context,
        { text: 'Heartbreaker', after: 4 },
        logo,
        sheet,
        () => 0.5,
      )
      expect(marks.map(({ kind }) => kind)).toContain(Kind.Scribble)
      for (const { start, takes } of [...drawn, ...marks]) {
        expect(start + takes).toBeLessThanOrEqual(2 + 1e-6)
      }
    }
  })
})

describe('LyricPicture', () => {
  it('starts a line falling from where it stood', () => {
    // Nothing lets go before the first frame.
    vi.spyOn(Math, 'random').mockReturnValue(0.5)
    let drawn: HTMLCanvasElement | null = null
    const image = {
      samplers: { lyrics: {} },
      bindTexture: (_: unknown, canvas: HTMLCanvasElement) => (drawn = canvas),
    }
    const visualizer = { renderer: { gl: {}, image } } as never
    const picture = new LyricPicture()
    const shape = lyricShape('water', 1600, 900)
    /** The box round what is drawn in one channel. */
    const box = (channel: number) => {
      const { width, height } = drawn!
      const { data } = drawn!.getContext('2d')!.getImageData(0, 0, width, height)
      const found = { left: width, right: 0, top: height, bottom: 0 }
      for (let i = channel; i < data.length; i += 4) {
        if (data[i]! < 128) continue
        const x = ((i - channel) / 4) % width
        const y = Math.floor(i / 4 / width)
        found.left = Math.min(found.left, x)
        found.right = Math.max(found.right, x)
        found.top = Math.min(found.top, y)
        found.bottom = Math.max(found.bottom, y)
      }
      return found
    }
    picture.step(visualizer, { key: 'a', text: 'Hello from the other side' }, 0, shape)
    const stood = box(0)
    picture.step(visualizer, null, 100, shape)
    const falls = box(1)
    for (const side of ['left', 'right', 'top', 'bottom'] as const) {
      expect(Math.abs(falls[side] - stood[side])).toBeLessThanOrEqual(2)
    }
  })

  afterEach(() => {
    showLyric(null)
    showLines(null)
    vi.restoreAllMocks()
  })

  // Where the words stand, as shares of the picture: left, top, width, height.
  // Then the milliseconds from frame to frame: they are drawn on the CPU, up to
  // a third of a second each on GitHub's machines in the two heaviest, which
  // come out the same in half as many. The others do not.
  it.each([
    ['beacon-cover-glow', [0, 0.65, 1, 0.16], 50],
    ['beacon-cover-stage', [0.52, 0.2, 0.48, 0.55], 100],
    ['beacon-milky-way', [0.1, 0.12, 0.8, 0.24], 100],
    ['beacon-strange-attractors', [0.1, 0.6, 0.8, 0.25], 50],
    ['beacon-ink-and-paper', [0.05, 0.1, 0.9, 0.7], 50],
    // Wherever there is room.
    ['beacon-fractal-zoom', [0, 0, 1, 1], 50],
  ] as const)(
    'puts the words on screen in %s',
    async (slug, [left, top, wide, high], stepMs) => {
      // The same star system in Milky Way each time.
      vi.spyOn(Math, 'random').mockReturnValue(0.5)
      const canvas = document.createElement('canvas')
      canvas.width = WIDTH
      canvas.height = HEIGHT
      const visualizer = butterchurn.createVisualizer(
        new OfflineAudioContext(2, 1, 44100),
        canvas,
        {
          width: WIDTH,
          height: HEIGHT,
          pixelRatio: 1,
        },
      )
      const file = await loadPresetFile(`builtin:${slug}`)
      // Drawing passes over a shader that does not compile.
      expect(shaderErrors(visualizer.shaderSources(file.preset))).toEqual([])
      visualizer.loadPreset(file.preset, 0)
      const shape = lyricShape(file.lyricsAs, WIDTH, HEIGHT)
      const lines = new LineLayer()
      showLines((buffer, at) => lines.upload(visualizer, buffer, at))
      const picture = new LyricPicture()
      let now = 0
      /** Bright pixels where the words stand, `ms` later. */
      const bright = (line: { key: string; text: string } | null, ms: number) => {
        for (const end = now + ms; now < end;) {
          now += stepMs
          showLyric(picture.step(visualizer, line, now, shape))
          visualizer.render({ elapsedTime: stepMs / 1000 })
        }
        const copy = document.createElement('canvas')
        copy.width = WIDTH
        copy.height = HEIGHT
        const context = copy.getContext('2d')!
        context.drawImage(canvas, 0, 0)
        const { data } = context.getImageData(
          Math.round(WIDTH * left),
          Math.round(HEIGHT * top),
          Math.round(WIDTH * wide),
          Math.round(HEIGHT * high),
        )
        let count = 0
        for (let i = 0; i < data.length; i += 4) if (data[i]! > 170) count++
        return count
      }
      const line = { key: 'a', text: 'Hello from the other side' }
      // The cover makes room first.
      bright(line, 3000)
      const sung = bright(line, 1000)
      const over = bright(null, 2000)
      expect(sung).toBeGreaterThan(over + 100)
    },
    60_000,
  )
})
