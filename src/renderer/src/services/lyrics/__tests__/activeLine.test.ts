// Which line is the one being sung, and which are sung along with it.
import { describe, expect, it } from 'vitest'
import { activeLineIndex, backingLines, leadLines, sungLines } from '../activeLine'
import { parseLyrics } from '../parseLrc'

const sheet = (...lines: [from: string, to: string, text: string][]) =>
  parseLyrics(
    lines.map(([from, to, text]) => `[00:${from}]<00:${from}>${text} <00:${to}>`).join('\n'),
  ).lines

// Doechii - Anxiety, from 1:47 on.
const anxiety = sheet(
  ['07.33', '11.06', "My anxiety, oh, I feel it tryin'"],
  ['08.05', '11.53', "(It's my anxiety, can't let it conquer me)"],
  ['11.08', '14.85', "Keep it tryin', oh, I feel the silence"],
)

describe('lines sung over one another', () => {
  it('leaves the lead its place, and the one behind it is sung as well', () => {
    expect(activeLineIndex(anxiety, 9)).toBe(0)
    expect(sungLines(anxiety, 7.5)).toEqual([0])
    expect(sungLines(anxiety, 9)).toEqual([0, 1])
    expect(activeLineIndex(anxiety, 11.3)).toBe(2)
    expect(sungLines(anxiety, 11.3)).toEqual([1, 2])
    expect(sungLines(anxiety, 12)).toEqual([2])
    expect(leadLines(anxiety)).toEqual([anxiety[0], anxiety[2]])
  })

  it('takes brackets on their own for an echo with its own place', () => {
    const echo = sheet(['27.35', '28.76', 'from popo'], ['28.76', '29.38', '(Popo)'])
    expect(backingLines(echo).size).toBe(0)
    expect(activeLineIndex(echo, 29)).toBe(1)
    expect(leadLines(echo)).toBe(echo)
  })

  it('does not call two in brackets the background of each other', () => {
    expect(backingLines(sheet(['01.00', '05.00', '(ah)'], ['02.00', '06.00', '(oh)'])).size).toBe(0)
  })

  it('lets a second voice without brackets take over, with the first sung to its end', () => {
    const duet = sheet(['01.00', '04.00', 'stay with me'], ['03.00', '06.00', 'I will'])
    expect(activeLineIndex(duet, 3.5)).toBe(1)
    expect(sungLines(duet, 3.5)).toEqual([0, 1])
    expect(sungLines(duet, 5)).toEqual([1])
  })

  it('keeps to one line where nobody knows how long they are sung', () => {
    const { lines } = parseLyrics('[00:01.00]one\n[00:02.00](two)')
    expect(sungLines(lines, 3)).toEqual([1])
    expect(sungLines(lines, 0)).toEqual([])
  })
})
