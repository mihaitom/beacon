import { afterEach, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import { i18n } from '@/i18n'
import PageFoot from '../PageFoot.vue'

afterEach(() => window.history.replaceState(null, ''))

it('goes back where it was opened from, and home from a link', async () => {
  const router = { back: vi.fn(), push: vi.fn() }
  const wrapper = mount(PageFoot, {
    props: { home: { name: 'tag-bulk' } },
    global: { plugins: [createVuetify({ components }), i18n], mocks: { $router: router } },
  })
  await wrapper.find('button').trigger('click')
  expect(router.push).toHaveBeenCalledWith({ name: 'tag-bulk' })
  expect(router.back).not.toHaveBeenCalled()

  window.history.replaceState({ back: '/tools/tags' }, '')
  await wrapper.find('button').trigger('click')
  expect(router.back).toHaveBeenCalledOnce()
  expect(router.push).toHaveBeenCalledOnce()
})
