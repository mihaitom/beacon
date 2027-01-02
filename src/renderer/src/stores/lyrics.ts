import {
  bindStoredOffset,
  isSheet,
  pushOffset,
  readStoredOffset,
  releaseStoredOffset,
  sendOffsetsNow,
  writeStoredOffset,
} from '@/services/lyrics/lyricsOffsets'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { defineStore } from 'pinia'
import {
  autoLyrics,
  getLyricsByRemoteId,
  searchLyrics,
  wordTimedInstead,
  type LyricsQuery,
} from '@/services/connect/lyrics'
import type { LyricSearchResult } from '@/services/connect/types'
import {
  fromStructuredLyrics,
  parseLyrics,
  withCleanText,
  type LyricLine,
} from '@/services/lyrics/parseLrc'
import { useLibraryStore } from '@/stores/library'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { useLyricsProvidersStore } from '@/stores/lyricsProviders'
import { accountScopedKey, getAccountKey } from '@/services/accountKey'
import {
  clearLyricsStore,
  readLyrics,
  writeLyrics,
  writeManyLyrics,
} from '@/services/lyrics/lyricsStore'
import {
  NO_LYRICS,
  fetchAccountSheet,
  reportSheet,
  type AccountSheet,
  type SheetRef,
} from '@/services/lyrics/lyricsSheets'
import { isExternalSong } from '@/services/playback/preview'
import type { Song } from '@/types/library'

// Source id for a song's own embedded/ID3-tag lyrics (getLyricsBySongId.view)
// — kept alongside connect's LyricSource values ('lrclib.net', 'lrc.red',
// 'SimpMusic', 'NetEase') as the value of CachedLyrics.source /
// LyricsState.source, distinguished by not being a valid search-candidate
// source (the file isn't something you can "pick a different match" from).
export const FILE_SOURCE = 'file'

interface LyricsState {
  songId: string | null
  synced: boolean
  lines: LyricLine[]
  /** Songwriter/producer credits the source put at the top of the sheet,
   * kept out of the lines themselves — see parseLrc.ts's splitOffCredits().
   * Shown beside the source in the panel, where they stay readable, rather
   * than flashing past in the first fraction of a second. */
  credits: string[]
  loading: boolean
  error: boolean
  // Where the currently-shown lyrics came from — FILE_SOURCE, one of
  // connect's LyricSource values, or null (nothing loaded / no match).
  // Shown in the UI so a bad match is easy to trace back to its provider.
  source: string | null
  // The matched candidate's id on `source`, for reference. Null for
  // FILE_SOURCE (there's no candidate id, just "this file's own tags") and
  // while nothing is loaded.
  remoteId: string | null
  /** Others on the media server picked these, not the listener. */
  shared: boolean
  // Per-source search results for the "pick a different match" flow. Held
  // for as long as the song is playing rather than only while the picker
  // is open: finding the right sheet usually takes several tries, and
  // re-running the search on every open meant a lookup at every provider
  // and a spinner between each one. Dropped on a song change, by the
  // watcher in LyricsPanel.vue — see loadCandidates() below.
  candidates: Record<string, LyricSearchResult[]> | null
  // Which song `candidates` belongs to, so the held list is only reused
  // for the song it was actually searched for.
  candidatesSongId: string | null
  candidatesLoading: boolean
  /** Which song is being searched for, so that the next one's search neither
   * waits for it nor takes its answer. */
  candidatesSearchedFor: string | null
  // Seconds to shift this song's line timestamps by before comparing
  // against playback position — positive delays the lyrics (use when they
  // fire too early), negative advances them. Per-song because the mismatch
  // comes from the *matched lyrics source* being a slightly different
  // edit/version than *this* audio file, not from anything global.
  offset: number
}

interface CachedPositive {
  synced: boolean
  lines: LyricLine[]
  // Absent on entries cached before credits were split out; treated as
  // none, which is what they were showing anyway.
  credits?: string[]
  source: string
  remoteId: string | null
  // When this was stored — only consulted for lyrics that came from a
  // third-party provider (see shouldRecheckFile()). Absent on entries
  // written before this existed, which is treated as "long ago" so they
  // get their one re-check.
  cachedAt?: number
  /** Chosen by hand, here or on another device: neither the file's own
   * lyrics nor another match replaces it. */
  picked?: boolean
  /** Picked by others on the media server: followed until the listener
   * chooses, and not reported as found here. */
  shared?: boolean
  /** A pick the account has not heard of yet, so its older sheet must not
   * take it back. */
  pickUnsent?: boolean
  /** Whether word times have been looked for everywhere, see
   * mayGetBetterTimes(). Absent on entries from before that was done. */
  wordsSettled?: boolean
  /** The sheet this one came in for because of its times. The account
   * may not have heard of that yet. */
  insteadOf?: SheetRef
}

interface CachedNegative {
  negative: true
  cachedAt: number
}

type CacheEntry = CachedPositive | CachedNegative

