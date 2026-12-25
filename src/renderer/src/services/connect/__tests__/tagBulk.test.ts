// Which albums can be written without a look, and which never from the list.
import { describe, expect, it } from 'vitest'
import { bulkGroup, canWrite, isOpen, isUnheardOf } from '../tagBulk'
import { bulkAlbum, effect, NOTHING } from './bulkFixtures'

describe('bulkGroup', () => {
  it('goes by what the chosen mode would do', () => {
    const tidy = bulkAlbum('a', { missing: NOTHING })
    expect(bulkGroup(tidy, 'missing')).toBe('unchanged')
    expect(bulkGroup(tidy, 'all')).toBe('clear')
    const splits = bulkAlbum('b', { all: effect({ regroups: true }) })
    expect(bulkGroup(splits, 'missing')).toBe('clear')
    expect(bulkGroup(splits, 'all')).toBe('check')
  })

  it('takes a cover alone for a change', () => {
    const album = bulkAlbum('a', { missing: { ...NOTHING, cover: true } })
    expect(bulkGroup(album, 'missing')).toBe('clear')
  })

  it('keeps doubtful ones apart, and those under way out', () => {
    expect(bulkGroup(bulkAlbum('a', { clear: false }), 'missing')).toBe('check')
    expect(bulkGroup(bulkAlbum('a', { clear: false, incomplete: true }), 'missing')).toBe('clear')
    expect(bulkGroup(bulkAlbum('a', { state: 'queued' }), 'missing')).toBeNull()
    expect(bulkGroup(bulkAlbum('a', { state: 'undone' }), 'missing')).toBe('written')
  })
})

describe('parts of one album', () => {
  it('are a group of their own, clear or not', () => {
    expect(bulkGroup(bulkAlbum('a', { joins: true }), 'missing')).toBe('join')
    expect(bulkGroup(bulkAlbum('a', { joins: true }), 'all')).toBe('join')
    const more = bulkAlbum('a', { joins: true, missing: effect({ regroups: true }) })
    expect(bulkGroup(more, 'missing')).toBe('check')
  })

  it('are looked at where something speaks against it', () => {
    expect(bulkGroup(bulkAlbum('a', { joins: true, clear: false }), 'missing')).toBe('check')
  })

  it('are looked at when nothing proved it, also when nothing was found', () => {
    const akin = [{ id: 'b', name: 'B' }]
    expect(bulkGroup(bulkAlbum('a', { akin }), 'missing')).toBe('check')
    expect(bulkGroup(bulkAlbum('a', { akin, state: 'none' }), 'missing')).toBe('check')
    expect(bulkGroup(bulkAlbum('a', { akin, state: 'waiting' }), 'missing')).toBe('searching')
    expect(bulkGroup(bulkAlbum('a', { akin: [] }), 'missing')).toBe('clear')
  })
})

describe('canWrite', () => {
  it('leaves what regroups albums to their page', () => {
    expect(canWrite(bulkAlbum('a', { clear: false }), 'missing')).toBe(true)
    expect(canWrite(bulkAlbum('a', { missing: effect({ regroups: true }) }), 'missing')).toBe(false)
    expect(canWrite(bulkAlbum('a', { state: 'failed', error: 'confirm' }), 'missing')).toBe(false)
    expect(canWrite(bulkAlbum('a', { state: 'failed', error: 'denied' }), 'missing')).toBe(true)
    expect(canWrite(bulkAlbum('a', { state: 'written' }), 'missing')).toBe(false)
  })
})

it('has nothing open once all is written, or nothing was to change', () => {
  expect(isOpen(bulkAlbum('a', { missing: NOTHING }))).toBe(true)
  expect(isOpen(bulkAlbum('a', { missing: NOTHING, all: NOTHING }))).toBe(false)
  expect(isOpen(bulkAlbum('a', { state: 'written' }))).toBe(false)
  expect(isOpen(bulkAlbum('a', { state: 'waiting' }))).toBe(true)
})

it('says an album is unheard of only where no song of several is known', () => {
  expect(isUnheardOf(bulkAlbum('a', { songs: 12, unknown: 12 }))).toBe(true)
  expect(isUnheardOf(bulkAlbum('a', { songs: 12, unknown: 11 }))).toBe(false)
  expect(isUnheardOf(bulkAlbum('a', { songs: 1, unknown: 1 }))).toBe(false)
  expect(isUnheardOf(bulkAlbum('a', { songs: 12 }))).toBe(false)
})
