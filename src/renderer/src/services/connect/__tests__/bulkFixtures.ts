import type { BulkAlbum, BulkEffect, BulkRun } from '../tagBulk'

export function effect(change: Partial<BulkEffect> = {}): BulkEffect {
  return { fields: ['date'], songs: 10, cover: false, regroups: false, ...change }
}

export const NOTHING = effect({ fields: [], songs: 0 })

/** Found, clear, and lacking a date. */
export function bulkAlbum(id: string, change: Partial<BulkAlbum> = {}): BulkAlbum {
  return {
    id,
    name: `Album ${id}`,
    artist: 'Band',
    coverArt: '',
    songs: 10,
    state: 'found',
    release: `r-${id}`,
    clear: true,
    incomplete: false,
    doubts: [],
    missing: effect(),
    all: effect({ fields: ['title', 'date'] }),
    locked: 0,
    error: '',
    detail: '',
    changeId: '',
    retry: '',
    ...change,
  }
}

export function bulkRun(albums: BulkAlbum[], change: Partial<BulkRun> = {}): BulkRun {
  return {
    id: 'run',
    createdAt: 1,
    state: 'ready',
    searched: albums.length,
    total: albums.length,
    writing: { done: 0, total: 0 },
    undoable: 0,
    unreachable: false,
    rev: '1',
    full: true,
    albums,
    ...change,
  }
}
