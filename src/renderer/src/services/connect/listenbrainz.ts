import { fetchConnect } from './http'
import type { SimilarArtist } from './recommendations'

/** One recording as ListenBrainz knows it. The playlist builder only reads
 * title/artist (see services/library/trackMatcher.ts, which is source
 * agnostic); the display fields are what Home's recommendation shelf uses
 * and are empty wherever a query has no way to know them. */
export interface ListenbrainzTrack {
  title: string
  artist: string
  /** MusicBrainz recording id where ListenBrainz has one. The matcher only
   * ever uses it as a confirmation — Beacon's library tracks carry no MBIDs to meet it with. */
  mbid: string
  album: string
  /** A Cover Art Archive URL for the release, or '' when there is none. */
  coverArtUrl: string
  /** Seconds, or 0 where unknown. */
  duration: number
}

export type ListenbrainzOp =
  'charts' | 'genre' | 'artist' | 'radio' | 'mytop' | 'recommended' | 'playlist'

/** The stats ranges ListenBrainz accepts, validated by the backend too
 * (routes/listenbrainz.py's Period). */
export type ListenbrainzPeriod = 'week' | 'month' | 'quarter' | 'half_yearly' | 'year' | 'all_time'

export interface ListenbrainzQuery {
  op: ListenbrainzOp
  limit: number
  /** genre only — a tag the community uses, e.g. "rock". */
  tag?: string
  /** artist and radio. */
  artist?: string
  /** mytop and recommended only — a public ListenBrainz name, no login. */
  username?: string
  /** charts and mytop only. */
  period?: ListenbrainzPeriod
  /** playlist only, its id. The whole playlist comes back, whatever
   * `limit` says. */
  playlist?: string
}

/** A public ListenBrainz playlist, as the builder's picker shows it. */
export interface ListenbrainzPlaylist {
  id: string
  title: string
  owner: string
  /** When it was last changed, ISO 8601, '' where unknown. */
  changed: string
}

/** Track lists and personalized recommendations from ListenBrainz, via
 * connect's core/listenbrainz.py. No key and no token: the endpoints are
 * public and a username is passed as a plain parameter. */
export async function getListenbrainzTracks(
  query: ListenbrainzQuery,
): Promise<ListenbrainzTrack[]> {
  const params = new URLSearchParams({ op: query.op, limit: String(query.limit) })
  if (query.tag) params.set('tag', query.tag)
  if (query.artist) params.set('artist', query.artist)
  if (query.username) params.set('username', query.username)
  if (query.period) params.set('period', query.period)
  if (query.playlist) params.set('playlist', query.playlist)
  const data = await fetchConnect<{ tracks: ListenbrainzTrack[] }>(
    `/listenbrainz/songs?${params.toString()}`,
  )
  return data.tracks
}

/** What the lists of playlists come without. */
export interface ListenbrainzPlaylistSummary {
  trackCount: number
  /** Up to four, each once. */
  coverArtUrls: string[]
  /** The first few, each once. */
  artists: string[]
}

/** Reads the whole playlist on connect's side, a second or more each. */
export function getListenbrainzPlaylistSummary(id: string): Promise<ListenbrainzPlaylistSummary> {
  return fetchConnect<ListenbrainzPlaylistSummary>(
    `/listenbrainz/playlists/${encodeURIComponent(id)}`,
  )
}

async function getPlaylists(params: Record<string, string>): Promise<ListenbrainzPlaylist[]> {
  const data = await fetchConnect<{ playlists: ListenbrainzPlaylist[] }>(
    `/listenbrainz/playlists?${new URLSearchParams(params).toString()}`,
  )
  return data.playlists
}

/** Public playlists by name, or the one behind a pasted link. A search takes
 * ListenBrainz some 20 seconds. */
export function searchListenbrainzPlaylists(query: string): Promise<ListenbrainzPlaylist[]> {
  return getPlaylists({ q: query })
}

/** The playlists ListenBrainz made for a user, then the user's own. */
export function getUserListenbrainzPlaylists(username: string): Promise<ListenbrainzPlaylist[]> {
  return getPlaylists({ username })
}

/** The artists behind the listener's recommended recordings — Home's
 * personalized shelf. Same `{name, mbid, score}` shape as
 * getSimilarArtists(), so the frontend reuses its enrichment and shelf
 * component unchanged (see core/listenbrainz.py's get_recommended_artists). */
export async function getListenbrainzArtists(
  username: string,
  limit = 30,
): Promise<SimilarArtist[]> {
  const params = new URLSearchParams({ username, limit: String(limit) })
  const data = await fetchConnect<{ artists: SimilarArtist[] }>(
    `/listenbrainz/artists?${params.toString()}`,
  )
  return data.artists
}
