import { afterEach, describe, expect, it, vi } from 'vitest'
import { checkForUpdate, compareVersions, isNewer, isPrerelease } from '../updateCheck'

describe('compareVersions', () => {
  it('orders releases by their numbers', () => {
    expect(isNewer('1.15.0', '1.14.9')).toBe(true)
    expect(isNewer('1.10.0', '1.9.0')).toBe(true)
    expect(isNewer('1.14.0', '1.14.0')).toBe(false)
  })

  it('puts a development build after the last release and before the next', () => {
    expect(isNewer('1.15.0-dev.0', '1.14.0')).toBe(true)
    expect(isNewer('1.15.0', '1.15.0-dev.5')).toBe(true)
    expect(isNewer('1.15.0-dev.5', '1.15.0')).toBe(false)
  })

  it('counts development builds as numbers, not as text', () => {
    expect(isNewer('1.15.0-dev.12', '1.15.0-dev.5')).toBe(true)
    expect(compareVersions('1.15.0-dev.3', '1.15.0-dev.3')).toBe(0)
  })

  it('reads a leading v the same as without', () => {
    expect(compareVersions('v1.15.0', '1.15.0')).toBe(0)
  })

  it('tells a development build from a release', () => {
    expect(isPrerelease('1.15.0-dev.3')).toBe(true)
    expect(isPrerelease('1.15.0')).toBe(false)
  })
})

describe('checkForUpdate', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  function release(tag: string, fields: Record<string, unknown> = {}) {
    return { tag_name: tag, html_url: `https://example.com/${tag}`, draft: false, ...fields }
  }

  function serve(body: unknown) {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify(body)))
    vi.stubGlobal('fetch', fetchMock)
    return fetchMock
  }

  it('asks a release build about releases only', async () => {
    const fetchMock = serve(release('v1.15.0'))

    const result = await checkForUpdate('1.14.0')

    expect(fetchMock.mock.calls[0]![0]).toMatch(/\/releases\/latest$/)
    expect(result).toEqual({
      available: true,
      latestVersion: '1.15.0',
      releaseUrl: 'https://example.com/v1.15.0',
      tag: 'v1.15.0',
    })
  })

  it('tells a development build of the next development build', async () => {
    const fetchMock = serve([
      release('v1.15.0-dev.4'),
      release('v1.15.0-dev.3'),
      release('v1.14.0'),
    ])

    const result = await checkForUpdate('1.15.0-dev.3')

    expect(fetchMock.mock.calls[0]![0]).not.toMatch(/latest/)
    expect(result.latestVersion).toBe('1.15.0-dev.4')
  })

  it('tells a development build of the release that ends its line', async () => {
    serve([release('v1.15.0-dev.4'), release('v1.15.0'), release('v1.14.0')])

    expect((await checkForUpdate('1.15.0-dev.4')).latestVersion).toBe('1.15.0')
  })

  it('has nothing for a development build ahead of every release', async () => {
    serve([release('v1.15.0-dev.2'), release('v1.14.0')])

    expect((await checkForUpdate('1.15.0-dev.2')).available).toBe(false)
  })

  it('passes over a draft', async () => {
    serve([release('v1.16.0', { draft: true }), release('v1.15.0-dev.2')])

    expect((await checkForUpdate('1.15.0-dev.1')).latestVersion).toBe('1.15.0-dev.2')
  })

  it('reports nothing when GitHub cannot be reached', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('offline')))

    expect((await checkForUpdate('1.15.0-dev.1')).available).toBe(false)
  })

  it('keeps a development build on the release channel to releases', async () => {
    const fetchMock = serve(release('v1.14.0'))

    const result = await checkForUpdate('1.15.0-dev.3', 'release')

    expect(fetchMock.mock.calls[0]![0]).toMatch(/\/releases\/latest$/)
    expect(result.available).toBe(false)
  })

  it('tells a release build on the dev channel of development builds', async () => {
    serve([release('v1.15.0-dev.1'), release('v1.14.0')])

    expect((await checkForUpdate('1.14.0', 'dev')).tag).toBe('v1.15.0-dev.1')
  })
})
