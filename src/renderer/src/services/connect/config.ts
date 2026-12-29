import { fetchConnect } from './http'
import type { ConfigRequest, ConfigResponse, HealthResponse } from './types'

export async function postConfig(req: ConfigRequest): Promise<ConfigResponse> {
  return fetchConnect<ConfigResponse>('/config', { method: 'POST', body: req })
}

export async function getHealth(): Promise<HealthResponse> {
  // A 401 must not sign in again: signing in asks for this, and would wait
  // for itself.
  return fetchConnect<HealthResponse>('/health', { withSession: false })
}

/** Ends this login's key to the session. The account's other logins stay
 * signed in. */
export async function postSignOut(): Promise<void> {
  await fetchConnect('/sign-out', { method: 'POST', withSession: false, keepalive: true })
}
