import { defineStore } from 'pinia'
import { serverOf } from '@/services/serverIds'
import { useLibraryFoldersStore } from './libraryFolders'
import { toRaw } from 'vue'
import {
  claimPartyHost,
  disableParty,
  enableParty,
  getPartyStatus,
  kickPartyGuest,
  rotatePartyLink,
  updatePartySettings,
  type PartyGuest,
  type PartyStatus,
} from '@/services/party/http'
import type { Song } from '@/types/library'
import type { CastPartyRequest } from '@/services/connect/types'
import { usePlaybackStore } from './playback'
import { PLAYBACK_WATCH_DEPTH } from './playback/state'
import { useRemoteControlStore } from './remoteControl'
import { useLyricsStore } from './lyrics'
import { useFanartStore } from './fanart'
import { useLibraryStore } from './library'
import { useConnectStore } from './connect'
import { fanartSource, getArtistArt, shownBackgroundSource } from '@/services/connect/fanart'
import { pushPartyLyrics } from '@/services/party/http'
import { insertSongs } from '@/services/playback/queueOps'
import { randomId } from '@/services/randomId'

/** One guest's wish, tied to the exact queue entry it put there - by
 * object, not by id, so the same song queued twice is still two entries. */
export interface PartyRequest {
  id: string
  song: Song
  guestId: string
  guestName: string
  requestedAt: number
  /** For a song the host had queued already: the id of the one it came after
   * then. Withdrawing the wish puts it back there instead of taking it out. */
  cameAfter: string | null
  /** How many more times that song came up behind it, to tell them apart. */
  cameAfterCopies: number
}

export interface PartySettings {
  maxPendingPerGuest: number
  /** Share of connected guests needed to skip; 0 switches skipping off. */
  skipRatio: number
  durationHours: number
  /** AAC bitrate guests can listen along at (connect's
   * core/party_broadcast.py); 0 switches listening along off. */
  listenKbps: number
  /** The server's libraries guests may search and wish from, whatever the
   * host's own app shows; empty means all of them. */
  libraryFolders: string[]
}

interface SnapshotRequest {
  id: string
  guest_id: string
  guest_name: string
  came_after: string | null
  came_after_copies: number
}

function fromCast(request: CastPartyRequest, song: Song): PartyRequest & { position: number } {
  return {
    id: request.id,
    song,
    guestId: request.guest_id,
    guestName: request.guest_name,
    requestedAt: request.requested_at * 1000,
    cameAfter: request.came_after ?? null,
    cameAfterCopies: request.came_after_copies ?? 0,
    position: request.position,
  }
}

/** A refusal the guest should see as such, not as a failure. Its string
 * form is the bare code, because that is what the command relay hands back
 * to connect (stores/remoteControl.ts's onCommand), and connect maps the
 * code to a status (routes/party.py's _REFUSALS). */
export class PartyRefusal extends Error {
  constructor(public readonly code: 'limit' | 'duplicate' | 'not-found' | 'forbidden' | 'radio') {
    super(code)
  }

  override toString(): string {
    return this.code
  }
}

interface PartyState {
  enabled: boolean
  /** Whether this window is the one answering guests. In the web build
   * every open tab would otherwise pick the party up and apply each wish
   * once per tab. connect knows which one it is (status.host_tab), so a
   * tab another one took the party from lets go (see applyStatus). */
  hostedHere: boolean
  /** Known once this window has started the party, renewed the link or
   * taken it over - /party-host/status never sends it. */
  inviteToken: string | null
  expiresAt: number | null
  lanIp: string
  port: number
  guests: PartyGuest[]
  /** Guests listening along right now. */
  listeners: number
  requests: PartyRequest[]
  /** While the host casts, connect holds the wishes and this window only
   * shows them (from the cast session's status); null otherwise, when
   * `requests` are the ones that count. */
  castRequests: CastPartyRequest[] | null
  settings: PartySettings
}

const SETTINGS_KEY = 'beacon_party_settings'
/** What connect gets when none of the guests' libraries is one the host
 * shows: nothing for them (connect's core/party_library.py NO_LIBRARY). */
export const NO_GUEST_LIBRARY = '-'
// Per tab and surviving a reload - see tabId().
const TAB_KEY = 'beacon_party_tab'
const STATUS_POLL_MS = 10_000

const DEFAULT_SETTINGS: PartySettings = {
  maxPendingPerGuest: 3,
  skipRatio: 0.5,
  durationHours: 12,
  listenKbps: 0,
  libraryFolders: [],
}

