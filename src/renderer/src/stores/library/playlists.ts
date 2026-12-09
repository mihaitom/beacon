/** Playlists: listing, creating and changing them. */
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { useLinkedServersStore } from '../linkedServers'
import type { PlaylistChanges } from '@/services/subsonic/client'
import { cachedFetch, saveLibraryCacheField } from '@/services/library/libraryCache'
import { serverOf } from '@/services/serverIds'
import type { Playlist } from '@/types/library'
import type { LibraryContext } from './context'

/** Says a playlist change went through, for the places that cannot show it
 * themselves. A playlist you are looking at reports its own changes — the
 * rows move, the heading counts them (see PlaylistNotice.vue) — but every
 * other way into these actions leaves you on a page where nothing visibly
 * happens: the queue drawer, a track's context menu, an album tile, the
 * phone's action sheet. Emitted here rather than in each of those, because
 * four copies of one sentence drift apart. */
function announce(message: string): void {
  emitter.emit('toast', {
    level: 'success',
    title: i18n.global.t('playlists.title'),
    message,
  })
}

export interface PlaylistActions {
  fetchPlaylists(force?: boolean): Promise<void>
  refetchPlaylists(server: string): Promise<void>
  fetchPlaylist(id: string): Promise<Playlist>
  createPlaylist(name: string, songIds?: string[], details?: PlaylistChanges): Promise<void>
  addToPlaylist(playlistId: string, songIds: string[]): Promise<void>
  reorderPlaylist(playlistId: string, songIds: string[]): Promise<void>
  removeFromPlaylist(playlistId: string, songIndexes: number[]): Promise<void>
  restorePlaylistSongs(playlistId: string, songIds: string[]): Promise<void>
  refreshPlaylistCache(server: string): Promise<void>
  updatePlaylist(id: string, updates: PlaylistChanges): Promise<void>
  deletePlaylist(id: string): Promise<void>
}

