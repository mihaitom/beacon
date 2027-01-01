import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory, type Router } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useLibraryStore } from '@/stores/library'
import { usePlaybackStore } from '@/stores/playback'
import { useAuthStore } from '@/stores/auth'
import type { Album, Artist, Song } from '@/types/library'
import { makeSong } from '@/stores/__tests__/fixtures'
import AlbumsView from '../AlbumsView.vue'
import ArtistsView from '../ArtistsView.vue'

const vuetify = createVuetify({ components, directives })

interface AlbumsVm {
  gridWidth: number
  visibleCount: number
  filterQuery: string
  debouncedQuery: string
  playingRandomAlbum: boolean
  playingTopAlbum: boolean
  readonly filteredAlbums: Album[]
  readonly visibleAlbums: Album[]
  readonly virtualizeAlbums: boolean
  readonly columns: number
  readonly albumRows: { items: Album[]; startIndex: number }[]
  readonly availableLetters: Set<string>
  loadMore(): void
  letterAt(index: number): string
  startsLetterSection(index: number): boolean
  jumpToLetter(letter: string): void
  sort: { key: string; direction: 'asc' | 'desc' }
  readonly sortItems: { value: string }[]
  pickSort(key: string): void
  toggleDirection(): void
  setListView(listView: boolean): void
  listView: boolean
  sectionLabel(section: string): string
  readonly barSections: string[]
  playRandomAlbum(): Promise<void>
  playTopAlbum(): Promise<void>
}

function album(id: string, name: string): Album {
  return {
    id,
    name,
    artist: 'A',
    artistId: 'a1',
    coverArtId: null,
    songCount: 1,
    duration: 0,
    year: 2000,
    genre: null,
    starred: false,
    rating: 0,
  } as Album
}

function makeRouter(): Router {
  return createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', component: { template: '<div />' } }],
  })
}

async function mountAlbums(albums: Album[]) {
  const store = useLibraryStore()
  store.fetchAlbums = vi.fn().mockResolvedValue(undefined)
  store.albums = albums

  const router = makeRouter()
  await router.push('/')
  await router.isReady()

  const wrapper = mount(AlbumsView, {
    global: {
      plugins: [vuetify, i18n, router],
      stubs: {
        DetailHeader: true,
        AlbumCard: true,
        AlphabetIndexBar: true,
        InfiniteScrollTrigger: true,
        StickyFilter: true,
      },
    },
  })
  await flushPromises()
  return { wrapper, store, vm: wrapper.vm as unknown as AlbumsVm }
}

/** Mounts the artists grid purely to read its column count — the two views
 * have to agree on where a column breaks (see the test that uses this). */
async function mountArtistsGrid(): Promise<{ gridWidth: number; readonly columns: number }> {
  const store = useLibraryStore()
  store.fetchArtists = vi.fn().mockResolvedValue(undefined)
  store.artists = Array.from(
    { length: 10 },
    (_, i) => ({ id: `a${i}`, name: `Artist ${i}`, albumCount: 1 }) as Artist,
  )
  const router = makeRouter()
  await router.push('/')
  await router.isReady()
  const wrapper = mount(ArtistsView, {
    global: {
      plugins: [vuetify, i18n, router],
      stubs: {
        DetailHeader: true,
        ArtistCard: true,
        AlphabetIndexBar: true,
        InfiniteScrollTrigger: true,
        StickyFilter: true,
      },
    },
  })
  await flushPromises()
  return wrapper.vm as unknown as { gridWidth: number; readonly columns: number }
}

const many = (n: number): Album[] =>
  Array.from({ length: n }, (_, i) => album(`al${i}`, `Album ${String(i).padStart(4, '0')}`))

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  localStorage.clear()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('AlbumsView grid columns', () => {
  it('fits one more card exactly at the width where it starts to fit', async () => {
    const { vm } = await mountAlbums(many(10))

    // 160px cards with a 20px gap: the third only fits from 520px on.
    vm.gridWidth = 519
    expect(vm.columns).toBe(2)
    vm.gridWidth = 520
    expect(vm.columns).toBe(3)
  })

  it('breaks columns at the same widths as the artists grid', async () => {
    const { vm } = await mountAlbums(many(10))
    const artistsVm = await mountArtistsGrid()

    // Both grids lay out the same 160px cards, so they have to agree on
    // where a column breaks. They did not: this grid used a 16px gap and
    // switched at 512 while the shelves and the artists grid used 20px and
    // switched at 520 — the same AlbumCards sat closer together here than
    // on the shelves. Compared across the boundary rather than asserting a
    // number, so this keeps holding if the shared card size ever changes.
    for (const width of [300, 400, 511, 512, 519, 520, 700, 1024]) {
      vm.gridWidth = width
      artistsVm.gridWidth = width
      expect(vm.columns).toBe(artistsVm.columns)
    }
  })

  it('falls back to a single column before the width is known', async () => {
    const { vm } = await mountAlbums(many(10))

    vm.gridWidth = 0

    expect(vm.columns).toBe(1)
  })
})

