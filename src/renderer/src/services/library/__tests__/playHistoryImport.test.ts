import { describe, expect, it } from 'vitest'
import type { PlayHistoryImportStatus } from '@/services/connect/playHistory'
import { importAction, importFailure, importOptions, type ImportOption } from '../playHistoryImport'

const listenbrainz: ImportOption = { source: 'listenbrainz', username: 'b' }

describe('importOptions', () => {
  it('offers the ListenBrainz profile once there is a name', () => {
    expect(importOptions('')).toEqual([])
    expect(importOptions('b')).toEqual([listenbrainz])
  })
})

describe('importAction', () => {
  it('starts by itself with a profile', () => {
    expect(importAction('none', [listenbrainz])).toBe('start')
  })

  it('does nothing without a profile', () => {
    expect(importAction('none', [])).toBe('nothing')
    expect(importAction('failed', [])).toBe('nothing')
  })

  it('offers a retry after a failure and never starts one', () => {
    expect(importAction('failed', [listenbrainz])).toBe('retry')
  })

  it('leaves a running import alone', () => {
    expect(importAction('running', [listenbrainz])).toBe('nothing')
  })

  it('offers a finished one again, without starting it', () => {
    expect(importAction('done', [listenbrainz])).toBe('again')
    expect(importAction('done', [])).toBe('nothing')
  })
})

describe('importFailure', () => {
  it('says nothing unless an import has failed', () => {
    expect(importFailure(null)).toBeNull()
    expect(importFailure({ status: 'running', source: 'listenbrainz' })).toBeNull()
  })

  it('names what went wrong', () => {
    const failed = (error: PlayHistoryImportStatus['error']) =>
      importFailure({ status: 'failed', source: 'listenbrainz', error })?.key
    expect(failed('not_found')).toBe('stats.importNotFound')
    expect(failed('not_an_export')).toBe('stats.exportWrong')
    expect(failed('unavailable')).toBe('stats.importFailed')
  })

  it('names the source', () => {
    expect(importFailure({ status: 'failed', source: 'listenbrainz' })?.params.source).toBe(
      'ListenBrainz',
    )
    // One from before Beacon dropped Last.fm.
    expect(importFailure({ status: 'failed', source: 'lastfm' })?.params.source).toBe('Last.fm')
  })
})
