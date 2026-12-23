// One path for all libraries, or one each: apart as soon as they differ.
import { beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { listLibraries, type OwnLibrary } from '@/services/connect/ownLibrary'
import FilePathsSection from '../FilePathsSection.vue'
import LibraryPathSetting from '../LibraryPathSetting.vue'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  listLibraries: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })

let reload: () => void

async function mountWith(...patterns: string[]) {
  vi.mocked(listLibraries).mockResolvedValue(
    patterns.map((pattern, i) => ({ id: i + 1, name: `L${i + 1}`, pattern })) as OwnLibrary[],
  )
  const wrapper = mount(FilePathsSection, {
    global: {
      plugins: [vuetify, i18n],
      stubs: { LibraryPathSetting: true },
      mocks: { $emitter: { on: (_: string, f: () => void) => (reload = f), off: vi.fn() } },
    },
  })
  await flushPromises()
  const settings = () => wrapper.findAllComponents(LibraryPathSetting)
  const groups = () => settings().map((s) => s.props('libraries').map(({ id }) => id))
  const apart = () => wrapper.find<HTMLInputElement>('input[type="checkbox"]')
  return { wrapper, settings, groups, apart }
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(listLibraries).mockReset()
})

it('has one path for libraries named alike, and one each when asked', async () => {
  const { groups, apart } = await mountWith('{a}', '{a}')
  expect(groups()).toEqual([[1, 2]])
  await apart().setValue(true)
  expect(groups()).toEqual([[1], [2]])
})

it('keeps those that differ apart, until one path is saved for them', async () => {
  const { groups, apart, settings } = await mountWith('{a}', '{b}')
  expect(groups()).toEqual([[1], [2]])

  await apart().setValue(false)
  expect(groups()).toEqual([[1, 2]])
  settings()[0]!.vm.$emit('cancel')
  await flushPromises()
  expect(groups()).toEqual([[1], [2]])

  await apart().setValue(false)
  settings()[0]!.vm.$emit('saved', { id: 2, name: 'L2', pattern: '{a}' } as OwnLibrary)
  await flushPromises()
  settings()[0]!.vm.$emit('cancel')
  await flushPromises()
  expect(groups()).toEqual([[1, 2]])
})

it('stays on one path until that is saved, whatever changes on the Library tab', async () => {
  const { groups, apart, settings } = await mountWith('{a}', '{b}')
  await apart().setValue(false)
  reload()
  await flushPromises()
  expect(groups()).toEqual([[1, 2]])

  // Once saved, libraries that differ are apart again.
  settings()[0]!.vm.$emit('saved', { id: 2, name: 'L2', pattern: '{a}' } as OwnLibrary)
  reload()
  await flushPromises()
  expect(groups()).toEqual([[1], [2]])
})

it('asks nothing about one library alone', async () => {
  const { groups, apart } = await mountWith('{a}')
  expect(groups()).toEqual([[1]])
  expect(apart().exists()).toBe(false)
})
