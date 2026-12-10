import { afterEach, describe, expect, it, vi } from 'vitest'
import { preloadImage } from '../preloadImage'

/** jsdom never fetches, so the stand-in fires `outcome` once a src is set. */
function stubImage(outcome: 'load' | 'error'): { fetchPriority: string; src: string }[] {
  const created: { fetchPriority: string; src: string }[] = []
  class FakeImage {
    fetchPriority = 'auto'
    onload: (() => void) | null = null
    onerror: (() => void) | null = null
    private url = ''
    constructor() {
      created.push(this)
    }
    get src(): string {
      return this.url
    }
    set src(value: string) {
      this.url = value
      queueMicrotask(() => (outcome === 'load' ? this.onload?.() : this.onerror?.()))
    }
  }
  vi.stubGlobal('Image', FakeImage)
  return created
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('preloadImage', () => {
  // At the default low priority the load sat ~15 s behind the cast
  // visualizer's stream before the backdrop could change.
  it('loads the image at high priority', async () => {
    const created = stubImage('load')

    await preloadImage('backdrop.jpg')

    expect(created).toHaveLength(1)
    expect(created[0]).toMatchObject({ fetchPriority: 'high', src: 'backdrop.jpg' })
  })

  it('resolves on a failed load too, so the caller is never left waiting', async () => {
    stubImage('error')

    await expect(preloadImage('missing.jpg')).resolves.toBeUndefined()
  })
})
