import { expect, it } from 'vitest'
import { isProblem, matches, parseLog } from '../logLines'

const LOG = [
  '2026-12-09 23:59:58 INFO    connect  Started',
  '2026-12-10 00:00:01 ERROR   delivery Kitchen stopped reading',
  'Traceback (most recent call last):',
  '  File "sonos.py", line 3, in play',
  'OSError: timed out',
  '2026-12-10 00:00:02 WARNING cast_permissions Refused: outside',
]

it('reads each message with its time, level and source', () => {
  const first = parseLog(LOG)[0]
  expect(first).toEqual({
    date: '2026-12-09',
    time: '23:59:58',
    level: 'INFO',
    source: 'connect',
    message: 'Started',
    more: [],
  })
})

it('keeps a traceback on the message it belongs to', () => {
  const entries = parseLog(LOG)
  expect(entries).toHaveLength(3)
  expect(entries[1]?.more).toEqual([
    'Traceback (most recent call last):',
    '  File "sonos.py", line 3, in play',
    'OSError: timed out',
  ])
})

it('reads a source longer than its column', () => {
  expect(parseLog(LOG)[2]).toMatchObject({
    source: 'cast_permissions',
    message: 'Refused: outside',
  })
})

it('keeps text that comes before any message', () => {
  expect(parseLog(['  half of a traceback', LOG[0] ?? ''])[0]).toMatchObject({
    level: '',
    message: '  half of a traceback',
  })
})

it('counts warnings and errors as problems, nothing else', () => {
  expect(parseLog(LOG).map(isProblem)).toEqual([false, true, true])
})

it('finds a word in the message, the source or the traceback, in any case', () => {
  const error = parseLog(LOG)[1]!
  expect(matches(error, 'oserror: TIMED')).toBe(true)
  expect(matches(error, 'delivery')).toBe(true)
  expect(matches(error, 'chromecast')).toBe(false)
  expect(matches(error, '  ')).toBe(true)
})
