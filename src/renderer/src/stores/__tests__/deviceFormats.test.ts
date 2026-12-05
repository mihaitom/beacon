import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { formatsFor, useDeviceFormatsStore } from '../deviceFormats'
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

  it('leaves a speaker on automatic until a format is picked for it', () => {
    expect(useDeviceFormatsStore().choice(RECEIVER)).toBe('auto')
  })

  it('keeps a pick, syncs it to the account and reads it back after a reload', async () => {
    const store = useDeviceFormatsStore()
    store.set(RECEIVER, 'mp3')

    expect(store.castPayload).toEqual({ 'dlna:Receiver': 'mp3' })
    await vi.waitFor(() =>
      expect(pushAccountSettings).toHaveBeenCalledWith({
        speakerFormats: { 'dlna:Receiver': 'mp3' },
      }),
    )
    store.formats = {}
    store.reloadForAccount()
    expect(store.choice(RECEIVER)).toBe('mp3')
  })

  it('forgets the speaker again when set back to automatic', () => {
    const store = useDeviceFormatsStore()
    store.set(RECEIVER, 'flac')
    store.set(RECEIVER, 'auto')
    expect(store.castPayload).toEqual({})
  })

  it('drops what it does not know from a value another build synced', () => {
    const store = useDeviceFormatsStore()
    store.setAll({ 'dlna:Receiver': 'aac', 'sonos:Kitchen': 'wav' } as never)
    expect(store.castPayload).toEqual({ 'dlna:Receiver': 'aac' })
  })

  it('tells the session about it while casting, and only then', async () => {
    const store = useDeviceFormatsStore()
    store.set(RECEIVER, 'mp3')
    await vi.waitFor(() => expect(pushAccountSettings).toHaveBeenCalled())
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(updateDeviceFormats).not.toHaveBeenCalled()

    useConnectStore().status = { targets: [RECEIVER] } as never
    store.set(RECEIVER, 'flac')
    await vi.waitFor(() =>
      expect(updateDeviceFormats).toHaveBeenCalledWith({ 'dlna:Receiver': 'flac' }),
    )
  })

  it('offers no AAC for AirPlay, which does not decode it', () => {
    expect(formatsFor('airplay')).not.toContain('aac')
    expect(formatsFor('dlna')).toContain('aac')
  })
})
