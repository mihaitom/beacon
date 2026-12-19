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

/** A client that counts how many of its album requests run at once. */
function slowAlbumClient(total: number, inFlight: { now: number; most: number }) {
  const getAlbumList2 = vi.fn(async (_type: string, size: number, offset: number) => {
    inFlight.now++
    inFlight.most = Math.max(inFlight.most, inFlight.now)
    await new Promise((resolve) => setTimeout(resolve, 1))
    inFlight.now--
    return albums(offset, Math.max(0, Math.min(size, total - offset)))
  })
  return { getAlbumList2 } as unknown as SubsonicClient
}

describe('background pace', () => {
  it('reads the whole catalog, one request at a time across catalogs', async () => {
    const inFlight = { now: 0, most: 0 }
    const [first, second] = await Promise.all([
      fetchAlbumPages(slowAlbumClient(9, inFlight), 2, undefined, [], 'background'),
      fetchAlbumPages(slowAlbumClient(5, inFlight), 2, undefined, [], 'background'),
    ])
    expect(first.map(({ id }) => id)).toEqual(albums(0, 9).map(({ id }) => id))
    expect(second).toHaveLength(5)
    expect(inFlight.most).toBe(1)
  })

  it('leaves a catalog someone is waiting for at full speed', async () => {
    const inFlight = { now: 0, most: 0 }
    await fetchAlbumPages(slowAlbumClient(20, inFlight), 2)
    expect(inFlight.most).toBeGreaterThan(1)
  })

  it('goes on after a request in the lane failed', async () => {
    const failing = {
      getAlbumList2: vi.fn().mockRejectedValue(new Error('500')),
    } as unknown as SubsonicClient
    await expect(fetchAlbumPages(failing, 2, undefined, [], 'background')).rejects.toThrow('500')
    const all = await fetchAlbumPages(albumClient(3).client, 2, undefined, [], 'background')
    expect(all).toHaveLength(3)
  })
})