describe('AlbumsView while the store is loading', () => {
  it('keeps the albums on screen while something else is being fetched', async () => {
    const { wrapper, store } = await mountAlbums(many(5))

    // What playing an album or Home's fetches in the background do.
    store.loadingCount = 1
    await flushPromises()

    expect(wrapper.findComponent({ name: 'AlbumCard' }).exists()).toBe(true)
    expect(wrapper.findComponent({ name: 'VSkeletonLoader' }).exists()).toBe(false)
  })

  it('shows placeholders until the albums arrive, also in a rescan', async () => {
    const { wrapper, store } = await mountAlbums(many(5))
    store.loadingCount = 1
    store.albums = []
    await flushPromises()

    expect(wrapper.findComponent({ name: 'VSkeletonLoader' }).exists()).toBe(true)
    expect(wrapper.findComponent({ name: 'EmptyState' }).exists()).toBe(false)

    store.albums = many(3)
    await flushPromises()
    expect(wrapper.findComponent({ name: 'AlbumCard' }).exists()).toBe(true)
  })

  it('says that a filter found nothing rather than waiting for more', async () => {
    const { wrapper, store, vm } = await mountAlbums(many(5))
    store.loadingCount = 1
    vm.debouncedQuery = 'nowhere'
    await flushPromises()

    expect(wrapper.findComponent({ name: 'VSkeletonLoader' }).exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'EmptyState' }).exists()).toBe(true)
  })
})

describe('AlbumsView paging and filtering', () => {
  it('renders only the first page until asked for more', async () => {
    const { vm } = await mountAlbums(many(200))

    expect(vm.visibleAlbums).toHaveLength(60)
    vm.loadMore()
    expect(vm.visibleAlbums).toHaveLength(120)
  })

  it('filters over the whole library, not just the loaded page', async () => {
    const { vm } = await mountAlbums([...many(100), album('zz', 'Zenith')])

    vm.debouncedQuery = 'Zenith'

    expect(vm.filteredAlbums.map((a) => a.id)).toEqual(['zz'])
  })

  it('waits a beat before filtering, then resets paging', async () => {
    vi.useFakeTimers()
    const { vm } = await mountAlbums(many(200))
    vm.loadMore()

    vm.filterQuery = 'Album 01'
    await flushPromises()

    expect(vm.visibleCount).toBe(60)
    expect(vm.debouncedQuery).toBe('')
    vi.advanceTimersByTime(200)
    expect(vm.debouncedQuery).toBe('Album 01')
  })
})

describe('AlbumsView virtualization', () => {
  it('switches to rows only past the threshold', async () => {
    const small = await mountAlbums(many(500))
    expect(small.vm.virtualizeAlbums).toBe(false)
    expect(small.vm.albumRows).toEqual([])

    setActivePinia(createPinia())
    const big = await mountAlbums(many(501))
    expect(big.vm.virtualizeAlbums).toBe(true)
  })

  it('chunks into rows of the current column count, last row short', async () => {
    const { vm } = await mountAlbums(many(505))
    vm.gridWidth = 520 // three columns

    const rows = vm.albumRows

    expect(vm.columns).toBe(3)
    expect(rows).toHaveLength(Math.ceil(505 / 3))
    expect(rows[rows.length - 1]!.items).toHaveLength(505 % 3)
    expect(rows.flatMap((row) => row.items)).toHaveLength(505)
  })

  it('never lets one row span two letters', async () => {
    // A row that mixed letters put the divider in the middle of a row and
    // left the line below it half empty.
    const { vm } = await mountAlbums([
      ...many(500),
      album('b1', 'Bravo'),
      album('b2', 'Blue'),
      album('c1', 'Charlie'),
    ])
    vm.gridWidth = 520 // three columns

    const rows = vm.albumRows

    expect(rows.at(-3)!.items.map((a) => a.name)).toEqual(['Album 0498', 'Album 0499'])
    expect(rows.at(-2)!.items.map((a) => a.name)).toEqual(['Bravo', 'Blue'])
    expect(rows.at(-1)!.items.map((a) => a.name)).toEqual(['Charlie'])
    expect(rows.at(-2)!.startIndex).toBe(500)
    expect(rows.at(-1)!.startIndex).toBe(502)
  })
})

