import { usePlaybackStore } from '@/stores/playback'
import type { Song } from '@/types/library'

let asked = 0

/** The songs to preview, where they have to be loaded first. Null when they
 * are no longer wanted: on a slow share the user may have left the page by
 * then, or be listening to something else. */
export async function loadForPreview(load: () => Promise<Song[]>): Promise<Song[] | null> {
  const mine = ++asked
  const playback = usePlaybackStore()
  const { preview } = playback
  const page = window.location.href
  const songs = await load()
  const wanted = mine === asked && playback.preview === preview && window.location.href === page
  return wanted ? songs : null
}
