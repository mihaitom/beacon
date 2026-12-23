// The installation's AcoustID key: asked for, pasted, waited for, removed.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import {
  getAcoustId,
  linkAcoustId,
  unlinkAcoustId,
  type AcoustIdLink,
} from '@/services/connect/tagging'
import TagAcoustId, { LINK_POLL_MS } from '../TagAcoustId.vue'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  getAcoustId: vi.fn(),
  linkAcoustId: vi.fn(),
  unlinkAcoustId: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t
const LINKING: AcoustIdLink = {
  state: 'linking',
  url: 'https://acoustid.org/link/x',
  code: 'AB-12',
}

/** Owned the way both users of it do: what it reports is what it shows. */
function mountIt(link: AcoustIdLink) {
  const wrapper = mount(TagAcoustId, {
    props: {
      link,
      'onUpdate:link': (next: AcoustIdLink) => void wrapper.setProps({ link: next }),
    },
    global: { plugins: [vuetify, i18n] },
  })
  return wrapper
}

function button(wrapper: ReturnType<typeof mountIt>, text: string) {
  return wrapper.findAll('button').find((b) => b.text() === text)
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.mocked(getAcoustId).mockReset().mockResolvedValue({ state: 'linked' })
  vi.mocked(linkAcoustId).mockReset().mockResolvedValue(LINKING)
  vi.mocked(unlinkAcoustId).mockReset().mockResolvedValue({ state: 'unlinked' })
})
afterEach(() => void vi.useRealTimers())

describe('TagAcoustId', () => {
  it('asks for a link, shows its page and code, and notices the approval', async () => {
    const wrapper = mountIt({ state: 'unlinked' })
    await button(wrapper, t('tagging.acoustid.connect'))!.trigger('click')
    await flushPromises()
    expect(linkAcoustId).toHaveBeenCalledWith('')
    expect(wrapper.text()).toContain('AB-12')
    expect(wrapper.find(`a[href="${LINKING.url}"]`).exists()).toBe(true)

    await vi.advanceTimersByTimeAsync(LINK_POLL_MS)
    expect(wrapper.props('link')).toEqual({ state: 'linked' })
    await vi.advanceTimersByTimeAsync(5 * LINK_POLL_MS)
    expect(getAcoustId).toHaveBeenCalledOnce()
  })

  it('keeps waiting while it stands open or connect is away, until it is left', async () => {
    vi.mocked(getAcoustId)
      .mockResolvedValueOnce({ ...LINKING })
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValue({ ...LINKING })
    const wrapper = mountIt(LINKING)
    await vi.advanceTimersByTimeAsync(3 * LINK_POLL_MS)
    expect(getAcoustId).toHaveBeenCalledTimes(3)
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(3 * LINK_POLL_MS)
    expect(getAcoustId).toHaveBeenCalledTimes(3)
  })

  it('takes a pasted key and does not keep it in the field', async () => {
    vi.mocked(linkAcoustId).mockResolvedValue({ state: 'linked' })
    const wrapper = mountIt({ state: 'unlinked' })
    await wrapper.find('input').setValue('  key  ')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(linkAcoustId).toHaveBeenCalledWith('key')
    expect(wrapper.find('input').element.value).toBe('')
  })

  it('says when AcoustID does not know the key, which stays to be corrected', async () => {
    vi.mocked(linkAcoustId).mockRejectedValue(
      new ConnectApiError('x', { detail: 'acoustid_key_rejected' }),
    )
    const wrapper = mountIt({ state: 'unlinked' })
    await wrapper.find('input').setValue('typo')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain(t('tagging.refused.acoustid_key_rejected'))
    expect(wrapper.find('input').element.value).toBe('typo')
  })

  it('removes a key that is there', async () => {
    const wrapper = mountIt({ state: 'linked' })
    expect(button(wrapper, t('tagging.acoustid.connect'))).toBeUndefined()
    await button(wrapper, t('settings.apiKeyClear'))!.trigger('click')
    await flushPromises()
    expect(unlinkAcoustId).toHaveBeenCalledOnce()
    expect(wrapper.props('link')).toEqual({ state: 'unlinked' })
  })

  it('gives up a link that was never approved', async () => {
    const wrapper = mountIt(LINKING)
    await button(wrapper, t('common.cancel'))!.trigger('click')
    await flushPromises()
    expect(unlinkAcoustId).toHaveBeenCalledOnce()
    await vi.advanceTimersByTimeAsync(3 * LINK_POLL_MS)
    expect(getAcoustId).not.toHaveBeenCalled()
  })
})
