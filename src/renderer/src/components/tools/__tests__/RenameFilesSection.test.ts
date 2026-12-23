// Renaming a whole library from the tools page.
import { beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { pathExamples } from '@/services/connect/filePaths'
import { listLibraries, type OwnLibrary } from '@/services/connect/ownLibrary'
import { useTaggingStore } from '@/stores/tagging'
import RenameFilesSection from '../RenameFilesSection.vue'

vi.mock('@/services/connect/filePaths', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/filePaths')>()),
  pathExamples: vi.fn(),
}))
vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  listLibraries: vi.fn(),
}))

const emit = vi.fn()
const t = i18n.global.t

async function mountIt() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/settings/:tab?', name: 'settings', component: { template: '<div />' } }],
  })
  const wrapper = mount(RenameFilesSection, {
    global: {
      plugins: [createVuetify({ components, directives }), i18n, router],
      mocks: { $emitter: { emit } },
    },
  })
  await flushPromises()
  const starts = () => wrapper.findAll('button').filter((b) => b.text() === t('tools.rename.start'))
  return { wrapper, starts }
}

beforeEach(() => {
  setActivePinia(createPinia())
  emit.mockReset()
  vi.mocked(listLibraries).mockResolvedValue([
    { id: 1, name: 'Music', pattern: '{title}' },
    { id: 2, name: 'Unsorted', pattern: '{artist}' },
  ] as OwnLibrary[])
  vi.mocked(pathExamples).mockImplementation(async (id, pattern) => [`${id}/${pattern}`])
})

it('renames the library picked, and leads to where its path is set', async () => {
  const { wrapper, starts } = await mountIt()
  expect(wrapper.text()).toContain('{artist}')
  await starts()[1]!.trigger('click')
  expect(emit).toHaveBeenCalledWith('renameFiles', { library: 2, name: 'Unsorted' })
  expect(wrapper.find('a[href="/settings/tags"]').exists()).toBe(true)
})

it('starts nothing while a change is being written', async () => {
  const { starts } = await mountIt()
  useTaggingStore().running = { id: 'c', name: 'x', done: 0, total: 1 }
  await flushPromises()
  for (const button of starts()) expect(button.attributes('disabled')).toBeDefined()
})

it('works without the examples', async () => {
  vi.mocked(pathExamples).mockRejectedValue(new Error('x'))
  const { starts } = await mountIt()
  expect(starts()).toHaveLength(2)
})
