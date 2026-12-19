// The desktop app's own log read into entries and filtered like connect's
// (connect/core/log_reader.py and its tests are the model for both).
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  AppLogParser,
  appLogFile,
  appLogSources,
  feedBytes,
  filterEntries,
  histogram,
  readAppLog,
  readAppLogSince,
} from '../appLog'
import type { LogFilters } from '@/services/connect/diagnostics'

const NONE: LogFilters = { start: '', end: '', problems: false, categories: [], query: '' }
const encode = (text: string) => new TextEncoder().encode(text)

// Written in UTC and shown in local time: the test pins local time to UTC
// so the expected times read the same as the lines.
beforeAll(() => vi.stubEnv('TZ', 'UTC'))
afterAll(() => vi.unstubAllEnvs())

const LOG = [
  '2026-12-10T07:00:00.000Z [log] [logging] Writing to main.log',
  '2026-12-10T07:00:01.250Z [log] [connect] \x1b[32m07:00:01 INFO\x1b[0m     main     [start] connect is starting',
  '2026-12-10T07:00:05.500Z [log] [connect] 07:00:05 ERROR    sonos    gone',
  '2026-12-10T07:00:05.500Z [log] [connect] Traceback (most recent call last):',
  '2026-12-10T07:00:06.000Z [error] [connect] Bundled backend exited (code=1)',
  '2026-12-10T07:00:07.000Z [warn] update check skipped',
  '',
].join('\n')

function parse(text: string) {
  const parser = new AppLogParser()
  feedBytes(parser, encode(text), 0)
  return parser.entries
}

describe('reading the app log', () => {
  it('reads connect lines, the app own tags and the console method', () => {
    const rows = parse(LOG).map((e) => [e.t.slice(11), e.level, e.source, e.message, e.more])
    expect(rows).toEqual([
      ['07:00:00', 'INFO', 'logging', 'Writing to main.log', []],
      ['07:00:01', 'INFO', 'main', '[start] connect is starting', []],
      ['07:00:05', 'ERROR', 'sonos', 'gone', ['Traceback (most recent call last):']],
      ['07:00:06', 'ERROR', 'connect', 'Bundled backend exited (code=1)', []],
      ['07:00:07', 'WARNING', 'app', 'update check skipped', []],
    ])
    expect(parse(LOG)[1]?.restart).toBe(true)
  })

  it('keeps each entry at the byte it starts at', () => {
    const entries = parse(LOG)
    const lines = LOG.split('\n')
    expect(entries[1]?.pos).toBe(encode(lines[0] + '\n').length)
  })

  it('leaves a line still being written for the next read', () => {
    const parser = new AppLogParser()
    const half = '2026-12-10T07:00:08.000Z [log] [upd'
    const end = feedBytes(parser, encode(LOG + half), 0)
    expect(end).toBe(encode(LOG).length)
    expect(parser.entries.at(-1)?.message).toBe('update check skipped')
  })

  it('skips the cut-off first line of a log read from its middle', () => {
    const parser = new AppLogParser()
    feedBytes(parser, encode('ing to main.log\n' + LOG.split('\n').slice(1).join('\n')), 30)
    expect(parser.entries[0]?.source).toBe('main')
    expect(parser.entries[0]?.pos).toBe(30 + 'ing to main.log\n'.length)
  })
})

