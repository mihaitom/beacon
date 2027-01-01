import { describe, expect, it } from 'vitest'
import { fromStructuredLyrics, parseLyrics, withCleanText } from '../parseLrc'

const NUL = '\u0000'

describe('fromStructuredLyrics', () => {
  it('reads the word times a file has, also from lines kept with them as text', () => {
    const value = '<00:10.00>Hello <00:10.50>there<00:11.00>' + NUL
    const line = {
      time: 10,
      text: 'Hello there',
      words: [
        { from: 0, time: 10 },
        { from: 6, time: 10.5 },
      ],
      ends: 11,
    }
    // The second time the line is sung at: these are not its words' times.
    const again = { start: 40000, value }
    const file = { lang: 'xxx', synced: true, line: [{ start: 10000, value }, again] }
    expect(fromStructuredLyrics(file).lines).toEqual([line, { time: 40, text: 'Hello there' }])
    expect(withCleanText([{ time: 10, text: value.replace(NUL, '') }])).toEqual([line])
    expect(withCleanText([line])).toEqual([line])
  })

  it('keeps timed lines in order, in seconds', () => {
    const parsed = fromStructuredLyrics({
      lang: 'xxx',
      synced: true,
      line: [
        { start: 16310, value: 'second' },
        { start: 13000, value: 'first' },
      ],
    })

    expect(parsed.synced).toBe(true)
    expect(parsed.lines).toEqual([
      { time: 13, text: 'first' },
      { time: 16.31, text: 'second' },
    ])
  })

  it('strips the NUL an ID3 tag leaves behind, keeping its line as a blank', () => {
    // Every server tested passes it through for a USLT tag - Navidrome and
    // Jellyfin alike (2026-08-27). The character has to go; the line does
    // not, because a timed line with no text is how LRC ends the previous
    // line's highlight.
    const parsed = fromStructuredLyrics({
      lang: 'xxx',
      synced: true,
      line: [
        { start: 186760, value: 'Come on, phy-phy-phy-physical' },
        { start: 187860, value: NUL },
      ],
    })

    expect(parsed.lines).toEqual([
      { time: 186.76, text: 'Come on, phy-phy-phy-physical' },
      { time: 187.86, text: '' },
    ])
  })

  it('keeps a mid-song instrumental break as its own blank line', () => {
    // Otherwise a single "Yeah" at 0:13 stays highlighted until the next
    // sung line at 0:27 - which is exactly what lrclib's own blank line
    // between them exists to prevent.
    const parsed = fromStructuredLyrics({
      lang: 'xxx',
      synced: true,
      line: [
        { start: 13420, value: 'Yeah' },
        { start: 14810, value: ' ' },
        { start: 26950, value: "I've been tryna call" },
      ],
    })

    expect(parsed.lines.map((line) => line.text)).toEqual(['Yeah', '', "I've been tryna call"])
  })

  it('drops blank lines from untimed lyrics, where they carry no timing', () => {
    const parsed = fromStructuredLyrics({
      lang: 'xxx',
      synced: false,
      line: [{ value: 'just words' }, { value: NUL }, { value: '   ' }],
    })

    expect(parsed.lines).toEqual([{ time: 0, text: 'just words' }])
  })

  it('leaves a song with nothing but that line with no lines at all', () => {
    // Which is what makes the caller fall back to a third-party lookup
    // instead of showing one blank line as if they were the lyrics.
    const parsed = fromStructuredLyrics({
      lang: 'xxx',
      synced: true,
      line: [{ start: 0, value: NUL }],
    })

    expect(parsed.lines).toEqual([])
  })
})

describe('parseLyrics', () => {
  it('reads LRC timestamps into seconds', () => {
    const parsed = parseLyrics('[00:13.00] first\n[00:16.31] second')

    expect(parsed.synced).toBe(true)
    expect(parsed.lines).toEqual([
      { time: 13, text: 'first' },
      { time: 16.31, text: 'second' },
    ])
  })

  it('falls back to plain lines when nothing is timed', () => {
    const parsed = parseLyrics('just words\n\nand more')

    expect(parsed.synced).toBe(false)
    expect(parsed.lines).toEqual([
      { time: 0, text: 'just words' },
      { time: 0, text: 'and more' },
    ])
  })
})

