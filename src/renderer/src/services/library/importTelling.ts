import {
  importGroup,
  isJoined,
  isSearched,
  songsToTake,
  type ImportAlbum,
  type ImportAlbumIn,
  type ImportTags,
} from '@/services/connect/importing'
import { formatSize } from './songFormat'

/** What there is to say about an album in the import folder, for its row and
 * for the detail beside the list. */

type Translate = (key: string, values?: Record<string, unknown>, plural?: number) => string
type Count = (n: number) => string

/** Where an album goes: the library, 0 while that is not known, and where the
 * tags of new ones come from. */
export interface ImportGoal {
  library: number
  tags: ImportTags
}

export function importName({ name, folder }: ImportAlbum, t: Translate): string {
  return name || folder || t('tagging.unnamed')
}

export function importLine(album: ImportAlbum, t: Translate, n: Count): string {
  const { artist, year, songs, folders, formats, size } = album
  const count = t('tagging.match.songCount', { n: n(songs) }, songs)
  return [
    artist,
    year || '',
    isJoined(album) ? t('importing.fromFolders', { songs: count, n: n(folders!.length) }) : count,
    formats.join(', '),
    formatSize(size),
  ]
    .filter(Boolean)
    .join(' · ')
}

/** Whether it was read, so it has a page and can be heard. */
export function isImportRead({ state }: ImportAlbum): boolean {
  return state === 'ready' || state === 'failed'
}

/** The edition whose tags it gets, '' where it keeps its own. */
export function importRelease({ match }: ImportAlbum, { tags }: ImportGoal): string {
  return tags === 'musicbrainz' && (match?.clear || match?.incomplete) ? match.release : ''
}

/** The library's album it becomes a part of. */
export function importTarget(album: ImportAlbum, goal: ImportGoal): ImportAlbumIn | null {
  const { library, tags } = goal
  const group = importGroup(album, library, tags)
  if (group !== 'new' && group !== 'check') return null
  // Not known before MusicBrainz has answered.
  if (tags === 'musicbrainz' && isSearched(album)) return null
  const into = album.into?.[library]
  const joined = importRelease(album, goal) ? into?.matched : into?.own
  return joined?.name ? joined : null
}

/** What sets it apart from the others in its group. */
export function importState(
  album: ImportAlbum,
  goal: ImportGoal,
  t: Translate,
  n: Count,
): string[] {
  const { library, tags } = goal
  const { unreadable, untagged, matching, match, state } = album
  const there = album.there[library] ?? 0
  const better = album.better[library] ?? 0
  const target = importTarget(album, goal)
  const joins = target ? t('importing.state.joins', { name: target.name }) : ''
  const unread = unreadable ? t('importing.unreadable', { n: n(unreadable) }, unreadable) : ''
  const doubts = [
    ...(matching === 'found' && !match?.clear
      ? (match?.doubts ?? []).map(({ kind, have, of }) =>
          t(`importing.doubt.${kind}`, { have: n(have), of: n(of) }, have),
        )
      : [t(`importing.matching.${matching}`)]),
    unread,
  ]
  const said = (): string[] => {
    switch (importGroup(album, library, tags)) {
      case 'new': {
        const come = songsToTake(album, library)
        return [
          there ? t('importing.state.some', { n: n(come), there }, come) : '',
          joins,
          // Their own tags stay, whatever MusicBrainz says.
          ...(tags === 'own' ? [unread] : doubts),
        ]
      }
      case 'better':
        return [t('importing.state.better', { n: n(better) }, better)]
      // As a part of another, songs that are missing say nothing.
      case 'together':
        return [unread]
      case 'check':
        return [
          joins,
          untagged ? t('importing.state.untagged', { n: n(untagged) }, untagged) : '',
          ...doubts,
        ]
      case 'preparing':
        return [t(`importing.state.${state === 'reading' ? 'reading' : 'arriving'}`)]
      default:
        return []
    }
  }
  return said().filter(Boolean)
}
