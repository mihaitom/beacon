/** Keeps the play queue on the media server (savePlayQueue), where other
 * apps - and Beacon on another device - can pick it up, and offers a
 * queue saved there elsewhere when this device comes back to it.
 *
 * Saves only while the server copy is this device's own: its own last
 * save, or nothing at all. Every save asks the server first, and once
 * another app or device has saved there since, this device stops saving
 * and offers that queue instead (offerOnce()). Only the user moves it on
 * from there - by loading that queue, or by saving over it by hand
 * (saveServerQueueByHand()). Either way the server copy is this device's
 * own again, and saving carries on as before, on the way out too.
 *
 * Another Beacon of the same account is another device like any app: one
 * account can be two people, or one person listening to two things, and
 * the server keeps a single queue for all of them.
 *
 * Nothing here plays: a queue taken over is loaded paused, and only after
 * the user asked for it. */

import { ref, watch } from 'vue'
import { emitter } from '@/emitter'
import { getLocale, i18n } from '@/i18n'
import { timeAgo } from '@/services/relativeTime'
import { useAuthStore } from '@/stores/auth'
import { isExternalSourceSong } from '@/services/connect/externalSource'
import { serverOf } from '@/services/serverIds'
import { useLibraryStore } from '@/stores/library'
import { usePlaybackStore } from '@/stores/playback'
import type { ServerPlayQueue } from '@/services/subsonic/client'
import {
  fingerprint,
  isForeign,
  loadMeta,
  sameQueue,
  saveMeta,
  serverSnapshot,
  type QueueSnapshot,
  type ServerQueueMeta,
} from './serverQueue'

// Position only travels with these periodic saves while playing - a save
// per position tick would be several requests a second for nothing.
export const SAVE_INTERVAL_MS = 30_000
// Coalesces a burst of queue edits (a drag, several "play next"s) into one
// request.
const SAVE_DEBOUNCE_MS = 2_000
// Returning to the window asks the server again, but not on every
// alt-tab.
const CHECK_MIN_INTERVAL_MS = 60_000
// A question, not a report - see Toast.timeoutMs.
const OFFER_TIMEOUT_MS = 45_000
// How long the server copy, last seen as this device's own, is trusted to
// still be - one periodic save while playing, with room for its request.
// Past that, the save on the way out stays home rather than risk going
// over a queue saved elsewhere meanwhile.
const OURS_TRUSTED_MS = SAVE_INTERVAL_MS + 10_000

// When the server was last seen holding this device's own queue (or none),
// from looking or saving; 0 where it wasn't. What lets the save on the way
// out go without asking first - it is the one save that can't.
let oursSeenAt = 0
let lastSaved: QueueSnapshot | null = null
// Mirrors ServerQueueMeta for when localStorage refuses the write - without
// it this device would take its own save for somebody else's and stop
// saving, and offer the same queue on every return to the window.
let metaMirror: Partial<ServerQueueMeta> = {}
let saveTimer: ReturnType<typeof setTimeout> | null = null
let lastCheckAt = 0
let featuresFor: { account: string; features: Promise<QueueFeatures> } | null = null
let lastRefreshAt = 0

// What the server holds, as far as this device last heard - from its own
// save or from asking. Undefined until it knows; null for no queue there.
// Only what decides whether the load button has anything to load.
const knownServer = ref<QueueSnapshot | null | undefined>(undefined)
// The drawer opening asks again, but not on every open and close.
const REFRESH_MIN_INTERVAL_MS = 10_000

function queueKey(songIds: string[], currentIndex: number): string {
  return `${currentIndex}|${songIds.join(',')}`
}

/** Called by the playback store each time it restores its local snapshot
 * (app start, account change): what was known about the server belonged to
 * the session before. */
export function markQueueRestored(): void {
  oursSeenAt = 0
  lastSaved = null
  metaMirror = {}
  knownServer.value = undefined
}

function meta(): ServerQueueMeta {
  return { ...loadMeta(), ...metaMirror }
}

function updateMeta(change: Partial<ServerQueueMeta>): void {
  metaMirror = { ...metaMirror, ...change }
  saveMeta(meta())
}