describe('credits at the top of a lyric sheet', () => {
  it('takes them out of the karaoke flow and hands them over separately', () => {
    // NetEase's own credit block, verbatim from "Bohemian Rhapsody": four
    // lines between 0.000s and 0.075s, 25ms of screen time each. They name
    // the songwriter, composer, arranger and producer, so they are moved
    // rather than dropped - the panel shows them beside the source.
    const parsed = parseLyrics(
      [
        '[00:00.00] 作词 : Freddie Mercury',
        '[00:00.02] 作曲 : Freddie Mercury',
        '[00:00.05] 编曲 : Queen',
        '[00:00.07] 制作人 : Roy Thomas Baker/Queen',
        '[00:00.13] Is this the real life?',
      ].join('\n'),
    )

    // Lyricist and composer are the same man, so those two roles end up on
    // one line — see mergeSameCredits().
    expect(parsed.credits).toEqual([
      '作词/作曲 : Freddie Mercury',
      '编曲 : Queen',
      '制作人 : Roy Thomas Baker/Queen',
    ])
    expect(parsed.lines).toEqual([{ time: 0.13, text: 'Is this the real life?' }])
  })

  it('recognises the English wording too', () => {
    const parsed = parseLyrics('[00:00.00] Written by Someone\n[00:20.00] First line')

    expect(parsed.credits).toEqual(['Written by Someone'])
    expect(parsed.lines).toEqual([{ time: 20, text: 'First line' }])
  })

  it('leaves a sung line alone even when it reads like a credit', () => {
    // Only the front of a sheet is ever examined, so a colon mid-song
    // cannot pull a real line out of the lyrics.
    const parsed = parseLyrics('[00:05.00] First line\n[00:10.00] Chorus : the good part')

    expect(parsed.credits).toEqual([])
    expect(parsed.lines.map((line) => line.text)).toEqual(['First line', 'Chorus : the good part'])
  })

  it('empties a sheet that is nothing but credits', () => {
    // What NetEase returns for a song it has no words for (verified
    // 2026-08-27 on "Drowning in Beauty"): two names, no singing. Showing
    // them as the lyrics is worse than saying there are none - and with no
    // lines left, that is exactly what the caller reports.
    const parsed = parseLyrics('[00:00.00-1] 作词 : Darryl Reid\n[00:00.00-1] 作曲 : Darryl Reid')

    expect(parsed.credits).toEqual(['作词/作曲 : Darryl Reid'])
    expect(parsed.lines).toEqual([])
  })

  it('reports none for an ordinary song', () => {
    const parsed = parseLyrics("[00:13.00] Common love isn't for us")

    expect(parsed.credits).toEqual([])
  })

  it("splits them off from a file's own lyrics as well", () => {
    // Lyrics copied into a tag carry whatever the source put at the top.
    const parsed = fromStructuredLyrics({
      lang: 'xxx',
      synced: true,
      line: [
        { start: 0, value: '作词 : Someone' },
        { start: 13000, value: 'First line' },
      ],
    })

    expect(parsed.credits).toEqual(['作词 : Someone'])
    expect(parsed.lines).toEqual([{ time: 13, text: 'First line' }])
  })
})

describe('timestamp shapes in the wild', () => {
  it('reads a tag with a trailing -N suffix', () => {
    // Reported 2026-08-27: these lines showed up as lyrics, tag and all,
    // because the suffix stopped the timestamp from matching at all.
    const parsed = parseLyrics(
      [
        '[00:00.00-1] 作词 : Darryl Reid',
        '[00:00.00-1] 作曲 : Darryl Reid',
        '[00:12.00] First line',
      ].join('\n'),
    )

    expect(parsed.synced).toBe(true)
    expect(parsed.credits).toEqual(['作词/作曲 : Darryl Reid'])
    expect(parsed.lines).toEqual([{ time: 12, text: 'First line' }])
  })

  it('reads a track past the hour mark', () => {
    const parsed = parseLyrics('[100:05.00] Still going')

    expect(parsed.lines).toEqual([{ time: 6005, text: 'Still going' }])
  })

  it('still reads an ordinary tag', () => {
    expect(parseLyrics('[01:02.50] Line').lines).toEqual([{ time: 62.5, text: 'Line' }])
  })
})

