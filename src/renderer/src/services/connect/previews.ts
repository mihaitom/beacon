import { fetchConnect } from './http'

/** A song that can be heard as a 30-second preview. */
export interface PreviewTrack {
  title: string
  artist: string
  album: string
  /** "deezer:42" or "itunes:de:42", "" without a preview
   * (connect/core/previews.py). */
  previewId: string
}

/** The country whose iTunes Store is asked and linked to, by the language
 * the device is set to: "de" and "de-DE" are Germany's. */
export function storeCountry(language = navigator.language): string {
  try {
    return new Intl.Locale(language).maximize().region?.toLowerCase() ?? ''
  } catch {
    return ''
  }
}

/** The preview to play for a track from any service, or null when there is
 * none. `previewId` is the one it came with; without it the track is looked
 * up by artist and title. */
export async function findPreview(track: {
  artist: string
  title: string
  previewId?: string
}): Promise<string | null> {
  const params = new URLSearchParams({
    artist: track.artist,
    title: track.title,
    country: storeCountry(),
  })
  if (track.previewId) params.set('id', track.previewId)
  const data = await fetchConnect<{ id: string }>(`/previews/song?${params.toString()}`)
  return data.id || null
}

/** An artist's top songs; empty for an artist nobody knows. `titles` are some
 * of the artist's own, where several have the name: connect takes the one who
 * has them. */
export async function getArtistPreviews(
  artist: string,
  limit: number,
  titles: readonly string[] = [],
): Promise<PreviewTrack[]> {
  const params = new URLSearchParams({
    name: artist,
    limit: String(limit),
    country: storeCountry(),
  })
  for (const title of titles) params.append('title', title)
  const data = await fetchConnect<{ tracks: PreviewTrack[] }>(
    `/previews/artist?${params.toString()}`,
  )
  return data.tracks
}
