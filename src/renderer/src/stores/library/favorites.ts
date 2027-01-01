/** Hearts and stars: favorites and personal ratings. */
import { songFieldsChanged } from '@/services/library/rawPass'
import { useLinkedServersStore } from '../linkedServers'
import { artistIds } from '@/services/library/mergeArtists'
import { serverPart } from '@/services/library/mergeServers'
import { serverOf } from '@/services/serverIds'
import type { Album, Artist, Song } from '@/types/library'
import type { LibraryContext } from './context'

/** The highest personal rating, five stars. */
const TOP_RATING = 5

export interface FavoriteActions {
  fetchStarred(): Promise<void>
  toggleStar(target: {
    id?: string
    albumId?: string
    artistId?: string
    starred: boolean
  }): Promise<void>
  toggleFavorite(kind: 'song' | 'album' | 'artist', item: Song | Album | Artist): Promise<void>
  onEachServer(ids: string[], change: (id: string) => Promise<void>): Promise<string[]>
  markFavorite(item: Song | Album | Artist, starred: boolean, ids?: string[]): void
  markRating(item: Song | Album | Artist, rating: number, ids?: string[]): void
  updateEveryCopy(
    item: Song | Album | Artist,
    ids: string[],
    apply: (copy: Song | Album | Artist) => void,
  ): void
  setRating(id: string, rating: number): Promise<void>
  rate(item: Song | Album | Artist, rating: number): Promise<void>
}

