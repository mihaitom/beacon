// A preset of Beacon's own draws the lyrics from a texture and a timing it
// is handed (see lyricPicture.ts): only a real renderer shows whether its
// shader compiles with them and they turn up on the screen.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { butterchurn } from '@/services/milkdrop/butterchurn'
import { loadPresetFile } from '@/services/milkdrop/presets'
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

describe('LyricPicture', () => {
  afterEach(() => {
    showLyric(null)
    vi.restoreAllMocks()
  })

  // Where the words stand, as shares of the picture: left, top, width, height.
  it.each([
    ['beacon-cover-glow', [0, 0.65, 1, 0.16]],
    ['beacon-cover-stage', [0.52, 0.2, 0.48, 0.55]],
    ['beacon-milky-way', [0.1, 0.12, 0.8, 0.24]],
  ] as const)(
    'puts the words on screen in %s',
    async (slug, [left, top, wide, high]) => {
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
      const shape = lyricShape(file.lyricsBeside === true, WIDTH, HEIGHT)
      const picture = new LyricPicture()
      let now = 0
      /** Bright pixels where the words stand, after `frames` more. */
      const bright = (line: { key: string; text: string } | null, frames: number) => {
        for (let i = 0; i < frames; i++) {
          now += 50
          showLyric(picture.step(visualizer, line, now, shape))
          visualizer.render({ elapsedTime: 0.05 })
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
      bright(line, 60)
      const sung = bright(line, 20)
      const over = bright(null, 40)
      expect(sung).toBeGreaterThan(over + 100)
    },
    30_000,
  )
})
