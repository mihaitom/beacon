// Where settings hold: this device, every account, synced with the paired
// server, or lent by it - at the section's heading or at each setting's.
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import SettingScopes, { type ScopeItem } from '../SettingScopes.vue'
import { useServerLinkStore } from '@/stores/serverLink'
import type { ServerLinkStatus } from '@/services/connect/serverLink'

const vuetify = createVuetify({ components, directives })
const t = (key: string) => i18n.global.t(key)

const PAIRED: ServerLinkStatus = {
  available: true,
  linked: true,
  url: 'https://beacon.example',
  state: 'connected',
  shared_settings: ['replayGain', 'transitions'],
}

/** The explanation of every mark, as a screen reader gets it. */
function marks(items: ScopeItem[], part?: string): string[] {
  const wrapper = mount(SettingScopes, {
    props: { items, part },
    global: { plugins: [vuetify, i18n] },
  })
  return wrapper.findAll('button').map((button) => button.attributes('aria-label') ?? '')
}

describe('SettingScopes', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  afterEach(() => {
    delete (window as unknown as { api?: unknown }).api
  })

  it('marks nothing for settings of the account', () => {
    expect(marks([{ shared: 'replayGain' }, {}])).toEqual([])
  })

  it("marks the installation's settings as everyone's on a server, and as this device's on the desktop app", () => {
    expect(marks([{ scope: 'everyone' }])).toEqual([t('settings.scope.everyone')])

    // The desktop app's backend serves nobody else.
    ;(window as unknown as { api: unknown }).api = {}
    expect(marks([{ scope: 'everyone' }])).toEqual([t('settings.scope.device')])
  })

  it("marks the media server's as everyone's on the desktop app too", () => {
    ;(window as unknown as { api: unknown }).api = {}
    expect(marks([{ scope: 'server' }])).toEqual([t('settings.scope.everyone')])
  })

  it('marks what the paired server lends rather than this device', () => {
    ;(window as unknown as { api: unknown }).api = {}
    expect(marks([{ scope: 'everyone', lent: true }])).toEqual([t('settings.scope.lent')])
  })

  it('marks an account setting once a pairing shares it', () => {
    useServerLinkStore().status = PAIRED
    expect(marks([{ shared: 'replayGain' }, { shared: 'transitions' }])).toEqual([
      t('settings.scope.shared'),
    ])
  })

  it("marks each setting's own heading, not the section's, where the section mixes them", () => {
    useServerLinkStore().status = PAIRED
    const items: ScopeItem[] = [
      { id: 'replayGain', shared: 'replayGain' },
      { id: 'transitions', shared: 'transitions' },
      { id: 'quality', scope: 'device' },
    ]
    expect(marks(items)).toEqual([])
    expect(marks(items, 'replayGain')).toEqual([t('settings.scope.shared')])
    expect(marks(items, 'quality')).toEqual([t('settings.scope.device')])
  })

  it("leaves a setting's own heading empty while its whole section holds alike", () => {
    useServerLinkStore().status = PAIRED
    const items: ScopeItem[] = [
      { id: 'replayGain', shared: 'replayGain' },
      { id: 'transitions', shared: 'transitions' },
    ]
    expect(marks(items, 'replayGain')).toEqual([])
  })

  it('claims nothing for a pairing made for another account', () => {
    useServerLinkStore().status = { ...PAIRED, state: 'other_account' }
    expect(marks([{ shared: 'replayGain' }, { shared: 'linkedServers' }])).toEqual([])
  })
})
