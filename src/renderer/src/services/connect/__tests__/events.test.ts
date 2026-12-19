// The status stream hands the session's newest dispatch to the request
// numbering before anyone reads the status, so a click right after a tick
// is numbered above what connect last took.
import { describe, expect, it, vi } from 'vitest'
import type { ConnectStatus } from '../types'

const noteSessionSeq = vi.fn()
vi.mock('../playback', () => ({ noteSessionSeq: (seq: number) => noteSessionSeq(seq) }))

let onMessage: ((event: { data: string }) => void) | undefined
vi.mock('../reconnectingEventSource', () => ({
  ReconnectingEventSource: class {
    constructor(_url: string, handlers: { onMessage: (event: { data: string }) => void }) {
      onMessage = handlers.onMessage
    }
    start() {}
    stop() {}
  },
}))

describe('ConnectEventSource', () => {
  it("notes the session's newest dispatch before passing the status on", async () => {
    const { ConnectEventSource } = await import('../events')
    const source = new ConnectEventSource('http://connect', 'token', 'session')
    const seen: (number | undefined)[] = []
    source.onStatus = (status: ConnectStatus) => {
      seen.push(noteSessionSeq.mock.calls.at(-1)?.[0])
      void status
    }
    source.start()

    onMessage!({ data: JSON.stringify({ play_seq: 1234 }) })

    expect(noteSessionSeq).toHaveBeenCalledWith(1234)
    expect(seen).toEqual([1234])
  })
})
