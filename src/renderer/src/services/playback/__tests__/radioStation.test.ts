import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useLibraryStore } from '@/stores/library'
import type { RadioStation } from '@/types/library'

const STATION: RadioStation = {
  id: 'r1',
  name: 'Harbor FM',
  streamUrl: 'http://harbor.example/live',
  homePageUrl: 'http://harbor.example',
}

/** A fresh module each time: it remembers having asked for the list. */
async function setUp(stored: RadioStation[], onServer: RadioStation[] = stored) {
  vi.resetModules()
  const { useLibraryStore: freshStore } = await import('@/stores/library')
  const { resolveRadioStation } = await import('../radioStation')
  const library = freshStore()
  library.radioStations = stored
  const fetch = vi.spyOn(library, 'fetchRadioStations').mockImplementation(async () => {
    library.radioStations = onServer
  })
  return { resolveRadioStation, fetch }
}

describe('resolveRadioStation', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    expect(useLibraryStore().radioStations).toEqual([])
  })

  it('fetches the stations when none are loaded yet', async () => {
    const { resolveRadioStation } = await setUp([], [STATION])

    expect(await resolveRadioStation(STATION.streamUrl, 'Harbor FM', null)).toEqual(STATION)
  })

  it('does not fetch with the list loaded, whether the station is in it or not', async () => {
    const { resolveRadioStation, fetch } = await setUp([STATION])

    await resolveRadioStation(STATION.streamUrl, 'Harbor FM', null)
    await resolveRadioStation('http://other.example', 'Other', null)

    expect(fetch).not.toHaveBeenCalled()
  })

  it('asks only once for a station that is nowhere', async () => {
    const { resolveRadioStation, fetch } = await setUp([])

    await resolveRadioStation('http://other.example', 'Other', null)
    await resolveRadioStation('http://other.example', 'Other', null)

    expect(fetch).toHaveBeenCalledOnce()
  })

  it('keeps the address that is playing over the stored one', async () => {
    const { resolveRadioStation } = await setUp([STATION])

    const found = await resolveRadioStation('http://cdn.example/42', 'Harbor FM', null)

    expect(found).toEqual({ ...STATION, streamUrl: 'http://cdn.example/42' })
  })
})
