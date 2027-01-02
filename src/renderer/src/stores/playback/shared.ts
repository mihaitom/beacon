/** Module-level state and helpers the playback store's action groups share. */
import { useConnectStore } from '../connect'
import { useLibraryStore } from '../library'
import type { StatusSong } from '@/services/connect/types'
import type { RadioStation, Song } from '@/types/library'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { createPositionTracker } from '@/services/playback/positionTracker'
import { createKeyedGuard } from '@/services/playback/keyedGuard'
import { createSequenceGuard } from '@/services/playback/sequenceGuard'

// Store actions, not components — no this.$emitter/this.$t here, hence
// going straight to the underlying singletons those are thin wrappers
// around. Shared by startSongRadio()/startArtistRadio()/maybeAutoplay(),
// the only three callers of getSimilarSongs2() and so the only places
// SimilarSongs2Response's plexPassRequired flag can ever come back true
// (see that type's own comment) — `titleKey` is whichever of the three
// triggered it, so the toast reads as "Song Radio: needs Plex Pass" etc.
// rather than a single generic title.
export function notifyPlexPassRequired(titleKey: string): void {
  emitter.emit('toast', {
    level: 'information',
    title: i18n.global.t(titleKey),
    message: i18n.global.t('library.plexPassRequired'),
  })
}

/** Only the songs in the selected libraries. Strict, unlike browsing's
 * fallbacks: a radio is asked for more of the same, and a song from a
 * library the listener has switched away from is not that. */
export function songsInScope(songs: Song[]): Song[] {
  const inScope = useLibraryStore().albumInScope
  return inScope ? songs.filter((song) => inScope(song.albumId)) : songs
}

/** For a radio whose every suggestion lay outside the selected libraries:
 * said, rather than silently playing from all of them. */
export function notifyNothingInLibraries(titleKey: string): void {
  emitter.emit('toast', {
    level: 'information',
    title: i18n.global.t(titleKey),
    message: i18n.global.t('library.nothingInLibraries'),
  })
}

// The seeds maybeAutoplay() already got nothing new for. Same question,
// same answer: without this, a library whose whole similar-songs pool is
// already in the queue is re-asked on every status tick — every ~2s while
// casting, since adoptCastQueue() calls the top-up on each one — for as
// long as the last song plays. A set rather than the single last-seed id
// it used to be, because the top-up now walks back through the queue for
// another seed (see maybeAutoplay) and has to remember each one it has
// already written off. Emptied wherever the queue is replaced outright.
export const autoplayExhaustedSeedIds = new Set<string>()

// Set while our own startCurrent() has told the connect backend to switch
// to a song but hasn't heard back yet — an SSE status tick can land in
// that gap still reporting the *previous* song (the backend hasn't
// processed our command yet), which reconcileFromStatus() would otherwise
// read as "a queue it doesn't recognize" and blow away the whole queue down
// to that one stale song. See reconcileFromStatus()'s early return (cast.ts).
export const localSongChangeGuard = createKeyedGuard<string>()

// Guards switchToIndex()'s catch block against rolling currentIndex back
// once it's no longer the *latest* switch attempt. Without this, a
// slow-to-fail older call (e.g. the first of two rapid Next clicks) can
// resolve its catch after a second, successful switchToIndex() has already
// moved currentIndex on, stomping it back to the wrong song. Module-level
// for the same reason as lifecycle.ts's endedEdge — this needs to survive across
// calls, not live in per-invocation local state.
export const switchToIndexGuard = createSequenceGuard()

// Radio's own counterpart, keyed by stream URL. Same race, same shape: the
// station is switched here first and /play-url told about it afterwards, so
// an SSE tick landing in that gap still reports the *previous* station -
// which reconcileFromStatus() (cast.ts) would read as another client having
// switched this shared session, and switch back to it. Reported live
// 2026-09-06 as the new station appearing in the player bar, the old one
// replacing it, and the new one returning two seconds later. Not cosmetic:
// that branch also resets the now-playing tag and the title log, so every
// flip threw away what had already arrived for the station actually
// starting.
export const localRadioChangeGuard = createKeyedGuard<string>()

// Set by playHere() until the cast it ended is seen to end: that one
// falling edge plays here instead of only loading. Every other way a cast
// ends stays silent (see prepareLocalPlayback()).
export const playHereRequest = { pending: false }

/** A song as far as connect's status knows it. */
export function songFromStatus(song: StatusSong): Song {
  return {
    id: song.id,
    title: song.title,
    artist: song.artist,
    artistId: '',
    album: song.album,
    albumId: '',
    duration: song.duration,
    trackNumber: null,
    discNumber: null,
    year: null,
    genre: null,
    coverArtId: null,
    starred: false,
    rating: 0,
    playCount: 0,
    format: null,
    bitRate: null,
    replayGain: null,
  }
}

