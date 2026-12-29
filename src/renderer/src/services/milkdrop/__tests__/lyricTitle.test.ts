import { describe, expect, it } from 'vitest'
import { titleWords } from '../lyricLettering'
import { bareTitle, titleLine } from '../lyricTitle'

const song = { id: 's1', title: 'Cross Me', artist: 'Ed Sheeran' }

describe('bareTitle', () => {
  it('drops what only names the edition, and nothing of the title itself', () => {
    expect(bareTitle('Cross Me (feat. Chance the Rapper)')).toBe('Cross Me')
    expect(bareTitle('Bohemian Rhapsody - Remastered 2011')).toBe('Bohemian Rhapsody')
    expect(bareTitle('Heroes - 2017 Remaster')).toBe('Heroes')
    for (const title of ["(I Can't Get No) Satisfaction", 'Live Forever', 'Alive - Part 2']) {
      expect(bareTitle(title)).toBe(title)
    }
  })
})

describe('titleLine', () => {
  it('comes at the start and again later, each time as a line of its own', () => {
    const first = titleLine(song, 1)
    expect(first).toMatchObject({ text: 'Cross Me', by: 'Ed Sheeran', into: 1 })
    expect(titleLine(song, 20)).toBeNull()
    const again = titleLine(song, 46)
    expect(again?.key).not.toBe(first?.key)
  })

  it('waits for the first beat, and counts from there', () => {
    const beats = (from: number, to: number) => [1.5, 2, 2.5].filter((b) => b >= from && b <= to)
    expect(titleLine(song, 1, beats)).toBeNull()
    const line = titleLine(song, 2, beats)
    expect(line?.into).toBe(0.5)
    expect(line?.beats?.(3)).toEqual([0, 0.5, 1])
  })
})

describe('titleWords', () => {
  it('puts the artist small on a row of its own', () => {
    const words = titleWords('Cross Me', 'Ed Sheeran')
    expect(words.filter((word) => word.fresh).map((word) => word.text)).toEqual(['Ed'])
    expect(words.map((word) => word.weight)).toEqual(['big', 'big', 'small', 'small'])
  })
})
