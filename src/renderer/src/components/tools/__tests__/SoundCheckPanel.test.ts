// The check of all tags by sound, as the tags' overview shows it: what it
// says, when it can be started, and that it is followed only while it runs.
import '@/stores/auth'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import {
  getSoundCheck,
  startSoundCheck,
  stopSoundCheck,
  type SoundCheckStatus,
} from '@/services/connect/soundCheck'
import { getAcoustId, linkAcoustId } from '@/services/connect/tagging'
import { POLL_MS, useSoundCheckStore } from '@/stores/soundCheck'
import SoundCheckPanel from '../SoundCheckPanel.vue'

vi.mock('@/services/connect/soundCheck', () => ({
  getSoundCheck: vi.fn(),
  startSoundCheck: vi.fn(),
  stopSoundCheck: vi.fn(),
}))
vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  getAcoustId: vi.fn(),
  linkAcoustId: vi.fn(),
}))

const t = i18n.global.t
const vuetify = createVuetify({ components, directives })
const status = (change: Partial<SoundCheckStatus> = {}): SoundCheckStatus => ({
  running: false,
  waiting: false,
  keyNeeded: false,
  failure: '',
  songs: 100,
  checked: 0,
  other: 0,
  unknown: 0,
  unreadable: 0,
  ...change,
})
const running = status({ running: true, checked: 40 })

let wrapper: VueWrapper
async function show(now: SoundCheckStatus | undefined, detailed = false) {
  vi.mocked(getSoundCheck).mockResolvedValue(now)
  const page = { template: '<p />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: page },
      { path: '/sound', name: 'sound-check', component: page },
    ],
  })
  wrapper = mount(SoundCheckPanel, {
    props: { detailed },
    attachTo: document.body,
    global: { plugins: [vuetify, i18n, router] },
  })
  await flushPromises()
}
const find = (text: string) =>
  [...document.querySelectorAll<HTMLElement>('button, a')].find(
    (b) => b.textContent?.trim() === text,
  )
async function click(text: string) {
  const found = find(text)
  if (!found) throw new Error(`no button "${text}" in ${document.body.textContent}`)
  found.click()
  await flushPromises()
}
const check = (n: number) => t('tools.sound.check', { n: String(n) }, n)

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  vi.mocked(getAcoustId).mockResolvedValue({ state: 'linked' })
  vi.mocked(startSoundCheck).mockResolvedValue(running)
})
afterEach(() => {
  wrapper.unmount()
  useSoundCheckStore().resetForLogout()
  document.body.innerHTML = ''
  vi.useRealTimers()
})

