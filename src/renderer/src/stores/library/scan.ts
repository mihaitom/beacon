/** A library scan on the media server, followed to its end. */
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import {
  clearServerCache,
  saveLibraryCacheField,
  type LibraryCacheField,
  type LibraryCacheTypes,
} from '@/services/library/libraryCache'
import {
  albumPageSize,
  fetchAlbumPages,
  fetchSongPages,
  songPageSize,
  withRetry,
} from '@/services/library/catalogFetch'
import { hasMain } from '@/services/library/mergeServers'
import { serverOf } from '@/services/serverIds'
import type { LibraryContext } from './context'

// How often the running scan is asked about. Frequent enough that the
// figure beside the button moves, sparse enough that a scan running for
// several minutes (a large Plex library) does not hammer the server.
const SCAN_POLL_INTERVAL_MS = 2000

// How many polls in a row may fail before the app gives up on a scan it
// knows is running. A scan takes minutes, and over that span a single
// hiccup - a proxy timeout, a moment of server load - is ordinary; giving
// up on the first one used to leave the button looking idle with the scan
// still going.
const SCAN_POLL_FAILURES_ALLOWED = 3

// Jellyfin and Plex only queue a scan when asked for one, and for a moment
// still say that nothing is running. Until it was seen running, or this much
// time has passed, that does not mean finished.
const SCAN_START_GRACE_MS = 5000
const SCAN_START_POLL_MS = 1000

// The poll timer lives outside the store: it belongs to the scan, not to
// any component, and must survive every navigation while the scan runs
// (which is the whole point of this living here at all).
let scanTimer: ReturnType<typeof setTimeout> | null = null
let scanPollFailures = 0
// Until when a started scan may still be on its way; 0 once it was seen.
let scanStartDeadline = 0

export interface ScanActions {
  reloadAfterScan(): Promise<void>
  startScan(folderId?: string | null): Promise<void>
  resumeScanIfRunning(): Promise<void>
  pollScanStatus(): Promise<void>
  stopScanTracking(): void
}