describe('filtering the app log', () => {
  it('narrows by every filter and counts each choice with the others applied', () => {
    const entries = parse(LOG)
    const problems = filterEntries(entries, { ...NONE, problems: true })
    expect(problems.matched.map((e) => e.message)).toEqual([
      'gone',
      'Bundled backend exited (code=1)',
      'update check skipped',
    ])
    expect(problems.categories).toEqual({ sonos: 1, connect: 1, app: 1 })

    const sonos = filterEntries(entries, { ...NONE, categories: ['sonos'] })
    expect(sonos.matched.map((e) => e.message)).toEqual(['gone'])
    expect(sonos.problems).toBe(1)
    expect(Object.keys(sonos.categories)).toHaveLength(5)

    const span = filterEntries(entries, {
      ...NONE,
      start: '2026-12-10T07:00:05',
      end: '2026-12-10T07:00:06',
    })
    expect(span.matched.map((e) => e.source)).toEqual(['sonos', 'connect'])

    const search = filterEntries(entries, { ...NONE, query: 'MOST RECENT' })
    expect(search.matched.map((e) => e.message)).toEqual(['gone'])
  })

  it('draws the timeline through the areas but not the level', () => {
    const entries = parse(LOG)
    // 07:00:00 to 07:00:07 in seven slices; the last second joins the
    // last slice.
    expect(histogram(entries, { ...NONE, problems: true }, 7)).toEqual([
      [1, 0, 0],
      [1, 0, 0],
      [0, 0, 0],
      [0, 0, 0],
      [0, 0, 0],
      [0, 0, 1],
      [0, 1, 1],
    ])
    const sonos = histogram(entries, { ...NONE, categories: ['sonos'] }, 7)
    expect(sonos[5]).toEqual([0, 0, 1])
    expect(sonos[6]).toEqual([0, 0, 0])
    const found = histogram(entries, { ...NONE, query: 'nothing like this' }, 7)
    expect(found.flat().every((count) => count === 0)).toBe(true)
  })

  it('counts only what starts from a byte on, for following', () => {
    const entries = parse(LOG)
    const since = entries[3]!.pos
    expect(filterEntries(entries, NONE, since).problems).toBe(2)
  })
})

describe('the app log through the window', () => {
  let file = ''
  const read = vi.fn(async (which: string, from: number) => {
    const bytes = encode(which === 'current' ? file : 'old start\n')
    return { start: from, size: bytes.length, bytes: bytes.subarray(from) }
  })

  beforeEach(() => {
    file = LOG
    window.api = {
      appLog: { read, sizes: vi.fn(async () => ({ current: 10 })) },
    } as unknown as typeof window.api
  })

  afterEach(() => {
    window.api = undefined as unknown as typeof window.api
    vi.clearAllMocks()
  })

  it('offers the logs that are there, and none outside the desktop app', async () => {
    expect(await appLogSources()).toEqual(['app'])
    window.api = undefined as unknown as typeof window.api
    expect(await appLogSources()).toEqual([])
  })

  it('follows this start: only what was written since, onto the last entry too', async () => {
    const view = await readAppLog('app', NONE)
    expect(view.entries).toHaveLength(5)
    expect(view.last).toBe('2026-12-10T07:00:07')

    file +=
      '2026-12-10T07:00:09.000Z [log] [connect] 07:00:09 INFO     mix      ready\n' +
      '2026-12-10T07:00:09.000Z [log] [connect] more of it\n'
    const update = await readAppLogSince(NONE, view.cursor!)
    if (update.reset) throw new Error('expected an update')

    expect(update.from_pos).toBe(view.entries.at(-1)!.pos)
    expect(update.entries.map((e) => e.message)).toEqual(['update check skipped', 'ready'])
    expect(update.entries[1]?.more).toEqual(['more of it'])
    expect(update.categories).toEqual({ mix: 1 })
    expect(read).toHaveBeenLastCalledWith('current', encode(LOG).length)
  })

  it('downloads what the filters show as written, or the whole file without', async () => {
    const lines = LOG.split('\n')
    const problems = { ...NONE, problems: true }

    expect(await (await appLogFile('app', NONE)).text()).toBe(LOG)
    // The traceback with its entry; the last entry up to the end.
    expect(await (await appLogFile('app', problems)).text()).toBe(
      [lines[2], lines[3], lines[4], lines[5], ''].join('\n'),
    )

    // Read from the middle of a long file: the bytes count from there.
    const long = encode(`xxxx\n${LOG}`)
    read.mockResolvedValueOnce({ start: 3, size: long.length, bytes: long.subarray(3) })
    const sonos = await appLogFile('app', { ...NONE, categories: ['sonos'] })
    expect(await sonos.text()).toBe(`${lines[2]}\n${lines[3]}\n`)
  })

  it('starts over when the file shrank or the cursor is not its own', async () => {
    const view = await readAppLog('app', NONE)
    expect(await readAppLogSince(NONE, 'elsewhere')).toEqual({ reset: true })
    file = 'x\n'
    expect(await readAppLogSince(NONE, view.cursor!)).toEqual({ reset: true })
  })

  it('does not follow the previous start', async () => {
    const view = await readAppLog('app-previous', NONE)
    expect(view.cursor).toBeNull()
    expect(view.entries.map((e) => e.message)).toEqual(['old start'])
  })
})