export const favoriteActions: FavoriteActions & ThisType<LibraryContext> = {
  async fetchStarred(): Promise<void> {
    await this.withLoading(async () => {
      const known = this.starred
      const answers = await this.askServers(
        (client, folders) => client.getStarred2(folders),
        (server) => ({
          artists: serverPart(known.artists, server),
          albums: serverPart(known.albums, server),
          songs: serverPart(known.songs, server),
        }),
      )
      this.starred = {
        artists: answers.flatMap((answer) => answer.artists),
        albums: answers.flatMap((answer) => answer.albums),
        songs: answers.flatMap((answer) => answer.songs),
      }
    })
  },

  async toggleStar(target: {
    id?: string
    albumId?: string
    artistId?: string
    starred: boolean
  }): Promise<void> {
    const { starred, ...params } = target
    await (starred ? this.client().unstar(params) : this.client().star(params))
    await this.fetchStarred()
  },

  /** Flips a song's, album's or artist's favorite on the server, then on
   * the object itself - the way every heart in the app goes. The object
   * is flipped, not whatever is showing by the time the answer is back:
   * the current song can move on during the round trip. */
  async toggleFavorite(kind: 'song' | 'album' | 'artist', item: Song | Album | Artist) {
    const wasStarred = item.starred
    const key = kind === 'song' ? 'id' : kind === 'album' ? 'albumId' : 'artistId'
    const ids = artistIds(item)
    if (ids.length === 1) {
      await this.toggleStar({ [key]: item.id, starred: wasStarred })
      this.markFavorite(item, !wasStarred)
      return
    }
    const client = this.client()
    const changed = await this.onEachServer(ids, (artistId) =>
      wasStarred ? client.unstar({ artistId }) : client.star({ artistId }),
    )
    await this.fetchStarred()
    this.markFavorite(item, !wasStarred, changed)
  },

  /** Changes an artist on every server they are on, so that the heart and
   * the stars say the same in each server's own apps. Answers where it
   * worked, and fails only if it did nowhere. */
  async onEachServer(ids: string[], change: (id: string) => Promise<void>): Promise<string[]> {
    const results = await Promise.allSettled(ids.map(change))
    const changed = ids.filter((_, i) => results[i]!.status === 'fulfilled')
    const failed = results.find((result) => result.status === 'rejected')
    if (failed && !changed.length) throw failed.reason
    if (failed) console.warn('[library] Not changed on every server:', failed.reason)
    return changed
  },

  /** Local state only. Where a favorite is the top rating (Plex, see
   * ServerCapabilities.favoritesAreTopRating), the stars move with it -
   * the server has already changed both. */
  markFavorite(item: Song | Album | Artist, starred: boolean, ids = artistIds(item)) {
    const servers = useLinkedServersStore()
    this.updateEveryCopy(item, ids, (copy) => {
      const { favoritesAreTopRating: topIsFavorite } = servers.capabilitiesOf(copy.id)
      copy.starred = starred
      if (!topIsFavorite) return
      if (starred) copy.rating = TOP_RATING
      else if (copy.rating === TOP_RATING) copy.rating = 0
    })
  },

  /** markFavorite()'s counterpart for a rating. */
  markRating(item: Song | Album | Artist, rating: number, ids = artistIds(item)) {
    const servers = useLinkedServersStore()
    this.updateEveryCopy(item, ids, (copy) => {
      const { favoritesAreTopRating: topIsFavorite } = servers.capabilitiesOf(copy.id)
      copy.rating = rating
      if (topIsFavorite) copy.starred = rating === TOP_RATING
    })
  },

  /** One song, album or artist is several objects in this store: the
   * album list's entry, the album page's own copy, a song in the
   * catalogue and the same song in its album. A heart or a rating set
   * through one of them has to reach the others, or the album list kept
   * showing the old stars until its cache ran out an hour later. The
   * cached lists that held a copy are written back for the same reason.
   * `item` itself is changed too, as it may sit in none of them (a Home
   * shelf, the queue). `ids` are an artist's on several servers. */
  updateEveryCopy(
    item: Song | Album | Artist,
    ids: string[],
    apply: (copy: Song | Album | Artist) => void,
  ) {
    apply(item)
    const changed = new Set<'albums' | 'artists' | 'songs'>()
    const visit = (list: (Song | Album | Artist)[], field?: 'albums' | 'artists' | 'songs') => {
      for (const copy of list) {
        const matches =
          ids.includes(copy.id) ||
          ('elsewhere' in copy && copy.elsewhere?.some((id) => ids.includes(id)))
        if (!matches) continue
        apply(copy)
        if (field) changed.add(field)
      }
    }
    visit(this.albums, 'albums')
    visit(this.artists, 'artists')
    visit(this.allSongs, 'songs')
    for (const list of [this.starred, this.searchResults]) {
      visit(list.albums)
      visit(list.artists)
      visit(list.songs)
    }
    for (const album of Object.values(this.albumCache)) visit([album, ...album.songs])
    for (const artist of Object.values(this.artistCache)) visit([artist, ...artist.albums])
    songFieldsChanged('starred', 'rating')

    for (const server of new Set(ids.map(serverOf))) {
      if (changed.has('albums')) void this.savePart('albums', server)
      if (changed.has('artists')) void this.savePart('artists', server)
      // Not a catalogue still arriving page by page: that would cache half
      // of it as the whole.
      if (changed.has('songs') && (server || this.allSongsLoaded)) {
        void this.savePart('songs', server)
      }
    }
  },

  /** Sets a song/album/artist's 1–5 star rating (0 clears it) on the
   * server only - see rate() for what the stars in the app use. */
  async setRating(id: string, rating: number): Promise<void> {
    await this.client().setRating(id, rating)
  },

  /** Rates a song, album or artist the way every row of stars in the app
   * does: shown at once, put back if the server refuses. Like
   * toggleFavorite(), it changes the object it was given, not whatever is
   * showing by the time the answer is back. */
  async rate(item: Song | Album | Artist, rating: number): Promise<void> {
    const previous = item.rating
    const servers = useLinkedServersStore()
    const ids = artistIds(item).filter(
      (id) => id === item.id || servers.capabilitiesOf(id).personalRating,
    )
    this.markRating(item, rating, ids)
    try {
      await this.onEachServer(ids, (id) => this.setRating(id, rating))
    } catch (error) {
      this.markRating(item, previous, ids)
      console.error('[library] Failed to set rating:', error)
    }
  },
}
