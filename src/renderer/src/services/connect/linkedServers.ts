import { ConnectApiError, fetchConnect } from './http'
import { loginErrorMessage } from './errorMessage'
import { i18n } from '@/i18n'
import type {
  JellyfinQuickConnectConnectResponse,
  JellyfinQuickConnectInitiateResponse,
  LoginAccess,
} from './types'
import type { ServerType } from '@/services/capabilities'

/** A media server linked to the account, as connect shows it: its login
 * stays there (connect/core/linked_servers.py). */
export interface LinkedServer {
  key: string
  name: string
  server_type: ServerType
  url: string
  username: string
  is_admin: boolean | null
  software: string | null
  /** Something gets Beacon past a login page in front of it. */
  has_access: boolean
  /** When the account moved from here into Beacon's own library (Unix
   * milliseconds), 0 before: its plays are counted there since. */
  moved_in: number
  state: 'ok' | 'unreachable' | 'sign_in'
}

/** A server linked on the Beacon server this desktop app is paired with,
 * waiting for its login here. */
export type OfferedServer = Pick<
  LinkedServer,
  'key' | 'name' | 'server_type' | 'url' | 'username' | 'has_access'
>

export interface LinkedServersAnswer {
  /** False where whoever runs this Beacon keeps it to one server. */
  allowed: boolean
  /** False for a Plex login connect has no confirmed name for. */
  account_confirmed: boolean
  servers: LinkedServer[]
  offered: OfferedServer[]
}

export interface LinkRequest {
  server_type: ServerType
  url: string
  credential?: string
  /** Jellyfin: exchanged for a token by connect, and not kept. */
  password?: string
  user_id?: string
  machine_identifier?: string
  /** Plex, right after the PIN login: says whose the server token is. */
  plex_account_token?: string
  username?: string
  name?: string
  access?: LoginAccess
  /** The key of a linked server to sign in to again, or of an offered one. */
  replaces?: string
  /** `credential` is a sign-in another Beacon just made for this link:
   * connect revokes it there if the link is not made. */
  fresh_sign_in?: boolean
}

const LINK_REFUSALS = [
  'account_unconfirmed',
  'not_allowed',
  'main_server',
  'unknown_server',
  'other_server',
  'already_linked',
  'too_many',
] as const

/** `check` has connect ask every server how it is, which takes a few seconds
 * for one that is off. */
export function getLinkedServers(check = false): Promise<LinkedServersAnswer> {
  return fetchConnect(check ? '/linked-servers?check=true' : '/linked-servers')
}

export function postLinkedServer(
  request: LinkRequest,
): Promise<LinkedServersAnswer & { key: string }> {
  return fetchConnect('/linked-servers', { method: 'POST', body: request })
}

interface QuickConnectRequest {
  url: string
  access?: LoginAccess
  replaces?: string
}

/** Quick Connect for a server to link. Unlike the login page's, these know
 * the access stored for one being signed in to again. */
export function startLinkedQuickConnect(
  request: QuickConnectRequest,
): Promise<JellyfinQuickConnectInitiateResponse> {
  return fetchConnect('/linked-servers/quickconnect/initiate', { method: 'POST', body: request })
}

export function checkLinkedQuickConnect(
  request: QuickConnectRequest & { secret: string },
): Promise<JellyfinQuickConnectConnectResponse> {
  return fetchConnect('/linked-servers/quickconnect/connect', { method: 'POST', body: request })
}

export function renameLinkedServer(key: string, name: string): Promise<LinkedServersAnswer> {
  return fetchConnect(`/linked-servers/${key}`, { method: 'PATCH', body: { name } })
}

export function deleteLinkedServer(key: string): Promise<LinkedServersAnswer> {
  return fetchConnect(`/linked-servers/${key}`, { method: 'DELETE' })
}

/** The address given for another Beacon answers as something else. */
export class LinkNotBeacon extends Error {
  constructor() {
    super('not_own_library')
  }
}

/** Why a server was not linked, in words. */
export function linkErrorMessage(error: unknown): string {
  if (error instanceof LinkNotBeacon) return i18n.global.t('settings.linkNotBeacon')
  if (error instanceof ConnectApiError) {
    const reason = (error.body as { reason?: unknown } | null)?.reason
    const refusal = LINK_REFUSALS.find((known) => known === reason)
    if (refusal) return i18n.global.t(`settings.linkRefused.${refusal}`)
  }
  return loginErrorMessage(error)
}
