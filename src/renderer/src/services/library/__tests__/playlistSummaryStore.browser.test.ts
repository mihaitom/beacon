import { beforeEach, describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'
import type { PlaylistSummary } from '../playlistSummary'
import {
  clearPlaylistSummaries,
  readPlaylistSummary,
  writePlaylistSummary,
} from '../playlistSummaryStore'

// Real Chromium, for a real IndexedDB - jsdom has none.

const summary = { covers: ['a'] } as unknown as PlaylistSummary

function logIn(username: string): void {
  const auth = useAuthStore()
  auth.serverType = 'subsonic'
  auth.serverUrl = 'https://music.example'
  auth.username = username
}

async function eventually<T>(read: () => Promise<T>, want: (value: T) => boolean): Promise<T> {
  for (let attempt = 0; attempt < 200; attempt++) {
    const value = await read()
    if (want(value)) return value
    await new Promise((resolve) => setTimeout(resolve, 10))
  }
  throw new Error('the store never reached the expected state')
}

describe('playlistSummaryStore', () => {
  beforeEach(async () => {
    setActivePinia(createPinia())
    logIn('anna')
    await clearPlaylistSummaries()
  })

  it('reads back the summary kept for that version of the playlist', async () => {
    writePlaylistSummary('p1', 'v1', summary)
    const read = await eventually(
      () => readPlaylistSummary('p1', 'v1'),
      (value) => value !== null,
    )
    expect(read).toEqual(summary)
  })

  it('has nothing for a playlist changed since', async () => {
    writePlaylistSummary('p1', 'v1', summary)
    await eventually(
      () => readPlaylistSummary('p1', 'v1'),
      (value) => value !== null,
    )
    expect(await readPlaylistSummary('p1', 'v2')).toBeNull()
  })

  it('keeps one account’s summaries from another', async () => {
    writePlaylistSummary('p1', 'v1', summary)
    await eventually(
      () => readPlaylistSummary('p1', 'v1'),
      (value) => value !== null,
    )
    logIn('ben')
    expect(await readPlaylistSummary('p1', 'v1')).toBeNull()
  })

  it('forgets everything when cleared', async () => {
    writePlaylistSummary('p1', 'v1', summary)
    await eventually(
      () => readPlaylistSummary('p1', 'v1'),
      (value) => value !== null,
    )
    await clearPlaylistSummaries()
    expect(await readPlaylistSummary('p1', 'v1')).toBeNull()
  })
})