// How long a confirmed "nothing found anywhere" result blocks a refetch —
// long enough that normal replays of a song don't keep re-hitting the
// uncached third-party APIs for something that isn't there, short enough
// that a source adding the song later (or a metadata fix) isn't stuck
// forever.
const NEGATIVE_TTL_MS = 24 * 60 * 60 * 1000

// How long lyrics found at a third-party provider are trusted to still be
// the best available answer. Not about those lyrics going stale — it's
// that the *file* may have gained its own since, which is what someone
// tagging their library is doing, and the whole reason file lyrics are
// preferred (see fetchFileLyrics()). A week is often enough to notice a
// tagging session, rare enough that it costs one extra request to the
// user's own server per song per week.
const PROVIDER_RECHECK_MS = 7 * 24 * 60 * 60 * 1000

// Persisted across restarts, unlike the old session-only cache this
// replaces — "save every lyrics lookup we've ever made" was the explicit
// ask, not just "avoid refetching within one run." A negative entry expires
// after NEGATIVE_TTL_MS; a positive one is kept indefinitely, but one that
// came from a third-party provider is re-checked against the file itself
// from time to time (see shouldRecheckFile()) — the lyrics don't go stale,
// the question of where the best copy lives does.
//
// Kept in IndexedDB (services/lyrics/lyricsStore.ts), one record per song.
// It used to be a single localStorage blob, which put an unbounded,
// ever-growing cache inside the ~5 MB every other persisted thing in the
// app shares — see that module's own comment for what ran out first. This
// key is only read now, once, to carry an existing cache over.
const LEGACY_CACHE_KEY = 'beacon.lyricsCache'

// This session's own copy, so a song looked at twice (a replay, a re-render,
// the panel being reopened) doesn't go back to disk. The store behind it is
// per record, so unlike the old blob there is nothing to parse up front —
// this fills as songs are actually played.
let sessionCache = new Map<string, CacheEntry>()
let inFlightSongId: string | null = null
// The song asked for last. One before it can still be on its way from disk,
// and must not be shown in its place.
let wantedSongId: string | null = null
// The song shown, for what setOffset() has to tell the account.
let shownSong: Song | null = null

// Which account the cache currently holds lyrics for. Bumped whenever that
// changes, and captured by every lookup before it starts, so an answer that
// was already in flight when someone else logged in is recognized as
// belonging to the previous one and dropped rather than stored.
//
// Without it, a provider lookup started before the switch writes its result
// under a key built *after* it — song ids are only unique within one media
// server (Plex's are small integers), so that is one account's lyrics filed
// under another account's song. The artwork cache has the same guard for the
// same reason (see services/connect/coverArtBatch.ts's own `generation`).
let generation = 0

/** Records are namespaced by account rather than the store being wiped when
 * one logs out: two people sharing a browser each keep their own lyrics,
 * and switching back doesn't start from nothing. */
function storeKey(songId: string): string {
  const account = getAccountKey()
  return account ? `${account}::${songId}` : songId
}

/** Whatever is known about this song, from this session first and from disk
 * otherwise. Null when nothing is. */
async function readCacheEntry(songId: string): Promise<CacheEntry | null> {
  const started = generation
  const remembered = sessionCache.get(songId)
  if (remembered) return remembered
  const key = storeKey(songId)
  await migrateLegacyCache()
  const stored = await readLyrics<CacheEntry>(key)
  // Someone else logged in while this was reading — that entry belongs to
  // the account that has just been left.
  if (started !== generation) return null
  if (stored) sessionCache.set(songId, stored)
  return stored
}

/** `startedAt` is the generation the work behind this entry began in (see
 * `generation`); an entry from a previous one is dropped rather than
 * stored. `cachedAt` for one that is no news about where the lyrics are, and
 * leaves the file's re-check due when it was. Callers that have nothing
 * asynchronous behind them can leave it at the current one. */
function writeCacheEntry(
  songId: string,
  entry: CacheEntry,
  startedAt = generation,
  cachedAt = Date.now(),
): void {
  if (startedAt !== generation) return
  // Stamped here rather than at each call site, so no path can store a
  // provider hit without one — an entry with no timestamp counts as
  // overdue for its file re-check (see shouldRecheckFile()), which would
  // otherwise fire on every single play.
  const stamped: CacheEntry = 'negative' in entry ? entry : { ...entry, cachedAt }
  sessionCache.set(songId, stamped)
  writeLyrics(storeKey(songId), stamped)
}

/** Moves an existing cache out of the old single localStorage blob and into
 * the store, once per account per app run, and takes the old key with it.
 * Without this, upgrading would silently throw away every lyric anyone had
 * ever looked up.
 *
 * The entries go into this session's own copy as well as to the store, so
 * they keep working immediately — and keep working at all in a browser
 * where nothing can be persisted, where the store would otherwise have
 * swallowed them. */
let migrations = new Map<string, Promise<void>>()

