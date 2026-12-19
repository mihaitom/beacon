/** Artwork that survives a reload — the on-disk half of coverArtBatch.ts's
 * cache.
 *
 * The memory cache next door makes browsing back and forth free for as long
 * as the page lives. This one covers what that cannot: a browser reload, a
 * second tab, tomorrow morning. It matters most in the Docker/web build,
 * where the app *is* a page and reloading it is a normal thing to do, and
 * where every cover it re-asks for crosses the reverse proxy twice.
 *
 * IndexedDB rather than the Cache Storage API, which would otherwise be the
 * obvious fit for "keep these image responses": Cache Storage only exists in
 * a secure context, and a self-hosted Beacon reached at http://192.168.x.y
 * is not one. IndexedDB has no such restriction, so it works everywhere this
 * app runs — including the packaged desktop build, whose renderer loads from
 * a file:// URL (Electron grants IndexedDB there; verified against the real
 * binary rather than assumed, because plain Chromium does not). A browser in
 * private mode or with site data blocked can still refuse at any point, so
 * every path here degrades to "no persistence" rather than failing: the
 * desktop app carries its own Beacon backend, whose cache
 * (connect/routes/coverart.py) already answers from memory on the same
 * machine.
 *
 * Nothing here is on the critical path twice: a miss costs one indexed
 * lookup before the request that was going to happen anyway. */

import { IdbStore } from '../idbStore'

const DB_NAME = 'beacon-artwork'
const DB_VERSION = 1
const STORE = 'images'

// How long a stored image stays good. The same month the rest of the app's
// artwork uses (connect/routes/coverart.py's own cache, and the
// Cache-Control the proxied image path hands the browser).
//
// Long, because expiry is not what keeps artwork current: a cover art id
// carries the version of the picture behind it, so re-tagging an album
// produces a different id and a different key here, and the stale entry is
// simply never asked for again. The expiry is the backstop for a server
// whose ids don't work that way — see connect/media/base.py's artwork_id
// for which do and why.
const TTL_MS = 30 * 24 * 60 * 60 * 1000

// How much disk to use at most, oldest evicted first. A large library
// browsed thoroughly would otherwise grow this without limit.
//
// Measured in bytes rather than in images, because "3000 images" says
// nothing about the space they take: three thousand list-row thumbnails are
// under ten megabytes, three thousand Now Playing covers are a few hundred,
// and three thousand artist photos would be more than a gigabyte. 250 MB is
// well within what a browser grants an origin, and holds a large library's
// covers at every size the app asks for (see CoverArt.vue's FETCH_SIZES).
const MAX_BYTES = 250 * 1024 * 1024

// Anything larger is used, but not stored — a single oversized artist photo
// is not worth a noticeable share of the budget above, and the memory cache
// still covers it for this session.
const MAX_RECORD_BYTES = 2 * 1024 * 1024

// How many writes to let by between maintenance passes. Trimming on every
// write would mean an index walk per cover; skipping it entirely would let
// the store grow past MAX_BYTES between reloads. A screenful of covers is
// dozens of writes, so this is a handful of passes per browsing session.
const WRITES_PER_MAINTENANCE = 200

interface StoredArtwork {
  key: string
  blob: Blob
  savedAt: number
  /** blob.size, kept alongside it so the budget above can be enforced
   * without reading the images themselves back out. */
  bytes: number
}

// Everything this store does in bulk (drop what has expired, drop the
// oldest when over budget) goes "in the order they were stored".
const idb = new IdbStore({
  dbName: DB_NAME,
  version: DB_VERSION,
  store: STORE,
  savedAtIndex: true,
})
const open = () => idb.open()
const run = idb.run.bind(idb)

let writesSinceMaintenance = 0
// Bumped by clear(). A read or write that started before a wipe must not
// resurrect what the wipe was for (another account's artwork), so anything
// that crosses one is dropped on the floor.
let generation = 0

/** The stored image for `key`, or null — for a miss, for an entry that has
 * aged out, and for a browser that has no store to read from. */
export async function readArtwork(key: string): Promise<Blob | null> {
  const started = generation
  const db = await open()
  if (!db) return null
  const record = (await run<StoredArtwork | undefined>(db, 'readonly', (store) =>
    store.get(key),
  )) as StoredArtwork | undefined | null
  if (!record || started !== generation) return null
  if (Date.now() - record.savedAt > TTL_MS) {
    void run(db, 'readwrite', (store) => store.delete(key))
    return null
  }
  return record.blob
}

