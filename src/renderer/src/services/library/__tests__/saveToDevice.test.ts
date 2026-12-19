// Saving music to this device: offered for servers that hand out their
// files, the main one included, and a refusal said in words.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { useTakeInStore } from '@/stores/takeIn'
import { ConnectApiError, fetchConnect } from '@/services/connect/http'
import { openDownload } from '@/services/download'
import { canSaveToDevice, saveToDevice } from '../saveToDevice'

vi.mock('@/services/download', () => ({ openDownload: vi.fn() }))
vi.mock('@/services/connect/http', async (original) => ({
  ...(await original<typeof import('@/services/connect/http')>()),
  fetchConnect: vi.fn(),
}))

describe('saving to this device', () => {
  let toasts: unknown[][]
  const onToast = (toast: unknown) => toasts.push(toast as unknown[])

  beforeEach(() => {
    setActivePinia(createPinia())
    toasts = []
    emitter.on('toast', onToast)
    vi.mocked(openDownload).mockReset()
    vi.mocked(fetchConnect).mockReset()
  })

  afterEach(() => {
    emitter.off('toast', onToast)
    vi.useRealTimers()
  })

  it('is offered to any account, where all of it is handed out', () => {
    useTakeInStore().sources = { '': true, friend: true, stingy: false }
    expect(canSaveToDevice(['a', 'srv:friend:b'])).toBe(true)
    expect(canSaveToDevice(['a', 'srv:stingy:b'])).toBe(false)
    expect(canSaveToDevice(['srv:unknown:b'])).toBe(false)
    expect(canSaveToDevice(['a', 'ext:x:1'])).toBe(false)
    expect(canSaveToDevice([])).toBe(false)
  })

  it('hands what connect prepared to the browser, with the session in the address', async () => {
    useAuthStore().$patch({ sessionId: 'me' })
    vi.mocked(fetchConnect).mockResolvedValue({ download: 'd1' })
    await saveToDevice({ albums: ['al'], name: 'First' })
    const url = vi.mocked(openDownload).mock.calls[0]![0]
    expect(url).toContain('/downloads/d1?')
    expect(url).toContain('session=me')
    expect(toasts).toEqual([])
  })

  it('says so when looking it up takes a while', async () => {
    vi.useFakeTimers()
    let answer: (a: unknown) => void = () => {}
    vi.mocked(fetchConnect).mockReturnValue(new Promise((resolve) => (answer = resolve)))
    const saving = saveToDevice({ artists: ['ar'], name: 'Band' })
    await vi.advanceTimersByTimeAsync(2000)
    expect(toasts.map((toast) => toast[0])).toEqual(['information'])
    answer({ download: 'd1' })
    await saving
    expect(openDownload).toHaveBeenCalled()
  })

  it('words a refusal and downloads nothing', async () => {
    vi.mocked(fetchConnect).mockRejectedValue(
      new ConnectApiError('no', { detail: 'downloads_not_allowed' }),
    )
    await saveToDevice({ songs: ['a'], name: 'One' })
    expect(openDownload).not.toHaveBeenCalled()
    expect(toasts[0]).toEqual([
      'error',
      i18n.global.t('library.saveToDevice.failed'),
      i18n.global.t('library.takeIn.refused.downloads_not_allowed'),
    ])
  })
})
