// An artist's songs sorted onto their albums: what would move is shown, can
// be left out, and is only written once it is agreed to.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { getOwnLibrarySettings } from '@/services/connect/ownLibrary'
import type { SortRun, SortSong, SortTarget } from '@/services/connect/artistSort'
import { songToHear } from '@/services/library/listening'
import { useAuthStore } from '@/stores/auth'
import { useArtistSortStore } from '@/stores/artistSort'
import { usePlaybackStore } from '@/stores/playback'
import LibraryItemMenu from '@/components/library/LibraryItemMenu.vue'
import SortArtistView from '../SortArtistView.vue'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  getOwnLibrarySettings: vi.fn(),
}))

vi.mock('@/services/library/listening', () => ({ songToHear: vi.fn(), songsById: vi.fn() }))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t
const many = (key: string, n: number, more = {}) =>
  t(`tools.sort.${key}`, { n: String(n), ...more }, n)

const target = (release: string, more: Partial<SortTarget> = {}): SortTarget => ({
  release,
  track: `${release}-1`,
  title: 'x',
  length: 200,
  album: release,
  albumArtist: 'Patsy',
  date: '1961',
  types: ['Album'],
  of: 11,
  have: 6,
  others: 6,
  ...more,
})
const song = (id: string, more: Partial<SortSong> = {}): SortSong => ({
  id,
  for: 'va',
  title: id,
  artist: 'Patsy',
  albumId: 'hits',
  album: 'Hits',
  coverArt: '',
  duration: 200,
  why: 'moves',
  to: target('Showcase'),
  choice: '',
  state: '',
  error: '',
  detail: '',
  ...more,
})
const sortRun = (songs: SortSong[], more: Partial<SortRun> = {}): SortRun => ({
  id: 'r',
  artists: [{ id: 'va', name: 'Various Artists' }],
  artistId: 'va',
  artist: 'Various Artists',
  options: { compilations: '', whole: false, alone: 'Single songs' },
  compilations: 'dissolve',
  state: 'ready',
  looked: songs.length,
  total: songs.length,
  done: 0,
  doing: 0,
  waiting: false,
  rev: 'x.1',
  full: true,
  songs,
  ...more,
})

let wrapper: VueWrapper
let router: Router
const calls = {
  start: vi.fn(),
  setOptions: vi.fn(),
  choose: vi.fn(),
  write: vi.fn(),
  undo: vi.fn(),
  discard: vi.fn(),
  stop: vi.fn(),
  resume: vi.fn(),
}

async function show(run: SortRun | null, query = '?artist=va&name=Various%20Artists') {
  const store = useArtistSortStore()
  store.$patch({ loaded: true, supported: true })
  store.run = run
  await router.push(`/tools/tags/sort${query}`)
  wrapper = mount(SortArtistView, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n, router] },
  })
  await flushPromises()
}
const buttons = () => [...document.querySelectorAll<HTMLElement>('button, a')]
async function click(text: string): Promise<void> {
  const found = buttons().find((b) => b.textContent?.trim() === text)
  if (!found) throw new Error(`no button "${text}"`)
  found.click()
  await flushPromises()
}
const rows = () => wrapper.findAll<HTMLElement>('[data-list-row]')
const names = () => rows().map((row) => row.find('.name-and-artist__name').text())
/** What the detail beside the list is about. */
const about = () => wrapper.find('.list-detail__detail h3 .name-and-artist__name').text()
const open = async (group: string) => {
  await wrapper
    .findAll('.v-chip')
    .find((chip) => chip.text().startsWith(t(`tools.sort.groups.${group}`)))!
    .trigger('click')
}

