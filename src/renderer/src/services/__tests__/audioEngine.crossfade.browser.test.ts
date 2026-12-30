// Whether both songs are heard at once, at a steady level: jsdom has no Web
// Audio, so there it can only be checked that the calls were made.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { userEvent } from 'vitest/browser'
import { AudioEngine } from '@/services/audioEngine'

const RATE = 44100

/** Ten seconds of a sine, as a WAV file. */
function tone(frequency: number): string {
  const frames = RATE * 10
  const view = new DataView(new ArrayBuffer(44 + frames * 2))
  const text = (at: number, value: string) =>
    [...value].forEach((char, i) => view.setUint8(at + i, char.charCodeAt(0)))
  text(0, 'RIFF')
  view.setUint32(4, 36 + frames * 2, true)
  text(8, 'WAVEfmt ')
  view.setUint32(16, 16, true)
  view.setUint16(20, 1, true)
  view.setUint16(22, 1, true)
  view.setUint32(24, RATE, true)
  view.setUint32(28, RATE * 2, true)
  view.setUint16(32, 2, true)
  view.setUint16(34, 16, true)
  text(36, 'data')
  view.setUint32(40, frames * 2, true)
  for (let i = 0; i < frames; i++) {
    view.setInt16(44 + i * 2, 8000 * Math.sin((2 * Math.PI * frequency * i) / RATE), true)
  }
  return URL.createObjectURL(new Blob([view], { type: 'audio/wav' }))
}

describe('a crossfade by hand', () => {
  let engine: AudioEngine
  afterEach(() => engine.stop())

  it('blends one song into the other without a hole between them', async () => {
    // Chromium plays nothing before a click.
    await userEvent.click(document.body)
    engine = new AudioEngine()
    const analyser = engine.getAnalyser()
    analyser.smoothingTimeConstant = 0
    const samples = new Float32Array(analyser.fftSize)
    const read = () => {
      analyser.getFloatTimeDomainData(samples)
      const level = (frequency: number) => {
        let re = 0
        let im = 0
        samples.forEach((x, i) => {
          const at = (2 * Math.PI * frequency * i) / analyser.context.sampleRate
          re += x * Math.cos(at)
          im += x * Math.sin(at)
        })
        return (2 * Math.hypot(re, im)) / samples.length
      }
      return { old: level(500), next: level(2000) }
    }

    engine.play(tone(500))
    await vi.waitFor(() => expect(read().old).toBeGreaterThan(0.2), { timeout: 5000 })
    const full = read().old

    engine.crossfadeNext(1)
    engine.play(tone(2000))
    const seen: { old: number; next: number }[] = []
    await vi.waitFor(
      () => {
        seen.push(read())
        expect(seen.at(-1)!.next).toBeGreaterThan(full * 0.95)
        expect(seen.at(-1)!.old).toBeLessThan(full * 0.05)
      },
      { timeout: 5000, interval: 20 },
    )

    const power = seen.map(({ old, next }) => Math.hypot(old, next) / full)
    expect(Math.min(...power)).toBeGreaterThan(0.85)
    expect(Math.max(...power)).toBeLessThan(1.15)
    expect(seen.some(({ old, next }) => old > full * 0.4 && next > full * 0.4)).toBe(true)
  })
})
