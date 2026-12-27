import { getImportAlbum } from '@/services/connect/importing'
import type { TagFile } from '@/services/connect/tagging'
import { previewSong } from '@/services/playback/preview'
import { fileName, valueText } from '@/services/library/tagEditing'
import { useLibraryStore } from '@/stores/library'
import type { Song } from '@/types/library'

/** Listening to songs while their tags are put right. Those of the library
 * are songs like any other; one that waits in the import folder is known to
 * no server, and connect reads that from its id (core/import_songs.py). */

export function listeningId(file: TagFile, waiting: boolean): string {
  return waiting ? `import:${file.id}` : file.id
}

function waitingSong(file: TagFile): Song {
  const { title, artist, albumartist, album } = file.fields
  return {
    ...previewSong(listeningId(file, true), {
      title: valueText(title) || fileName(file.path),
      artist: valueText(artist) || valueText(albumartist),
      album: valueText(album),
    }),
    duration: file.duration,
  }
}

export async function songsToHear(files: TagFile[], waiting: boolean): Promise<Song[]> {
  const heard = files.filter(({ locked }) => locked !== 'unreadable')
  if (waiting) return heard.map(waitingSong)
  if (heard.length === 1) return songToHear(heard[0]!.id)
  const songs = await albumSongs([...new Set(heard.map(({ albumId }) => albumId))])
  const wanted = new Set(heard.map(({ id }) => id))
  return songs.filter(({ id }) => wanted.has(id))
}

export async function songToHear(id: string): Promise<Song[]> {
  return [await useLibraryStore().client().getSong(id)]
}

/** A preview plays a few of them, and each is a question to the server. */
const ENOUGH_TO_HEAR = 12

export async function songsById(ids: string[]): Promise<Song[]> {
  const client = useLibraryStore().client()
  return Promise.all(ids.slice(0, ENOUGH_TO_HEAR).map((id) => client.getSong(id)))
}

export async function albumSongs(ids: string[]): Promise<Song[]> {
  const albums = await Promise.all(ids.map((id) => useLibraryStore().fetchAlbum(id)))
  return albums.flatMap(({ songs }) => songs)
}

export async function waitingAlbumSongs(id: string): Promise<Song[]> {
  return songsToHear((await getImportAlbum(id)).files, true)
}
