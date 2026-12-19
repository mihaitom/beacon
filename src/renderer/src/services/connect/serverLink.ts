import { fetchConnect } from './http'

/** Why a pairing cannot do its work right now, or why one was refused - see
 * connect/core/server_link.py. */
export type ServerLinkState =
  | 'connected'
  | 'wrong_key'
  | 'unreachable'
  | 'server_too_old'
  | 'blocked'
  | 'other_account'
  | 'key_of_another_account'
  | 'invalid_url'
  | 'insecure_url'
  | 'sign_in_refused'
  | 'too_many_tries'
  | 'too_many_keys'

/** What Settings says for each state, by its i18n key. */
export const SERVER_LINK_STATE_TEXT: Record<ServerLinkState, string> = {
  connected: 'settings.serverLinkConnected',
  wrong_key: 'settings.serverLinkWrongKey',
  unreachable: 'settings.serverLinkUnreachable',
  server_too_old: 'settings.serverLinkTooOld',
  blocked: 'settings.serverLinkBlocked',
  other_account: 'settings.serverLinkOtherAccount',
  key_of_another_account: 'settings.serverLinkKeyOfAnotherAccount',
  invalid_url: 'settings.serverLinkInvalidUrl',
  insecure_url: 'settings.serverLinkInsecureUrl',
  sign_in_refused: 'settings.serverLinkSignInRefused',
  too_many_tries: 'settings.serverLinkTooManyTries',
  too_many_keys: 'settings.serverLinkTooManyKeys',
}

/** This desktop's pairing with a Beacon server. The key is only ever sent
 * here, never read back. */
export interface ServerLinkStatus {
  /** False on a Docker install, which has no use for it. */
  available: boolean
  linked: boolean
  url?: string
  remote_username?: string
  state?: ServerLinkState
  /** UTC seconds. */
  last_sync_at?: number | null
  unsent?: number
  /** The account settings the pairing keeps in step with the server, by
   * their names in services/connect/accountSettings.ts. */
  shared_settings?: string[]
  /** Set when a pairing attempt was refused. */
  error?: ServerLinkState
}

export function getServerLink(): Promise<ServerLinkStatus> {
  return fetchConnect<ServerLinkStatus>('/server-link')
}

export function pairServerLink(url: string, key: string): Promise<ServerLinkStatus> {
  return fetchConnect<ServerLinkStatus>('/server-link', { method: 'PUT', body: { url, key } })
}

/** Pairs with the Beacon whose library this session signed in to, with
 * that sign-in instead of a key (the login page's "also share" box). */
export function pairServerLinkBySignIn(label: string): Promise<ServerLinkStatus> {
  return fetchConnect<ServerLinkStatus>('/server-link/by-sign-in', {
    method: 'PUT',
    body: { label },
  })
}

export function unpairServerLink(): Promise<ServerLinkStatus> {
  return fetchConnect<ServerLinkStatus>('/server-link', { method: 'DELETE' })
}

export type DeviceKeyScope = 'sync' | 'api_keys' | 'sources' | 'source_tokens' | AppScope
export type AppScope = 'history' | 'stats' | 'now_playing' | 'lyrics' | 'control' | 'library'

export const APP_SCOPES: readonly AppScope[] = [
  'history',
  'stats',
  'now_playing',
  'lyrics',
  'control',
  'library',
]

export interface DeviceKey {
  id: string
  label: string
  /** UTC seconds. */
  created_at: number
  last_used_at: number | null
  /** The device has checked in recently, so it is connected right now. */
  active: boolean
  /** Chosen when the key was made; a different answer takes a new key. */
  scopes: DeviceKeyScope[]
}

export async function listDeviceKeys(): Promise<DeviceKey[]> {
  const { keys } = await fetchConnect<{ keys: DeviceKey[] }>('/device-keys')
  return keys
}

/** The one response that carries the key itself. */
export function createDeviceKey(
  label: string,
  scopes: DeviceKeyScope[],
): Promise<DeviceKey & { key: string }> {
  return fetchConnect('/device-keys', {
    method: 'POST',
    body: { label, scopes },
  })
}

export function revokeDeviceKey(id: string): Promise<unknown> {
  return fetchConnect(`/device-keys/${encodeURIComponent(id)}`, { method: 'DELETE' })
}
