import { beforeEach, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { diagnosticsReport } from '../diagnosticsReport'
import { useAuthStore } from '@/stores/auth'
import { useLinkedServersStore } from '@/stores/linkedServers'

beforeEach(() => setActivePinia(createPinia()))

it('names types and states, and nothing that says whose servers they are', () => {
  useAuthStore().$patch({
    serverType: 'plex',
    serverUrl: 'https://music.example',
    username: 'alice',
  })
  useLinkedServersStore().servers = [
    {
      key: 'k3f9',
      name: 'Attic',
      server_type: 'subsonic',
      url: 'https://attic.example',
      username: 'sam',
      is_admin: true,
      software: 'navidrome',
      has_access: true,
      state: 'unreachable',
    },
  ]
  const report = diagnosticsReport()
  expect(report).toContain('Main server: plex')
  expect(report).toMatch(/Linked server 1: subsonic \(navidrome\), unreachable, behind/)
  expect(report).not.toMatch(/example|alice|sam|Attic|k3f9/)
})
