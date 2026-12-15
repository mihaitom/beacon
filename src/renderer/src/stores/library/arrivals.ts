/** Linked lists that arrive one after another are put in together: 28 came
 * within ten seconds of a start with four servers (measured 2026-12-15), and
 * each had everything that counts over the catalogue count again. Gathered
 * until none has come for ARRIVAL_QUIET_MS, at most ARRIVAL_WAIT_MS long. */
const ARRIVAL_QUIET_MS = 100
const ARRIVAL_WAIT_MS = 400

let arrivals: (() => void)[] = []
let gathering: {
  since: number
  timer?: ReturnType<typeof setTimeout>
  done: Promise<void>
  settle: () => void
} | null = null

/** Puts `put` in with the others arriving about now; resolves once it is in. */
export function arrive(put: () => void): Promise<void> {
  arrivals.push(put)
  const now = Date.now()
  if (!gathering) {
    let settle = () => {}
    const done = new Promise<void>((resolve) => (settle = resolve))
    gathering = { since: now, done, settle }
  }
  clearTimeout(gathering.timer)
  const wait = Math.min(ARRIVAL_QUIET_MS, gathering.since + ARRIVAL_WAIT_MS - now)
  gathering.timer = setTimeout(putArrivals, Math.max(0, wait))
  return gathering.done
}

/** Whatever is being gathered, once it is in; null with nothing on its way. */
export function arrivalsIn(): Promise<void> | null {
  return gathering?.done ?? null
}

function putArrivals(): void {
  const batch = arrivals
  const settle = gathering!.settle
  arrivals = []
  gathering = null
  for (const put of batch) {
    try {
      put()
    } catch (error) {
      console.error('[library] Putting in a linked list failed:', error)
    }
  }
  settle()
}
