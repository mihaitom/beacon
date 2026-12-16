// Where a setting holds: this device, every account, or the paired server.
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import SettingScope from '../SettingScope.vue'
import { useServerLinkStore } from '@/stores/serverLink'
import type { ServerLinkStatus } from '@/services/connect/serverLink'

const vuetify = createVuetify({ components, directives })
const TEXT = {
  device: i18n.global.t('settings.scope.device'),
  everyone: i18n.global.t('settings.scope.everyone'),
  shared: i18n.global.t('settings.scope.shared'),
}

const PAIRED: ServerLinkStatus = {
  available: true,
  linked: true,
  url: 'https://beacon.example',
  state: 'connected',
  shared_settings: ['replayGain', 'locale'],
}

function mountScope(props: Record<string, unknown>) {
  return mount(SettingScope, { props, global: { plugins: [vuetify, i18n] } })
}

describe('SettingScope', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  afterEach(() => {
    delete (window as unknown as { api?: unknown }).api
  })

  it('marks a setting of this device', () => {
    expect(mountScope({ scope: 'device' }).text()).toBe(TEXT.device)
  })

  it("marks the installation's settings as everyone's on a server, and as this device's on the desktop app", () => {
    expect(mountScope({ scope: 'everyone' }).text()).toBe(TEXT.everyone)

    // The desktop app's backend serves nobody else.
    ;(window as unknown as { api: unknown }).api = {}
    expect(mountScope({ scope: 'everyone' }).text()).toBe(TEXT.device)
  })

  it('says nothing of an account setting until a pairing shares it', async () => {
    const wrapper = mountScope({ shared: 'replayGain' })
    expect(wrapper.text()).toBe('')

    useServerLinkStore().status = PAIRED
    await wrapper.vm.$nextTick()
    expect(wrapper.text()).toBe(TEXT.shared)
  })

  it('marks a section only when the pairing shares every setting in it', () => {
    useServerLinkStore().status = PAIRED
    expect(mountScope({ shared: ['replayGain', 'locale'] }).text()).toBe(TEXT.shared)
    expect(mountScope({ shared: ['replayGain', 'transitions'] }).text()).toBe('')
  })

  it('claims nothing for a pairing made for another account', () => {
    useServerLinkStore().status = { ...PAIRED, state: 'other_account' }
    expect(mountScope({ shared: 'replayGain' }).text()).toBe('')
    expect(mountScope({ shared: 'linkedServers' }).text()).toBe('')
  })
})
