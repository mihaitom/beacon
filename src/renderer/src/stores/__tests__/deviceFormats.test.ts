import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { formatsFor, normalizeFormats, useDeviceFormatsStore } from '../deviceFormats'
import { useConnectStore } from '../connect'
import { pushAccountSettings } from '@/services/connect/accountSettings'
import { updateDeviceFormats } from '@/services/connect/playback'

vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))
vi.mock('@/services/connect/playback', () => ({
  updateDeviceFormats: vi.fn().mockResolvedValue(undefined),
}))

const RECEIVER = { type: 'dlna' as const, name: 'Receiver' }

describe('device formats store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.clearAllMocks()
  })

  it('leaves a speaker on automatic until something is ticked for it', () => {
    expect(useDeviceFormatsStore().ticked(RECEIVER)).toEqual([])
  })

  it('keeps what was ticked, syncs it to the account and reads it back after a reload', async () => {
    const store = useDeviceFormatsStore()
    store.set(RECEIVER, ['flac', 'mp3'])

    expect(store.castPayload).toEqual({ 'dlna:Receiver': ['flac', 'mp3'] })
    await vi.waitFor(() =>
      expect(pushAccountSettings).toHaveBeenCalledWith({
        speakerFormats: { 'dlna:Receiver': ['flac', 'mp3'] },
      }),
    )
    store.formats = {}
    store.reloadForAccount()
    expect(store.ticked(RECEIVER)).toEqual(['flac', 'mp3'])
  })

  it('always keeps MP3 in a list, since everything falls back to it', () => {
    const store = useDeviceFormatsStore()
    store.set(RECEIVER, ['flac'])
    expect(store.ticked(RECEIVER)).toEqual(['flac', 'mp3'])
  })

  it('goes back to automatic when nothing is ticked', () => {
    const store = useDeviceFormatsStore()
    store.set(RECEIVER, ['flac', 'mp3'])
    store.set(RECEIVER, [])
    expect(store.castPayload).toEqual({})
  })

  it('drops what it does not know from a value another build synced', () => {
    expect(normalizeFormats(['aac', 'wav'])).toEqual(['aac', 'mp3'])
    expect(normalizeFormats(['wav'])).toEqual([])
    expect(normalizeFormats('flac')).toEqual([])
  })

  it('tells the session about it while casting, and only then', async () => {
    const store = useDeviceFormatsStore()
    store.set(RECEIVER, ['mp3'])
    await vi.waitFor(() => expect(pushAccountSettings).toHaveBeenCalled())
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(updateDeviceFormats).not.toHaveBeenCalled()

    useConnectStore().status = { targets: [RECEIVER] } as never
    store.set(RECEIVER, ['flac', 'mp3'])
    await vi.waitFor(() =>
      expect(updateDeviceFormats).toHaveBeenCalledWith({ 'dlna:Receiver': ['flac', 'mp3'] }),
    )
  })

  it('offers only what the kind of speaker can decode', () => {
    expect(formatsFor('airplay')).not.toContain('aac')
    expect(formatsFor('dlna')).not.toContain('opus')
    expect(formatsFor('chromecast')).toContain('opus')
  })
})
