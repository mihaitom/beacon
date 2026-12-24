// A library's path pattern: shown on its own songs while typing, saved
// only when it can be used.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { PATTERN_TEMPLATES, pathExamples, type PathExamples } from '@/services/connect/filePaths'
import { ConnectApiError } from '@/services/connect/http'
import { updateLibrary, type OwnLibrary } from '@/services/connect/ownLibrary'
import LibraryPathSetting from '../LibraryPathSetting.vue'

vi.mock('@/services/connect/filePaths', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/filePaths')>()),
  pathExamples: vi.fn(),
}))
vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  updateLibrary: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t
const library = { id: 7, name: 'Music', songs: 5, pattern: '{artist}/{title}' } as OwnLibrary
const router = createRouter({
  history: createMemoryHistory(),
  routes: [{ path: '/tools/:tool?', name: 'tools', component: { template: '<div />' } }],
})

const made = (examples: string[]): PathExamples => ({ examples, values: { artist: 'Somebody' } })

function wrong(reason: string): ConnectApiError {
  return Object.assign(new ConnectApiError('x', 400), { body: { detail: 'pattern', reason } })
}

async function mountIt(...shown: OwnLibrary[]) {
  const libraries = shown.length ? shown : [library]
  const wrapper = mount(LibraryPathSetting, {
    props: { libraries },
    global: { plugins: [vuetify, i18n, router] },
  })
  await flushPromises()
  const button = (key: string) => wrapper.findAll('button').find((b) => b.text() === t(key))
  const type = async (text: string) => {
    await wrapper.find<HTMLInputElement>('input[type="text"]').setValue(text)
    await vi.runAllTimersAsync()
    await flushPromises()
  }
  return { wrapper, button, type }
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.mocked(pathExamples)
    .mockReset()
    .mockImplementation(async (pattern) => made([`made of ${pattern.replaceAll('/', '+')}`]))
  vi.mocked(updateLibrary)
    .mockReset()
    .mockImplementation(async (_id, change) => ({ ...library, ...change }))
})
afterEach(() => vi.useRealTimers())

describe('LibraryPathSetting', () => {
  it('shows what the pattern makes of songs, at once and while typing', async () => {
    const { wrapper, type } = await mountIt()
    expect(wrapper.text()).toContain('made of {artist}+{title}')
    await type('{title}')
    expect(wrapper.text()).toContain('made of {title}')
  })

  it('leads to renaming by the saved pattern only', async () => {
    const { wrapper, button, type } = await mountIt()
    const link = () => wrapper.find('a[href="/tools/tags"]')
    expect(link().exists()).toBe(true)

    await type('{title}')
    expect(link().exists()).toBe(false)
    await button('common.save')!.trigger('click')
    await flushPromises()
    expect(updateLibrary).toHaveBeenCalledWith(7, { pattern: '{title}' })
    expect(wrapper.emitted('saved')).toEqual([[{ ...library, pattern: '{title}' }]])
  })

  it('says what is wrong, keeps the last examples and does not save', async () => {
    const { wrapper, button, type } = await mountIt()
    vi.mocked(pathExamples).mockRejectedValue(wrong('unknown titel'))
    await type('{titel}')
    expect(wrapper.text()).toContain(t('settings.paths.problem.unknown', { about: 'titel' }))
    expect(wrapper.text()).toContain('made of {artist}+{title}')
    expect(button('common.save')!.attributes('disabled')).toBeDefined()

    await type(' ')
    expect(wrapper.text()).toContain(t('settings.paths.problem.empty'))
  })

  it('does not let a slow answer replace a newer one', async () => {
    const { wrapper, type } = await mountIt()
    let late: (examples: PathExamples) => void = () => {}
    vi.mocked(pathExamples).mockReturnValueOnce(new Promise((resolve) => (late = resolve)))
    await type('{album}{title}')
    await type('{title}')
    late(made(['too late']))
    await flushPromises()
    expect(wrapper.text()).not.toContain('too late')
  })

  it('says on each value what it is', async () => {
    const { wrapper } = await mountIt()
    const chip = wrapper.findAll('.v-chip').find((c) => c.attributes('title') === '{artist}')!
    expect(chip.text()).toContain('Somebody')
  })

  it('puts a value where the cursor is', async () => {
    const { wrapper } = await mountIt()
    const input = wrapper.find<HTMLInputElement>('input[type="text"]').element
    input.setSelectionRange(9, 9)
    const chip = wrapper.findAll('.v-chip').find((c) => c.attributes('title') === '{album}')!
    await chip.trigger('click')
    expect(input.value).toBe('{artist}/{album}{title}')
  })

  it('offers templates by what they make of the songs, without the code', async () => {
    const [first, second] = PATTERN_TEMPLATES
    const { wrapper, button } = await mountIt({ ...library, pattern: first.pattern })
    expect(wrapper.find('input[type="text"]').exists()).toBe(false)
    expect(wrapper.text()).toContain(t('settings.paths.template.plain'))

    await button(`settings.paths.template.${second.key}`)!.trigger('click')
    await button('common.save')!.trigger('click')
    await flushPromises()
    expect(updateLibrary).toHaveBeenCalledWith(7, { pattern: second.pattern })
  })

  it('shows the songs as the chosen template would lay them out, shared folders once', async () => {
    const [first, second] = PATTERN_TEMPLATES
    vi.mocked(pathExamples).mockImplementation(async (pattern) =>
      made(
        pattern === second.pattern
          ? ['Artist/Album/1.mp3', 'Artist/Other/2.mp3']
          : ['Artist/Album (2004)/1.mp3'],
      ),
    )
    const { wrapper, button } = await mountIt({ ...library, pattern: first.pattern })
    const names = () => wrapper.findAll('li > span').map((row) => row.text())
    expect(names()).toEqual(['Artist', 'Album (2004)', '1.mp3'])

    await button(`settings.paths.template.${second.key}`)!.trigger('click')
    expect(names()).toEqual(['Artist', 'Album', '1.mp3', 'Other', '2.mp3'])
  })

  it('saves one path for several libraries, to those that have another', async () => {
    const other = { ...library, id: 8, pattern: '{title}' }
    const { wrapper, button, type } = await mountIt(library, other, { ...library, id: 9, songs: 0 })
    // They differ, so there is something to save before anything is typed.
    expect(button('common.save')).toBeDefined()
    await button('common.save')!.trigger('click')
    await flushPromises()
    expect(vi.mocked(updateLibrary).mock.calls).toEqual([[8, { pattern: '{artist}/{title}' }]])

    vi.mocked(updateLibrary).mockClear()
    await type('{album}')
    await button('common.save')!.trigger('click')
    await flushPromises()
    expect(vi.mocked(updateLibrary).mock.calls.map(([id]) => id)).toEqual([7, 8, 9])
    expect(wrapper.emitted('saved')).toHaveLength(4)
  })

  it('starts a path of its own from the template chosen', async () => {
    const [first] = PATTERN_TEMPLATES
    const { wrapper, button } = await mountIt({ ...library, pattern: first.pattern })
    await button('settings.paths.template.custom')!.trigger('click')
    expect(wrapper.find<HTMLInputElement>('input[type="text"]').element.value).toBe(first.pattern)
    expect(button('common.save')).toBeUndefined()
  })
})
