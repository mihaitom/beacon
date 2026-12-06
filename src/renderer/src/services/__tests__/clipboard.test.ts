import { afterEach, describe, expect, it, vi } from 'vitest'
import { emitter } from '@/emitter'
import { copyToClipboard } from '../clipboard'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('copyToClipboard', () => {
  it('copies the text and says so', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { clipboard: { writeText } })

    expect(await copyToClipboard('beacon')).toBe(true)
    expect(writeText).toHaveBeenCalledWith('beacon')
  })

  it('explains that copying needs https where the browser offers no clipboard', async () => {
    // What a page opened over plain http by its network address gets.
    vi.stubGlobal('navigator', {})
    const toast = vi.fn()
    emitter.on('toast', toast)

    expect(await copyToClipboard('beacon')).toBe(false)
    expect(toast).toHaveBeenCalledWith(expect.objectContaining({ level: 'information' }))
    emitter.off('toast', toast)
  })

  it('reports a refused copy as not done, without the https hint', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.stubGlobal('navigator', {
      clipboard: { writeText: vi.fn().mockRejectedValue(new Error('denied')) },
    })
    const toast = vi.fn()
    emitter.on('toast', toast)

    expect(await copyToClipboard('beacon')).toBe(false)
    expect(toast).not.toHaveBeenCalled()
    emitter.off('toast', toast)
  })
})