export const scanActions: ScanActions & ThisType<LibraryContext> = {
  /** Brings everything a finished scan may have changed up to date.
   *
   * The lists already in memory are fetched whole and swapped in one step,
   * because a page may be showing them: emptying them first blanked the
   * page and refilled it page by page, with Home's top songs reshuffling
   * at every one. What was never loaded is left for its first reader,
   * which the emptied cache sends to the server. If a list cannot be
   * read, it is emptied after all so that the next visit tries again
   * rather than the old one standing until a restart. */
  async reloadAfterScan(): Promise<void> {
    await clearServerCache('')
    this.albumCache = {}
    this.artistCache = {}
    const client = this.client()

    const reload = async <K extends LibraryCacheField>(
      field: K,
      loaded: boolean,
      fetcher: () => Promise<LibraryCacheTypes[K][]>,
      apply: (items: LibraryCacheTypes[K][]) => void,
    ): Promise<void> => {
      if (!loaded) return
      try {
        const fresh = await withRetry(fetcher)
        apply(fresh)
        await saveLibraryCacheField(field, fresh)
      } catch (error) {
        console.error(`[library] Reloading ${field} after a scan failed:`, error)
        apply([])
      }
    }

    await Promise.all([
      reload(
        'songs',
        this.allSongsLoaded,
        () => fetchSongPages(client, songPageSize()),
        (songs) => {
          this.put('songs', '', songs)
          this.allSongsLoaded = songs.length > 0
        },
      ),
      reload(
        'albums',
        hasMain(this.albums),
        () => fetchAlbumPages(client, albumPageSize()),
        (albums) => this.put('albums', '', albums),
      ),
      reload(
        'artists',
        hasMain(this.artists),
        () => client.getArtists(),
        (artists) => this.put('artists', '', artists),
      ),
      hasMain(this.folderMembership) ? this.fetchFolderMembership(true) : undefined,
    ])
  },

  /** Starts a scan on the media server and follows it to the end, no
   * matter where the person goes in the meantime.
   *
   * Everything about a scan used to live in SettingsView: its state, its
   * poll timer, and the reload at the end. Leaving that page
   * cleared the timer, so a scan longer than the visit simply stopped
   * being watched - the button read as idle on the way back (a second
   * click would have started a second scan), and, worse, the
   * reload that makes the scan's results actually show up never ran. That is the very complaint the feature exists for.
   *
   * Rejects only when the scan could not be *started*; a scan that is
   * running is then followed by pollScanStatus() below.
   *
   * A library's id says which server scans; null is all of the main
   * server's. */
  async startScan(folderId: string | null = null): Promise<void> {
    this.scanning = true
    this.scanFolder = folderId
    this.scanServer = serverOf(folderId)
    this.scanCount = null
    this.scanPercent = null
    scanPollFailures = 0
    try {
      const status = await this.client(this.scanServer).startScan(false, folderId)
      this.scanCount = status.count
      this.scanPercent = status.percent
    } catch (error) {
      this.scanning = false
      throw error
    }
    scanStartDeadline = Date.now() + SCAN_START_GRACE_MS
    void this.pollScanStatus()
  },

  /** Picks a scan back up that is already running on the server - one
   * this app started and then forgot across a restart, or one somebody
   * kicked off elsewhere. Asked once, by whoever shows the scan control.
   * Silent about failure: not knowing whether a scan is running is not
   * worth telling anyone about. */
  async resumeScanIfRunning(): Promise<void> {
    if (this.scanning) return
    try {
      const status = await this.client().getScanStatus()
      // One started here while this was being asked is followed already.
      if (!status.scanning || this.scanning) return
      this.scanServer = ''
      this.scanning = true
      this.scanCount = status.count
      this.scanPercent = status.percent
      scanPollFailures = 0
      scanTimer = setTimeout(() => void this.pollScanStatus(), SCAN_POLL_INTERVAL_MS)
    } catch {
      // No scan control on this account, server unreachable, ... - the
      // button simply stays as it is.
    }
  },

  /** Asks how the running scan is doing and either schedules the next
   * ask or finishes up: the library is read again (a scan can add, remove
   * or re-tag songs, and without this Beacon keeps serving what it already
   * had) and the person is told, wherever they happen to be by then. */
  async pollScanStatus(): Promise<void> {
    let status
    try {
      status = await this.client(this.scanServer).getScanStatus()
      scanPollFailures = 0
    } catch (error) {
      scanPollFailures += 1
      console.error('[library] Failed to poll library scan status:', error)
      if (scanPollFailures < SCAN_POLL_FAILURES_ALLOWED) {
        scanTimer = setTimeout(() => void this.pollScanStatus(), SCAN_POLL_INTERVAL_MS)
        return
      }
      this.stopScanTracking()
      emitter.emit('toast', {
        level: 'error',
        title: i18n.global.t('settings.rescanLibrary'),
        message: i18n.global.t('settings.scanFailed'),
      })
      return
    }

    this.scanCount = status.count
    this.scanPercent = status.percent
    if (status.scanning) {
      scanStartDeadline = 0
      scanTimer = setTimeout(() => void this.pollScanStatus(), SCAN_POLL_INTERVAL_MS)
      return
    }
    // A server that counts (Navidrome, Beacon's own library) is scanning by
    // the time it answers, so its short scan is over without a wait.
    if (status.count === null && Date.now() < scanStartDeadline) {
      scanTimer = setTimeout(() => void this.pollScanStatus(), SCAN_START_POLL_MS)
      return
    }

    this.stopScanTracking()
    this.scansFinished++
    void this.reloadServer(this.scanServer)
    emitter.emit('toast', {
      level: 'success',
      title: i18n.global.t('settings.rescanLibrary'),
      message: i18n.global.t('settings.scanComplete', {
        count: i18n.global.n(this.scanCount ?? 0),
      }),
    })
  },

  /** Stops following a scan — on logout as well as at the end of one, so
   * a poll cannot outlive the account it was started under. */
  stopScanTracking(): void {
    if (scanTimer) clearTimeout(scanTimer)
    scanTimer = null
    scanPollFailures = 0
    scanStartDeadline = 0
    this.scanning = false
    this.scanFolder = null
  },
}
