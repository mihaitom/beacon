import { fetchConnect } from './http'
import type { ListenbrainzTrack } from './listenbrainz'

/** The most songs a chart has. */
export const APPLE_CHART_LIMIT = 100

/** What a country (two letters) plays most on Apple Music, via connect's
 * core/apple_music.py. No key: the feed is public. */
export async function getAppleChart(country: string, limit: number): Promise<ListenbrainzTrack[]> {
  const params = new URLSearchParams({ country, limit: String(limit) })
  const data = await fetchConnect<{ tracks: ListenbrainzTrack[] }>(
    `/apple-music/songs?${params.toString()}`,
  )
  return data.tracks
}
