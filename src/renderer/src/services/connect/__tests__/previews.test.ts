import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchConnect } from '../http'
import { findPreview, storeCountry } from '../previews'

vi.mock('../http', () => ({ fetchConnect: vi.fn() }))

describe('storeCountry', () => {
  it("is the language's own country where it names none", () => {
    expect(storeCountry('de-AT')).toBe('at')
    expect(storeCountry('de')).toBe('de')
    expect(storeCountry('en')).toBe('us')
    expect(storeCountry('not a language')).toBe('')
  })
})

describe('findPreview', () => {
  beforeEach(() => {
    vi.mocked(fetchConnect).mockReset()
  })

  it('sends the id a track came with, and takes an empty answer for none', async () => {
    vi.mocked(fetchConnect).mockResolvedValue({ id: '' })
    expect(await findPreview({ artist: 'A & B', title: 'T', previewId: 'deezer:1' })).toBeNull()
    const url = new URL(vi.mocked(fetchConnect).mock.calls[0]![0], 'http://connect')
    expect(url.pathname).toBe('/previews/song')
    expect(url.searchParams.get('artist')).toBe('A & B')
    expect(url.searchParams.get('id')).toBe('deezer:1')
  })
})