describe('credits naming the same people', () => {
  it('merges them into one line, keeping both roles', () => {
    // Reported 2026-08-27: a song written and composed by the same people
    // showed the identical list of names twice.
    const parsed = parseLyrics(
      [
        '[00:00.00-1] 作词 : FLORENT HUGEL/LORIS CIMINO',
        '[00:00.00-1] 作曲 : FLORENT HUGEL/LORIS CIMINO',
        '[00:12.00] First line',
      ].join('\n'),
    )

    expect(parsed.credits).toEqual(['作词/作曲 : FLORENT HUGEL/LORIS CIMINO'])
  })

  it('keeps credits naming different people apart', () => {
    const parsed = parseLyrics(
      ['[00:00.00] 作词 : Someone', '[00:00.02] 作曲 : Somebody Else', '[00:12.00] Line'].join(
        '\n',
      ),
    )

    expect(parsed.credits).toEqual(['作词 : Someone', '作曲 : Somebody Else'])
  })

  it('drops an outright duplicate that has no role at all', () => {
    const parsed = parseLyrics(
      ['[00:00.00] Written by Someone', '[00:00.02] Written by Someone', '[00:12.00] Line'].join(
        '\n',
      ),
    )

    expect(parsed.credits).toEqual(['Written by Someone'])
  })
})

describe('spaces a line cannot wrap at', () => {
  // NetEase separates the words of some sheets with no-break spaces only, so
  // a long line was one unbreakable word and ran off the side of the panel.
  const nbsp = ' '

  it('turns them into plain spaces in a synced sheet', () => {
    const parsed = parseLyrics(`[00:10.00]You${nbsp}the${nbsp}best,${nbsp}shawty`)
    expect(parsed.lines[0]!.text).toBe('You the best, shawty')
  })

  it('turns them into plain spaces in plain text', () => {
    const parsed = parseLyrics(`Back${nbsp}it${nbsp}up\nlike that`)
    expect(parsed.lines.map((line) => line.text)).toEqual(['Back it up', 'like that'])
  })

  it('turns them into plain spaces in lyrics read from the file', () => {
    const parsed = fromStructuredLyrics({
      synced: true,
      line: [{ start: 1000, value: `Work${nbsp}it${nbsp}in${nbsp}place` }],
    } as Parameters<typeof fromStructuredLyrics>[0])
    expect(parsed.lines[0]!.text).toBe('Work it in place')
  })
})

describe('word times', () => {
  const line = (raw: string) => parseLyrics(raw).lines[0]!

  it('keeps them apart from the text, each by where its word begins', () => {
    const { text, words } = line(
      "[00:06.05]<00:06.05>Hello, <00:08.90>it's <00:09.24>me <00:10.34>",
    )
    expect(text).toBe("Hello, it's me")
    expect(words).toEqual([
      { from: 0, time: 6.05 },
      { from: 7, time: 8.9 },
      { from: 12, time: 9.24 },
    ])
  })

  it('takes syllables, a tag before the space and text without any', () => {
    expect(line('[00:01.00] <00:01.00>won<00:01.40>der<00:02.00> wall').words).toEqual([
      { from: 0, time: 1 },
      { from: 3, time: 1.4 },
      { from: 7, time: 2 },
    ])
    expect(line('[00:01.00]no times')).toEqual({ time: 1, text: 'no times' })
  })

  it('moves them along where a line is sung again', () => {
    const { lines } = parseLyrics('[00:10.00][00:40.00]<00:10.00>oh <00:10.50>no')
    expect(lines[1]!.words!.map(({ time }) => time)).toEqual([40, 40.5])
  })

  it('drops those that cannot be right, but not the line', () => {
    const backwards = '[00:01.00]<00:03.00>a <00:02.00>b'
    const early = '[00:05.00]<00:01.00>a <00:05.50>b'
    expect(line(backwards)).toEqual({ time: 1, text: 'a b' })
    expect(line(early)).toEqual({ time: 5, text: 'a b' })
  })

  it('keeps those of a line that another one is sung over, and when it ends', () => {
    const { lines } = parseLyrics(
      '[00:01.00]<00:01.00>a <00:05.00>b <00:06.00>\n[00:02.00]<00:02.00>(c) <00:03.00>',
    )
    expect(lines.map(({ words, ends }) => [words?.length, ends])).toEqual([
      [2, 6],
      [1, 3],
    ])
  })

  it('takes a line to end with its last word where the source does not say', () => {
    expect(line('[00:01.00]<00:01.00>a <00:05.00>b').ends).toBe(5)
    const again = parseLyrics('[00:10.00][00:40.00]<00:10.00>oh <00:10.50>no <00:11.00>').lines
    expect(again.map(({ ends }) => ends)).toEqual([11, 41])
  })
})

