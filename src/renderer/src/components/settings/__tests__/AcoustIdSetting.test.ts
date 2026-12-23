// The AcoustID key in the settings: what it does with a key is
// TagAcoustId's, tested there.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { getAcoustId, unlinkAcoustId } from '@/services/connect/tagging'
import TagAcoustId from '@/components/tagging/TagAcoustId.vue'
import AcoustIdSetting from '../AcoustIdSetting.vue'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  getAcoustId: vi.fn(),
  unlinkAcoustId: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })

async function mountIt() {
  const wrapper = mount(AcoustIdSetting, { global: { plugins: [vuetify, i18n] } })
  await flushPromises()
  return wrapper
}

describe('AcoustIdSetting', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(getAcoustId).mockReset()
  })

  it('shows the key there is and what becomes of it', async () => {
    vi.mocked(getAcoustId).mockResolvedValue({ state: 'linked' })
    vi.mocked(unlinkAcoustId).mockResolvedValue({ state: 'unlinked' })
    const key = (await mountIt()).findComponent(TagAcoustId)
    expect(key.props('link')).toEqual({ state: 'linked' })
    const remove = key
      .findAll('button')
      .find((b) => b.text() === i18n.global.t('settings.apiKeyClear'))
    await remove!.trigger('click')
    await flushPromises()
    expect(key.props('link')).toEqual({ state: 'unlinked' })
  })

  it('is not there where no key would help', async () => {
    vi.mocked(getAcoustId).mockResolvedValue({ state: 'unavailable' })
    expect((await mountIt()).text()).toBe('')
  })

  it('says so when the state could not be read', async () => {
    vi.mocked(getAcoustId).mockRejectedValue(new Error('offline'))
    const wrapper = await mountIt()
    expect(wrapper.text()).toContain('offline')
    expect(wrapper.findComponent(TagAcoustId).exists()).toBe(false)
  })
})
