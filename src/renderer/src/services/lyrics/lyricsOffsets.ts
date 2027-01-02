/** The per-song lyrics timing corrections: read from localStorage, so a song
 * opens with its correction without waiting for anything, and kept in step
 * with the account's copy in connect (core/lyrics_offsets.py). */

import { accountScopedKey, getAccountKey } from '@/services/accountKey'
import { fetchConnect } from '@/services/connect/http'
import type { SheetRef } from './lyricsSheets'

const OFFSETS_KEY = 'beacon.lyricsOffsets'
// Beside the corrections rather than in them, which older versions read too.
const SHEETS_KEY = 'beacon.lyricsOffsetSheets'

// What others on the media server corrected. Apart from the above, which goes
// up to the account.
const SHARED_KEY = 'beacon.lyricsSharedOffsets'

// A nudge button gets pressed several times in a row.
const PUSH_DEBOUNCE_MS = 1_000
// A change that did not get through must still reach the account: an undo
// has no other way there, since nothing local is left to upload later.
const RETRY_MS = 30_000
// The most connect takes in one request.
const UPLOAD_BATCH = 500

type Offsets = Record<string, number>

interface StoredSheet extends SheetRef {
  /** The account has not heard of the pick of this sheet yet, and would turn
   * the correction away: it is only sent once it has. */
  waiting?: boolean
}

export interface SharedOffset extends SheetRef {
  seconds: number
}

type Sheets = Record<string, StoredSheet>

/** What is stored: the corrections, and the sheet each was made for as far as
 * that is known. */
interface Stored {
  offsets: Offsets
  sheets: Sheets
}

interface Correction {
  seconds: number
  sheet: StoredSheet | null
}

const unsent = new Map<string, Correction>()
/** The last change of each song, sent or not: what an older one that failed
 * must not replace. */
const latest = new Map<string, Correction>()
/** Whose changes those are: the session a request goes out with may be
 * somebody else's by then. */
let unsentFor: string | null = null
/** On their way to the account, which may still answer without them. */
let sending: [string, Correction][][] = []
let sent: Promise<unknown> = Promise.resolve()
let pushTimer: ReturnType<typeof setTimeout> | undefined

export const isSheet = (a: SheetRef, b: SheetRef) => a.source === b.source && a.id === b.id

function read<T>(key: string): Record<string, T> {
  try {
    return JSON.parse(localStorage.getItem(accountScopedKey(key)) ?? '{}') as Record<string, T>
  } catch {
    return {}
  }
}

function readAll(): Stored {
  return { offsets: read<number>(OFFSETS_KEY), sheets: read<StoredSheet>(SHEETS_KEY) }
}

function writeAll({ offsets, sheets }: Stored): void {
  try {
    localStorage.setItem(accountScopedKey(OFFSETS_KEY), JSON.stringify(offsets))
    localStorage.setItem(accountScopedKey(SHEETS_KEY), JSON.stringify(sheets))
  } catch {
    // Losing a saved offset on write failure (e.g. storage full/disabled)
    // isn't worth surfacing — the in-memory value for this session still works.
  }
}

function put({ offsets, sheets }: Stored, songId: string, { seconds, sheet }: Correction): void {
  if (seconds === 0) delete offsets[songId]
  else offsets[songId] = seconds
  if (!sheet || (seconds === 0 && !sheet.waiting)) delete sheets[songId]
  else sheets[songId] = sheet
}

function keepShared(songId: string, offsets: SharedOffset[]): void {
  const all = read<SharedOffset[]>(SHARED_KEY)
  if (!offsets.length && !all[songId]) return
  if (offsets.length) all[songId] = offsets
  else delete all[songId]
  try {
    localStorage.setItem(accountScopedKey(SHARED_KEY), JSON.stringify(all))
  } catch {
    // As in writeAll().
  }
}

function readShared(songId: string, sheet: SheetRef): number {
  const offsets = read<SharedOffset[]>(SHARED_KEY)[songId]
  return offsets?.find((offset) => isSheet(offset, sheet))?.seconds ?? 0
}

/** The correction as `sheet` is to be shown with: the listener's own, or else
 * what others made for it. Without `sheet`, whatever own there is. */
export function readStoredOffset(songId: string, sheet?: SheetRef | null): number {
  const { offsets, sheets } = readAll()
  const madeFor = sheets[songId]
  const own = sheet && madeFor && !isSheet(madeFor, sheet) ? 0 : (offsets[songId] ?? 0)
  return own || (sheet ? readShared(songId, sheet) : 0)
}

/** Whether the listener corrected other lyrics than `sheet` for this song,
 * and so has settled on those. */
export function correctedBeside(songId: string, sheet: SheetRef): boolean {
  const { offsets, sheets } = readAll()
  const madeFor = sheets[songId]
  return !!offsets[songId] && !(madeFor && isSheet(madeFor, sheet))
}

export function writeStoredOffset(
  songId: string,
  seconds: number,
  sheet: StoredSheet | null = null,
): void {
  const all = readAll()
  put(all, songId, { seconds, sheet })
  writeAll(all)
  if (!sheet) return
  // Also where that is zero: put back by hand, theirs must not return.
  const shared = read<SharedOffset[]>(SHARED_KEY)[songId] ?? []
  keepShared(
    songId,
    shared.filter((offset) => !isSheet(offset, sheet)),
  )
}

/** Ends the wait of the song's correction, now that the account has a pick:
 * sent if that is the sheet it was made for. */