function rememberInStep(snapshot: QueueSnapshot, isByIndex: boolean): void {
  lastSaved = snapshot
  knownServer.value = snapshot
  oursSeenAt = Date.now()
  updateMeta({ savedFingerprint: fingerprint(snapshot, isByIndex) })
}

/** Takes note of what the server just said it holds. */
function observe(server: ServerPlayQueue | null, isByIndex: boolean): void {
  const snapshot = server && serverSnapshot(server)
  knownServer.value = snapshot
  const ours = !snapshot || fingerprint(snapshot, isByIndex) === meta().savedFingerprint
  oursSeenAt = ours ? Date.now() : 0
}

// Signed in comes a moment before the login page is left, longer where it
// still has something to set up - and a queue is nothing to offer there.
let isLoginPage = (): boolean => false

function enabled(): boolean {
  const auth = useAuthStore()
  return auth.authenticated && auth.capabilities.serverQueue && !isLoginPage()
}

/** Songs of a linked server or an external source are in the queue. The main
 * server can hold only its own, and a queue that came back shortened is worse
 * than none: it would also look like one another device had saved. */
export function queueHasSongsFromElsewhere(): boolean {
  return usePlaybackStore().queue.some(
    (song) => serverOf(song.id) !== '' || isExternalSourceSong(song),
  )
}

/** What this device would save right now, or null where it has nothing to
 * say: an empty queue (clearing the server copy would wipe what another
 * app may still want), a station playing over the queue, or a queue the
 * server cannot hold. */
function localSnapshot(): QueueSnapshot | null {
  const playback = usePlaybackStore()
  if (playback.queue.length === 0 || playback.currentIndex < 0 || playback.radioStation) return null
  if (queueHasSongsFromElsewhere()) return null
  return {
    songIds: playback.queue.map((song) => song.id),
    currentIndex: playback.currentIndex,
    position: playback.preview ? playback.preview.resumeAt : playback.localPosition,
  }
}

interface QueueFeatures {
  /** indexBasedQueue, so a song queued twice keeps the right copy current. */
  byIndex: boolean
  /** formPost, so a long queue goes as a body rather than outgrowing a URL. */
  formPost: boolean
}

/** What the server offers for the queue, asked once per account - and
 * again next time where it gave no answer, which says nothing about it. */
function queueFeatures(): Promise<QueueFeatures> {
  const auth = useAuthStore()
  const account = `${auth.serverUrl}|${auth.username}`
  if (featuresFor?.account !== account) {
    const asked = useLibraryStore()
      .client()
      .getOpenSubsonicExtensions()
      .then((extensions) => ({
        byIndex: extensions.has('indexBasedQueue'),
        formPost: extensions.has('formPost'),
      }))
    const entry = { account, features: asked }
    featuresFor = entry
    asked.catch(() => {
      if (featuresFor === entry) featuresFor = null
    })
  }
  return featuresFor.features
}

/** Whether it saved - false for nothing to save, a foreign queue in the
 * way, or a failure.
 *
 * `overwrite` saves without asking: the user's own decision by hand, or
 * `keepalive` on the way out, which only goes while the server copy was
 * this device's own a moment ago. */
export async function saveServerQueue({
  keepalive = false,
  overwrite = false,
} = {}): Promise<boolean> {
  if (saveTimer) clearTimeout(saveTimer)
  saveTimer = null
  if (!enabled()) return false
  const snapshot = localSnapshot()
  if (!snapshot) return false
  if (!overwrite && lastSaved && sameQueue(snapshot, lastSaved, 1)) return true
  const client = useLibraryStore().client()
  try {
    const features = await queueFeatures()
    if (!overwrite && !keepalive) {
      const server = await client.getPlayQueue(features.byIndex)
      observe(server, features.byIndex)
      if (isForeign(server, snapshot, meta(), features.byIndex)) {
        offerOnce(server, features.byIndex)
        return false
      }
    }
    await client.savePlayQueue(snapshot.songIds, snapshot.currentIndex, snapshot.position, {
      ...features,
      keepalive,
    })
    rememberInStep(snapshot, features.byIndex)
    return true
  } catch (error) {
    console.warn('[serverQueue] Saving the queue failed:', error)
    return false
  }
}

