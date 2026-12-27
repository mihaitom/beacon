import { beforeEach, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import TaskButton from '@/components/tasks/TaskButton.vue'
import { useAuthStore } from '@/stores/auth'
import DefaultLayout from '../DefaultLayout.vue'

async function hasTasks(admin: boolean, beside: boolean): Promise<boolean> {
  useAuthStore().$patch({ isAdmin: admin, health: { session_library_beside: beside } as never })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:path(.*)', component: { template: '<div />' } }],
  })
  await router.push('/')
  return mount(DefaultLayout, {
    global: {
      plugins: [createVuetify({ components, directives }), i18n, router],
      stubs: {
        PlayerBar: true,
        QueueDrawer: true,
        CastTakeoverConfirmDialog: true,
        TopBarSearch: true,
        TaskButton: true,
      },
    },
  })
    .findComponent(TaskButton)
    .exists()
}

beforeEach(() => setActivePinia(createPinia()))

it('asks what the library is working on only for who administers the one beside', async () => {
  expect(await hasTasks(true, true)).toBe(true)
  expect(await hasTasks(false, true)).toBe(false)
  expect(await hasTasks(true, false)).toBe(false)
})