describe('AlbumsView jump to letter', () => {
  it('pages far enough forward to reach the letter', async () => {
    const { vm } = await mountAlbums([...many(100), album('zz', 'Zenith')])

    vm.jumpToLetter('Z')

    expect(vm.visibleCount).toBeGreaterThan(100)
  })

  it('scrolls the virtual list to the row holding the letter', async () => {
    const { vm, wrapper } = await mountAlbums([...many(600), album('zz', 'Zenith')])
    vm.gridWidth = 520 // three columns
    await flushPromises()
    const virtualScroll = wrapper.findComponent({ name: 'VVirtualScroll' })
    const scrollToIndex = vi.spyOn(
      virtualScroll.vm as unknown as { scrollToIndex: (i: number) => void },
      'scrollToIndex',
    )

    vm.jumpToLetter('Z')

    // Item 600 across three columns is row 200. 'start' (the default) keeps
    // the section in the upper half; see jumpToLetter.
    expect(scrollToIndex).toHaveBeenCalledWith(200)
  })

  it('does nothing for a letter no album starts with', async () => {
    const { vm } = await mountAlbums(many(100))
    const before = vm.visibleCount

    vm.jumpToLetter('Q')

    expect(vm.visibleCount).toBe(before)
  })

  it('files an album under its server sort name, not its display name', async () => {
    const { vm } = await mountAlbums([{ ...album('a1', 'The Wall'), sortName: 'wall' }])

    // Navidrome puts this album in the W section; deriving the letter from
    // the display name would offer T and jump to the wrong place.
    expect(vm.availableLetters.has('W')).toBe(true)
    expect(vm.availableLetters.has('T')).toBe(false)
  })

  it('marks exactly the first album of each letter section', async () => {
    const { vm } = await mountAlbums([
      { ...album('a1', 'Alpha'), sortName: 'alpha' },
      { ...album('a2', 'Amber'), sortName: 'amber' },
      { ...album('b1', 'Bravo'), sortName: 'bravo' },
      { ...album('c1', 'Charlie'), sortName: 'charlie' },
      { ...album('c2', 'Cobra'), sortName: 'cobra' },
    ])

    expect([0, 1, 2, 3, 4].map((index) => vm.startsLetterSection(index))).toEqual([
      true,
      false,
      true,
      true,
      false,
    ])
    expect([0, 1, 2, 3, 4].map((index) => vm.letterAt(index))).toEqual(['A', 'A', 'B', 'C', 'C'])
  })
})

describe('AlbumsView random playback', () => {
  const tracks: Song[] = [makeSong('t1'), makeSong('t2'), makeSong('t3')]

  async function setupPlay() {
    const { vm, store } = await mountAlbums(many(3))
    const playback = usePlaybackStore()
    playback.playSongList = vi.fn().mockResolvedValue(undefined)
    store.fetchAlbum = vi.fn().mockResolvedValue({ ...album('al0', 'Album 0000'), songs: tracks })
    store.fetchFrequentAlbums = vi.fn().mockResolvedValue([])
    return { vm, store, playback }
  }

  it('plays an album in its own track order, not shuffled', async () => {
    const { vm, playback } = await setupPlay()

    await vm.playRandomAlbum()

    // An album is a deliberately sequenced work — unlike an artist's
    // catalogue, which ArtistsView shuffles on purpose.
    expect(vi.mocked(playback.playSongList).mock.calls[0]?.[0]).toEqual(tracks)
  })

  it('ignores a second click while the first is still loading', async () => {
    const { vm, store } = await setupPlay()
    let release: () => void = () => {}
    vi.mocked(store.fetchAlbum).mockReturnValue(
      new Promise((r) => (release = () => r({ ...album('al0', 'A'), songs: tracks }))),
    )

    const first = vm.playRandomAlbum()
    await vm.playRandomAlbum()
    release()
    await first

    expect(store.fetchAlbum).toHaveBeenCalledTimes(1)
  })

  it('does nothing with an empty library', async () => {
    const { vm } = await mountAlbums([])
    const playback = usePlaybackStore()
    playback.playSongList = vi.fn()

    await vm.playRandomAlbum()

    expect(playback.playSongList).not.toHaveBeenCalled()
    expect(vm.playingRandomAlbum).toBe(false)
  })

  it('releases the top-album button when the server returns nothing', async () => {
    const { vm, store, playback } = await setupPlay()
    vi.mocked(store.fetchFrequentAlbums).mockResolvedValue([])

    await vm.playTopAlbum()

    expect(playback.playSongList).not.toHaveBeenCalled()
    expect(vm.playingTopAlbum).toBe(false)
  })

  it('plays a frequently played album when there is one', async () => {
    const { vm, store, playback } = await setupPlay()
    vi.mocked(store.fetchFrequentAlbums).mockResolvedValue([album('top', 'Top Album')])

    await vm.playTopAlbum()

    expect(store.fetchAlbum).toHaveBeenCalledWith('top')
    expect(playback.playSongList).toHaveBeenCalled()
  })
})