async function migrateLegacyCache(): Promise<void> {
  const key = accountScopedKey(LEGACY_CACHE_KEY)
  let migration = migrations.get(key)
  if (migration) return migration
  migration = (async () => {
    let legacy: Record<string, CacheEntry>
    try {
      const raw = localStorage.getItem(key)
      if (!raw) return
      legacy = JSON.parse(raw) as Record<string, CacheEntry>
    } catch {
      return
    }
    const entries: [string, CacheEntry][] = []
    for (const [songId, entry] of Object.entries(legacy)) {
      if (!entry) continue
      if (!sessionCache.has(songId)) sessionCache.set(songId, entry)
      entries.push([storeKey(songId), entry])
    }
    // One write for the whole cache, not one per song: the fallback backend
    // rewrites its entire blob per call, which for a few thousand entries
    // would be a visible freeze at first launch after an upgrade.
    writeManyLyrics(entries)
    try {
      localStorage.removeItem(key)
    } catch {
      // Storage disabled between the read and now — a second run would
      // simply copy the same entries again, which costs nothing.
    }
  })()
  migrations.set(key, migration)
  return migration
}

/** Stands for the lyrics of a song that is to show none. */
const noLyricsEntry = (): CachedPositive => ({
  synced: false,
  lines: [],
  source: NO_LYRICS.source,
  remoteId: NO_LYRICS.id,
  picked: true,
  wordsSettled: true,
})

/** Has the next ensureLoaded() look the song up afresh. */
function forgetEntry(songId: string): void {
  writeCacheEntry(songId, { negative: true, cachedAt: 0 })
}

function isExpiredNegative(entry: CachedNegative): boolean {
  return Date.now() - entry.cachedAt > NEGATIVE_TTL_MS
}

/** Whether a cached hit is worth asking the file about again. Only ever
 * true for lyrics that came from a provider: the file's own are already
 * the best answer there is, so those are never re-checked, and neither is
 * a match somebody picked by hand. */
export function shouldRecheckFile(entry: CachedPositive, now = Date.now()): boolean {
  if (entry.source === FILE_SOURCE || entry.picked) return false
  return now - (entry.cachedAt ?? 0) > PROVIDER_RECHECK_MS
}

// Its lines have the same times with words as without. The others' are off
// from those of their sheet without, by up to a second.
const SAME_TIMES_SOURCE = 'lrc.red'

/** The file's own lyrics have no id. */
const sheetOf = ({ source, remoteId }: Pick<CachedPositive, 'source' | 'remoteId'>): SheetRef => ({
  source,
  id: remoteId ?? '',
})

/** Kept from before lines had an end: those sung over the next one had lost
 * their word times as well. */
function lacksEnds({ lines }: CachedPositive): boolean {
  return hasWordTimes(lines) && !lines.some((line) => line.ends !== undefined)
}

function hasWordTimes(lines: LyricLine[]): boolean {
  return lines.some((line) => line.words)
}

/** Whether it is still open if this song can have word times, or any at all. */
function mayGetBetterTimes(entry: CachedPositive): boolean {
  if (!entry.remoteId) return false
  return lacksEnds(entry) || (!hasWordTimes(entry.lines) && !entry.wordsSettled)
}

/** Called from SettingsView.vue's "clear caches" action. Only the fetched-
 * lyrics cache — deliberately leaves OFFSETS_KEY (per-song sync-offset
 * corrections, see services/lyrics/lyricsOffsets.ts) alone, since that's the user's
 * own manual work, not a re-fetchable cache. */
export function clearLyricsCache(): Promise<void> {
  sessionCache = new Map()
  // A lookup still in flight was started against what has just been thrown
  // away, and storing its answer would put back part of what someone asked
  // to be cleared.
  generation += 1
  const cleared = clearLyricsStore()
  try {
    localStorage.removeItem(accountScopedKey(LEGACY_CACHE_KEY))
  } catch {
    // Nothing to clean up if storage isn't available in the first place.
  }
  return cleared
}

/** Drops this session's copy and the in-flight guard so the next read goes
 * back to the store under the now-current account's own keys — unlike
 * clearLyricsCache() above, this deletes nothing: the previous account's
 * entries stay exactly where they are, and so do this one's, which may
 * already be there from an earlier login. Wired up once from
 * services/accountScopedStores.ts via accountKey.ts's onAccountChange(). */
export function reloadLyricsCacheForAccount(): void {
  sessionCache = new Map()
  migrations = new Map()
  inFlightSongId = null
  generation += 1
}

/** What the providers are asked with. The ISRC is only worth a request to
 * the user's own server when lrc.red, the one provider that looks it up, is
 * among them - Song deliberately doesn't carry it (see RawSongDetail). A
 * server that cannot answer just means the search goes by title. */