/** The songs for `ids`, in that order: from `known` (this client's own
 * objects - rows are keyed by them), the library, or the server. Null when
 * any lookup fails, rather than a list with a hole in it. */
export async function resolveSongs(
  ids: readonly string[],
  known: readonly Song[],
): Promise<Song[] | null> {
  const library = useLibraryStore()
  const knownById = new Map(known.map((song) => [song.id, song]))
  const resolvedById = new Map<string, Song>()
  await Promise.all(
    [...new Set(ids)].map(async (id) => {
      const cached = knownById.get(id) ?? library.allSongs.find((song) => song.id === id)
      if (cached) {
        resolvedById.set(id, cached)
        return
      }
      try {
        resolvedById.set(id, await library.client().getSong(id))
      } catch (error) {
        console.error('[playback] Failed to resolve a song connect reported:', id, error)
      }
    }),
  )
  if (ids.some((id) => !resolvedById.has(id))) return null
  return ids.map((id) => resolvedById.get(id)!)
}

// Smooths cast playback's position — see positionTracker.ts's own comment
// for why and how. The status tick's position is server-authoritative and
// buffering-delay-calibrated (see connect/core/cast_position.py's
// apply_position_offset) — exactly what record() should anchor to.
export const positionTracker = createPositionTracker()

/** Whether what plays is connect's to report: a cast, unless connect is too
 * old to (ConnectStatus.play_counted). */
export function connectCountsPlays(): boolean {
  const connect = useConnectStore()
  return connect.isActive && connect.status?.play_counted !== undefined
}

/** Tells the media server what plays now - not that it counts as played. */
export function announceNowPlaying(songId: string): void {
  if (connectCountsPlays()) return
  void useLibraryStore()
    .client()
    .scrobble(songId, false)
    .catch((error) => console.error('[scrobble] now-playing failed:', error))
}

/** Module state more than one group of actions writes - plain `let`s
 * until the store was split, and an imported binding cannot be
 * reassigned. Outside Pinia's state on purpose, like the guards. */
export const runtime = {
  // The song id already registered as "played" (scrobble submission=true)
  // during the current play-through — guards checkScrobbleThreshold() against
  // submitting more than once per play, and naturally allows a re-scrobble
  // when the same song is played again later (a fresh startCurrent() resets
  // this to null first).
  scrobbledSongId: null as string | null,
  // How far the element holds the mix, in stream time. Kept rather than
  // mapped once, so followLocalMix() can map it into whichever song is
  // heard as one gives way to the next.
  mixBufferedEnd: 0,
  // Whether the sessionStorage marker read at boot (see SESSION_WAS_PLAYING_KEY
  // in services/playback/persistence.ts) says this is a reload of a session that was already playing — set
  // once by restoreFromStorage(), read once by resumeLocalPlayback().
  restoredWasPlaying: false,
  // The connection id of the relayed station playing locally, null for a
  // station fetched directly - see startLocalRadio() and wireAudioEngine()'s
  // onSilence.
  radioConnectionId: null as string | null,
  // Songs skipped one after the other because they could not be played - see
  // skipUnplayable().
  unplayableInARow: 0,
  // When the song fading in over `fadingOut` on a cast is due, in
  // performance.now() time.
  fadesInAt: 0,
  // The song picked here that the media server is told of once it is heard.
  pickToAnnounce: null as string | null,
  // The start still waiting for connect, if any. Only the one in here may
  // still change what plays; pressing pause meanwhile marks it.
  pendingStart: null as PendingStart | null,
  // The station whose address is still being looked up.
  pendingStation: null as RadioStation | null,
  // The cast being set up, for a pause pressed before the speakers are this
  // client's to pause.
  pendingCast: null as { paused: boolean } | null,
}

export interface PendingStart {
  /** Null for a station. */
  songId: string | null
  paused: boolean
}

export function beginPendingStart(songId: string | null, paused = false): PendingStart {
  runtime.pendingStation = null
  return (runtime.pendingStart = { songId, paused })
}

export function endPendingStart(start: PendingStart): void {
  if (runtime.pendingStart === start) runtime.pendingStart = null
}

/** For whatever takes the place of a start still on its way: without this it
 * would begin to play once its answer arrives. The queue stays where the
 * start had moved it. */
export function cancelPendingStart(): void {
  runtime.pendingStart = null
  runtime.pendingStation = null
  switchToIndexGuard.begin()
}

/** Pause pressed while something is on its way: a song arrives paused, a
 * station - which cannot be loaded without playing - not at all. */
export function pausePendingStart(): void {
  if (runtime.pendingStart) runtime.pendingStart.paused = true
  if (runtime.pendingCast) runtime.pendingCast.paused = true
  runtime.pendingStation = null
}