let fallbackTabId: string | null = null

/** This window's name to connect as the party's host (core/party.py's
 * host_tab): made up once per tab, and kept across a reload so a host tab
 * that reloads picks its party back up. */
export function tabId(): string {
  try {
    const stored = sessionStorage.getItem(TAB_KEY)
    if (stored) return stored
    const id = randomId()
    sessionStorage.setItem(TAB_KEY, id)
    return id
  } catch {
    // Without storage a reload simply has to take the party over again.
    fallbackTabId ??= randomId()
    return fallbackTabId
  }
}

function loadSettings(): PartySettings {
  try {
    const raw = localStorage.getItem(SETTINGS_KEY)
    return raw ? { ...DEFAULT_SETTINGS, ...JSON.parse(raw) } : { ...DEFAULT_SETTINGS }
  } catch {
    return { ...DEFAULT_SETTINGS }
  }
}

let statusTimer: ReturnType<typeof setInterval> | null = null
let unsubscribePlayback: (() => void) | null = null
let unsubscribeLyrics: (() => void) | null = null
let unsubscribeCast: (() => void) | null = null
// What the guests were last sent, so lyrics go out once per change rather
// than with every snapshot.
let sentLyricsKey: string | null = null
// The last of them connect has: guests ask only once per key, so one that is
// still on its way would leave them without.
let arrivedLyrics: { songId: string; key: string } | null = null
let lyricsSongId: string | null = null
let artistBackdrops: { artist: string; urls: string[] } | null = null

if (import.meta.hot) {
  import.meta.hot.accept(() => {
    import.meta.hot!.invalidate('stores/party.ts holds timers that cannot be safely hot-reloaded')
  })
}

/** Where each request sits in the queue right now, or -1 once it is gone. */
function queuePosition(queue: Song[], song: Song): number {
  const raw = toRaw(song)
  return queue.findIndex((t) => toRaw(t) === raw)
}

/** Songs that may stand between two wishes, or before the first, for them to
 * count as one block - connect's core/party_queue.py has the same number, and
 * says why. */
const MAX_GAP = 3

/** Where a new wish goes: round-robin across guests, inside the block of
 * wishes right after the current song. A guest's n-th open wish belongs to
 * round n, and a new one is placed after the last open wish of the same or
 * an earlier round - so A, A, A, then B queues as A, B, A, A. */
export function wishInsertIndex(
  pending: { guestId: string; position: number }[],
  guestId: string,
  currentIndex: number,
): number {
  const block: typeof pending = []
  let last = currentIndex
  for (const p of [...pending].sort((a, b) => a.position - b.position)) {
    if (p.position - last - 1 > MAX_GAP) break
    block.push(p)
    last = p.position
  }
  const seen = new Map<string, number>()
  const myRound = block.filter((p) => p.guestId === guestId).length
  let after = currentIndex
  for (const p of block) {
    const round = seen.get(p.guestId) ?? 0
    seen.set(p.guestId, round + 1)
    if (round <= myRound) after = p.position
  }
  return after + 1
}