/** The queue toolbar's save button: this device's queue onto the server
 * now, over a foreign one too - after which it is this device's own again
 * and the saving carries on by itself. */
export async function saveServerQueueByHand(): Promise<boolean> {
  if (!canSaveServerQueue()) return false
  const t = i18n.global.t
  const saved = await saveServerQueue({ overwrite: true })
  emitter.emit(
    'toast',
    saved
      ? ['success', t('queue.serverSave'), t('queue.serverSaved')]
      : ['error', t('queue.serverSave'), t('queue.serverSaveFailed')],
  )
  return saved
}

/** Whether the save button has anything to save. */
export function canSaveServerQueue(): boolean {
  return enabled() && localSnapshot() !== null
}

function scheduleSave(): void {
  if (saveTimer) clearTimeout(saveTimer)
  saveTimer = setTimeout(() => void saveServerQueue(), SAVE_DEBOUNCE_MS)
}

/** Asks the server for its queue, and offers it where somebody else saved
 * it and it is somewhere else. Not while something is playing here, or
 * casting: whoever is listening on this device is not asking to move -
 * saveServerQueue() offers it once that stops. */
export async function checkServerQueue({ force = false } = {}): Promise<void> {
  if (!enabled()) return
  const playback = usePlaybackStore()
  if (playback.isPlaying || playback.isCasting) return
  const now = Date.now()
  if (!force && now - lastCheckAt < CHECK_MIN_INTERVAL_MS) return
  lastCheckAt = now
  let server: ServerPlayQueue | null
  let isByIndex: boolean
  try {
    isByIndex = (await queueFeatures()).byIndex
    server = await useLibraryStore().client().getPlayQueue(isByIndex)
  } catch (error) {
    console.warn('[serverQueue] Reading the queue failed:', error)
    return
  }
  observe(server, isByIndex)
  const local = localSnapshot() ?? { songIds: [], currentIndex: -1, position: 0 }
  if (isForeign(server, local, meta(), isByIndex)) offerOnce(server, isByIndex)
}

/** Offers the server's queue once each time the server copy stops being
 * this device's own: the device that saved it goes on saving its position
 * every SAVE_INTERVAL_MS, and asking again for each of those would be a
 * toast every half minute. Not while something plays here, or casts -
 * re-checked, since asking the server may have taken long enough for
 * something to start. */
function offerOnce(server: ServerPlayQueue, isByIndex: boolean): void {
  const playback = usePlaybackStore()
  if (playback.isPlaying || playback.isCasting) return
  const { savedFingerprint, offeredAfter } = meta()
  if (offeredAfter === savedFingerprint) return
  updateMeta({ offeredAfter: savedFingerprint })
  offer(server, isByIndex)
}

function offer(server: ServerPlayQueue, isByIndex: boolean): void {
  const t = i18n.global.t
  const song = server.songs[server.currentIndex]
  emitter.emit('toast', {
    level: 'information',
    title: t('queue.serverOfferTitle'),
    message: t('queue.serverOfferMessage', {
      app: server.changedBy || t('queue.serverUnknownApp'),
      when: timeAgo(server.changed, Date.now(), getLocale()),
      title: song?.title ?? '',
      count: server.songs.length,
    }),
    timeoutMs: OFFER_TIMEOUT_MS,
    action: {
      label: t('queue.serverOfferAction'),
      onClick: () => adopt(server, isByIndex),
    },
  })
}

function adopt(server: ServerPlayQueue, isByIndex: boolean): void {
  // A cast may have started since the toast went up.
  if (usePlaybackStore().isCasting) return
  void take(server, isByIndex)
}

/** False if the speakers did not take it. */
async function take(server: ServerPlayQueue, isByIndex: boolean): Promise<boolean> {
  const { songs, currentIndex, position } = server
  if (!(await usePlaybackStore().adoptServerQueue(songs, currentIndex, position))) return false
  // Taken, so in step with the server and not to be offered.
  rememberInStep(serverSnapshot(server), isByIndex)
  return true
}

