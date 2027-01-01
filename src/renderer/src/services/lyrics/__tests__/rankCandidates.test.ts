import { describe, expect, it } from 'vitest'
import type { LyricSearchResult } from '@/services/connect/types'
import { rankCandidates } from '../rankCandidates'

function candidate(id: string, fields: Partial<LyricSearchResult> = {}): LyricSearchResult {
  return {
    id,
    name: 'Song',
    artist: 'Artist',
    source: '',
    score: 0,
    duration: 200,
    isSync: true,
    hasWords: false,
    ...fields,
  }
}

function ids(candidates: Record<string, LyricSearchResult[]>, duration: number | null = 200) {
  return rankCandidates(candidates, duration).map(({ tier, front, rest }) => [
    tier,
    front.map(({ id }) => id),
    rest.map(({ id }) => id),
  ])
}

describe('rankCandidates', () => {
  it('goes by how exactly a sheet is timed, across the providers', () => {
    expect(
      ids({
        a: [
          candidate('plain', { isSync: false }),
          candidate('lines'),
          candidate('unchecked', { isSync: null }),
        ],
        b: [candidate('words', { hasWords: true })],
      }),
    ).toEqual([
      ['words', ['words'], []],
      ['lines', ['lines'], []],
      ['plain', ['plain'], []],
      ['unknown', ['unchecked'], []],
    ])
  })

  it('puts what is not this recording last, even with word times', () => {
    const far = { hasWords: true, duration: 206 }
    const alien = { hasWords: true, score: 0.6 }
    expect(
      ids({ a: [candidate('far', far), candidate('alien', alien), candidate('fits')] }),
    ).toEqual([
      ['lines', ['fits'], []],
      ['other', ['far', 'alien'], []],
    ])
  })

  it('has the best of every provider in front, ahead of better ones of the same', () => {
    const many = Array.from({ length: 6 }, (_, i) => candidate(`a${i}`))
    const late = { duration: 204 }
    expect(ids({ a: many, b: [candidate('b', late)], c: [candidate('c', late)] })).toEqual([
      ['lines', ['a0', 'a1', 'b', 'c'], ['a2', 'a3', 'a4', 'a5']],
    ])
  })

  it('weighs a second of length over an apostrophe, and a different name over both', () => {
    expect(
      ids({
        a: [
          candidate('other name', { score: 0.4 }),
          candidate('late', { duration: 203 }),
          candidate('apostrophe', { score: 0.08, duration: 201 }),
        ],
      }),
    ).toEqual([['lines', ['apostrophe', 'late', 'other name'], []]])
  })

  it('does not hold an unknown length against anyone', () => {
    const unknown = { a: [candidate('unknown', { duration: null })] }
    expect(ids(unknown)).toEqual([['lines', ['unknown'], []]])
    expect(ids({ a: [candidate('a', { duration: 500 })] }, null)).toEqual([['lines', ['a'], []]])
  })
})
