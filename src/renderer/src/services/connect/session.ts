import { useAuthStore } from '@/stores/auth'
import { fetchConnect } from './http'

/** The key to this account's session, once connect has confirmed that it
 * still has it. An event stream cannot tell a refusal from a dropped line,
 * so it asks here before it connects again: signing in again, where that is
 * needed, is fetchConnect()'s. */
export async function currentSession(): Promise<string> {
  await fetchConnect('/status')
  return useAuthStore().sessionId
}
