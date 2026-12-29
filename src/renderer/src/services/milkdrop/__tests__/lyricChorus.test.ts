import { describe, expect, it } from 'vitest'
import { chorusLines } from '../lyricChorus'

const song = (...texts: string[]) => texts.map((text, time) => ({ time, text }))
const chorus = (...texts: string[]) => [...chorusLines(song(...texts))].sort((a, b) => a - b)

describe('chorusLines', () => {
  it('finds lines that come again together, however they are written', () => {
    const lines = ['One', 'Hey, you', 'Come on', 'Two', 'Three', '', 'hey you!', '', 'Come on...']
    expect(chorus(...lines)).toEqual([1, 2, 6, 8])
  })

  it('keeps a line sung differently in the middle of it', () => {
    const lines = ['a', 'b', 'c', 'd', 'verse', 'more', 'a', 'b', 'oh', 'c', 'd']
    expect(chorus(...lines)).toEqual([0, 1, 2, 3, 6, 7, 8, 9, 10])
  })

  it('leaves out a phrase that returns by itself, or over and over', () => {
    expect(chorus('oh yeah', 'one', 'oh yeah', 'two')).toEqual([])
    expect(chorus('one', 'la la', 'la la', 'la la', 'two')).toEqual([])
  })
})
