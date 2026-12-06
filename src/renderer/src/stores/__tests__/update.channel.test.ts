import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import packageJson from '../../../../../package.json'
import { useUpdateStore } from '../update'

/** The update channel picked in Settings, and the desktop app downloading
 * what the check found on it. */
describe('update store — the update channel', () => {
  const download = vi.fn().mockResolvedValue(undefined)

  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    download.mockClear()
    window.api = { updater: { download } } as unknown as Window['api']
  })

  afterEach(() => {
    delete window.api
    vi.unstubAllGlobals()
  })

  function serveReleases(tags: string[]) {
    const fetchMock = vi.fn((url: string) => {
      const releases = tags.map((tag) => ({ tag_name: tag, html_url: `https://x/${tag}` }))
      // /latest is GitHub's newest release that is not a pre-release.
      const body = url.endsWith('/latest')
        ? releases.find((r) => !r.tag_name.includes('-'))
        : releases
      return Promise.resolve(new Response(JSON.stringify(body)))
    })
    vi.stubGlobal('fetch', fetchMock)
    return fetchMock
  }

  it('hears of development builds once the dev channel is picked, and keeps it', async () => {
    serveReleases(['v99.0.0-dev.1', 'v1.0.0'])

    await useUpdateStore().setChannel('dev')

    expect(useUpdateStore().latestVersion).toBe('99.0.0-dev.1')
    setActivePinia(createPinia())
    expect(useUpdateStore().channel).toBe('dev')
  })

  it('hears of releases only on the release channel', async () => {
    serveReleases(['v99.0.0-dev.1', 'v98.0.0'])

    await useUpdateStore().setChannel('release')

    expect(useUpdateStore().latestVersion).toBe('98.0.0')
  })

  it('has the desktop app download exactly the release the check found', async () => {
    serveReleases(['v99.0.0-dev.1', 'v98.0.0'])

    await useUpdateStore().setChannel('dev')

    expect(download).toHaveBeenCalledWith('v99.0.0-dev.1')
  })

  it('downloads nothing when nothing is newer', async () => {
    serveReleases([`v${packageJson.version}`])

    await useUpdateStore().setChannel('release')

    expect(download).not.toHaveBeenCalled()
  })

  it('starts on the channel of the kind of build it is', () => {
    const expected = packageJson.version.includes('-') ? 'dev' : 'release'
    expect(useUpdateStore().channel).toBe(expected)
  })
})
