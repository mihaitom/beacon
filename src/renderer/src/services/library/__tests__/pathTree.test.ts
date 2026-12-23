// Old and new paths as two folder trees, with what differs marked.
import { describe, expect, it } from 'vitest'
import { pathTrees, type TreeRow } from '../pathTree'

const move = (from: string, to: string, song = true) => ({ from, to, song })

/** A row as text: indented, marked words in brackets. */
function draw(rows: TreeRow[]): string[] {
  return rows.map(({ depth, kind, parts, count }) => {
    const name = parts.map(({ text, marked }) => (marked ? `[${text}]` : text)).join('|')
    return '  '.repeat(depth) + (kind === 'more' ? `+${count}` : name)
  })
}

describe('pathTrees', () => {
  it('puts files below their folders, and marks only what the other side has not', () => {
    const { before, after } = pathTrees({
      moves: [
        move('Air - Moon Safari/01 - Sexy Boy.mp3', 'Air/Moon Safari/01 Sexy Boy.mp3'),
        move('Air/Talkie/01 Venus.mp3', 'Air/Talkie (2004)/01 Venus.mp3'),
      ],
    })
    expect(draw(before)).toEqual([
      '[Air - Moon Safari]',
      '  01|[-]|Sexy Boy|.mp3',
      'Air',
      '  [Talkie]',
      '    01 Venus.mp3',
    ])
    expect(draw(after)).toEqual([
      'Air',
      '  [Moon Safari]',
      '    01|Sexy Boy|.mp3',
      '  [Talkie (2004)]',
      '    01 Venus.mp3',
    ])
  })

  it('keeps every word of both names, whatever their case', () => {
    const { before, after } = pathTrees({
      moves: [move('a/02 sour times.mp3', 'a/02 Sour Times.mp3')],
    })
    expect(draw(before)[1]).toBe('  02|[sour times]|.mp3')
    expect(draw(after)[1]).toBe('  02|[Sour Times]|.mp3')
  })

  it('marks the same words as moved on both sides when they changed places', () => {
    const { before, after } = pathTrees({ moves: [move('Air - Talkie.mp3', 'Talkie - Air.mp3')] })
    const kept = (rows: TreeRow[]) => rows[0]!.parts.filter((p) => !p.marked).map((p) => p.text)
    expect(kept(before)).toEqual(kept(after))
  })

  it('does not take a folder that is there already for a new one', () => {
    const moves = [move('in/1.mp3', 'Air/Moon Safari/1.mp3')]
    const { after } = pathTrees({ moves, existing: ['Air'] })
    expect(draw(after).slice(0, 2)).toEqual(['Air', '  [Moon Safari]'])
  })

  it('counts files that were not sent, and shows none for them', () => {
    const moves = Array.from({ length: 16 }, (_, i) => move(`box/${i}.mp3`, `X/${i}.mp3`))
    const plan = { moves, moreFrom: { box: 44 }, moreTo: { X: 24 } }
    const { before, after } = pathTrees(plan)
    expect(before.at(-1)).toMatchObject({ kind: 'more', count: 57, here: true })
    expect(after.at(-1)).toMatchObject({ kind: 'more', count: 37, here: true })
    expect(pathTrees(plan, true).before.at(-1)).toMatchObject({ count: 44, here: false })
  })

  it('marks a name whole that words do not tell apart', () => {
    const { before, after } = pathTrees({ moves: [move('One  Two.mp3', 'One Two.mp3')] })
    expect([...draw(before), ...draw(after)]).toEqual(['[One  Two.mp3]', '[One Two.mp3]'])
  })

  it('shows the same few files of a folder on both sides', () => {
    const names = ['1', '2', '3', '4', '5', '6']
    const moves = names.map((name) => move(`in/${name}.mp3`, `X/${name}.mp3`))
    const few = pathTrees({ moves })
    expect(draw(few.before)).toEqual(['[in]', '  1.mp3', '  2.mp3', '  3.mp3', '  +3'])
    expect(draw(few.after)).toEqual(['[X]', '  1.mp3', '  2.mp3', '  3.mp3', '  +3'])
    expect(pathTrees({ moves }, true).after).toHaveLength(7)
    // One more would take the line of what stands for it.
    expect(draw(pathTrees({ moves: moves.slice(0, 4) }).after).at(-1)).toBe('  4.mp3')
  })

  it('counts what is left out where each folder is', () => {
    const disc = (n: number) =>
      Array.from({ length: 5 }, (_, i) => move(`in/${n}${i}.mp3`, `X/Disc ${n}/${i}.mp3`))
    const { before, after } = pathTrees({ moves: [...disc(1), ...disc(2)] })
    const more = (rows: TreeRow[]) => rows.filter((r) => r.kind === 'more').map((r) => r.count)
    expect(more(before)).toEqual([4])
    expect(more(after)).toEqual([2, 2])
  })
})
