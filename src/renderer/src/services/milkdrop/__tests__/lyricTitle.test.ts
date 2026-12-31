import { describe, expect, it } from 'vitest'
import { titleWords } from '../lyricLettering'
import {
  bareTitle,
  closingLine,
  hasWords,
  SongEntry,
  titleLine,
  wordsToLetter,
} from '../lyricTitle'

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

describe('a song that takes over in a transition', () => {
  it('has its first title from there on, with time for the logo', () => {
    expect(titleLine(song, 12, undefined, { from: 12 })).toMatchObject({ into: 0, opens: true })
    expect(titleLine(song, 20, undefined, { from: 12 })).toBeNull()
    expect(titleLine(song, 58, undefined, { from: 12 })?.opens).toBe(false)
    const beats = (from: number, to: number) => [12.5, 13].filter((b) => b >= from && b <= to)
    expect(titleLine(song, 13, beats, { from: 12 })?.into).toBe(0.5)
  })

  it('is told from one that was playing before anybody looked', () => {
    const entry = new SongEntry()
    expect(entry.at('a', 90, 0)).toBe(0)
    expect(entry.at('a', 90.1, 100)).toBe(0)
    expect(entry.at('b', 8, 200)).toBe(8)
    expect(entry.at('b', 30, 300)).toBe(8)
    expect(entry.at('c', 90, 60_000)).toBe(0)
  })

  it('counts from the right place where the position is late, or sought back', () => {
    const entry = new SongEntry()
    entry.at('a', 180, 0)
    expect(entry.at('b', 180, 16)).toBe(180)
    expect(entry.at('b', 2, 32)).toBe(2)
    expect(entry.at('b', 50, 48)).toBe(2)
    expect(entry.at('b', 0, 64)).toBe(0)
  })
})

describe('hasWords', () => {
  it('takes a sheet that only says there are none for none', () => {
    expect(hasWords([])).toBe(false)
    expect(hasWords([{ text: '' }, { text: '[Instrumental]' }])).toBe(false)
    expect(hasWords([{ text: 'An instrumental part of me' }])).toBe(true)
  })
})

describe('wordsToLetter', () => {
  const sung = { key: 'a', text: 'la' }

  it('has the singing go before the title, but not before the last picture', () => {
    const logo = {} as never
    const title = titleLine(song, 46)
    expect(wordsToLetter(sung, title, logo)).toBe(sung)
    const rest = { key: 'b', text: '' }
    expect(wordsToLetter(rest, title, logo)).toEqual({ ...title, sung: rest })
    expect(wordsToLetter(sung, closingLine(song, 195, 200), logo)).toMatchObject({
      text: 'Cross Me',
      logo,
    })
  })

  it('has the logo with the first title, which waits a moment for it', () => {
    const logo = {} as never
    expect(wordsToLetter(null, titleLine(song, 0.2), undefined)).toBeNull()
    expect(wordsToLetter(null, titleLine(song, 0.2), logo)?.logo).toBe(logo)
    expect(wordsToLetter(null, titleLine(song, 0.2), null)?.text).toBe('Cross Me')
    expect(wordsToLetter(null, titleLine(song, 1), undefined)?.text).toBe('Cross Me')
    expect(wordsToLetter(null, titleLine(song, 46), logo)?.logo).toBeUndefined()
  })
})

describe('titleWords', () => {
  it('puts the artist small on a row of its own', () => {
    const words = titleWords('Cross Me', 'Ed Sheeran')
    expect(words.filter((word) => word.fresh).map((word) => word.text)).toEqual(['Ed'])
    expect(words.map((word) => word.weight)).toEqual(['big', 'big', 'small', 'small'])
  })
})
