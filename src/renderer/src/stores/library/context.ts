/** What `this` is inside the library store's actions.
 *
 * Written out by hand, for the same reason as stores/playback/context.ts:
 * deriving it from the store itself (ReturnType<typeof useLibraryStore>) is
 * circular once the actions live in their own files, and TypeScript then
 * quietly widens the whole store to unknown instead of reporting it.
 * stores/library.ts checks that the store Pinia builds still matches this. */
import type { _StoreWithState } from 'pinia'
import type { Album, Artist, Genre, Playlist, Song } from '@/types/library'
import type { CreditPart } from '@/services/artistCredits'
import type { ArtistStats, ArtistStatsOf } from '@/services/library/artistStats'
import type { Namesakes } from '@/services/library/mergeArtists'
import type { LibraryState, PlaylistChoice } from './state'
import type { CoreActions } from './core'
import type { LinkedActions } from './linked'
import type { FolderActions } from './folders'
import type { ScanActions } from './scan'
import type { CatalogActions } from './catalog'
import type { PlaylistActions } from './playlists'
import type { SearchActions } from './search'
import type { FavoriteActions } from './favorites'
import type { RadioActions } from './radio'

export interface LibraryGetters {
  readonly scopeKey: string
  readonly albumInScope: ((albumId: string) => boolean) | null
  readonly artistInScope: ((artistId: string) => boolean) | null
  readonly visibleSongs: Song[]
  readonly visibleAlbums: Album[]
  readonly visibleArtists: Artist[]
  readonly visiblePlaylists: Playlist[]
  readonly mergedArtists: Artist[]
  readonly starredArtists: Artist[]
  readonly asOneList: (artists: Artist[]) => Artist[]
  readonly albumInFolders: (folders: string[]) => ((albumId: string) => boolean) | null
  readonly albumsInScope: (albums: Album[]) => Album[]
  readonly albumLibraryName: (albumId: string) => string | null
  readonly artistStatsByName: Map<string, ArtistStats>
  readonly namesakes: Namesakes
  readonly sharesName: (artist: Artist) => boolean
  readonly artistStatsOf: ArtistStatsOf
  readonly artistIdsByServer: Map<string, Map<string, string>>
  readonly artistCredit: (credit: string, artistId?: string | null) => CreditPart[]
  readonly mostPlayedSongs: Song[]
  readonly soundsLikeYouPool: Song[]
  readonly loading: boolean
  readonly playlistsAcceptingSongs: Playlist[]
  readonly playlistChoices: (server: string | null) => PlaylistChoice[]
  readonly genres: Genre[]
}

export type LibraryActions = CoreActions &
  LinkedActions &
  FolderActions &
  ScanActions &
  CatalogActions &
  PlaylistActions &
  SearchActions &
  FavoriteActions &
  RadioActions

export interface LibraryContext
  extends
    LibraryState,
    LibraryGetters,
    CoreActions,
    LinkedActions,
    FolderActions,
    ScanActions,
    CatalogActions,
    PlaylistActions,
    SearchActions,
    FavoriteActions,
    RadioActions,
    Pick<_StoreWithState<'library', LibraryState, LibraryGetters, LibraryActions>, '$reset'> {}
