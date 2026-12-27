import { describeAkin } from '@/services/connect/importing'
import {
  bulkGroup,
  describeBulkRefusal,
  isUnheardOf,
  type BulkAlbum,
  type BulkMode,
} from '@/services/connect/tagBulk'
import { tagFieldLabel } from '@/services/connect/tagging'
import { groupsOf } from '@/services/library/tagEditing'

/** What there is to say about an album of a bulk run, for its row and for the
 * detail beside the list. */

type Translate = (key: string, values?: Record<string, unknown>, plural?: number) => string
type Count = (n: number) => string

/** More of them say no more. */
const FIELDS_NAMED = 3

/** Doubts, those that rather mean another album first. */
const WEIGHTS = ['sound', 'lengths', 'pairs', 'extra', 'missing', 'score']

export function bulkLine(album: BulkAlbum, t: Translate, n: Count): string {
  const { artist, songs, parts = [], beside = [] } = album
  const count = t('tagging.match.songCount', { n: n(songs) }, songs)
  return [
    artist,
    parts.length > 1 ? t('tagging.bulk.parts', { songs: count, n: n(parts.length) }) : count,
    beside.length ? t('tagging.bulk.beside', { n: n(beside.length) }, beside.length) : '',
  ]
    .filter(Boolean)
    .join(' · ')
}

function doubtsOf({ doubts }: BulkAlbum, t: Translate, n: Count): string[] {
  const weight = (kind: string): number => WEIGHTS.indexOf(kind)
  return [...doubts]
    .sort((a, b) => weight(a.kind) - weight(b.kind))
    .map(({ kind, have, of }) => t(`importing.doubt.${kind}`, { have: n(have), of: n(of) }, have))
}

function unheardOf(album: BulkAlbum, t: Translate): string {
  return isUnheardOf(album) ? t('tagging.bulk.listen.unknown') : ''
}

function lockedOf({ locked }: BulkAlbum, t: Translate, n: Count): string {
  return locked ? t('tagging.bulk.locked', { n: n(locked) }, locked) : ''
}

/** All that speaks against its match, what weighs most first. */
export function bulkAgainst(album: BulkAlbum, mode: BulkMode, t: Translate, n: Count): string[] {
  return [
    album[mode].regroups ? t('tagging.bulk.regroups') : '',
    describeAkin(album.akin, t),
    ...doubtsOf(album, t, n),
    unheardOf(album, t),
    lockedOf(album, t, n),
  ].filter(Boolean)
}

/** What its match would change. */
export function bulkChanges(album: BulkAlbum, mode: BulkMode, t: Translate): string[] {
  const { fields, cover } = album[mode]
  const names = groupsOf(fields).map((field) => tagFieldLabel(field, t))
  return cover ? [...names, t('tagging.cover.title')] : names
}

/** Where only some of its songs are changed. */
export function bulkInSongs(album: BulkAlbum, mode: BulkMode, t: Translate, n: Count): string {
  const { songs } = album[mode]
  return songs && songs < album.songs ? t('tagging.inSongs', { n: n(songs) }, songs) : ''
}

/** How far it is, of one that is not to be decided about. */
export function bulkStage(album: BulkAlbum, mode: BulkMode, t: Translate): string {
  const { state, kept } = album
  const group = bulkGroup(album, mode)
  if (group === 'searching')
    return state === 'unavailable' ? t('importing.matching.unavailable') : ''
  if (group !== 'written') return ''
  return t(`tagging.bulk.state.${state === 'undone' && kept ? 'undoneMostly' : state}`)
}

/** What sets it apart from the others in its group, in a few words. */
export function bulkState(album: BulkAlbum, mode: BulkMode, t: Translate, n: Count): string {
  const group = bulkGroup(album, mode)
  if (group === 'check') {
    const [first = '', ...others] = bulkAgainst(album, mode, t, n)
    const more = others.length
    return more ? `${first} · ${t('tagging.bulk.moreReasons', { n: n(more) }, more)}` : first
  }
  if (group !== 'clear' && group !== 'join') return bulkStage(album, mode, t)
  const names = bulkChanges(album, mode, t)
  const more = names.length - FIELDS_NAMED
  return [
    album.incomplete ? doubtsOf(album, t, n).join(' · ') : '',
    [names.slice(0, FIELDS_NAMED).join(', '), more > 0 ? `+${n(more)}` : '']
      .filter(Boolean)
      .join(' '),
    bulkInSongs(album, mode, t, n),
    unheardOf(album, t),
    lockedOf(album, t, n),
  ]
    .filter(Boolean)
    .join(' · ')
}

export function bulkRefusal({ state, error, detail }: BulkAlbum, t: Translate): string {
  return state === 'failed' ? describeBulkRefusal(error, detail, t) : ''
}
