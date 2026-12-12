import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '../auth'
import { useLibraryStore } from '../library'

// The web build's values, as settings.js sets them (settings.js.template).
describe('the library client in the web build', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    window.__CONNECT_URL__ = '/api'
    window.__CONNECT_URL_BASE__ = ''
  })

  afterEach(() => {
    delete window.__CONNECT_URL__
    delete window.__CONNECT_URL_BASE__
  })

  it('asks the media server under /api/, keeping the bare /rest/ free', async () => {
    await useAuthStore().loadConnectDefaults()
    const client = useLibraryStore().client()

    expect(client.coverArtUrl('al-1')).toMatch(/^\/api\/rest\/getCoverArt\.view\?/)
    expect(client.streamUrl('s-1')).toMatch(/^\/api\/rest\/stream\.view\?/)
    expect(client.streamUrl('s-1', { format: 'mp3', bitrate: 192 })).toMatch(
      /^\/api\/stream\/local\//,
    )
  })
})
