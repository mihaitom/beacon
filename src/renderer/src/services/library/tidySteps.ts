import type { SortRun } from '@/services/connect/artistSort'
import type { SoundCheckStatus } from '@/services/connect/soundCheck'
import { isOpen, type BulkRun } from '@/services/connect/tagBulk'
import { TIDY_STEPS, type TidyStepKey, type TidySteps } from '@/services/connect/tidySteps'

/** `idle` has not looked yet, `found` needs somebody. */
export type TidyState = 'idle' | 'running' | 'found' | 'done' | 'unavailable'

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

function stateOf(key: TidyStepKey, steps: TidySteps, work: TidyWork): TidyState {
  const { open } = steps[key]
  switch (key) {
    case 'sound':
      if (work.sound?.running) return 'running'
      if (open) return 'found'
      return steps.sound.unheard ? 'idle' : 'done'
    case 'tags':
      if (work.bulk && work.bulk.state !== 'ready') return 'running'
      // A match may have other values for a complete album: nothing to wait for.
      if (!open) return 'done'
      return work.bulk?.albums.some(isOpen) ? 'found' : 'idle'
    case 'artists':
      if (work.sorting && work.sorting.state !== 'ready') return 'running'
      return open ? 'found' : 'done'
    case 'duplicates':
      if (work.searching) return 'running'
      if (open) return 'found'
      return steps.duplicates.searched ? 'done' : 'idle'
    default:
      if (steps.names.failure) return 'unavailable'
      if (!steps.names.known) return 'running'
      return open ? 'found' : 'done'
  }
}

/** Whether all there is to do in a step came with new music. */
function onlyFresh(key: TidyStepKey, state: TidyState, steps: TidySteps): boolean {
  // Files are compared anew after every restart: no reason to show the steps.
  if (key === 'names' && !steps.names.known) return steps.through > 0
  if (!steps.fresh || state === 'running') return false
  if (key === 'sound') return state === 'idle'
  const { open, fresh } = steps[key]
  return open > 0 && open <= fresh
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

/** The one whose button stands out: the first that waits for somebody. */
export function nextTidyStep(views: TidyStepView[]): TidyStepKey | null {
  const waits = ({ state, skipped }: TidyStepView) =>
    !skipped && (state === 'idle' || state === 'found')
  return views.find(waits)?.key ?? null
}