export const usePartyStore = defineStore('party', {
  state: (): PartyState => ({
    enabled: false,
    hostedHere: false,
    inviteToken: null,
    expiresAt: null,
    lanIp: '',
    port: 0,
    guests: [],
    listeners: 0,
    requests: [],
    castRequests: null,
    settings: loadSettings(),
  }),

  getters: {
    inviteUrl(state): string | null {
      if (!state.inviteToken) return null
      // The web build is reached under the address the host has open,
      // reverse proxy included; the desktop app only on this machine's LAN.
      const base = window.api ? `http://${state.lanIp}:${state.port}` : window.location.origin
      return `${base}/party/#t=${state.inviteToken}`
    },

    /** Whether guests can listen along. Only in the web build: the desktop
     * app's link is this machine's LAN address (see inviteUrl), which
     * nobody outside the room can reach. */
    onlineAvailable(): boolean {
      return !window.api
    },

    /** The libraries ticked for guests among those the host shows; none is
     * every one of the main server's. A tick on a library the host has
     * switched off is kept, and counts again once it is back. */
    guestFolderChoice(state): string[] {
      const shown = useLibraryFoldersStore().shown
      return (state.settings.libraryFolders ?? []).filter((id) => shown.includes(id))
    },
    /** The guests' libraries as connect gets them: what is ticked for them,
     * only ever narrowing what the host shows. None at all - every library
     * of the main server - when that is what it comes to, NO_GUEST_LIBRARY
     * when nothing is left, null while the libraries are not listed yet. A
     * linked server is only ever in there by name. */
    guestLibraryFolders(state): string[] | null {
      const folders = useLibraryFoldersStore()
      const known = folders.folders.map((folder) => folder.id)
      if (!known.length) return null
      const main = known.filter((id) => !serverOf(id))
      const ticked = (state.settings.libraryFolders ?? []).some((id) => known.includes(id))
      const kept = ticked ? this.guestFolderChoice : main.filter((id) => folders.shown.includes(id))
      if (!kept.length) return [NO_GUEST_LIBRARY]
      const isMain = kept.length === main.length && kept.every((id) => main.includes(id))
      return isMain ? [] : kept
    },
    /** The listen-along bitrate connect is asked for - none from the
     * desktop app, whatever an earlier setting says. */
    listenKbps(state): number {
      return window.api ? 0 : state.settings.listenKbps
    },

    /** Requests still ahead in the queue, or playing right now. */
    activeRequests(state): (PartyRequest & { position: number })[] {
      const playback = usePlaybackStore()
      if (state.castRequests) {
        return state.castRequests.flatMap((r) => {
          const song = playback.queue[r.position]
          if (!song || r.position < playback.currentIndex) return []
          return [fromCast(r, song)]
        })
      }
      return state.requests
        .map((r) => ({ ...r, position: queuePosition(playback.queue, r.song) }))
        .filter((r) => r.position >= 0 && r.position >= playback.currentIndex)
    },

    /** Queue position -> request, for the queue rows to look up. */
    requestsByPosition(): Map<number, PartyRequest> {
      return new Map(this.activeRequests.map((r) => [r.position, r]))
    },

    connectedGuests(state): number {
      return state.guests.filter((g) => g.connected).length
    },

    /** Whether connect answers guests on its own right now: the host casts
     * a queue (not radio), so the party survives this window sleeping - see
     * docs/plans/party-mode-server-side.md. */
    serverHosted(): boolean {
      const playback = usePlaybackStore()
      return playback.isCasting && !playback.radioStation
    },
  },

  actions: {
    saveSettings(patch: Partial<PartySettings>): void {
      this.settings = { ...this.settings, ...patch }
      // The guests' libraries follow the account, like the host's own.
      if (patch.libraryFolders) {
        const partyLibraryFolders = patch.libraryFolders
        void import('@/services/connect/accountSettings').then(({ pushAccountSettings }) =>
          pushAccountSettings({ partyLibraryFolders }).catch(() => {}),
        )
      }
      this.applySettings()
    },

    /** The account's choice from another device: kept, not pushed back. */
    adoptLibraryFolders(ids: string[]): void {
      this.settings = { ...this.settings, libraryFolders: ids }
      this.applySettings()
    },

    /** Kept for the next party, and handed to a running one. */
    applySettings(): void {
      try {
        localStorage.setItem(SETTINGS_KEY, JSON.stringify(this.settings))
      } catch {
        // Settings still apply for this session.
      }
      if (this.enabled) {
        void updatePartySettings({
          max_pending_per_guest: this.settings.maxPendingPerGuest,
          skip_ratio: this.settings.skipRatio,
          listen_kbps: this.listenKbps,
          library_folders: this.guestLibraryFolders ?? undefined,
        })
          .then((status) => this.applyStatus(status))
          .catch(() => {})
      }
    },

    applyStatus(status: PartyStatus): void {
      this.enabled = status.enabled
      this.expiresAt = status.expires_at
      this.lanIp = status.lan_ip
      this.port = status.port
      this.guests = status.guests
      this.listeners = status.listeners ?? 0
      if (!status.enabled) this.stopped()
      // Another window took the party over (see takeOver()).
      else if (this.hostedHere && status.host_tab !== tabId()) this.stopped()
      // Again, in case they did not get through.
      else if (unsubscribeLyrics) this.shareLyrics()
    },

    async enable(): Promise<void> {
      const invite = await enableParty({
        duration_hours: this.settings.durationHours,
        max_pending_per_guest: this.settings.maxPendingPerGuest,
        skip_ratio: this.settings.skipRatio,
        listen_kbps: this.listenKbps,
        // A server that lists no libraries never lists them: all of it.
        library_folders: this.guestLibraryFolders ?? [],
        tab_id: tabId(),
      })
      this.inviteToken = invite.token
      this.requests = []
      this.applyStatus(invite)
      this.started()
    },

    async rotate(): Promise<void> {
      const invite = await rotatePartyLink()
      this.inviteToken = invite.token
      this.applyStatus(invite)
    },

    async disable(): Promise<void> {
      try {
        await disableParty()
      } finally {
        this.enabled = false
        this.stopped()
      }
    },

    async kick(guestId: string): Promise<void> {
      this.applyStatus(await kickPartyGuest(guestId))
    },

    /** At app start, on opening the party dialog and when the window comes
     * back into view: a party can outlive a reload of this window, since
     * connect keeps running, or have been started from another one. The
     * desktop app is the only window there is; a browser tab only resumes
     * a party it was hosting itself - by taking it over again, which is
     * also what brings its link back (see takeOver()). */
    async refreshStatus(): Promise<void> {
      let status: PartyStatus
      try {
        status = await getPartyStatus()
      } catch {
        return
      }
      this.applyStatus(status)
      if (!this.enabled || this.hostedHere) return
      if (window.api || status.host_tab === tabId()) await this.takeOver()
    },

    /** Makes this window the one answering guests (see hostedHere), with
     * the party's existing link: renewing it would sign out every guest. */
    async takeOver(): Promise<void> {
      if (!this.enabled) return
      const invite = await claimPartyHost(tabId())
      this.applyStatus(invite)
      if (!this.enabled) return
      this.inviteToken = invite.token
      this.started()
    },

    started(): void {
      this.hostedHere = true
      // The relay is how guests' wishes reach this window, and its
      // keepalive is what keeps the party alive on connect's side.
      useRemoteControlStore().startRelay()
      if (!statusTimer) {
        statusTimer = setInterval(() => {
          void getPartyStatus()
            .then((status) => this.applyStatus(status))
            .catch(() => {})
        }, STATUS_POLL_MS)
      }
      if (!unsubscribePlayback) {
        unsubscribePlayback = usePlaybackStore().$subscribe(
          () => {
            this.prune()
            this.followSong()
          },
          { detached: true, deep: PLAYBACK_WATCH_DEPTH },
        )
        this.followSong()
      }
      if (!unsubscribeCast) {
        const connect = useConnectStore()
        unsubscribeCast = connect.$subscribe(
          () => this.applyCastRequests(connect.status?.party_requests),
          { detached: true },
        )
        this.applyCastRequests(connect.status?.party_requests)
      }
      if (!unsubscribeLyrics) {
        unsubscribeLyrics = useLyricsStore().$subscribe(() => this.shareLyrics(), {
          detached: true,
        })
      }
    },

    /** Guests read along whether or not this window shows the lyrics, so
     * they are looked up for every song while a party runs - the same
     * lookup Now Playing makes, sharing its caches. */
    followSong(): void {
      const song = usePlaybackStore().currentSong
      if (!song || song.id === lyricsSongId) return
      lyricsSongId = song.id
      void useLyricsStore()
        .ensureLoaded(song)
        .catch(() => {})
      // Same for the artist's background: picked once per artist and
      // session (services/connect/fanart.ts), so guests get the one this
      // window shows, or will show once Now Playing opens.
      if (song.artist && useFanartStore().enabled) {
        const artist = song.artist
        void getArtistArt(artist, useLibraryStore().namesakeMbid(song.artistId))
          .then((art) => {
            // Every background, so guests can step through them on their
            // own as the app's cycle button does.
            artistBackdrops = {
              artist,
              urls: (art?.backgrounds ?? [])
                .map((url) => fanartSource(url))
                .filter((url): url is string => Boolean(url)),
            }
            useRemoteControlStore().refreshSnapshot()
          })
          .catch(() => {})
      }
    },

    /** The lyrics as this window has them - its chosen match and sync
     * offset included - for connect to hand to guests (core/party.py). */
    shareLyrics(): void {
      const key = this.lyricsKey()
      if (!key || key === sentLyricsKey) return
      const lyrics = useLyricsStore()
      sentLyricsKey = key
      const songId = lyrics.songId!
      void pushPartyLyrics({
        song_id: songId,
        synced: lyrics.synced,
        offset: lyrics.offset,
        lines: lyrics.lines.map(({ time, text, words, ends }) => ({ time, text, words, ends })),
      })
        .then(() => {
          if (sentLyricsKey !== key) return
          arrivedLyrics = { songId, key }
          useRemoteControlStore().refreshSnapshot()
        })
        .catch(() => {
          if (sentLyricsKey === key) sentLyricsKey = null
        })
    },

    /** The key guests are told, once the lyrics behind it are there to ask for. */
    sharedLyricsKey(): string | null {
      const song = usePlaybackStore().currentSong
      return arrivedLyrics && arrivedLyrics.songId === song?.id ? arrivedLyrics.key : null
    },

    /** Changes whenever the lyrics guests should see do; null while there
     * are none for the playing song. */
    lyricsKey(): string | null {
      const lyrics = useLyricsStore()
      const song = usePlaybackStore().currentSong
      if (!song || lyrics.songId !== song.id || lyrics.loading) return null
      // Turned off is news to guests too: they may have been shown some.
      if (!lyrics.lines.length && !lyrics.turnedOff) return null
      return `${lyrics.songId}:${lyrics.source ?? ''}:${lyrics.remoteId ?? ''}:${lyrics.offset}:${lyrics.lines.length}:${lyrics.lines.filter((line) => line.words).length}:${lyrics.lines.filter((line) => line.ends !== undefined).length}`
    },

    /** The Fanart.tv background this window shows for the playing artist,
     * if Fanart.tv is on. */
    backdropSource(): string | null {
      const song = usePlaybackStore().currentSong
      if (!song?.artist || !useFanartStore().enabled) return null
      return shownBackgroundSource(song.artist, useLibraryStore().namesakeMbid(song.artistId))
    },

    /** All of the playing artist's backgrounds, for guests to step through. */
    backdropSources(): string[] {
      const song = usePlaybackStore().currentSong
      if (!song?.artist || !useFanartStore().enabled) return []
      return artistBackdrops?.artist === song.artist ? artistBackdrops.urls : []
    },

    stopped(): void {
      this.hostedHere = false
      this.inviteToken = null
      this.guests = []
      this.listeners = 0
      this.requests = []
      this.expiresAt = null
      if (statusTimer) clearInterval(statusTimer)
      statusTimer = null
      unsubscribePlayback?.()
      unsubscribePlayback = null
      unsubscribeLyrics?.()
      unsubscribeLyrics = null
      unsubscribeCast?.()
      unsubscribeCast = null
      this.castRequests = null
      sentLyricsKey = null
      arrivedLyrics = null
      lyricsSongId = null
      artistBackdrops = null
      useRemoteControlStore().stopRelayUnlessNeeded()
    },

    /** Follows the cast session's status: while it carries the wishes,
     * connect holds them and this window shows them; when it stops - the
     * cast has ended - this window takes them back, at the places they
     * were (its queue is the one the cast played). */
    applyCastRequests(list: CastPartyRequest[] | undefined): void {
      if (list) {
        // connect took over the ones this window had when the cast began.
        if (!this.castRequests) this.requests = []
        this.castRequests = list
        return
      }
      if (!this.castRequests) return
      const queue = usePlaybackStore().queue
      this.requests = this.castRequests.flatMap((r) => {
        const song = queue[r.position]
        return song ? [fromCast(r, song)] : []
      })
      this.castRequests = null
    },

    /** Drops requests that have been played or that the host removed. */
    prune(): void {
      const active = new Set(this.activeRequests.map((r) => r.id))
      if (active.size !== this.requests.length) {
        this.requests = this.requests.filter((r) => active.has(r.id))
      }
    },

    /** A guest's wish, relayed from connect (routes/party.py). */
    wish(song: Song, guestId: string, guestName: string, maxPending: number): void {
      const playback = usePlaybackStore()
      // A station has no queue a wish would play from.
      if (playback.radioStation) throw new PartyRefusal('radio')
      const pending = this.activeRequests.filter((r) => r.position > playback.currentIndex)
      if (pending.filter((r) => r.guestId === guestId).length >= maxPending) {
        throw new PartyRefusal('limit')
      }
      if (pending.some((r) => r.song.id === song.id)) throw new PartyRefusal('duplicate')

      const index =
        playback.currentIndex < 0
          ? playback.queue.length
          : wishInsertIndex(pending, guestId, playback.currentIndex)
      const coming = this.comingUpAt(song)
      const cameAfter = coming > 0 ? playback.queue[coming - 1]!.id : null
      const cameAfterCopies = playback.queue.filter(
        (other, position) => coming > 0 && position > coming && other.id === cameAfter,
      ).length
      const entry = this.wishEntry(song, index)
      if (!entry) return
      this.requests.push({
        id: randomId(),
        song: entry,
        guestId,
        guestName,
        requestedAt: Date.now(),
        cameAfter,
        cameAfterCopies,
      })
    },

    /** The wishes still to come, before the host starts another queue - for
     * carryOver() once it is there. */
    waitingWishes(): PartyRequest[] {
      const { currentIndex } = usePlaybackStore()
      return this.activeRequests.filter((r) => r.position > currentIndex)
    },

    /** Puts wishes the host's new queue does not hold right after position
     * `after`, in their order - connect's core/party_queue.py does the same
     * for a cast started elsewhere. While casting, the requests themselves
     * are connect's, which finds their songs in the queue it is sent. */
    carryOver(waiting: PartyRequest[], after: number): void {
      const { queue, originalQueue, currentIndex } = usePlaybackStore()
      if (!waiting.length || !queue.length) return
      const held = (wish: PartyRequest) =>
        queue.find((entry, position) => position >= currentIndex && entry.id === wish.song.id)
      const missing = waiting.filter((wish) => !held(wish))
      const entries = insertSongs(
        queue,
        originalQueue,
        after + 1,
        missing.map((wish) => toRaw(wish.song)),
      )
      if (this.castRequests) return
      this.requests = waiting.map((wish) => {
        const at = missing.indexOf(wish)
        // What it came after was in the queue that is gone.
        return { ...wish, song: at < 0 ? held(wish)! : entries[at]!, cameAfter: null }
      })
    },

    /** Where `song` already stands in the queue ahead, or -1. */
    comingUpAt(song: Song): number {
      const { queue, currentIndex } = usePlaybackStore()
      return queue.findIndex((entry, position) => position > currentIndex && entry.id === song.id)
    },

    /** The queue entry a wish for `song` becomes, `index` being where the
     * turn order puts it. A song already coming up - not as anyone's wish,
     * those were refused as duplicates - is moved forward to there rather
     * than queued a second time, and left alone if it comes sooner anyway.
     * One already played is queued again. */
    wishEntry(song: Song, wanted: number): Song | undefined {
      const playback = usePlaybackStore()
      // Never in front of a song the mix has settled on as next.
      const index = Math.max(wanted, playback.lockedNextIndex + 1)
      const queued = this.comingUpAt(song)
      if (queued < 0) {
        // What went in, not `song`: insertAt() hands back a copy when that
        // very object is queued already, and the request has to point at
        // its own entry.
        return playback.insertAt(index, [song])[0]
      }
      if (queued > index) playback.reorderQueue(queued, index)
      return playback.queue[Math.min(queued, index)]
    },

    withdraw(requestId: string, guestId: string): void {
      const playback = usePlaybackStore()
      const request = this.activeRequests.find((r) => r.id === requestId)
      // A wish the mix has settled on as next is as good as playing.
      const playing = Math.max(playback.currentIndex, playback.lockedNextIndex)
      if (!request || request.position <= playing) {
        throw new PartyRefusal('not-found')
      }
      if (request.guestId !== guestId) throw new PartyRefusal('forbidden')
      if (request.cameAfter === null) {
        playback.removeFromQueue(request.position)
      } else {
        // The host's own song: back to where it was, or left where it is
        // once what it came after has gone by.
        const places = playback.queue.flatMap((entry, position) =>
          position > request.position && entry.id === request.cameAfter ? [position] : [],
        )
        const back = places[places.length - 1 - request.cameAfterCopies]
        if (back !== undefined) playback.reorderQueue(request.position, back)
      }
      this.requests = this.requests.filter((r) => r.id !== requestId)
    },

    /** Who wished for the song at this queue position, if anyone. */
    requestAt(position: number): PartyRequest | null {
      return this.requestsByPosition.get(position) ?? null
    },

    /** For the snapshot connect filters for guests (core/party.py). */
    snapshotRequests(): Record<string, SnapshotRequest> {
      const result: Record<string, SnapshotRequest> = {}
      for (const r of this.activeRequests) {
        result[String(r.position)] = {
          id: r.id,
          guest_id: r.guestId,
          guest_name: r.guestName,
          came_after: r.cameAfter,
          came_after_copies: r.cameAfterCopies,
        }
      }
      return result
    },
  },
})
