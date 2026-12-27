import type { ReleaseMatch, ReleaseTrack, TagFile } from '@/services/connect/tagging'
import { fileName, valueText } from './tagEditing'

/** A track in a list of an album's (components/tagging/TrackRows.vue). */
export interface TrackRow {
  id: string
  number: string
  title: string
  artist: string
  /** Seconds, 0 when not known. */
  length: number
  /** It is what the list is shown for. */
  current: boolean
  /** The library has it. */
  there: boolean
}

type Says = (track: ReleaseTrack) => boolean

/** The tracks of an edition. */
export function releaseRows(
  { release, tracks }: ReleaseMatch,
  isCurrent: Says,
  isThere: Says,
): TrackRow[] {
  const discs = new Set(tracks.map(({ disc }) => disc)).size
  return tracks.map((track) => ({
    id: track.id,
    number: discs > 1 ? `${track.disc}-${track.number}` : track.number,
    title: track.title,
    artist: track.artist || release.artist,
    length: track.length,
    current: isCurrent(track),
    there: isThere(track),
  }))
}

/** The songs an album has, with those that would join it in their place. */
export function joinedRows(has: TagFile[], joining: TagFile[]): TrackRow[] {
  const numberIn = (file: TagFile, field: string) => parseInt(valueText(file.fields[field])) || 0
  const all = [
    ...has.map((file) => ({ file, there: true })),
    ...joining.map((file) => ({ file, there: false })),
  ].map((one) => ({
    ...one,
    disc: numberIn(one.file, 'disc') || 1,
    track: numberIn(one.file, 'track'),
  }))
  const discs = new Set(all.map(({ disc }) => disc)).size
  return all
    .sort((a, b) => a.disc - b.disc || a.track - b.track)
    .map(({ file, there, disc, track }) => ({
      id: file.id,
      number: track ? (discs > 1 ? `${disc}-${track}` : `${track}`) : '',
      title: valueText(file.fields.title) || fileName(file.path),
      artist: valueText(file.fields.artist),
      length: file.duration,
      current: !there,
      there,
    }))
}
