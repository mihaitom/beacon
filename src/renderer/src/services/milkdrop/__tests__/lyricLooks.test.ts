import { describe, expect, it } from 'vitest'
import { songLooks } from '../lyricLooks'

const looks = (title: string, ...texts: string[]) =>
  songLooks(
    texts.map((text, time) => ({ time, text })),
    title,
  )
const filler = (count: number) => Array.from({ length: count }, (_, i) => `nothing here ${i}`)

describe('a coloured word', () => {
  it('is one of the title, but not a little one', () => {
    const coloured = (title: string, text: string) => looks(title, text)[0]!.coloured
    expect(coloured('The Way You Shiver', 'you know the way, it makes me SHIVER!')).toBe(3)
    expect(coloured('What You Are', 'you are what you are')).toBeNull()
    expect(coloured('Shiver (Live Version)', 'the live version')).toBeNull()
  })

  it('may be one there is a drawing for, where nothing is drawn', () => {
    const drawn = looks('Untitled', 'all my love', ...filler(1), 'all my love')
    expect(drawn[0]!.drawings.size).toBe(1)
    expect(drawn.map((look) => look.coloured)).toEqual([null, null, 2])
  })

  it('never stands in or right after a line with a drawing', () => {
    const [first, second, third] = looks('Shiver', 'shiver my love', 'shiver', 'shiver')
    expect([first!.coloured, second!.coloured, third!.coloured]).toEqual([null, null, 0])
  })

  it('is rare, and the same one rarer still', () => {
    const at = (title: string, ...texts: string[]) =>
      looks(title, ...texts).flatMap((look, i) => (look.coloured === null ? [] : [i]))
    expect(at('Shiver', ...Array.from({ length: 20 }, () => 'shiver'))).toEqual([0, 16])
    expect(at('Shiver Slowly', 'shiver', 'slowly', ...filler(6), 'slowly')).toEqual([0, 8])
  })
})

describe('take', () => {
  const takes = (...texts: string[]) => looks('', ...texts).map((look) => look.take)

  it('counts a line repeated right away, or in turn with another', () => {
    expect(takes('Go on', 'go on!', '', 'go on')).toEqual([0, 1, 0, 2])
    expect(takes('one', 'two', 'one', 'two')).toEqual([0, 0, 1, 1])
  })

  it('starts over when a chorus comes back', () => {
    expect(takes('go on', 'go on', ...filler(5), 'go on', 'go on').slice(-2)).toEqual([0, 1])
  })
})
