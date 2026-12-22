import { beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { fetchConnect } from '../http'
import { getArtistImages } from '../recommendations'

vi.mock('../http', () => ({ fetchConnect: vi.fn() }))

beforeEach(() => setActivePinia(createPinia()))

it("loads Fanart.tv's photos through connect and leaves Deezer's alone", async () => {
  const photo = 'https://assets.fanart.tv/fanart/a.jpg'
  const deezer = 'https://cdn-images.dzcdn.net/images/artist/x/250x250-0.jpg'
  vi.mocked(fetchConnect).mockResolvedValue({
    images: {
      A: { image: photo, image_large: photo, link: null },
      B: { image: deezer, image_large: deezer, link: null },
      C: null,
    },
  })

  const images = await getArtistImages(['A', 'B', 'C'], ['1', '2', '3'])

  for (const url of [images.A!.image!, images.A!.imageLarge!]) {
    expect(url).toContain('/fanart/image?')
    expect(new URL(url, 'http://x').searchParams.get('url')).toBe(photo)
  }
  expect(images.B!.image).toBe(deezer)
  expect(images.C).toBeNull()
})