beforeEach(() => {
  setActivePinia(createPinia())
  useAuthStore().$patch({ isAdmin: true, health: { session_library_beside: true } as never })
  vi.mocked(getOwnLibrarySettings).mockResolvedValue({
    externalInfo: false,
    tagPreferences: { types: [], avoidTypes: ['Compilation'], countries: [] },
  })
  const store = useArtistSortStore()
  store.watch = vi.fn()
  store.unwatch = vi.fn()
  for (const call of Object.values(calls)) call.mockReset().mockResolvedValue(undefined)
  Object.assign(store, calls)
  const page = { template: '<div />' }
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'home', component: page },
      { path: '/albums/:id', name: 'album-detail', component: page },
      { path: '/artists/:id', name: 'artist-detail', component: page },
      { path: '/tools/tags/sound', name: 'sound-check', component: page },
      { path: '/tools/tags/sort', name: 'sort-artist', component: page },
      { path: '/tools/tags/artists', name: 'sort-artists', component: page },
      { path: '/tools/:tool?', name: 'tools', component: page },
      { path: '/settings/:tab?', name: 'settings', component: page },
    ],
  })
})
afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

describe('SortArtistView', () => {
  it('starts with the options picked for the artist it was opened for', async () => {
    await show(null)
    expect(wrapper.text()).toContain('Various Artists')
    await click(t('tools.sort.adjust'))
    await wrapper.find(`input[aria-label="${t('tools.sort.alone')}"]`).setValue(true)
    await click(t('tools.sort.start'))
    expect(calls.start).toHaveBeenCalledWith(['va'], {
      compilations: '',
      whole: false,
      fresh: false,
      join: false,
      alone: t('tools.sort.aloneName'),
    })
  })

  it('says how many albums there are before and after', async () => {
    const to = target('Showcase', { others: 0 })
    await show(sortRun([song('Crazy', { release: 'a', to }), song('Sweet', { release: 'b', to })]))
    const figures = wrapper.findAll('.sort-sum__figure').map((figure) => figure.text())
    expect(figures).toEqual([
      `2${t('tools.sort.albums.before')}`,
      `1${t('tools.sort.albums.after')}`,
    ])
    expect(wrapper.text()).toContain(many('albums.gone', 2))
    expect(wrapper.text()).toContain(many('albums.added', 1))
  })

  it('has the menus of songs and albums on a right-click', async () => {
    await show(
      sortRun([
        song('Crazy', { release: 'a' }),
        song('Sweet', { release: 'Showcase', albumId: 'here', why: 'best', to: undefined }),
        song('Lost', { release: 'b', to: target('New one') }),
        song('Gone', { why: 'gone', to: undefined }),
      ]),
    )
    const menu = wrapper.getComponent(LibraryItemMenu).vm
    const album = vi.spyOn(menu, 'openAlbum').mockResolvedValue()
    const one = vi.spyOn(menu, 'openSong').mockResolvedValue()
    const click = (name: string) =>
      wrapper
        .findAll('.list-row')
        .find((row) => row.find('.name-and-artist__name').text() === name)!
        .trigger('contextmenu')

    await click('Showcase')
    await click('New one')
    // Not in the library yet: there is no album to act on.
    expect(album.mock.calls.map(([, id]) => id)).toEqual(['here'])
    await click('Lost')
    await open('stays')
    await click('Sweet')
    await click('Gone')
    expect(one.mock.calls.map(([, id]) => id)).toEqual(['Lost', 'Sweet'])
  })

  it.each(['moves', 'maybe'])('plays a song without choosing it: %s', async (group) => {
    const maybe = {
      why: 'best' as const,
      to: undefined,
      maybe: target('Showcase', { length: 300 }),
    }
    await show(sortRun([song('Crazy', group === 'maybe' ? maybe : {})]))
    await open(group)
    const heard = [{ id: 'Crazy' }] as never
    vi.mocked(songToHear).mockResolvedValue(heard)
    const play = vi.fn()
    usePlaybackStore().startTracksPreview = play
    usePlaybackStore().startPreview = play
    await wrapper.find(`button[aria-label="${t('library.preview')}: Crazy"]`).trigger('click')
    await flushPromises()
    expect(songToHear).toHaveBeenCalledWith('Crazy')
    expect(play).toHaveBeenCalledWith(heard)
    expect(calls.choose).not.toHaveBeenCalled()
  })

  describe('deciding about many at once', () => {
    const doubtful = (id: string, length: number, more: Partial<SortSong> = {}) =>
      song(id, {
        why: 'best',
        to: undefined,
        maybe: target('Showcase', { length, track: id }),
        ...more,
      })
    const songs = [
      doubtful('Near', 212),
      doubtful('Nearer', 209),
      doubtful('Taken', 212, { choice: 'take' }),
      doubtful('Long', 300),
      doubtful('Longer', 320),
      doubtful('Live', 212, {
        maybe: target('On Stage', { length: 212, types: ['Album', 'Live'] }),
      }),
    ]
    const kind = (key: string) =>
      wrapper
        .findAll('[role="radio"]')
        .find((radio) => radio.text().startsWith(t(`tools.sort.doubts.${key}`)))!
        .trigger('click')

    it('moves those nearly as long, but none decided before', async () => {
      await show(sortRun(songs))
      await click(t('tools.sort.moveAll', { n: '2' }))
      expect(calls.choose).toHaveBeenCalledWith(['Near', 'Nearer'], 'take')
    })

    it('moves those of another length only once that is confirmed', async () => {
      await show(sortRun(songs))
      await kind('length')
      await click(t('tools.sort.moveAll', { n: '2' }))
      await click(t('common.cancel'))
      expect(calls.choose).not.toHaveBeenCalled()
      await click(t('tools.sort.moveAll', { n: '2' }))
      await click(t('tools.sort.ask.takeYes'))
      expect(calls.choose).toHaveBeenCalledWith(['Long', 'Longer'], 'take')
    })

    it('counts a track once, and leaves out one that is given already', async () => {
      const at = (id: string, track: string, choice: SortSong['choice'] = '') =>
        doubtful(id, 300, { choice, maybe: target('Showcase', { length: 300, track }) })
      const run = [at('A', '1'), at('B', '1'), at('C', '2', 'take'), at('D', '2')]
      await show(sortRun(run))
      await click(t('tools.sort.moveAll', { n: '1' }))
      expect(document.body.textContent).toContain(t('tools.sort.ask.takeRivals', { n: '1' }, 1))
      await click(t('tools.sort.ask.takeYes'))
      expect(calls.choose).toHaveBeenCalledWith(['A', 'B'], 'take')
      wrapper.unmount()
      await show(sortRun(run.slice(2)))
      expect(wrapper.find('.sort-artist__move-all').exists()).toBe(false)
    })

    it('counts the same track in another library for itself', async () => {
      const at = (id: string, library: number) =>
        doubtful(id, 300, { library, maybe: target('Showcase', { length: 300, track: '1' }) })
      await show(sortRun([at('A', 1), at('B', 2)]))
      await click(t('tools.sort.moveAll', { n: '2' }))
      expect(document.body.textContent).not.toContain(t('tools.sort.ask.takeRivals', { n: '1' }, 1))
    })

    it('leaves those of another length where they are', async () => {
      await show(sortRun(songs))
      await kind('length')
      await click(t('tools.sort.keepAll', { n: '2' }))
      expect(calls.choose).toHaveBeenCalledWith(['Long', 'Longer'], 'skip')
    })

    it('does not take a live version for the same one', async () => {
      await show(sortRun(songs))
      await kind('version')
      expect(names()).toEqual(['Live'])
    })
  })

  it('has the options folded beside a result, until somebody wants to change them', async () => {
    await show(sortRun([song('Crazy')]))
    expect(wrapper.find('[role="radio"]').exists()).toBe(false)
    await click(t('tools.sort.change'))
    expect(wrapper.find('[role="radio"]').exists()).toBe(true)
  })

  it('puts everything together anew when told to', async () => {
    await show(sortRun([song('Crazy')]))
    await click(t('tools.sort.change'))
    await wrapper
      .find(`[role="radio"][aria-label="${t('tools.sort.hows.fresh')}"]`)
      .trigger('click')
    expect(calls.setOptions).toHaveBeenCalledWith(expect.objectContaining({ fresh: true }))
  })

  it('takes no other way while something is on its way', async () => {
    await show(sortRun([song('Crazy')]))
    await click(t('tools.sort.change'))
    calls.setOptions.mockReturnValueOnce(new Promise(() => {}))
    const way = (key: string) =>
      wrapper.find(`[role="radio"][aria-label="${t(`tools.sort.hows.${key}`)}"]`)
    await way('fresh').trigger('click')
    expect(way('join').attributes('aria-disabled')).toBe('true')
    await way('join').trigger('click')
    expect(calls.setOptions).toHaveBeenCalledTimes(1)
  })

  it('only joins editions when told to, with nothing to adjust', async () => {
    await show(
      sortRun([song('Crazy')], {
        options: { compilations: '', whole: false, fresh: true, alone: '' },
      }),
    )
    await click(t('tools.sort.change'))
    await wrapper.find(`[role="radio"][aria-label="${t('tools.sort.hows.join')}"]`).trigger('click')
    expect(calls.setOptions).toHaveBeenCalledWith(
      expect.objectContaining({ join: true, fresh: false }),
    )
    const options = { compilations: '' as const, whole: false, join: true, alone: '' }
    useArtistSortStore().run = sortRun([song('Crazy')], { options })
    await flushPromises()
    expect(wrapper.text()).not.toContain(t('tools.sort.adjust'))
  })

  describe('a run of several artists', () => {
    const several = (songs: SortSong[], more: Partial<SortRun> = {}) =>
      sortRun(songs, {
        artists: [
          { id: 'm', name: 'Moby' },
          { id: 'a', name: 'ATB' },
        ],
        artistId: '',
        artist: 'Moby +1',
        ...more,
      })
    const songs = [
      song('Porcelain', { for: 'm', to: target('Play') }),
      song('Honey', { for: 'm', to: target('Play'), choice: 'skip' }),
      song('Extreme Ways', { for: 'm', to: target('18') }),
      song('9 PM', { for: 'a', to: target('Movin') }),
    ]

    it('lists the artists, with all albums of one beside them', async () => {
      await show(several(songs), '')
      expect(wrapper.find('h1').text()).toBe(t('tools.sort.artists.several', { n: '2' }, 2))
      expect(names()).toEqual(['ATB', 'Moby'])
      expect(about()).toBe('ATB')
      await rows()[1]!.trigger('click')
      expect(about()).toBe('Moby')
      const albums = wrapper.findAll('.list-detail__detail h4 .name-and-artist__name')
      expect(albums.map((album) => album.text()).sort()).toEqual(['18', 'Play'])
    })

    it('leaves out an artist, or puts all of their songs back in', async () => {
      await show(several(songs), '')
      const ticks = wrapper.findAll('.list-detail__list input[type="checkbox"]')
      await ticks[0]!.trigger('click')
      expect(calls.choose).toHaveBeenLastCalledWith(['9 PM'], 'skip')
      // Partly left out: a click first takes in the rest.
      await ticks[1]!.trigger('click')
      expect(calls.choose).toHaveBeenLastCalledWith(['Porcelain', 'Honey', 'Extreme Ways'], '')
    })

    it('has nobody decide about the doubts of all together', async () => {
      const maybe = { why: 'best' as const, maybe: target('Play', { length: 210 }) }
      const doubts = [song('One', { for: 'm', ...maybe }), song('Two', { for: 'a', ...maybe })]
      await show(several(doubts), '')
      expect(wrapper.find('.sort-artist__move-all').exists()).toBe(false)
      expect(wrapper.find('.sort-artist__keep-all').exists()).toBe(false)
    })

    it('goes back to the list once it is done', async () => {
      await show(several([song('Porcelain', { for: 'm', state: 'written' })]), '')
      await click(t('tools.sort.finish'))
      expect(router.currentRoute.value.name).toBe('sort-artists')
    })
  })

  it("does not pass another artist's result off as this one's", async () => {
    await show(sortRun([song('Crazy')], { artistId: 'x', artist: 'Madonna' }))
    expect(wrapper.text()).toContain(t('tools.sort.other', { name: 'Madonna' }))
    expect(wrapper.text()).not.toContain('Showcase')
    expect(calls.start).not.toHaveBeenCalled()
  })

  it('is not held up by a result with nothing left to do', async () => {
    const songs = [song('Crazy', { state: 'written' }), song('Fake', { why: 'best' })]
    await show(sortRun(songs, { artistId: 'x', artist: 'Madonna' }))
    expect(wrapper.text()).not.toContain('Madonna')
    await click(t('tools.sort.start'))
    expect(calls.start).toHaveBeenCalledOnce()
  })

  it('is done when nothing is left, without a question', async () => {
    await show(sortRun([song('Crazy', { state: 'written', changeId: 'c' })]))
    expect(wrapper.text()).toContain(t('tools.sort.undo'))
    await click(t('tools.sort.finish'))
    expect(calls.discard).toHaveBeenCalledOnce()
    expect(router.currentRoute.value.name).toBe('artist-detail')
    expect(router.currentRoute.value.params.id).toBe('va')
  })

  it('says how compilations are treated by the settings', async () => {
    await show(null)
    expect(wrapper.text()).toContain(t('tools.sort.ways.dissolveHint'))
    expect(wrapper.text()).toContain(t('tools.sort.ways.bestOfAlbum'))
  })

  it('does not call a best-of an album where the settings list it', async () => {
    vi.mocked(getOwnLibrarySettings).mockResolvedValue({
      tagPreferences: { types: ['Album', 'Best-of'], avoidTypes: ['Compilation'], countries: [] },
    } as never)
    await show(null)
    expect(wrapper.text()).toContain(t('tools.sort.ways.bestOfListed'))
    expect(wrapper.text()).not.toContain(t('tools.sort.ways.bestOfAlbum'))
  })

  it.each(['strange', 'unheard'] as const)('leads to the sound check: %s', async (why) => {
    await show(sortRun([song('Home', { why, to: undefined })]))
    expect(wrapper.find('.sort-places a').attributes('href')).toBe('/tools/tags/sound')
  })

  it('looks up again what was changed since', async () => {
    await show(sortRun([song('Sunrise', { why: 'changed', to: undefined })]))
    expect(wrapper.text()).toContain(t('tools.sort.why.changed'))
    await click(many('again', 1))
    expect(calls.resume).toHaveBeenCalledOnce()
  })

  it('shows by album what would move, and leaves out what is unticked', async () => {
    await show(
      sortRun([song('Crazy'), song('Strange'), song('Alone', { why: 'best', to: undefined })]),
    )
    expect(names()).toEqual(['Showcase'])
    expect(wrapper.text()).toContain(t('tools.sort.filling', { n: '6', of: '11', after: '8' }))
    // "Alone" stays there.
    expect(wrapper.text()).toContain(t('tools.sort.fate.torn', { n: '1', of: '3' }))
    await wrapper
      .find(`input[aria-label="${t('importing.pick', { name: 'Crazy' })}"]`)
      .setValue(false)
    expect(calls.choose).toHaveBeenCalledWith(['Crazy'], 'skip')
  })

  it('writes only once that is confirmed', async () => {
    await show(sortRun([song('Crazy'), song('Strange', { choice: 'skip' })]))
    await click(many('write', 1))
    expect(calls.write).not.toHaveBeenCalled()
    await click(t('common.cancel'))
    expect(calls.write).not.toHaveBeenCalled()
    await click(many('write', 1))
    await click(t('tools.sort.ask.writeYes'))
    expect(calls.write).toHaveBeenCalledOnce()
  })

  it('writes files with a second name once that is allowed', async () => {
    const failed = { state: 'failed' as const, error: 'locked', detail: 'hardlinked' }
    await show(sortRun([song('Crazy', failed), song('Strange')]))
    expect(wrapper.text()).toContain(t('tagging.locked.hardlinked'))
    await wrapper.find('.tag-hardlinks input').setValue(true)
    await click(many('write', 2))
    await click(t('tools.sort.ask.writeYes'))
    expect(calls.write).toHaveBeenCalledWith(true)
  })

  it('takes another version only when told to', async () => {
    const maybe = target('Homework', { length: 427 })
    await show(sortRun([song('Around', { why: 'best', to: undefined, maybe })]))
    expect(wrapper.text()).toContain(t('tools.sort.nothing'))
    await click(t('tools.sort.moveIt'))
    expect(calls.choose).toHaveBeenCalledWith(['Around'], 'take')
  })

  it('says where another version goes unasked, and lets it stay', async () => {
    const more = { why: 'alone' as const, to: undefined, by: { id: 'x', name: 'X' } }
    await show(sortRun([song('Around', { ...more, maybe: target('Homework') })]))
    expect(wrapper.text()).toContain(t('tools.sort.unchosenAlone', { name: 'Single songs' }))
    await click(t('tools.sort.keepIt'))
    expect(calls.choose).toHaveBeenCalledWith(['Around'], 'skip')
  })

  describe('one song after the other', () => {
    const doubtful = (id: string, choice: SortSong['choice'] = '') =>
      song(id, {
        why: 'best',
        to: undefined,
        choice,
        maybe: target('Showcase', { length: 300, track: id }),
      })

    it('goes on to the next that is undecided, from the end to the start', async () => {
      await show(sortRun([doubtful('A'), doubtful('B'), doubtful('C', 'take'), doubtful('D')]))
      await rows()[1]!.trigger('click')
      expect(about()).toBe('B')
      await click(t('tools.sort.moveIt'))
      expect(calls.choose).toHaveBeenCalledWith(['B'], 'take')
      expect(about()).toBe('D')
      await click(t('tools.sort.moveIt'))
      expect(about()).toBe('A')
    })

    it('stays with one whose choice is taken back', async () => {
      await show(sortRun([doubtful('A', 'take'), doubtful('B')]))
      await click(t('tools.sort.willMove'))
      expect(calls.choose).toHaveBeenCalledWith(['A'], '')
      expect(about()).toBe('A')
    })

    it('stays with one that could not be decided', async () => {
      await show(sortRun([doubtful('A'), doubtful('B')]))
      calls.choose.mockRejectedValue(new Error('gone'))
      vi.spyOn(console, 'error').mockImplementation(() => {})
      useArtistSortStore().load = vi.fn()
      await click(t('tools.sort.moveIt'))
      expect(about()).toBe('A')
    })

    it('does not leave the song somebody went on to meanwhile', async () => {
      await show(sortRun([doubtful('A'), doubtful('B'), doubtful('C')]))
      let written = () => {}
      calls.choose.mockReturnValue(new Promise<void>((resolve) => (written = resolve)))
      await click(t('tools.sort.moveIt'))
      await rows()[2]!.trigger('click')
      written()
      await flushPromises()
      expect(about()).toBe('C')
    })

    it('is gone through and heard by keyboard', async () => {
      await show(sortRun([doubtful('A'), doubtful('B')]))
      await rows()[0]!.trigger('keydown', { key: 'ArrowDown' })
      expect(about()).toBe('B')
      expect(document.activeElement).toBe(rows()[1]!.element)
      await rows()[1]!.trigger('keydown', { key: ' ' })
      expect(songToHear).toHaveBeenCalledWith('B')
      await rows()[1]!.trigger('keydown', { key: 'ArrowUp' })
      expect(about()).toBe('A')
    })
  })

  it('leads to the album songs join, where the library has it', async () => {
    const there = song('Fool', { release: 'Showcase', albumId: 'sc', why: 'best', to: undefined })
    const link = () => wrapper.find('.sort-album > a').attributes('href')
    await show(sortRun([song('Crazy', { release: 'Hits' }), there]))
    expect(link()).toBe('/albums/sc')
    wrapper.unmount()
    await show(sortRun([song('Crazy', { release: 'Hits' })]))
    expect(wrapper.find('.sort-album > a').exists()).toBe(false)
  })

  it('has a song left where it is decided about again', async () => {
    const maybe = target('Homework')
    await show(sortRun([song('Around', { why: 'best', to: undefined, maybe, choice: 'skip' })]))
    expect(wrapper.text()).toContain(t('tools.sort.left'))
    await click(t('tools.sort.decide'))
    expect(calls.choose).toHaveBeenCalledWith(['Around'], '')
  })

  it.each([
    ['listed', target('Hits'), 'listed'],
    ['listed', target('Hits', { types: ['Album', 'Compilation'] }), 'compilation'],
    ['unlisted', undefined, 'unlisted'],
    ['no_album', undefined, 'no_album'],
  ] as const)(
    'says beside the list whether a song is right where it is',
    async (fits, now, said) => {
      const maybe = target('Homework')
      await show(sortRun([song('Around', { why: 'best', to: undefined, maybe, now, fits })]))
      expect(wrapper.text()).toContain(t(`tools.sort.fits.${said}`))
      expect(wrapper.find('.sort-places').text()).toContain('Patsy - Homework')
    },
  )

  it.each([
    ['moves', 'becomes'],
    ['there', 'room.takenTrack'],
  ] as const)('says which track it is there: %s', async (why, room) => {
    await show(sortRun([song('Crazy', { why, to: target('Showcase', { at: [2, 4] }) })]))
    const said = t(`tools.sort.${room}`, { track: '2-5' })
    expect(wrapper.find('.list-detail__detail').text()).toContain(said)
  })

  it('offers no undo for what nothing was written into', async () => {
    await show(sortRun([song('Crazy', { state: 'written' })]))
    expect(wrapper.text()).not.toContain(t('tools.sort.undo'))
  })

  it('says why a song was not changed', async () => {
    await show(
      sortRun([
        song('Crazy', { state: 'failed', error: 'track_gone' }),
        song('Strange', { state: 'failed', error: 'denied', detail: 'a/b.mp3\n\n' }),
      ]),
    )
    expect(wrapper.text()).toContain(t('tools.sort.errors.track_gone'))
    expect(wrapper.text()).toContain('b.mp3')
  })

  it('takes back what was written, once that is confirmed', async () => {
    await show(sortRun([song('Crazy', { state: 'written', changeId: 'c' })]))
    await click(t('tools.sort.undo'))
    await click(t('tools.sort.ask.undoYes'))
    expect(calls.undo).toHaveBeenCalledOnce()
  })

  it('says that MusicBrainz is waited for, and can be stopped', async () => {
    await show(
      sortRun([song('Crazy', { why: '' })], { state: 'looking', looked: 0, waiting: true }),
    )
    expect(wrapper.text()).toContain(t('tools.sort.waiting'))
    await click(t('importing.stop'))
    expect(calls.stop).toHaveBeenCalledOnce()
  })

  it('says that the folder is waited for', async () => {
    await show(
      sortRun([song('Crazy', { why: '' })], { state: 'writing', doing: 1, unreachable: true }),
    )
    expect(wrapper.text()).toContain(t('tasks.for.folder'))
  })

  it('lists thousands in parts', async () => {
    const songs = Array.from({ length: 220 }, (_, i) =>
      song(`s${i}`, { why: 'best', to: undefined }),
    )
    await show(sortRun(songs))
    await open('stays')
    const before = rows().length
    expect(before).toBeLessThan(220)
    await click(many('more', 220 - before))
    expect(rows().length).toBeGreaterThan(before)
  })

  it('is not for an account that may not write tags', async () => {
    useAuthStore().$patch({ isAdmin: false })
    await show(null)
    expect(wrapper.text()).toBe('')
    expect(useArtistSortStore().watch).not.toHaveBeenCalled()
  })
})