async function lyricsQuery(song: Song, sources: readonly string[]): Promise<LyricsQuery> {
  const query: LyricsQuery = {
    name: song.title,
    artist: song.artist,
    album: song.album,
    duration: song.duration,
  }
  if (!sources.includes('lrc.red')) return query
  try {
    const details = await useLibraryStore().client().getSongDetails(song.id)
    const isrc = details.isrc?.filter((code) => code.trim().length > 0)
    return isrc?.length ? { ...query, isrc } : query
  } catch {
    return query
  }
}

/** The song's own embedded/ID3-tag lyrics, if its server exposes them —
 * tried before the third-party lookup below since it matches this exact
 * file rather than "some song with this name/artist" that may be a
 * different edit. Null (not an error) on any server that doesn't support
 * the OpenSubsonic extension, same as a genuine "no lyrics tagged". */
async function fetchFileLyrics(song: Song): Promise<CachedPositive | null> {
  // Skipped entirely where the server has no such thing to answer with
  // (Plex, see services/capabilities.ts) — the call would otherwise be
  // made and thrown away once per track played, for an answer already
  // known in advance.
  if (!useLinkedServersStore().capabilitiesOf(song.id).fileLyrics) return null
  const candidates = await useLibraryStore().client().getLyricsBySongId(song.id)
  const best = candidates.find((c) => c.synced) ?? candidates[0]
  if (!best || best.line.length === 0) return null
  const parsed = fromStructuredLyrics(best)
  if (parsed.lines.length === 0) return null
  return {
    synced: parsed.synced,
    lines: parsed.lines,
    credits: parsed.credits,
    source: FILE_SOURCE,
    remoteId: null,
  }
}

/** The words of a sheet the account names, or null where they cannot be
 * had: a provider switched off in Settings is not asked for them either. */
async function fetchSheet(sheet: AccountSheet): Promise<CachedPositive | null> {
  if (sheet.source === NO_LYRICS.source) return noLyricsEntry()
  if (!useLyricsProvidersStore().enabled.some((source) => source === sheet.source)) return null
  try {
    const raw = await getLyricsByRemoteId(sheet.source, sheet.id)
    const parsed = raw ? parseLyrics(raw) : null
    if (!parsed || parsed.lines.length === 0) return null
    return {
      synced: parsed.synced,
      lines: parsed.lines,
      credits: parsed.credits,
      source: sheet.source,
      remoteId: sheet.id,
      picked: sheet.picked,
      shared: sheet.shared,
    }
  } catch (error) {
    console.error('[lyrics] Failed to fetch the account’s sheet:', error)
    return null
  }
}

// A correction only fits the sheet it was made for. Kept for this session, as
// finding the right match means trying one after the other and back.
const offsetsBySheet = new Map<string, number>()

/** Call before `songId` gets another sheet than `sheet`: a correction that
 * does not say what it was made for was made for this one. */
function keepOffsetWith(songId: string, sheet: SheetRef): void {
  const seconds = bindStoredOffset(songId, sheet)
  if (seconds !== null) pushOffset(songId, seconds, sheet)
}

/** Call with the sheet `songId` has had so far, before the new one is shown. */
function changeOffsetWithSheet(songId: string, from: SheetRef | null, to: SheetRef): void {
  const key = (sheet: SheetRef) => `${storeKey(songId)}::${sheet.source}::${sheet.id}`
  if (from) {
    offsetsBySheet.set(key(from), readStoredOffset(songId, from))
    keepOffsetWith(songId, from)
  }
  const theirs = offsetsBySheet.get(key(to))
  if (!theirs || theirs === readStoredOffset(songId, to)) return
  writeStoredOffset(songId, theirs, { ...to, waiting: true })
}

/** Keeps a correction made for `sheet`, and tells the account as soon as that
 * knows of the sheet. */
function saveOffset(songId: string, seconds: number, sheet: SheetRef | null): void {
  const entry = sessionCache.get(songId)
  if (sheet && entry && !('negative' in entry) && entry.pickUnsent) {
    writeStoredOffset(songId, seconds, { ...sheet, waiting: true })
    return
  }
  writeStoredOffset(songId, seconds, sheet)
  pushOffset(songId, seconds, sheet)
}

/** A sheet with word times for a song that has had another one so far, or with
 * any times at all where that one has none. Null
 * where there is none, undefined where it is not to be replaced or that
 * could not be found out. */
async function findBetterTimes(
  song: Song,
  current: CachedPositive,
): Promise<CachedPositive | null | undefined> {
  const enabled = useLyricsProvidersStore().enabled
  const mayAsk = (name: string) => enabled.some((source) => source === name)
  if (current.picked || current.shared || !mayAsk(current.source)) return undefined
  // Made by hand, and only right for the sheet it was made for.
  const insteadOf = sheetOf(current)
  if (readStoredOffset(song.id, insteadOf) !== 0) return undefined
  try {
    const found = await wordTimedInstead(await lyricsQuery(song, enabled), insteadOf, enabled)
    if (readStoredOffset(song.id, insteadOf) !== 0) return undefined
    const parsed = found && parseLyrics(found.lyrics)
    const better = (parsed && hasWordTimes(parsed.lines)) || (!current.synced && parsed?.synced)
    if (!parsed || !better) return null
    return {
      synced: parsed.synced,
      lines: parsed.lines,
      credits: parsed.credits,
      source: found!.source,
      remoteId: found!.id,
      wordsSettled: true,
      insteadOf: isSheet({ source: found!.source, id: found!.id }, insteadOf)
        ? undefined
        : insteadOf,
    }
  } catch (error) {
    console.error('[lyrics] Failed to look for word times:', error)
    return undefined
  }
}

