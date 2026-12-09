import { describe, expect, it, vi } from 'vitest'
import { fetchAlbumPages, fetchSongPages } from '../catalogFetch'
import type { SubsonicClient } from '@/services/subsonic/client'
import type { Album, Song } from '@/types/library'

const albums = (from: number, count: number) =>
  Array.from({ length: count }, (_, i) => ({ id: `a${from + i}` }) as Album)

/** A client whose album list holds `total` albums. */
function albumClient(total: number) {
  const getAlbumList2 = vi.fn(async (_type: string, size: number, offset: number) =>
    albums(offset, Math.max(0, Math.min(size, total - offset))),
  )
  return { client: { getAlbumList2 } as unknown as SubsonicClient, getAlbumList2 }
}

describe('fetchAlbumPages', () => {
  it('reads past the first wave, in order, and stops at the end', async () => {
    // 2 per page: the first page, a wave of four, and a second wave that
    // runs out halfway.
    const { client } = albumClient(13)
    const pages: string[][] = []
    const all = await fetchAlbumPages(client, 2, (page) => pages.push(page.map(({ id }) => id)))
    expect(all.map(({ id }) => id)).toEqual(albums(0, 13).map(({ id }) => id))
    expect(pages.flat()).toEqual(all.map(({ id }) => id))
  })

  it('asks once for a library that fits on one page', async () => {
    const { client, getAlbumList2 } = albumClient(1)
    await fetchAlbumPages(client, 2)
    expect(getAlbumList2).toHaveBeenCalledTimes(1)
  })
})

describe('fetchSongPages', () => {
  it('reports progress after every page', async () => {
    const songs = Array.from({ length: 5 }, (_, i) => ({ id: `s${i}` }) as Song)
    const search3 = vi.fn(
      async (_q: string, size: number, _a: number, _b: number, offset: number) => ({
        songs: songs.slice(offset, offset + size),
        totalRecordCount: songs.length,
      }),
    )
    const progress: number[] = []
    const all = await fetchSongPages({ search3 } as unknown as SubsonicClient, 2, ({ loaded }) =>
      progress.push(loaded),
    )
    expect(all).toHaveLength(5)
    expect(progress).toEqual([2, 4, 5])
  })
})