describe('SoundCheckPanel', () => {
  it('is not there with an older library, without music, or without a way to ask', async () => {
    await show(undefined)
    expect(wrapper.find('section').exists()).toBe(false)
    wrapper.unmount()
    await show(status({ songs: 0 }))
    expect(wrapper.find('section').exists()).toBe(false)
    wrapper.unmount()
    vi.mocked(getAcoustId).mockResolvedValue({ state: 'unavailable' })
    await show(status())
    expect(wrapper.find('section').exists()).toBe(false)
  })

  it('starts, and is stopped again', async () => {
    await show(status())
    await click(check(100))
    expect(startSoundCheck).toHaveBeenCalledWith(false)
    vi.mocked(stopSoundCheck).mockResolvedValue(status({ checked: 41 }))
    await click(t('importing.stop'))
    // What is left goes on where it was.
    expect(find(check(59))).toBeTruthy()
  })

  it('has AcoustID connected first, and starts by itself then', async () => {
    vi.mocked(getAcoustId).mockResolvedValue({ state: 'unlinked' })
    await show(status())
    await click(check(100))
    expect(startSoundCheck).not.toHaveBeenCalled()
    vi.mocked(linkAcoustId).mockResolvedValue({ state: 'linked' })
    await click(t('tagging.acoustid.connect'))
    expect(startSoundCheck).toHaveBeenCalledWith(false)
    expect(find(t('tagging.acoustid.connect'))).toBeUndefined()
  })

  it('waits while AcoustID has not agreed yet', async () => {
    vi.mocked(getAcoustId).mockResolvedValue({ state: 'unlinked' })
    await show(status())
    await click(check(100))
    vi.mocked(getAcoustId).mockClear()
    vi.mocked(linkAcoustId).mockResolvedValue({ state: 'linking', code: 'C0DE' })
    await click(t('tagging.acoustid.connect'))
    expect(wrapper.text()).toContain('C0DE')
    expect(getAcoustId).not.toHaveBeenCalled()
    expect(startSoundCheck).not.toHaveBeenCalled()
  })

  it('says how many songs are another one and how many AcoustID does not know', async () => {
    await show(status({ checked: 100, other: 3, unknown: 7 }))
    expect(wrapper.text()).toContain(t('tools.sound.other', { n: '3' }, 3))
    expect(wrapper.text()).toContain(t('tools.sound.unknown', { n: '7' }, 7))
    expect(find(t('tagging.bulk.show'))?.getAttribute('href')).toBe('/sound')
  })

  it('checks all again only after asking', async () => {
    await show(status({ checked: 100 }), true)
    await click(t('tools.sound.again'))
    await click(t('common.cancel'))
    expect(startSoundCheck).not.toHaveBeenCalled()
    await click(t('tools.sound.again'))
    await click(t('importing.go'))
    expect(startSoundCheck).toHaveBeenCalledWith(true)
  })

  it('has AcoustID connected anew when its key is gone', async () => {
    await show(status({ checked: 40 }))
    // It was linked when the page was opened, and is refused by now.
    vi.mocked(startSoundCheck).mockResolvedValue(status({ checked: 40, keyNeeded: true }))
    vi.mocked(getAcoustId).mockResolvedValue({ state: 'unlinked' })
    await click(check(60))
    expect(find(t('tagging.acoustid.connect'))).toBeTruthy()
    vi.mocked(startSoundCheck).mockResolvedValue(running)
    vi.mocked(getAcoustId).mockResolvedValue({ state: 'linked' })
    vi.mocked(linkAcoustId).mockResolvedValue({ state: 'linked' })
    await click(t('tagging.acoustid.connect'))
    expect(startSoundCheck).toHaveBeenCalledTimes(2)
    expect(find(t('importing.stop'))).toBeTruthy()
  })

  it('does not start with a key that went during the check', async () => {
    await show(status({ checked: 40, keyNeeded: true }))
    vi.mocked(getAcoustId).mockResolvedValue({ state: 'unlinked' })
    await click(check(60))
    expect(startSoundCheck).not.toHaveBeenCalled()
    expect(find(t('tagging.acoustid.connect'))).toBeTruthy()
  })

  it('tries unreadable songs again, and leads to the songs while all are heard anew', async () => {
    await show(status({ checked: 100, unreadable: 2 }), true)
    await click(t('tools.sound.retryUnreadable'))
    expect(startSoundCheck).toHaveBeenCalledWith(false)
    wrapper.unmount()
    useSoundCheckStore().resetForLogout()
    await show(status({ other: 3 }))
    expect(find(t('tagging.bulk.show'))).toBeTruthy()
  })

  it('says that it broke off', async () => {
    await show(status({ checked: 40, failure: 'no_fingerprints' }))
    expect(wrapper.find('[role="alert"]').text()).toBe(t('tools.sound.failure.no_fingerprints'))
  })

  it('says why it stands still', async () => {
    await show(status({ keyNeeded: true, checked: 4 }))
    expect(wrapper.text()).toContain(t('tagging.refused.acoustid_key_needed'))
    useSoundCheckStore().status = { ...running, waiting: true }
    await flushPromises()
    expect(wrapper.text()).toContain(t('tools.sound.waiting'))
  })

  it('is followed while it runs, and no longer', async () => {
    vi.useFakeTimers()
    await show(running)
    const asked = () => vi.mocked(getSoundCheck).mock.calls.length
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(asked()).toBe(2)
    // One failed answer does not end it.
    vi.mocked(getSoundCheck).mockRejectedValueOnce(new Error('away'))
    await vi.advanceTimersByTimeAsync(2 * POLL_MS)
    expect(asked()).toBe(4)
    vi.mocked(getSoundCheck).mockResolvedValue(status({ checked: 100 }))
    await vi.advanceTimersByTimeAsync(5 * POLL_MS)
    expect(asked()).toBe(5)
  })

  it('is not followed once the page is left', async () => {
    vi.useFakeTimers()
    await show(running)
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(3 * POLL_MS)
    expect(getSoundCheck).toHaveBeenCalledTimes(1)
  })
})
