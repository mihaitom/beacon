import { expect, it } from 'vitest'
import { bulkAlbum, bulkRun } from '@/services/connect/__tests__/bulkFixtures'
import { tidySteps } from '@/services/connect/__tests__/tidyFixtures'
import type { TidySteps } from '@/services/connect/tidySteps'
import { nextTidyStep, tidyStepViews, type TidyWork } from '../tidySteps'

const NOTHING: TidyWork = {
  sound: null,
  listens: true,
  bulk: null,
  sorting: null,
  searching: false,
}
const views = (steps: TidySteps, work: Partial<TidyWork> = {}) =>
  tidyStepViews(steps, { ...NOTHING, ...work })
const states = (steps: TidySteps, work: Partial<TidyWork> = {}) =>
  Object.fromEntries(views(steps, work).map(({ key, state }) => [key, state]))
const settled = (steps: TidySteps, work: Partial<TidyWork> = {}) =>
  views(steps, work).every((view) => view.settled)

it('is through when nothing needs anybody', () => {
  expect(settled(tidySteps())).toBe(true)
  expect(nextTidyStep(views(tidySteps()))).toBeNull()
})

it('goes from one step to the next', () => {
  const fresh = tidySteps({
    sound: { unheard: 5 },
    tags: { open: 2 },
    artists: { open: 1 },
    duplicates: { searched: false },
    names: { open: 3 },
  })
  expect(states(fresh)).toEqual({
    sound: 'idle',
    tags: 'idle',
    artists: 'found',
    duplicates: 'idle',
    names: 'found',
  })
  expect(nextTidyStep(views(fresh))).toBe('sound')
  // Without AcoustID there is no such step.
  expect(nextTidyStep(views(fresh, { listens: false }))).toBe('tags')
})

it('waits for nobody while a step is running, and goes on with the next', () => {
  const steps = tidySteps({ sound: { unheard: 5 }, tags: { open: 2 }, duplicates: { open: 1 } })
  const work = {
    sound: { running: true } as TidyWork['sound'],
    bulk: bulkRun([], { state: 'searching' }),
  }
  expect(states(steps, work)).toMatchObject({ sound: 'running', tags: 'running' })
  expect(nextTidyStep(views(steps, work))).toBe('duplicates')
  expect(settled(tidySteps(), { searching: true })).toBe(false)
})

it('does not wait for matches of albums that lack nothing', () => {
  const work = { bulk: bulkRun([bulkAlbum('1')]) }
  expect(states(tidySteps(), work).tags).toBe('done')
  expect(states(tidySteps({ tags: { open: 1 } }), work).tags).toBe('found')
})

it('puts matches that are waiting before anything else', () => {
  const steps = tidySteps({ sound: { open: 7 }, tags: { open: 2 } })
  const next = (bulk: TidyWork['bulk'], from = steps) => nextTidyStep(views(from, { bulk }), bulk)
  expect(next(bulkRun([bulkAlbum('1')]))).toBe('tags')
  expect(next(null)).toBe('sound')
  expect(next(bulkRun([bulkAlbum('1')], { state: 'searching' }))).toBe('sound')
  expect(next(bulkRun([bulkAlbum('1', { state: 'written' })]))).toBe('sound')
  expect(next(bulkRun([bulkAlbum('1')]), { ...steps, skipped: ['tags'] })).toBe('sound')
})

it('counts a skipped step as settled', () => {
  const steps = tidySteps({ artists: { open: 97 }, skipped: ['artists'] })
  expect(settled(steps)).toBe(true)
  expect(nextTidyStep(views(steps))).toBeNull()
  expect(settled({ ...steps, skipped: [] })).toBe(false)
})

it('tells what came with new music from what was open before', () => {
  const change = {
    through: 1,
    fresh: 2,
    sound: { unheard: 9, fresh: 9 },
    names: { open: 4, fresh: 4 },
  }
  expect(settled(tidySteps({ ...change, tags: { open: 2, fresh: 2 } }))).toBe(true)
  expect(settled(tidySteps({ ...change, tags: { open: 3, fresh: 2 } }))).toBe(false)
  // Songs from before that nobody listened to.
  expect(settled(tidySteps({ ...change, sound: { unheard: 10, fresh: 9 } }))).toBe(false)
  // Once they are being checked they are no longer new.
  expect(settled(tidySteps({ ...change, sound: { unheard: 9 } }))).toBe(false)
})

it('does not show all steps again while files are compared after a restart', () => {
  const names = { known: false, counting: true }
  expect(settled(tidySteps({ through: 1, names }))).toBe(true)
  expect(settled(tidySteps({ names }))).toBe(false)
  // Nothing can be renamed: that is no reason to wait.
  expect(settled(tidySteps({ names: { known: false, failure: 'read_only' } }))).toBe(true)
})

it('calls files done once the rest cannot be renamed, but not where none were looked at', () => {
  expect(states(tidySteps({ names: { stays: 1 } })).names).toBe('done')
  expect(states(tidySteps({ names: { stays: 1, open: 1 } })).names).toBe('found')
  // A value can be added, and old numbers say nothing of the end.
  expect(states(tidySteps({ names: { stays: 2, lacking: 1 } })).names).toBe('unavailable')
  expect(states(tidySteps({ names: { stays: 1, counting: true } })).names).toBe('running')
  const missed = [{ name: 'Away', failure: 'unreachable' }]
  expect(states(tidySteps({ names: { missed } })).names).toBe('unavailable')
  expect(settled(tidySteps({ names: { missed, stays: 1 } }))).toBe(true)
})

it('waits for somebody where a run was stopped, unless it is skipped', () => {
  const work = { bulk: bulkRun([], { state: 'stopped' }) }
  const steps = tidySteps({ tags: { open: 2 } })
  expect(states(steps, work).tags).toBe('stopped')
  expect(nextTidyStep(views(steps, work))).toBe('tags')
  expect(settled({ ...steps, skipped: ['tags'] }, work)).toBe(true)
})
