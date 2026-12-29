// Picking artists to sort in one go: all that are shown or those ticked, and
// nothing begins before it is agreed to.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import type { SortRun } from '@/services/connect/artistSort'
import { ConnectApiError } from '@/services/connect/http'
import { leaveTidy, openTidyArtists, type TidyArtist } from '@/services/connect/tidySteps'
import { tidySteps } from '@/services/connect/__tests__/tidyFixtures'
import { useArtistSortStore } from '@/stores/artistSort'
import { useAuthStore } from '@/stores/auth'
import SortArtistsView from '../SortArtistsView.vue'

vi.mock('@/services/connect/tidySteps', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tidySteps')>()),
  leaveTidy: vi.fn(),
  openTidyArtists: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t
const a = (key: string, n?: number, more = {}) =>
  n === undefined
    ? t(`tools.sort.artists.${key}`, more)
    : t(`tools.sort.artists.${key}`, { n: String(n), ...more }, n)

const artist = (name: string, more: Partial<TidyArtist> = {}): TidyArtist => ({
  id: name.toLowerCase(),
  name,
  coverArt: '',
  albums: 4,
  single: 1,
  doubles: 0,
  scattered: false,
  songs: 100,
  ...more,
})
const ALL = [
  artist('Madonna', { albums: 60, single: 40, scattered: true }),
  artist('Klangkarussell', { doubles: 1 }),
  artist('Moby', { doubles: 2 }),
]

let wrapper: VueWrapper
let router: Router
let start: ReturnType<typeof vi.fn>

async function show(query = '') {
  router = createRouter({
    history: createMemoryHistory(),
    routes: ['/|home', '/list|sort-artists', '/sort|sort-artist', '/a/:id|artist-detail']
      .concat('/tools/:tool?|tools')
      .map((route) => {
        const [path, name] = route.split('|') as [string, string]
        return { path, name, component: { template: '<div />' } }
      }),
  })
  await router.push(`/list${query}`)
  wrapper = mount(SortArtistsView, {
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n, router],
      stubs: {
        CoverArt: true,
        // jsdom has no heights to go by.
        VVirtualScroll: {
          props: ['items'],
          template:
            '<div><template v-for="item in items" :key="item.id"><slot :item="item" :item-ref="() => {}" /></template></div>',
        },
      },
      mocks: { $emitter: emitter },
    },
  })
  await flushPromises()
}
const names = () =>
  wrapper.findAll('[data-list-row] .name-and-artist__name').map((name) => name.text())
async function click(text: string): Promise<void> {
  const found = [...document.querySelectorAll<HTMLElement>('button, a')].find(
    (b) => b.textContent?.trim() === text,
  )
  if (!found) throw new Error(`no button "${text}"`)
  found.click()
  await flushPromises()
}

beforeEach(() => {
  setActivePinia(createPinia())
  useAuthStore().$patch({ isAdmin: true, health: { session_library_beside: true } as never })
  vi.mocked(openTidyArtists).mockReset().mockResolvedValue(ALL)
  vi.mocked(leaveTidy).mockReset().mockResolvedValue(tidySteps())
  start = vi.fn().mockResolvedValue(undefined)
  const store = useArtistSortStore()
  Object.assign(store, { watch: vi.fn(), unwatch: vi.fn(), start })
})
afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

it('sorts all of a group in one go, by joining, once that is confirmed', async () => {
  await show()
  expect(names()).toHaveLength(3)
  await wrapper
    .findAll('.v-chip')
    .find((chip) => chip.text().startsWith(a('groups.doubles')))!
    .trigger('click')
  await flushPromises()
  expect(names()).toEqual(['Klangkarussell', 'Moby'])
  await click(a('start', 2))
  expect(document.body.textContent).toContain(
    a('askLookUp', undefined, { n: '200', time: '7 minutes' }),
  )
  await click(t('common.cancel'))
  expect(start).not.toHaveBeenCalled()
  await click(a('start', 2))
  await click(a('askYes'))
  expect(start).toHaveBeenCalledWith(
    ['klangkarussell', 'moby'],
    expect.objectContaining({ join: true, fresh: false }),
  )
  expect(router.currentRoute.value.name).toBe('sort-artist')
})

it('sorts only those ticked, and anew when told to', async () => {
  await show()
  await wrapper.find('.list-row input[type="checkbox"]').setValue(true)
  await wrapper.find(`[role="radio"][aria-label="${t('tools.sort.hows.fresh')}"]`).trigger('click')
  await click(a('start', 1))
  await click(a('askYes'))
  expect(start).toHaveBeenCalledWith(
    ['madonna'],
    expect.objectContaining({ join: false, fresh: true }),
  )
})

it('opens with the albums there twice where the new names lead to it', async () => {
  await show('?group=doubles')
  expect(names()).toEqual(['Klangkarussell', 'Moby'])
})

it('says that an open result would be lost', async () => {
  const run = { artist: 'ATB +3', state: 'looking', songs: [], artists: [] } as unknown as SortRun
  useArtistSortStore().run = run
  await show()
  const lost = a('openResult', undefined, { name: 'ATB +3' })
  expect(wrapper.text()).toContain(lost)
  await click(a('start', 3))
  expect(document.querySelector('.v-dialog')!.textContent).toContain(lost)
})

it('does not begin while songs are written', async () => {
  const run = { artist: 'ATB', state: 'writing', songs: [], artists: [] } as unknown as SortRun
  useArtistSortStore().run = run
  await show()
  await click(a('start', 3))
  expect(document.querySelector('.v-dialog')).toBeNull()
})

it('leaves an artist as they are', async () => {
  await show()
  await click(t('tools.steps.leave'))
  expect(leaveTidy).toHaveBeenCalledWith('artists', 'madonna', true)
  expect(names()).toEqual(['Klangkarussell', 'Moby'])
})

it('stays, and says why, where it are too many songs', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  start.mockRejectedValue(new ConnectApiError('409', { detail: 'too_many_songs' }, 409))
  await show()
  await click(a('start', 3))
  await click(a('askYes'))
  expect(wrapper.text()).toContain(a('tooMany'))
  expect(router.currentRoute.value.name).toBe('sort-artists')
})

it('says so when nobody needs sorting, or nobody can be asked', async () => {
  vi.mocked(openTidyArtists).mockResolvedValue([])
  await show()
  expect(wrapper.text()).toContain(a('none'))
  wrapper.unmount()
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  vi.mocked(openTidyArtists).mockRejectedValue(new Error('gone'))
  await show()
  expect(wrapper.find('[role="alert"]').text()).toBe(a('unread'))
})
