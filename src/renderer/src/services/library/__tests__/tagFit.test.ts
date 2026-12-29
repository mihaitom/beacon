// Whether files are an edition, and which of them it is written into.
import { describe, expect, it } from 'vitest'
import type { ReleaseMatch, TagFile, TrackFit } from '@/services/connect/tagging'
import { doubtOf, heardAs, leftOutAtFirst, verdictOf } from '../tagFit'

function albumOf(...fits: TrackFit[]): [ReleaseMatch, TagFile[]] {
  const pairs = Object.fromEntries(fits.map((fit, i) => [`s${i}`, { track: `t${i}`, fit }]))
  return [{ pairs } as unknown as ReleaseMatch, fits.map((_, i) => ({ id: `s${i}` }) as TagFile)]
}

describe('verdictOf', () => {
  it.each([
    [10, 10, 'all'],
    [9, 10, 'partly'],
    [5, 10, 'partly'],
    [4, 10, 'wrong'],
    [0, 3, 'wrong'],
    // Two files that do not fit may be two radio edits.
    [0, 2, 'doubtful'],
  ])('%i of %i', (fits, files, verdict) => {
    expect(verdictOf(fits, files)).toBe(verdict)
  })
})

describe('doubtOf', () => {
  it.each([
    [{ notes: ['number', 'title'] }, 'title'],
    [{ notes: ['number'] }, 'number'],
    [{ notes: [], confidence: 'check' }, 'unclear'],
    [{ notes: [] }, ''],
    [{ notes: ['title'], fit: 'length' }, ''],
    [{ notes: ['title'], heard: true }, ''],
    [{ notes: ['title'], heard: true, stray: true }, 'title'],
  ])('%j', (pair, doubt) => {
    const match = { pairs: { a: { track: 't', fit: 'fits', confidence: 'high', ...pair } } }
    expect(doubtOf(match as unknown as ReleaseMatch, 'a')).toBe(doubt)
  })
})

describe('leftOutAtFirst', () => {
  it('leaves out only what is heard to be another song on the right album', () => {
    expect(leftOutAtFirst(...albumOf('fits', 'fits', 'fits', 'length', 'other', 'unsure'))).toEqual(
      ['s4'],
    )
  })

  it('writes into nothing but what fits where it is another album', () => {
    expect(leftOutAtFirst(...albumOf('fits', 'length', 'other', 'none', 'double'))).toEqual([
      's1',
      's2',
      's3',
      's4',
    ])
  })
})

describe('heardAs', () => {
  it('takes the first with a name', () => {
    const songs = ['', 'Satisfy You', 'You'].map((title) => ({
      id: title,
      title,
      artists: [{ id: '', name: 'Puff Daddy' }],
    }))
    expect(heardAs({ id: 'x', sure: true, songs })).toBe('Puff Daddy - Satisfy You')
    expect(heardAs({ id: 'x', sure: true, songs: songs.slice(0, 1) })).toBe('')
  })
})
