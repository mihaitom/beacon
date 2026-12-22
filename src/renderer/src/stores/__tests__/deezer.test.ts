import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useDeezerStore } from '../deezer'
import { getDeezerStatus } from '@/services/connect/deezer'

vi.mock('@/services/connect/deezer', () => ({ getDeezerStatus: vi.fn() }))

const MINUTE = 60_000

describe('whether Deezer still answers', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(getDeezerStatus).mockReset()
  })

  it('is asked once for several callers, and again when the answer has run out', async () => {
    vi.mocked(getDeezerStatus).mockResolvedValue({ available: true, previews: false })
    const store = useDeezerStore()

    await Promise.all([store.ensure(MINUTE), store.ensure(MINUTE)])
    await store.ensure(2 * MINUTE)
    expect(getDeezerStatus).toHaveBeenCalledTimes(1)
    expect([store.available, store.previews]).toEqual([true, false])

    vi.mocked(getDeezerStatus).mockResolvedValue({ available: false, previews: false })
    await store.ensure(30 * MINUTE)
    expect(store.available).toBe(false)
  })

  it('takes connect not answering for no word about Deezer', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(getDeezerStatus).mockRejectedValue(new Error('offline'))
    const store = useDeezerStore()

    await store.ensure(MINUTE)
    expect([store.available, store.previews]).toEqual([true, true])

    await store.ensure(MINUTE)
    expect(getDeezerStatus).toHaveBeenCalledTimes(2)
  })
})