// Written as escapes: in an editor the letters cannot be told apart.
describe('Cyrillic letters that look like Latin ones', () => {
  const text = (line: string) => parseLyrics(`[00:01.00]${line}`).lines[0]!.text

  it.each([
    ['inside a word', 'W\u0435 mak\u0435 it r\u0435al', 'We make it real'],
    ['after an apostrophe', "it'\u0455 over", "it's over"],
    ['as a whole word', '\u041c\u0443 \u0435\u0443\u0435\u0455 ar\u0435', 'My eyes are'],
    [
      'as a word of its own',
      '\u0430 heart of \u0406ce and \u0406 know',
      'a heart of Ice and I know',
    ],
  ])('become Latin %s', (_where, sheet, shown) => {
    expect(text(sheet)).toBe(shown)
  })

  it.each([
    ['a Russian line of nothing but twins', '\u0410\u0445, \u0430\u0445'],
    ['a Russian line', '\u042f \u0438 \u0442\u044b, \u0430 \u043e\u043d\u0430'],
    [
      'a word of twins beside a Russian one',
      'I say \u043e\u043d\u043e and \u0441\u043e\u0440 to you',
    ],
    [
      'a lone letter beside a Russian word',
      'Hello to you \u0430 \u043f\u0440\u0438\u0432\u0435\u0442',
    ],
    ['a word with other Cyrillic letters', 'the \u0436\u043e\u0440a song'],
  ])('stay in %s', (_what, line) => {
    expect(text(line)).toBe(line)
  })

  it('leave the word times where they were', () => {
    const [line] = parseLyrics('[00:01.00]<00:01.00>W\u0435 <00:01.50>mak\u0435 <00:02.00>it').lines
    expect(line).toEqual({
      time: 1,
      text: 'We make it',
      words: [
        { from: 0, time: 1 },
        { from: 3, time: 1.5 },
        { from: 8, time: 2 },
      ],
      ends: 2,
    })
  })

  it('go from lyrics in the cache and in the file as well', () => {
    expect(withCleanText([{ time: 1, text: 'mak\u0435' }])[0]!.text).toBe('make')
    const file = { synced: true, line: [{ start: 1000, value: 'mak\u0435' }] }
    expect(fromStructuredLyrics(file as never).lines[0]!.text).toBe('make')
  })
})

// The same sheets as in connect/tests/test_lyrics.py: both sides have to
// agree on which of these lines are sung.
describe('a space before the colon, as French writes it', () => {
  const texts = (sheet: string) => parseLyrics(sheet).lines.map((line) => line.text)

  it('does not make a sung line a credit', () => {
    expect(texts('[00:12.00]Elle me dit : viens danser\n[00:15.00]Encore')).toEqual([
      'Elle me dit : viens danser',
      'Encore',
    ])
    expect(texts('Elle me dit : viens danser\nEncore')).toHaveLength(2)
  })

  it('leaves a duet its lines', () => {
    expect(texts('[00:12.00]Lui : Bonjour\n[00:15.00]Elle : Bonsoir')).toHaveLength(2)
    expect(texts('Lui : Bonjour\nElle : Bonsoir')).toHaveLength(2)
  })

  it('never empties a sheet that runs through the song', () => {
    expect(texts('[00:12.00]Music : la la\n[01:40.00]Music : la la la')).toHaveLength(2)
  })

  it('still takes known roles anywhere at the top, and any at the very start', () => {
    expect(
      texts('[00:00.00]Ukulele : X\n[00:04.00]Executive Producer : Y\n[00:12.00]First line'),
    ).toEqual(['First line'])
    expect(texts('混音工程师 : X\nComposer : Y\nFirst line')).toEqual(['First line'])
  })
})

describe('sheets as they are in the wild', () => {
  const read = (sheet: string) => parseLyrics(sheet).lines.map(({ time, text }) => [time, text])

  it('takes a colon before the fraction for one, not for hours', () => {
    expect(read('[00:10:50]First')).toEqual([[10.5, 'First']])
  })

  it('reads timestamps with spaces around them', () => {
    expect(read(' [00:10.00] [00:40.00]Chorus')).toEqual([
      [10, 'Chorus'],
      [40, 'Chorus'],
    ])
  })

  it('leaves the headers out of an untimed sheet, but not the parts of a song', () => {
    const sheet = ['[ti:Song]', '[AR: Someone]', '[Chorus]', '[Chorus: Both]', 'La la']
    const sung = ['[Chorus]', '[Chorus: Both]', 'La la']
    expect(parseLyrics(sheet.join('\n')).lines.map(({ text }) => text)).toEqual(sung)
    const file = { lang: 'xxx', synced: false, line: sheet.map((value) => ({ value })) }
    expect(fromStructuredLyrics(file).lines.map(({ text }) => text)).toEqual(sung)
  })
})
