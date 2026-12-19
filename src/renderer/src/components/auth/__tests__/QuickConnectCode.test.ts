import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import { i18n } from '@/i18n'
import QuickConnectCode from '../QuickConnectCode.vue'

const vuetify = createVuetify({ components })

async function copyWith(writeText: (text: string) => Promise<void>) {
  vi.stubGlobal('navigator', { clipboard: { writeText } })
  const wrapper = mount(QuickConnectCode, {
    props: { code: '123456' },
    global: { plugins: [vuetify, i18n] },
  })
  await wrapper.find('button').trigger('click')
  await flushPromises()
  return wrapper.vm
}

afterEach(() => {
  vi.unstubAllGlobals()
})

it('puts the code on the clipboard and confirms it did', async () => {
  const writeText = vi.fn().mockResolvedValue(undefined)
  expect((await copyWith(writeText)).copied).toBe(true)
  expect(writeText).toHaveBeenCalledWith('123456')
})

it('does not claim success when the clipboard refuses', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  expect((await copyWith(vi.fn().mockRejectedValue(new Error('denied')))).copied).toBe(false)
})
