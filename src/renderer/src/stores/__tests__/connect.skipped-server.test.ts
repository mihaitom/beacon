import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { emitter } from '@/emitter'
import type { LinkedServer } from '@/services/connect/linkedServers'
import type { ConnectStatus } from '@/services/connect/types'
import { useConnectStore } from '../connect'
import { useLinkedServersStore } from '../linkedServers'
import { makeStatus } from './fixtures'

const source = vi.hoisted(() => ({
  onStatus: null as ((status: ConnectStatus) => void) | null,
}))
vi.mock('@/services/connect/events', () => ({
  ConnectEventSource: class {
    constructor() {
      return Object.assign(source, { start: vi.fn(), stop: vi.fn() })
    }
  },
}))

const toast = vi.fn()

beforeEach(() => {
  setActivePinia(createPinia())
  emitter.on('toast', toast)
})

afterEach(() => {
  useConnectStore().unsubscribeEvents()
  emitter.off('toast', toast)
})

it('names a server whose songs connect skips, and marks it', () => {
  const servers = useLinkedServersStore()
  servers.servers = [{ key: 'k', name: 'Attic', state: 'ok' } as LinkedServer]
  useConnectStore().subscribeEvents()

  source.onStatus!(makeStatus({}))
  expect(toast).not.toHaveBeenCalled()
  for (let i = 0; i < 2; i++) {
    source.onStatus!(makeStatus({ skipped_server: { key: 'k', state: 'unreachable' } }))
  }
  expect(toast).toHaveBeenCalledOnce()
  expect(toast.mock.calls[0]![0].title).toContain('Attic')
  expect(servers.byKey.get('k')?.state).toBe('unreachable')
})
