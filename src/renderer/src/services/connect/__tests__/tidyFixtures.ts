import type { TidyNumbers, TidyStepKey, TidySteps } from '../tidySteps'

type Change = { [Key in TidyStepKey]?: Partial<TidySteps[Key]> } & {
  through?: number
  fresh?: number
  freshTagged?: number
  skipped?: TidyStepKey[]
}

const numbers = (): TidyNumbers => ({ right: 0, fine: 10, open: 0, left: 0, fresh: 0 })

/** Everything tidy, but for what is changed. */
export function tidySteps(change: Change = {}): TidySteps {
  const { through = 0, fresh = 0, freshTagged = fresh, skipped = [] } = change
  return {
    through,
    fresh,
    freshTagged,
    skipped,
    sound: { ...numbers(), unheard: 0, finds: [], ...change.sound },
    tags: { ...numbers(), finds: [], ...change.tags },
    artists: { ...numbers(), finds: [], ...change.artists },
    duplicates: { ...numbers(), searched: true, ...change.duplicates },
    names: {
      ...numbers(),
      known: true,
      counting: false,
      failure: '',
      libraries: [],
      stays: 0,
      missed: [],
      examples: [],
      pattern: '',
      ...change.names,
    },
  }
}
