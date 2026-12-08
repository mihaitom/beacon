import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createTestingPinia } from '@pinia/testing'
import LoginBackdrop from '../LoginBackdrop.vue'
import { getLoginBackdrops } from '@/services/connect/fanart'

vi.mock('@/services/connect/fanart', () => ({ getLoginBackdrops: vi.fn() }))
vi.mock('@/services/preloadImage', () => ({ preloadImage: () => Promise.resolve() }))

const image = (url: string) => ({ url, logo: `${url}-logo` })

async function mountBackdrop() {
  const wrapper = mount(LoginBackdrop, {
    global: { plugins: [createTestingPinia({ createSpy: vi.fn })] },
  })
  await flushPromises()
  const shown = () => wrapper.vm.layers.urls[wrapper.vm.layers.active]
  return { wrapper, shown }
}

async function wait(ms: number) {
  vi.advanceTimersByTime(ms)
  await flushPromises()
}

describe('LoginBackdrop', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.mocked(getLoginBackdrops).mockReset()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('goes round the pictures', async () => {
    vi.mocked(getLoginBackdrops).mockResolvedValue({
      images: [image('a'), image('b')],
      more: false,
    })
    const { wrapper, shown } = await mountBackdrop()
    expect(shown()).toBe('a')
    expect(wrapper.vm.logo).toBe('a-logo')
    await wait(12_000)
    expect(shown()).toBe('b')
    expect(wrapper.vm.logo).toBe('b-logo')
    await wait(12_000)
    expect(shown()).toBe('a')
  })

  it('picks up the ones connect was still fetching', async () => {
    vi.mocked(getLoginBackdrops)
      .mockResolvedValueOnce({ images: [], more: true })
      .mockResolvedValueOnce({ images: [image('a')], more: true })
      .mockResolvedValue({ images: [image('b'), image('a')], more: false })
    const { wrapper, shown } = await mountBackdrop()
    expect(shown()).toBeNull()
    await wait(4_000)
    expect(shown()).toBe('a')
    await wait(4_000)
    expect(wrapper.vm.images).toEqual([image('a'), image('b')])
    await wait(4_000)
    expect(getLoginBackdrops).toHaveBeenCalledTimes(3)
  })

  it('stands still for anyone who has asked for less motion', async () => {
    vi.stubGlobal('matchMedia', () => ({ matches: true }))
    vi.mocked(getLoginBackdrops).mockResolvedValue({
      images: [image('a'), image('b')],
      more: false,
    })
    const { shown } = await mountBackdrop()
    await wait(12_000)
    expect(shown()).toBe('a')
    vi.unstubAllGlobals()
  })

  it('leaves the login alone when there are none to be had', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(getLoginBackdrops).mockRejectedValue(new Error('404'))
    const { shown } = await mountBackdrop()
    expect(shown()).toBeNull()
  })
})