/** The same sheet once more, for its word times: all there is for one picked
 * by hand, and the first place to look where its lines keep their times.
 * Undefined where it is not to be replaced or could not be had. */
async function sameSheetAgain(
  song: Song,
  { source, remoteId, picked = false, shared }: CachedPositive,
): Promise<CachedPositive | undefined> {
  const sheet = { source, id: remoteId! }
  const chosen = picked || shared
  if (source !== SAME_TIMES_SOURCE && (!chosen || readStoredOffset(song.id, sheet) !== 0)) {
    return undefined
  }
  const again = await fetchSheet({ ...sheet, picked, shared })
  return again ? { ...again, wordsSettled: true } : undefined
}

export const useLyricsStore = defineStore('lyrics', {
  state: (): LyricsState => ({
    songId: null,
    synced: false,
    lines: [],
    credits: [],
    loading: false,
    error: false,
    source: null,
    remoteId: null,
    shared: false,
    candidates: null,
    candidatesSongId: null,
    candidatesLoading: false,
    candidatesSearchedFor: null,
    offset: 0,
  }),

  getters: {
    /** Whether the song shows no lyrics because that was picked. */
    turnedOff: (state): boolean => state.source === NO_LYRICS.source,
  },

  actions: {
    /** Fetches (or reuses the persisted cache for) `song`'s lyrics. Not
     * called eagerly on every song change — only when the lyrics are
     * actually on screen, which is Now Playing's own panel: see
     * LyricsPanel.vue's one consumer, NowPlayingView.vue. */
    /** Re-asks the file about a song whose cached lyrics came from a
     * third-party provider. Written for the case that actually happens:
     * someone tags their library *after* having played the song, which
     * used to leave Beacon showing the provider's copy forever, since a
     * positive cache entry was never revisited.
     *
     * Silent either way — no loading state, no error surface. If the file
     * has lyrics now they replace what's on screen; if not, the existing
     * entry is kept and simply marked as checked, so this doesn't run
     * again for another week. */
    async recheckFileLyrics(song: Song, cached: CachedPositive): Promise<void> {
      const startedAt = generation
      let fromFile: CachedPositive | null = null
      try {
        fromFile = await fetchFileLyrics(song)
      } catch {
        // A failed re-check leaves the cached lyrics exactly as they were,
        // including their age, so the next play tries again.
        return
      }
      // Changed meanwhile, by a pick say: that is the newer word.
      if (sessionCache.get(song.id) !== cached) return
      if (fromFile) keepOffsetWith(song.id, sheetOf(cached))
      writeCacheEntry(song.id, fromFile ?? cached, startedAt)
      // The song may have changed while this was in flight — the point of
      // this call is the *next* play either way, not overwriting whatever
      // is on screen now.
      if (!fromFile || this.songId !== song.id) return
      this.show(fromFile)
    },

    /** Null for a song without lyrics, or none yet. */
    show(entry: CachedPositive | null): void {
      this.synced = entry?.synced ?? false
      this.lines = entry?.lines ?? []
      this.credits = entry?.credits ?? []
      this.source = entry?.source ?? null
      this.remoteId = entry?.remoteId ?? null
      this.shared = entry?.shared ?? false
      this.refreshOffset()
    },

    /** Brings what this device has for `song` in step with the account's
     * sheet: takes over another device's, or reports its own where the
     * account has none. The file's own lyrics only give way to a pick. */
    async followAccountSheet(song: Song): Promise<void> {
      const startedAt = generation
      const entry = sessionCache.get(song.id)
      const own = entry && !('negative' in entry) ? entry : null
      let sheet: AccountSheet | null | undefined = null
      // The last sheet's correction first: with the pick in place, the account
      // takes none for another.
      if (own?.pickUnsent) await sendOffsetsNow()
      else {
        releaseStoredOffset(song.id, null)
        sheet = await fetchAccountSheet(song.id)
      }
      this.refreshOffset()
      const takenBack = own?.source === NO_LYRICS.source && !own.pickUnsent && !sheet?.picked
      if (takenBack && sheet !== undefined) {
        if (startedAt !== generation || sessionCache.get(song.id) !== entry) return
        forgetEntry(song.id)
        if (this.songId === song.id) await this.ensureLoaded(song)
        return
      }
      const replaced = own?.insteadOf
      const outdated =
        !!sheet && !sheet.picked && !sheet.shared && !!replaced && isSheet(sheet, replaced)
      if ((sheet === null || outdated) && own?.remoteId && !own.shared) {
        sheet = await reportSheet(
          song.id,
          { source: own.source, id: own.remoteId, picked: own.picked ?? false },
          replaced,
        )
      }
      // Changed while the account was being asked, by a pick say: that is
      // the newer word.
      const superseded = () => startedAt !== generation || sessionCache.get(song.id) !== entry
      if (!sheet || superseded()) return
      if (own?.pickUnsent) releaseStoredOffset(song.id, sheet)
      if (own && own.source === sheet.source && own.remoteId === sheet.id) {
        const shared = !!sheet.shared
        if (own.pickUnsent || !!own.picked !== sheet.picked || !!own.shared !== shared) {
          const { picked } = sheet
          writeCacheEntry(song.id, { ...own, picked, shared, pickUnsent: false }, startedAt)
          if (this.songId === song.id) this.shared = shared
        }
        return
      }
      if (own?.source === FILE_SOURCE && !sheet.picked) return
      // A desktop without its server only knows what was found before.
      if (own?.shared && !sheet.picked && !sheet.shared) return
      const theirs = await fetchSheet(sheet)
      if (!theirs || superseded()) return
      writeCacheEntry(song.id, theirs, startedAt)
      if (this.songId === song.id) this.show(theirs)
    },

    /** What is still to be asked about lyrics already on screen. In this
     * order, since a sheet picked on another device settles the second. */
    async refreshCached(song: Song): Promise<void> {
      await this.followAccountSheet(song)
      const entry = sessionCache.get(song.id)
      if (!entry || 'negative' in entry) return
      if (shouldRecheckFile(entry)) await this.recheckFileLyrics(song, entry)
      await this.fetchBetterTimes(song)
    },

    /** Gives lyrics kept without word times, or any, theirs: the same sheet once
     * more where its source has them, else one that fits it as well. Asked
     * until there is an answer, and then never again for this song. */
    async fetchBetterTimes(song: Song): Promise<void> {
      const startedAt = generation
      const entry = sessionCache.get(song.id)
      if (!entry || 'negative' in entry || !mayGetBetterTimes(entry)) return
      const { pickUnsent, cachedAt } = entry
      const again = await sameSheetAgain(song, entry)
      // What findBetterTimes() may not replace has to do with that.
      const found =
        again && hasWordTimes(again.lines) ? undefined : await findBetterTimes(song, entry)
      const timed = found === undefined ? again : found
      if (startedAt !== generation || sessionCache.get(song.id) !== entry) return
      if (!timed) {
        if (timed === null) {
          writeCacheEntry(song.id, { ...entry, wordsSettled: true }, startedAt, cachedAt)
        }
        return
      }
      writeCacheEntry(song.id, { ...timed, pickUnsent }, startedAt, cachedAt)
      if (this.songId === song.id) this.show(timed)
      if (timed.insteadOf) await this.followAccountSheet(song)
    },

    async ensureLoaded(song: Song): Promise<void> {
      wantedSongId = song.id
      shownSong = song
      // A Deezer preview is 30 seconds from somewhere in the song: synced
      // lines would run against the wrong part of it, and the server has
      // no file to ask. Shown as a song without lyrics.
      if (isExternalSong(song)) {
        this.songId = song.id
        this.loading = false
        this.error = false
        this.show(null)
        return
      }
      const startedAt = generation

      const cached = await readCacheEntry(song.id)
      if (wantedSongId !== song.id) return
      if (cached && !('negative' in cached && isExpiredNegative(cached))) {
        this.songId = song.id
        this.loading = false
        this.error = false
        this.show('negative' in cached ? null : { ...cached, lines: withCleanText(cached.lines) })
        // Shown first, checked after: whatever is cached is displayed
        // immediately, and nothing waits on the account's sheet or on the
        // file, which is asked only when it's due (see shouldRecheckFile()).
        void this.refreshCached(song)
        return
      }
      this.songId = song.id
      this.loading = true
      this.error = false
      this.show(null)
      // Another entry by the end of this is a match picked meanwhile.
      const known = sessionCache.get(song.id)
      const superseded = () => startedAt === generation && sessionCache.get(song.id) !== known
      // Already fetching this one, which shows it once it is there: this can
      // be the way back from a song played in between.
      if (inFlightSongId === song.id) return
      inFlightSongId = song.id
      try {
        let fileAnswered = true
        const [sheet, fromFile] = await Promise.all([
          fetchAccountSheet(song.id),
          fetchFileLyrics(song).catch((error) => {
            console.warn('[lyrics] The server did not say what the file has:', error)
            fileAnswered = false
            return null
          }),
        ])
        this.refreshOffset()
        let positive = fromFile
        if (sheet && (sheet.picked || !fromFile)) {
          const theirs = await fetchSheet(sheet)
          // The correction that came along is not for what is shown instead.
          if (!theirs) bindStoredOffset(song.id, sheet)
          positive = theirs ?? fromFile
        }
        // Only actually asked once something is enabled — every provider,
        // by default (see stores/lyricsProviders.ts's own comment), but
        // Settings can empty that out. `queriedProviders` (not just
        // `positive`) decides below whether a miss is worth caching:
        // skipping the lookup entirely isn't the same fact as asking and
        // getting nothing back, and caching it as a negative would leave a
        // song stuck showing "no lyrics" for NEGATIVE_TTL_MS after someone
        // changes their provider selection, for a lookup that was never
        // actually tried with the new selection.
        let queriedProviders = false
        if (!positive) {
          const enabledSources = useLyricsProvidersStore().enabled
          if (enabledSources.length > 0) {
            queriedProviders = true
            const result = await autoLyrics(await lyricsQuery(song, enabledSources), enabledSources)
            const parsed = result ? parseLyrics(result.lyrics) : null
            // Lines, not just a result: a sheet can come back holding
            // nothing but the songwriter credits, which parseLyrics moves
            // out of the lyrics (see splitOffCredits). Two names are not a
            // song, and recording them as a hit would leave the panel
            // claiming a source for lyrics it doesn't have.
            if (result && parsed && parsed.lines.length > 0) {
              positive = {
                synced: parsed.synced,
                lines: parsed.lines,
                credits: parsed.credits,
                source: result.source,
                remoteId: result.id,
                wordsSettled: !result.wordsUnknown,
              }
            }
          }
        }
        if (superseded()) return
        // Without the file's answer, what was found is due for its re-check at
        // once, and nothing found is not settled.
        if (positive) {
          writeCacheEntry(song.id, positive, startedAt, fileAnswered ? Date.now() : 0)
        } else if (queriedProviders && fileAnswered) {
          writeCacheEntry(song.id, { negative: true, cachedAt: Date.now() }, startedAt)
        }
        // Found here first, or by another device in the meantime.
        if (positive && startedAt === generation) {
          void (sheet ? this.fetchBetterTimes(song) : this.followAccountSheet(song))
        }
        // A newer song may have started while this was in flight — don't
        // let a slower, stale response overwrite what's actually playing now.
        if (this.songId !== song.id) return
        this.show(positive)
      } catch (error) {
        // Deliberately not cached (unlike a genuine "no match" above) — a
        // request failure is more likely transient than a stable fact
        // about the song, so the next ensureLoaded() call retries instead
        // of being stuck with a permanent false negative.
        console.error('[lyrics] Failed to fetch lyrics:', error)
        if (this.songId === song.id && !superseded()) this.error = true
      } finally {
        if (inFlightSongId === song.id) inFlightSongId = null
        if (this.songId === song.id) this.loading = false
      }
    },

    /** Fetches every third-party candidate for `song`, grouped by source
     * — backing the "pick a different match" affordance in LyricsPanel.vue
     * for when the automatic best match isn't the right one. Does not
     * touch the song's own file lyrics (there's nothing to "pick" there,
     * it's either tagged or it isn't). */
    async loadCandidates(song: Song): Promise<void> {
      // Already searched for this song, or searching for it right now:
      // reopening the picker shows what was found instead of asking the
      // providers again.
      if (this.candidatesSongId === song.id && this.candidates) return
      if (this.candidatesSearchedFor === song.id) return

      // The same opt-out the automatic lookup honours: with nothing enabled
      // there is nobody to ask, and connect would read an empty list as
      // "every provider".
      const enabledSources = useLyricsProvidersStore().enabled
      if (enabledSources.length === 0) {
        this.candidates = {}
        this.candidatesSongId = song.id
        return
      }

      this.candidatesLoading = true
      this.candidatesSearchedFor = song.id
      const superseded = () => this.candidatesSearchedFor !== song.id
      try {
        const results = await searchLyrics(await lyricsQuery(song, enabledSources), enabledSources)
        // The song can change while the providers are being asked.
        // Storing the result anyway would file one song's matches under
        // the next one's name and hand them straight back from the cache.
        if (superseded() || this.songId !== song.id) return
        this.candidates = results
        this.candidatesSongId = song.id
      } catch (error) {
        console.error('[lyrics] Failed to search lyrics candidates:', error)
        if (superseded()) return
        // Shown as "no matches", but deliberately not filed under the song:
        // a failed lookup should be retried on the next open, not kept.
        this.candidates = {}
      } finally {
        if (!superseded()) {
          this.candidatesLoading = false
          this.candidatesSearchedFor = null
        }
      }
    },

    clearCandidates(): void {
      this.candidates = null
      this.candidatesSongId = null
      this.candidatesLoading = false
      this.candidatesSearchedFor = null
    },

    /** Settles a held candidate's timed/untimed state from its fetched
     * sheet, so the picker stops showing it as unknown. Only for the song
     * the held list belongs to — a stale one must not be edited. */
    markCandidateSync(song: Song, source: string, id: string, synced: boolean): void {
      if (this.candidatesSongId !== song.id) return
      const candidate = this.candidates?.[source]?.find((c) => c.id === id)
      if (candidate) candidate.isSync = synced
    },

    /** Applies one specific candidate from loadCandidates() as `song`'s
     * lyrics, overwriting whatever was cached/shown before — the explicit
     * override for when the automatic best match was wrong. One that cannot
     * be had, or holds no lyrics, leaves everything as it was. */
    async selectCandidate(song: Song, source: string, id: string): Promise<void> {
      const startedAt = generation
      this.loading = true
      try {
        const raw = await getLyricsByRemoteId(source, id)
        const parsed = raw ? parseLyrics(raw) : null
        if (!parsed?.lines.length) throw new Error('The sheet has no lyrics')
        // A candidate connect could not check during the search arrives as
        // "unknown" (see connect/routes/lyrics.py's _fetch_missing_sheets).
        // The sheet is here now, so settle it.
        this.markCandidateSync(song, source, id, parsed.synced)
        if (startedAt !== generation) return
        const picked: CachedPositive = {
          synced: parsed.synced,
          lines: parsed.lines,
          credits: parsed.credits,
          source,
          remoteId: id,
          picked: true,
          pickUnsent: true,
          wordsSettled: true,
        }
        this.applyPick(song, picked)
      } catch (error) {
        console.error('[lyrics] Failed to load selected lyrics candidate:', error)
        emitter.emit('toast', ['error', i18n.global.t('tasks.failed'), source])
      } finally {
        if (this.songId === song.id) this.loading = false
      }
    },

    /** Shows what was picked by hand, and tells the account. */
    applyPick(song: Song, picked: CachedPositive): void {
      const before = sessionCache.get(song.id)
      const from = before && !('negative' in before) ? sheetOf(before) : null
      changeOffsetWithSheet(song.id, from, sheetOf(picked))
      writeCacheEntry(song.id, picked)
      void this.followAccountSheet(song)
      if (this.songId !== song.id) return
      this.error = false
      this.show(picked)
    },

    /** For a song none of the matches fit, or that has nothing to sing. */
    turnOff(song: Song): void {
      this.applyPick(song, { ...noLyricsEntry(), pickUnsent: true })
    },

    /** Takes turnOff() back: the song is looked up as if for the first time.
     * Not without the account, which would only turn them off again. */
    async turnOnAgain(song: Song): Promise<void> {
      const startedAt = generation
      this.loading = true
      const answer = await reportSheet(song.id, { ...NO_LYRICS, picked: false }, NO_LYRICS)
      if (startedAt !== generation) return
      if (answer === undefined) {
        emitter.emit('toast', ['error', i18n.global.t('tasks.failed'), song.title])
        if (this.songId === song.id) this.loading = false
        return
      }
      forgetEntry(song.id)
      if (this.songId === song.id) await this.ensureLoaded(song)
    },

    /** Sets the current song's timing offset to an absolute value (unlike
     * adjustOffset below, not relative to whatever it already was) and
     * persists it. Used by the "click the line being sung" calibration
     * flow in LyricsPanel.vue, which computes the exact offset needed in
     * one shot rather than nudging toward it. No-op with nothing loaded. */
    setOffset(offsetSeconds: number): void {
      if (!this.songId) return
      // Rounded to avoid float noise, same as adjustOffset below.
      this.offset = Math.round(offsetSeconds * 10) / 10
      // Somebody who corrects what others picked has chosen it: it must not
      // change under the correction.
      const adopted = this.shared && this.adoptShared()
      saveOffset(this.songId, this.offset, this.shownSheet())
      if (adopted && shownSong?.id === this.songId) void this.followAccountSheet(shownSong)
    },

    /** Makes what others picked the listener's own pick. */
    adoptShared(): boolean {
      const entry = this.songId ? sessionCache.get(this.songId) : undefined
      if (!entry || 'negative' in entry || !entry.shared) return false
      writeCacheEntry(this.songId!, { ...entry, shared: false, picked: true, pickUnsent: true })
      this.shared = false
      return true
    },

    /** Picks up a correction that arrived from another device for the
     * song already showing. */
    refreshOffset(): void {
      if (this.songId) this.offset = readStoredOffset(this.songId, this.shownSheet())
    },

    shownSheet(): SheetRef | null {
      return this.source ? sheetOf({ source: this.source, remoteId: this.remoteId }) : null
    },

    /** Nudges the current song's timing offset by `deltaSeconds` (typically
     * ±0.1) and persists it — see LyricsState.offset's comment on sign
     * convention. No-op with nothing loaded (nothing to offset). */
    adjustOffset(deltaSeconds: number): void {
      this.setOffset(this.offset + deltaSeconds)
    },
  },
})
