/** What a bug report has to say about the setup. Types and states only: it
 * ends up in public, so no address, name or account. In English whatever the
 * app speaks, for whoever reads it there. */
import packageJson from '../../../../package.json'
import { useAuthStore } from '@/stores/auth'
import { useLinkedServersStore } from '@/stores/linkedServers'

const STATES = { ok: 'ok', unreachable: 'unreachable', sign_in: 'needs a new login' }

function named(type: string, software: string | null | undefined): string {
  return software && software !== type ? `${type} (${software})` : type
}

export function diagnosticsReport(): string {
  const auth = useAuthStore()
  const { servers } = useLinkedServersStore()
  return [
    `Beacon ${packageJson.version}, ${window.api ? 'desktop app' : 'browser'}`,
    `Main server: ${named(auth.serverType, auth.health?.session_server_software)}`,
    ...servers.map((server, i) => {
      const access = server.has_access ? ', behind a login page or certificate' : ''
      return `Linked server ${i + 1}: ${named(server.server_type, server.software)}, ${STATES[server.state]}${access}`
    }),
  ].join('\n')
}
