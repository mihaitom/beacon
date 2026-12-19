/** The playlist overview's summaries, kept between runs of the app.
 *
 * A summary is derived from the playlist's whole track list, one
 * getPlaylist call each, and the overview needs one per visible card: a
 * page of 33 playlists was 33 calls on every start (measured 2026-12-09).
 * Kept with the playlist version it was made for (summaryKey()), so an
 * edited playlist is still fetched again. Per account, since playlist ids
 * are only unique within one media server. */
import { IdbStore } from '@/services/idbStore'
import { getAccountKey } from '@/services/accountKey'
import type { PlaylistSummary } from './playlistSummary'

interface StoredSummary {
  key: string
  version: string
  summary: PlaylistSummary
}

const idb = new IdbStore({ dbName: 'beacon-playlist-summaries', version: 1, store: 'summaries' })

function recordKey(playlistId: string): string {
  return `${getAccountKey() ?? ''}|${playlistId}`
}

/** The stored summary for this version of the playlist, or null. */
export async function readPlaylistSummary(
  playlistId: string,
  version: string,
): Promise<PlaylistSummary | null> {
  const db = await idb.open()
  if (!db) return null
  const record = (await idb.run(db, 'readonly', (store) => store.get(recordKey(playlistId)))) as
    StoredSummary | undefined | null
  return record?.version === version ? record.summary : null
}

/** Stores a summary for next time. Fire-and-forget. */
export function writePlaylistSummary(
  playlistId: string,
  version: string,
  summary: PlaylistSummary,
): void {
  const key = recordKey(playlistId)
  void (async () => {
    const db = await idb.open()
    if (!db) return
    await idb.run(db, 'readwrite', (store) => store.put({ key, version, summary }))
  })()
}

/** Throws away every stored summary, for Settings' "clear caches". */
export async function clearPlaylistSummaries(): Promise<void> {
  const db = await idb.open()
  if (!db) return
  await idb.run(db, 'readwrite', (store) => store.clear())
}
