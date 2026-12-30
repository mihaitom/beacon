import type { SortRun } from '@/services/connect/artistSort'
import type { SoundCheckStatus } from '@/services/connect/soundCheck'
import { isOpen, type BulkRun } from '@/services/connect/tagBulk'
import { TIDY_STEPS, type TidyStepKey, type TidySteps } from '@/services/connect/tidySteps'

/** `idle` has not looked yet, `found` needs somebody, `stopped` was halted, and
 * `unavailable` has something left that cannot be done here. */
export type TidyState = 'idle' | 'running' | 'stopped' | 'found' | 'done' | 'unavailable'

export interface TidyStepView {
  key: TidyStepKey
  state: TidyState
  skipped: boolean
  /** Nothing to do here, but for what only came with new music. */
  settled: boolean
}

/** What is under way beside what the steps know. */
export interface TidyWork {
  sound: SoundCheckStatus | null
  /** Whether Beacon can ask AcoustID at all. */
  listens: boolean
  bulk: BulkRun | null
  sorting: SortRun | null
  /** Whether duplicates are being searched. */
  searching: boolean
}

/** How many matches of a search for tags that is over wait for somebody. */
export function waitingMatches(bulk: BulkRun | null): number {
  return bulk?.state === 'ready' ? bulk.albums.filter(isOpen).length : 0
}

/** A run that is not over; `ready` waits with its results. */
function underWay(run: { state: string } | null): 'running' | 'stopped' | null {
  if (!run || run.state === 'ready') return null
  return run.state === 'stopped' ? 'stopped' : 'running'
}

function stateOf(key: TidyStepKey, steps: TidySteps, work: TidyWork): TidyState {
  const { open } = steps[key]
  const run = key === 'tags' ? work.bulk : key === 'artists' ? work.sorting : null
  const halfway = underWay(run)
  if (halfway) return halfway
  switch (key) {
    case 'sound':
      if (work.sound?.running) return 'running'
      if (open) return 'found'
      return steps.sound.unheard ? 'idle' : 'done'
    case 'tags':
      // A match may have other values for a complete album: nothing to wait for.
      if (!open) return 'done'
      return work.bulk?.albums.some(isOpen) ? 'found' : 'idle'
    case 'artists':
      return open ? 'found' : 'done'
    case 'duplicates':
      if (work.searching) return 'running'
      if (open) return 'found'
      return steps.duplicates.searched ? 'done' : 'idle'
    default:
      if (steps.names.failure) return 'unavailable'
      if (!steps.names.known) return 'running'
      if (open) return 'found'
      if (steps.names.counting) return 'running'
      // A value can be added to the tags. For the others that stay there is
      // nothing to do here.
      return steps.names.missed.length || steps.names.lacking ? 'unavailable' : 'done'
  }
}

/** Whether all there is to do in a step came with new music. */
function onlyFresh(key: TidyStepKey, state: TidyState, steps: TidySteps): boolean {
  // Files are compared anew after every restart: no reason to show the steps.
  if (key === 'names' && state === 'running') return steps.through > 0
  if (state === 'running' || state === 'stopped') return false
  const { open, fresh } = steps[key]
  const waiting = key === 'sound' ? open + steps.sound.unheard : open
  return waiting > 0 && waiting <= fresh
}

/** The steps in their order; without AcoustID there is nothing to listen with. */
export function tidyStepViews(steps: TidySteps, work: TidyWork): TidyStepView[] {
  return TIDY_STEPS.filter((key) => key !== 'sound' || work.listens).map((key) => {
    const state = stateOf(key, steps, work)
    const skipped = steps.skipped.includes(key)
    const over = state === 'done' || state === 'unavailable'
    return {
      key,
      state,
      skipped,
      settled: over || (skipped && state !== 'running') || onlyFresh(key, state, steps),
    }
  })
}

/** The one whose button stands out: the first that waits for somebody, or the
 * tags once their search, which can take a night, has brought something. */
export function nextTidyStep(
  views: TidyStepView[],
  bulk: BulkRun | null = null,
): TidyStepKey | null {
  const waits = ({ state, skipped }: TidyStepView) =>
    !skipped && (state === 'idle' || state === 'found' || state === 'stopped')
  const found = views.find(({ key, state }) => key === 'tags' && state === 'found')
  if (found && !found.skipped && waitingMatches(bulk)) return found.key
  return views.find(waits)?.key ?? null
}