/** Stores an image for next time. Fire-and-forget: the caller already has
 * the bytes it needs, and nothing it does depends on this landing.
 *
 * Only images are stored, never a remembered "this has no artwork" — that
 * answer is kept in memory for the session (see coverArtBatch.ts) but not
 * on disk, so a library scan that fills in the missing art shows up on the
 * next reload rather than being masked by a stale "there is none". */
export function writeArtwork(key: string, blob: Blob): void {
  if (blob.size > MAX_RECORD_BYTES) return
  const started = generation
  void (async () => {
    const db = await open()
    if (!db || started !== generation) return
    await run(db, 'readwrite', (store) =>
      store.put({ key, blob, savedAt: Date.now(), bytes: blob.size }),
    )
    writesSinceMaintenance += 1
    if (writesSinceMaintenance >= WRITES_PER_MAINTENANCE) {
      writesSinceMaintenance = 0
      await maintain(db)
    }
  })()
}

/** Throws away everything stored. Called when the account changes: cover
 * ids are only unique within one media server, so another account's
 * library must not be shown this one's artwork. */
/** Resolves once the store is actually empty. Awaitable because Settings'
 * "clear cache" reports success to the person who pressed it, and saying so
 * while a wipe of the largest store here is still running is both untrue
 * and losable: a reload right after can abort the transaction, leaving the
 * artwork that was just declared gone still sitting there. */
export function clearArtwork(): Promise<void> {
  generation += 1
  return (async () => {
    const db = await open()
    if (!db) return
    await run(db, 'readwrite', (store) => store.clear())
  })()
}

/** Drops what has expired, then whatever no longer fits in the budget.
 * `budget` is a parameter only so a test can fill the store without
 * writing a quarter of a gigabyte first. */
async function maintain(db: IDBDatabase, budget: number = MAX_BYTES): Promise<void> {
  await expire(db)
  await idb.trimToBudget(db, budget)
}

/** Deletes everything stored longer ago than the TTL. Walks the savedAt
 * index, which is ordered oldest-first, so it stops at the first entry that
 * is still good. */
function expire(db: IDBDatabase): Promise<void> {
  return idb.transact(db, (images) => {
    // openKeyCursor, not openCursor: this only needs to know *which*
    // records to delete, and reading the values would pull every image it
    // walks past out of storage just to throw it away.
    const request = images
      .index('savedAt')
      .openKeyCursor(IDBKeyRange.upperBound(Date.now() - TTL_MS))
    request.onsuccess = () => {
      const cursor = request.result
      if (!cursor) return
      images.delete(cursor.primaryKey)
      cursor.continue()
    }
  })
}

// ── Test seams ───────────────────────────────────────────────────────────
// This module is nothing but I/O against a store nobody else can see, so
// what it does can only be checked from inside it. These four are what
// artworkStore.browser.test.ts (a real browser, for a real IndexedDB) uses;
// nothing in the app calls them.

/** The open database and the counters outlive any one test. */
export async function _resetArtworkStore(): Promise<void> {
  const db = await open()
  if (db) await run(db, 'readwrite', (images) => images.clear())
  await idb.close()
  writesSinceMaintenance = 0
  generation = 0
}

/** Puts records in directly, timestamps included — both to age an entry
 * without waiting a day for it, and to fill the store past MAX_RECORDS in
 * one transaction rather than in thousands of separate writes. */
export async function _seedForTest(records: Omit<StoredArtwork, 'bytes'>[]): Promise<void> {
  const db = await open()
  if (!db) throw new Error('no IndexedDB in this environment')
  await new Promise<void>((resolve, reject) => {
    const transaction = db.transaction(STORE, 'readwrite')
    const store = transaction.objectStore(STORE)
    for (const record of records) store.put({ ...record, bytes: record.blob.size })
    transaction.oncomplete = () => resolve()
    transaction.onerror = () => reject(transaction.error)
  })
}

/** Runs the maintenance pass that normally only happens every
 * WRITES_PER_MAINTENANCE writes, optionally against a smaller budget than
 * the real one. */
export async function _maintainNow(budget?: number): Promise<void> {
  const db = await open()
  if (db) await maintain(db, budget)
}

/** How many records are stored right now. */
export async function _countForTest(): Promise<number> {
  const db = await open()
  if (!db) return 0
  return (await run<number>(db, 'readonly', (store) => store.count())) ?? 0
}