export function releaseStoredOffset(songId: string, picked: SheetRef | null): void {
  const { offsets, sheets } = readAll()
  const madeFor = sheets[songId]
  if (!madeFor?.waiting) return
  const sheet = { source: madeFor.source, id: madeFor.id }
  const seconds = offsets[songId] ?? 0
  writeStoredOffset(songId, seconds, sheet)
  if (picked && isSheet(sheet, picked)) pushOffset(songId, seconds, sheet)
}

/** Notes that the song's correction was made for `sheet`, where that is not
 * known yet. Answers with the correction if this was news. */
export function bindStoredOffset(songId: string, sheet: SheetRef): number | null {
  const { offsets, sheets } = readAll()
  const seconds = offsets[songId]
  if (!seconds || sheets[songId]) return null
  writeStoredOffset(songId, seconds, sheet)
  return seconds
}

function send(corrections: [string, Correction][]): Promise<unknown> {
  const all: Stored = { offsets: {}, sheets: {} }
  for (const [songId, { seconds, sheet }] of corrections) {
    all.offsets[songId] = seconds
    if (sheet) all.sheets[songId] = sheet
  }
  return fetchConnect('/lyrics-offsets', { method: 'PUT', body: all })
}

function flush(): void {
  pushTimer = undefined
  const account = unsentFor
  if (getAccountKey() !== account) {
    unsent.clear()
    return
  }
  const batch = [...unsent]
  unsent.clear()
  sending.push(batch)
  const arrives = send(batch)
    .catch((error) => {
      console.error('[lyrics] Failed to save a correction to the account:', error)
      if (getAccountKey() !== account) return
      for (const [songId, correction] of batch) {
        if (latest.get(songId) === correction) unsent.set(songId, correction)
      }
      if (unsent.size) pushTimer ??= setTimeout(flush, RETRY_MS)
    })
    .finally(() => {
      sending = sending.filter((other) => other !== batch)
    })
  sent = Promise.all([sent, arrives])
}

/** Sends what is waiting for more nudges, and resolves once the account has
 * answered, whatever it said. */
export async function sendOffsetsNow(): Promise<void> {
  clearTimeout(pushTimer)
  if (unsent.size) flush()
  await sent
}

/** Zero goes too: it is how another device hears a correction was undone. */
export function pushOffset(songId: string, seconds: number, sheet: SheetRef | null = null): void {
  const account = getAccountKey()
  if (account !== unsentFor) {
    unsent.clear()
    unsentFor = account
  }
  const correction = { seconds, sheet }
  unsent.set(songId, correction)
  latest.set(songId, correction)
  clearTimeout(pushTimer)
  pushTimer = setTimeout(flush, PUSH_DEBOUNCE_MS)
}

/** What the account says, in the terms of what is stored here: one that does
 * not know the sheet takes away none that is known. */
function fromAccount(
  { offsets, sheets }: Stored,
  songId: string,
  seconds: number,
  sheet?: SheetRef | null,
): Correction {
  const known = offsets[songId] === seconds ? sheets[songId] : undefined
  return { seconds, sheet: sheet ?? known ?? null }
}

/** Called before the account is asked about one song; takes over what it
 * answers, unless the song was corrected here in the meantime. Null is an
 * account that knows of no correction, which takes none away. */
export function accountOffsetTaker(
  songId: string,
): (seconds?: number | null, sheet?: SheetRef | null, shared?: SharedOffset[]) => void {
  const account = getAccountKey()
  const before = readStoredOffset(songId)
  const newerHere =
    unsent.has(songId) || sending.some((batch) => batch.some(([song]) => song === songId))
  return (seconds, sheet, shared) => {
    if (newerHere || getAccountKey() !== account) return
    if (shared) keepShared(songId, shared)
    if (seconds == null) return
    const all = readAll()
    if ((all.offsets[songId] ?? 0) !== before || all.sheets[songId]?.waiting) return
    put(all, songId, fromAccount(all, songId, seconds, sheet))
    writeAll(all)
  }
}

/** Brings this device in step with the account. The account wins for songs
 * it knows; what only this device knows goes up, which is also how the
 * corrections from before this existed get there. */
export async function pullLyricsOffsets(): Promise<void> {
  const account = getAccountKey()
  // The answer may be from before any of these.
  const before = readAll().offsets
  const latestBefore = new Map(latest)
  const onTheirWay = new Set(sending.flatMap((batch) => batch.map(([songId]) => songId)))
  const { offsets: remote, sheets = {} } = await fetchConnect<{
    offsets: Offsets
    sheets?: Sheets
  }>('/lyrics-offsets')
  if (getAccountKey() !== account) return

  const all = readAll()
  const newerHere = (songId: string) =>
    unsent.has(songId) ||
    onTheirWay.has(songId) ||
    latest.get(songId) !== latestBefore.get(songId) ||
    all.offsets[songId] !== before[songId]
  const onlyHere = Object.entries(all.offsets)
    .filter(([songId]) => !(songId in remote) && !all.sheets[songId]?.waiting)
    .map(([songId, seconds]): [string, Correction] => [
      songId,
      { seconds, sheet: all.sheets[songId] ?? null },
    ])
  for (const [songId, seconds] of Object.entries(remote)) {
    if (newerHere(songId) || all.sheets[songId]?.waiting) continue
    put(all, songId, fromAccount(all, songId, seconds, sheets[songId]))
  }
  writeAll(all)

  for (let start = 0; start < onlyHere.length; start += UPLOAD_BATCH) {
    await send(onlyHere.slice(start, start + UPLOAD_BATCH))
  }
}

export function resetLyricsOffsetsForTests(): void {
  clearTimeout(pushTimer)
  pushTimer = undefined
  unsent.clear()
  sending = []
  sent = Promise.resolve()
  unsentFor = null
}
