import { randomId } from '../randomId'
import { ConnectApiError, ConnectUnreachableError, fetchConnect } from './http'
import { ownLibraryErrorKey } from './ownLibraryError'
import { isBackingOff } from './pollGate'

/** The connection broke or a proxy gave up; what was asked for may have
 * happened all the same. */
export function isLostAnswer(error: unknown): boolean {
  if (error instanceof ConnectUnreachableError) return true
  return (
    error instanceof ConnectApiError &&
    [502, 503, 504].includes(error.status) &&
    !ownLibraryErrorKey(error)
  )
}

/** What a call waits for before it can begin (the library's Waiting). */
export interface Waiting {
  for: 'scan' | 'measure' | 'duplicates' | 'change'
  /** How far that is; total 0 where it is not known. */
  done: number
  total: number
  /** Others that go first. */
  ahead: number
}

/** For a call that may have to wait for its turn. */
export interface Turn {
  signal: AbortSignal
  /** Null once it does not wait any more. */
  onWaiting: (waiting: Waiting | null) => void
}

/** Whether a change that was sent off is made all the same is not known: no
 * answer came, or connect did not get one from the library. */
export function isOutcomeUnknown(error: unknown): boolean {
  const key = ownLibraryErrorKey(error)
  // call_lost: the library does not know any more what became of it.
  return isLostAnswer(error) || key === 'own_library_unreachable' || key === 'call_lost'
}

const LOST_PAUSE_MS = 3000
const LOST_ALLOWED = 10

/** A call the library may need longer for than a proxy waits: it says that
 * it is still at it, and is asked again until it answers. Named here, so
 * asking again after a broken connection is safe as well. How long ago it was
 * asked first (`age`, in ms) keeps the library from beginning a change anew
 * that it has forgotten, after a computer slept or a restart.
 *
 * `signal` asks the library to stop. The call still ends with its answer:
 * refused as `cancelled`, or what it did when it was too late for that.
 *
 * Giving up asks it to stop as well: a change that waits would otherwise be
 * made after somebody was told that nothing came of it. */
export async function postPatiently<T extends object>(
  path: string,
  body: unknown,
  { signal, onWaiting }: Partial<Turn> = {},
  method: 'POST' | 'DELETE' = 'POST',
): Promise<T> {
  signal?.throwIfAborted()
  const call = randomId()
  const cancel = async (): Promise<void> => {
    // One that does not get there is sent again with the next ask.
    await fetchConnect(`/own-library/tagging/calls/${call}`, { method: 'DELETE' }).catch(() => {})
  }
  signal?.addEventListener('abort', cancel, { once: true })
  let lost = 0
  const first = Date.now()
  let age = ''
  try {
    for (;;) {
      try {
        const answer = await fetchConnect<T | { pending: string; waiting?: Waiting }>(
          `${path}?call=${call}${age}`,
          { method, body },
        )
        if (!('pending' in answer)) return answer
        onWaiting?.(answer.waiting ?? null)
        lost = 0
      } catch (error) {
        if (!isLostAnswer(error)) throw error
        if (isBackingOff() || ++lost > LOST_ALLOWED) {
          void cancel()
          throw error
        }
        await pause(LOST_PAUSE_MS)
      }
      if (signal?.aborted) await cancel()
      age = `&age=${Math.max(1, Date.now() - first)}`
    }
  } finally {
    signal?.removeEventListener('abort', cancel)
  }
}

export function pause(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal?.aborted) return resolve()
    const timer = setTimeout(done, ms)
    function done(): void {
      clearTimeout(timer)
      signal?.removeEventListener('abort', done)
      resolve()
    }
    signal?.addEventListener('abort', done)
  })
}