/** The queue toolbar's button: whatever the server holds, however old and
 * whoever saved it - the toast only offers what is new. Asked for, so it
 * replaces a queue that is playing too, here or on the speakers (loaded
 * paused, like the toast's). Answers whether it did. */
export async function loadServerQueue(): Promise<boolean> {
  if (!enabled()) return false
  const t = i18n.global.t
  let server: ServerPlayQueue | null
  let isByIndex: boolean
  try {
    isByIndex = (await queueFeatures()).byIndex
    server = await useLibraryStore().client().getPlayQueue(isByIndex)
  } catch (error) {
    console.warn('[serverQueue] Reading the queue failed:', error)
    emitter.emit('toast', ['error', t('queue.serverLoad'), t('queue.serverLoadFailed')])
    return false
  }
  observe(server, isByIndex)
  if (!server) {
    emitter.emit('toast', ['information', t('queue.serverLoad'), t('queue.serverEmpty')])
    return false
  }
  if (await take(server, isByIndex)) return true
  emitter.emit('toast', ['error', t('queue.serverLoad'), t('queue.serverLoadCastFailed')])
  return false
}

/** Asks the server what it holds, for the load button - called as the
 * queue comes into view, since another device may have saved since. */
export async function refreshServerQueueState(): Promise<void> {
  if (!enabled()) return
  const now = Date.now()
  if (now - lastRefreshAt < REFRESH_MIN_INTERVAL_MS) return
  lastRefreshAt = now
  try {
    const { byIndex } = await queueFeatures()
    observe(await useLibraryStore().client().getPlayQueue(byIndex), byIndex)
  } catch (error) {
    console.warn('[serverQueue] Reading the queue failed:', error)
  }
}

export type ServerQueueLoadState = 'ready' | 'current' | 'empty'

/** The load button's tooltip for each state - why it is greyed out, where
 * it is. */
export const SERVER_QUEUE_LOAD_TITLES: Record<ServerQueueLoadState, string> = {
  ready: 'queue.serverLoad',
  current: 'queue.serverLoadCurrent',
  empty: 'queue.serverLoadEmpty',
}

/** Whether the load button has something to do: 'current' when the
 * server holds the queue this device already has (or one at most a
 * periodic save behind it), 'empty' when it holds none. While it doesn't
 * know, it lets the button try. */
export function serverQueueLoadState(): ServerQueueLoadState {
  const server = knownServer.value
  if (server === null) return 'empty'
  const local = localSnapshot()
  if (server && local && sameQueue(server, local)) return 'current'
  return 'ready'
}

/** Call once, from App.vue. `onLoginPage` is watched, so it has to read
 * something reactive. */
export function initServerQueueSync(onLoginPage = isLoginPage): void {
  isLoginPage = onLoginPage
  const playback = usePlaybackStore()

  watch(
    () => enabled(),
    (on) => {
      if (on) void checkServerQueue({ force: true })
    },
  )
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') void checkServerQueue()
  })
  // A desktop window left open never stops being visible - coming back to
  // it is a focus.
  window.addEventListener('focus', () => void checkServerQueue())

  // The position only while paused: there it moves by a seek alone, while
  // playing it ticks and the interval below carries it.
  watch(
    () =>
      `${playback.isPlaying}|${queueKey(
        playback.queue.map((song) => song.id),
        playback.currentIndex,
      )}|${playback.isPlaying ? '' : playback.localPosition}`,
    () => scheduleSave(),
  )
  setInterval(() => {
    if (playback.isPlaying) void saveServerQueue()
  }, SAVE_INTERVAL_MS)
  // The last position before the window goes away - in the browser, that
  // is; Electron's quit waits for an ordinary save first (App.vue). This
  // one cannot ask the server first, so it only goes while the copy there
  // was seen as this device's own recently enough to still be.
  window.addEventListener('pagehide', () => {
    if (Date.now() - oursSeenAt < OURS_TRUSTED_MS) void saveServerQueue({ keepalive: true })
  })
}
