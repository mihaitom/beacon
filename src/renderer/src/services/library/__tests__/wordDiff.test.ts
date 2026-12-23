import { describe, expect, it } from 'vitest'
import { wordDiff, type DiffPart } from '../wordDiff'

/** [gone] and +new+, for reading. */
const shown = (parts: DiffPart[]): string =>
  parts
    .map(({ text, kind }) => ({ same: text, gone: `[${text}]`, new: `+${text}+` })[kind])
    .join(' ')

describe('wordDiff', () => {
  it.each([
    ['Strangers (Album Version)', 'Strangers', 'Strangers [(Album Version)]'],
    ['Roads', 'Roads (Live)', 'Roads +(Live)+'],
    ['Its a Fire', 'It’s a Fire', '[Its] +It’s+ a Fire'],
    ['Old', 'New Name', '[Old] +New Name+'],
    ['Same', 'Same', 'Same'],
    ['', 'New', '+New+'],
  ])('%s -> %s', (before, after, expected) => {
    expect(shown(wordDiff(before, after))).toBe(expected)
  })

  it('does not strike out a word that only changed its case', () => {
    expect(shown(wordDiff('sour times', 'Sour Times'))).toBe('+Sour Times+')
    expect(shown(wordDiff('all i need', 'All I need'))).toBe('+All I+ need')
  })

  it('loses no word of either text', () => {
    const before = 'one two three four'
    const after = 'two one four five'
    const parts = wordDiff(before, after)
    const without = (kind: string) =>
      parts
        .filter((part) => part.kind !== kind)
        .map(({ text }) => text)
        .join(' ')
    expect(without('new')).toBe(before)
    expect(without('gone')).toBe(after)
  })

  it('shows long texts whole', () => {
    const long = 'word '.repeat(100).trim()
    expect(wordDiff(long, `${long} more`).map(({ kind }) => kind)).toEqual(['gone', 'new'])
  })
})
