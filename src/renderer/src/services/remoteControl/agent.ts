/** Mirrors services/connect/events.ts's ConnectEventSource, but subscribes to
 * GET /remote/agent-events instead of /events — this is the renderer's single
 * long-lived connection to connect's Remote Control relay, carrying both
 * phone-issued playback commands and data queries (see routes/remote.py).
 * Auth travels as a query param — EventSource can't send custom headers,
 * same reasoning as ConnectEventSource (core/auth.py's require_token already
 * has a ?token= fallback for exactly this).
 *
 * Wraps ReconnectingEventSource rather than a plain EventSource — see that
 * file for why: a paired phone's connection to this backend is exactly the
 * kind of flaky link (mobile data, a household WiFi hiccup) a native
 * EventSource's unbacked-off retry-every-~2-3s can turn into the same
 * proxy-flood/CrowdSec-ban risk the status and visualizer channels were
 * moved off of it to avoid. */

import { ReconnectingEventSource } from '@/services/connect/reconnectingEventSource'
import { currentSession } from '@/services/connect/session'

export interface RemoteCommandMessage {
  kind: 'command'
  request_id: string
  type: string
  payload: Record<string, unknown>
}

export interface RemoteQueryMessage {
  kind: 'query'
  request_id: string
  type: string
  payload: Record<string, unknown>
}

/** How many phones hold an open event stream — see routes/remote.py's
 * phone_events(), which sends this both when one arrives and when one
 * drops off. */
export interface RemotePhoneCountMessage {
  kind: 'phones'
  count: number
}

export class RemoteAgentEventSource {
  private source: ReconnectingEventSource | null = null

  onCommand: ((message: RemoteCommandMessage) => void) | null = null
  onQuery: ((message: RemoteQueryMessage) => void) | null = null
  onPhoneCount: ((count: number) => void) | null = null

  constructor(
    private readonly connectUrl: string,
    private readonly connectToken: string,
    private readonly sessionId: string,
  ) {}

  private url(session: string): string {
    const params = new URLSearchParams({ token: this.connectToken, session })
    return `${this.connectUrl}/remote/agent-events?${params.toString()}`
  }

  start(): void {
    if (this.source) return
    this.source = new ReconnectingEventSource(this.url(this.sessionId), {
      nextUrl: async () => this.url(await currentSession()),
      onMessage: (event) => {
        let message: RemoteCommandMessage | RemoteQueryMessage | RemotePhoneCountMessage
        try {
          message = JSON.parse(event.data)
        } catch {
          return // heartbeat comments never reach onmessage; ignore anything else malformed
        }
        if (message.kind === 'command') this.onCommand?.(message)
        else if (message.kind === 'query') this.onQuery?.(message)
        else if (message.kind === 'phones') this.onPhoneCount?.(message.count)
      },
    })
    this.source.start()
  }

  stop(): void {
    this.source?.stop()
    this.source = null
  }
}