describe('AlbumsView sort order', () => {
  it('reorders by year into decade sections, named in words beside the cards', async () => {
    const { vm } = await mountAlbums([
      { ...album('old', 'Old'), year: 1984 },
      { ...album('new', 'New'), year: 2012 },
      { ...album('mid', 'Mid'), year: 1986 },
    ])

    vm.pickSort('year')
    await flushPromises()

    expect(vm.filteredAlbums.map((a) => a.id)).toEqual(['new', 'mid', 'old'])
    expect(vm.barSections).toEqual(['2010', '2000', '1990', '1980'])
    expect([0, 1, 2].map((index) => vm.startsLetterSection(index))).toEqual([true, true, false])
    expect(vm.sectionLabel(vm.letterAt(1))).toBe('1980s')
  })

  it('files recently added under how long ago it was', async () => {
    const daysAgo = (days: number) => new Date(Date.now() - days * 86_400_000).toISOString()
    const { vm } = await mountAlbums([
      { ...album('a', 'A'), created: daysAgo(60) },
      { ...album('b', 'B'), created: daysAgo(2) },
    ])

    vm.pickSort('added')
    await flushPromises()

    expect(vm.filteredAlbums.map((a) => a.id)).toEqual(['b', 'a'])
    expect([0, 1].map((index) => vm.startsLetterSection(index))).toEqual([true, true])
    expect(vm.barSections).toEqual(['d7', 'm3'])
    expect(vm.sectionLabel(vm.letterAt(0))).toBe('In the last 7 days')
  })

  it('turns the order round, the bar with it', async () => {
    const { vm } = await mountAlbums([
      { ...album('old', 'Old'), year: 1984 },
      { ...album('new', 'New'), year: 2012 },
    ])

    vm.pickSort('year')
    vm.toggleDirection()
    await flushPromises()

    expect(vm.filteredAlbums.map((a) => a.id)).toEqual(['old', 'new'])
    expect(vm.barSections).toEqual(['1980', '1990', '2000', '2010'])
  })

  it('puts the most stars first, under dividers drawn as stars', async () => {
    const { vm } = await mountAlbums([
      album('none', 'None'),
      { ...album('four', 'Four'), rating: 4 },
      { ...album('five', 'Five'), rating: 5 },
    ])

    vm.pickSort('rating')
    await flushPromises()

    expect(vm.filteredAlbums.map((a) => a.id)).toEqual(['five', 'four', 'none'])
    expect(vm.sectionLabel(vm.letterAt(1))).toBe('★★★★☆')
    expect(vm.sectionLabel(vm.letterAt(2))).toBe('Unrated')
  })

  it('offers no rating order where the server has no stars, even one left in it', async () => {
    const first = await mountAlbums([album('a', 'A')])
    first.vm.pickSort('rating')
    first.wrapper.unmount()
    useAuthStore().serverType = 'jellyfin'

    const { vm } = await mountAlbums([album('a', 'A')])

    expect(vm.sort.key).toBe('name')
    expect(vm.sortItems.map((option) => option.value)).not.toContain('rating')
  })

  it('opens in the order it was left in', async () => {
    const first = await mountAlbums([album('a', 'A')])
    first.vm.pickSort('year')
    first.wrapper.unmount()

    const { vm } = await mountAlbums([album('a', 'A')])

    expect(vm.barSections).toEqual(['2000'])
  })
})

describe('AlbumsView list layout', () => {
  it('lays one album per row and keeps a letter divider above each section', async () => {
    const { vm } = await mountAlbums(many(505))
    vm.gridWidth = 1200

    vm.setListView(true)
    await flushPromises()

    expect(vm.columns).toBe(1)
    expect(vm.albumRows.every((row) => row.items.length === 1)).toBe(true)
  })

  it('draws a column picked in the header on the rows and over them', async () => {
    const { wrapper, vm } = await mountAlbums([album('a', 'A')])
    vm.setListView(true)
    await flushPromises()
    const header = wrapper.getComponent({ name: 'LibraryListHeader' })
    const shown = () => ({
      header: (header.props('columns') as { key: string }[]).map((column) => column.key),
      row: (wrapper.getComponent({ name: 'AlbumCard' }).props('columns') as { key: string }[]).map(
        (column) => column.key,
      ),
    })
    expect(shown().header).not.toContain('releaseType')

    header.vm.$emit('toggle-column', 'releaseType')
    await flushPromises()

    expect(shown().header).toContain('releaseType')
    expect(shown().row).toEqual(shown().header)
  })

  it('opens in the layout it was left in', async () => {
    const first = await mountAlbums([album('a', 'A')])
    first.vm.setListView(true)
    first.wrapper.unmount()

    const { vm } = await mountAlbums([album('a', 'A')])

    expect(vm.listView).toBe(true)
  })
})