export const playlistActions: PlaylistActions & ThisType<LibraryContext> = {
  /** `force` skips the cache entirely — used right after a mutation
   * (createPlaylist()) that needs the real, current list back, not
   * whatever was last cached. Without the loading flag: the list being
   * replaced is already on screen. */
  async fetchPlaylists(force = false): Promise<void> {
    if (force) {
      const { servers } = useLinkedServersStore()
      await Promise.all([
        this.refetchPlaylists(''),
        ...servers.map(({ key }) => this.loadLinked('playlists', key, true).shown),
      ])
      return
    }
    const linked = this.fetchLinked('playlists')
    await cachedFetch(
      this,
      'playlists',
      () => this.client().getPlaylists(),
      (playlists) => this.put('playlists', '', playlists),
    )
    await linked
  },

  /** One server's playlists as they are now. */
  async refetchPlaylists(server: string): Promise<void> {
    await this.withErrorReported(async () => {
      const playlists = await this.client(server).getPlaylists()
      this.put('playlists', server, playlists)
      await saveLibraryCacheField('playlists', playlists, server)
    })
  },

  async fetchPlaylist(id: string): Promise<Playlist> {
    return this.withLoading(async () => this.client().getPlaylist(id))
  },

  async createPlaylist(
    name: string,
    songIds: string[] = [],
    details: PlaylistChanges = {},
  ): Promise<void> {
    const id = await this.withErrorReported(() => this.client().createPlaylist(name, songIds))
    // A second call: creating takes only a name and songs. Its failure is
    // not the creation's, or trying again would make a second playlist.
    if (id && Object.keys(details).length) {
      await this.client()
        .updatePlaylist(id, details)
        .catch((error) => console.error('[library] Could not save the details:', error))
    }
    await this.refreshPlaylistCache(serverOf(songIds[0]))
    announce(i18n.global.t('playlists.created', { name }))
  },

  async addToPlaylist(playlistId: string, songIds: string[]): Promise<void> {
    await this.withErrorReported(() => this.client().addToPlaylist(playlistId, songIds))
    // Without this, PlaylistsView's list (and its cached songCount)
    // silently goes stale until something else happens to force a
    // refetch — same reasoning as createPlaylist()'s identical call.
    await this.refreshPlaylistCache(serverOf(playlistId))
    // Named after the refetch above, so a playlist created moments ago is
    // already in the list to look up.
    const name = this.playlists.find((playlist) => playlist.id === playlistId)?.name ?? ''
    announce(
      songIds.length === 1
        ? i18n.global.t('playlists.addedOne', { name })
        : i18n.global.t('playlists.addedMany', { count: songIds.length, name }),
    )
  },

  /** Persists a new song order (see the client's setPlaylistSongs()).
   * Deliberately outside withLoading(): the view has already moved the
   * row and reverts it itself if this throws, so flipping the shared
   * loading flag would only make the page it's on flash a loader over a
   * change that's already visible. Nothing cached needs updating either
   * — reordering changes neither songCount nor duration, and the songs
   * themselves are fetched fresh per visit (fetchPlaylist()). */
  async reorderPlaylist(playlistId: string, songIds: string[]): Promise<void> {
    await this.client().setPlaylistSongs(playlistId, songIds)
  },

  /** Drops the entries at these positions (see the client's
   * removeFromPlaylist()). Outside withLoading() for the same reason as
   * reorderPlaylist() above — but unlike a reorder this does change
   * songCount, so PlaylistsView's cached list has to be refreshed the
   * way addToPlaylist() does it. */
  async removeFromPlaylist(playlistId: string, songIndexes: number[]): Promise<void> {
    await this.client().removeFromPlaylist(playlistId, songIndexes)
    await this.refreshPlaylistCache(serverOf(playlistId))
  },

  /** Puts a playlist back to exactly this list of songs — the undo path
   * for removeFromPlaylist(). setPlaylistSongs() re-adds what is missing
   * rather than only reordering (see its own comment, and the bridges'
   * _set_playlist_songs), so a removed entry really does come back. */
  async restorePlaylistSongs(playlistId: string, songIds: string[]): Promise<void> {
    await this.client().setPlaylistSongs(playlistId, songIds)
    await this.refreshPlaylistCache(serverOf(playlistId))
  },

  /** Re-reads the playlist list after a write that changed a songCount.
   * Its own failure is not the write's failure: the entry really is gone
   * (or back), and passing this on would report a removal that worked as
   * one that didn't — and offer to undo it. */
  async refreshPlaylistCache(server: string): Promise<void> {
    try {
      await this.refetchPlaylists(server)
    } catch (error) {
      console.error('[library] Could not refresh the playlist list after a write:', error)
    }
  },

  async updatePlaylist(id: string, updates: PlaylistChanges): Promise<void> {
    await this.withLoading(async () => {
      await this.client().updatePlaylist(id, updates)
      const cached = this.playlists.find((p) => p.id === id)
      if (cached) {
        if (updates.name !== undefined) cached.name = updates.name
        if (updates.public !== undefined) cached.public = updates.public
        if (updates.comment !== undefined) cached.comment = updates.comment
        await this.savePart('playlists', serverOf(id))
      }
    })
  },

  async deletePlaylist(id: string): Promise<void> {
    await this.withLoading(async () => {
      await this.client().deletePlaylist(id)
      this.playlists = this.playlists.filter((p) => p.id !== id)
      // Without this, PlaylistsView's next mount (e.g. right after this
      // same delete navigates back to it) reads the cache-first path in
      // cachedFetch() — which, within CACHE_TTL_MS, serves the stale
      // cached list straight back over this in-memory update, bringing
      // the just-deleted playlist right back until the cache happens to
      // go stale. createPlaylist()/updatePlaylist() already avoid this
      // (via fetchPlaylists(true) / their own saveLibraryCacheField
      // call); this was the one mutation missing it.
      await this.savePart('playlists', serverOf(id))
    })
  },
}
