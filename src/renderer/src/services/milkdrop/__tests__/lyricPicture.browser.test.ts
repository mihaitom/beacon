// A preset of Beacon's own draws the lyrics from a texture and a timing it
// is handed (see lyricPicture.ts): only a real renderer shows whether its
// shader compiles with them and they turn up on the screen.
import { afterEach, describe, expect, it } from 'vitest'
import { butterchurn } from '@/services/milkdrop/butterchurn'
import { loadPresetFile } from '@/services/milkdrop/presets'
import { LyricPicture, showLyric } from '../lyricPicture'

const WIDTH = 256
const HEIGHT = 144

describe('LyricPicture', () => {
  afterEach(() => showLyric(null))

  it('puts the words on the screen in Cover Glow', async () => {
    const canvas = document.createElement('canvas')
    canvas.width = WIDTH
    canvas.height = HEIGHT
    const visualizer = butterchurn.createVisualizer(new OfflineAudioContext(2, 1, 44100), canvas, {
      width: WIDTH,
      height: HEIGHT,
      pixelRatio: 1,
    })
    visualizer.loadPreset((await loadPresetFile('builtin:beacon-cover-glow')).preset, 0)
    const picture = new LyricPicture()
    let now = 0
    /** Bright pixels in the strip under the cover, after `frames` more. */
    const bright = (line: { key: string; text: string } | null, frames: number) => {
      for (let i = 0; i < frames; i++) {
        now += 50
        showLyric(picture.step(visualizer, line, now, false))
        visualizer.render({ elapsedTime: 0.05 })
      }
      const copy = document.createElement('canvas')
      copy.width = WIDTH
      copy.height = HEIGHT
      const context = copy.getContext('2d')!
      context.drawImage(canvas, 0, 0)
      const top = Math.round(HEIGHT * 0.65)
      const { data } = context.getImageData(0, top, WIDTH, Math.round(HEIGHT * 0.16))
      let count = 0
      for (let i = 0; i < data.length; i += 4) if (data[i]! > 170) count++
      return count
    }
    const line = { key: 'a', text: 'Hello from the other side' }
    // Up first, out of the strip: the cover makes room.
    bright(line, 40)
    const sung = bright(line, 20)
    const over = bright(null, 40)
    expect(sung).toBeGreaterThan(over + 100)
  })
})
