import type { ServerType } from '@/services/capabilities'
import { fetchConnect } from './http'

/** A media server people may sign in at, or tried to
 * (connect/core/allowed_servers.py). `server_url` is what connect knows it
 * by, for Plex an id; `address` is for reading. */
export interface LoginServer {
  server_type: ServerType
  server_url: string
  address: string
}

export interface LoginServers {
  /** `mine`: the one this account is signed in at, which has to stay.
   * Beacon's own library and SERVER_URL are allowed without being listed. */
  allowed: (LoginServer & { mine: boolean })[]
  /** Refused, the last one first. `at` in seconds. */
  asked: (LoginServer & { at: number })[]
}

export function getLoginServers(): Promise<LoginServers> {
  return fetchConnect<LoginServers>('/login-servers')
}

export function allowLoginServer(server: LoginServer): Promise<LoginServers> {
  return fetchConnect<LoginServers>('/login-servers', {
    method: 'POST',
    body: { server_type: server.server_type, server_url: server.server_url },
  })
}

/** Off either list. Whoever is signed in there is signed out. */
export function removeLoginServer(server: LoginServer): Promise<LoginServers> {
  const which = new URLSearchParams({
    server_type: server.server_type,
    server_url: server.server_url,
  })
  return fetchConnect<LoginServers>(`/login-servers?${which}`, { method: 'DELETE' })
}
