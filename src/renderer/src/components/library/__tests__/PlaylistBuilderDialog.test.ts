// The playlist builder's wiring: which service and query it sends for the
// chosen source, that the result step reports what the library does and
// doesn't have, and that creating the playlist sends the matched ids. The
// matching itself has its own test next to it
// (services/library/lastfmMatcher.ts).
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import { useLibraryStore } from '@/stores/library'
import { useListenbrainzStore } from '@/stores/listenbrainz'
import { useLastfmStore } from '@/stores/lastfm'
import { usePlaybackStore } from '@/stores/playback'
import { makeSong } from '@/stores/__tests__/fixtures'
import { usePartyStore } from '@/stores/party'
import type { SubsonicClient } from '@/services/subsonic/client'
import PlaylistBuilderDialog from '../PlaylistBuilderDialog.vue'
import * as lastfmApi from '@/services/connect/lastfm'
import * as listenbrainzApi from '@/services/connect/listenbrainz'
import * as deezerApi from '@/services/connect/deezer'
import * as audiomuseApi from '@/services/connect/audiomuse'
import { useAudioMuseStore } from '@/stores/audiomuse'

const vuetify = createVuetify({ components, directives })

const globalOptions = {
  plugins: [vuetify, i18n],
  stubs: { CoverArt: true },
  mocks: { $emitter: emitter },
}

function dialogText(): string {
  return document.body.textContent ?? ''
}

// v-dialog teleports its card out of the component's own tree, so the
// rendered rows are read off the document rather than the wrapper.
function rowTexts(selector: string): string[] {
  return [...document.querySelectorAll(selector)].map((n) => n.textContent?.trim() ?? '')
}

/** Opens the dialog and returns the wrapper plus its component instance,
 * typed loosely enough to drive the form fields directly — the point of
 * each test is what leaves the dialog, not how a v-select is clicked. */
async function openDialog() {
  const wrapper = mount(PlaylistBuilderDialog, { global: globalOptions })
  const vm = wrapper.vm as unknown as Record<string, unknown> & { open: (s?: string) => void }
  vm.open('lastfm')
  await flushPromises()
  return { wrapper, vm }
}

function stubSearch(songs: ReturnType<typeof makeSong>[]) {
  const search3 = vi.fn().mockResolvedValue({ songs, albums: [], artists: [] })
  const createPlaylist = vi.fn().mockResolvedValue(undefined)
  vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
    search3,
    createPlaylist,
  } as unknown as SubsonicClient)
  return { search3, createPlaylist }
}

describe('PlaylistBuilderDialog', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    // open() loads the playlist names in the background. Stubbed for every
    // test: without it the ones that stub a client with only search3 would
    // reject on the missing getPlaylists(), and the ones that stub no
    // client at all would reach the real one and its localhost URL.
    vi.spyOn(useLibraryStore(), 'fetchPlaylists').mockResolvedValue(undefined)
    // A key is on file unless a test says otherwise, so a Last.fm test is
    // not switched over to Deezer by the availability check.
    useLastfmStore().configured = true
    vi.spyOn(deezerApi, 'getDeezerGenres').mockResolvedValue([])
    // AudioMuse is not set up unless a test says otherwise.
    vi.spyOn(audiomuseApi, 'getAudioMuseStatus').mockResolvedValue({ available: false })
    // The recent-countries list lives here and would otherwise leak from
    // one test into the next.
    localStorage.clear()
  })

  afterEach(() => {
    vi.restoreAllMocks()
    document.body.innerHTML = ''
  })

  it('asks for the global chart when the scope is worldwide', async () => {
    const getTracks = vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([])
    stubSearch([])

    const { vm } = await openDialog()
    // A country left in the field from before switching to worldwide is
    // what makes this worth asserting: sending it anyway would quietly
    // fetch that country's chart instead.
    vm.country = 'spain'
    vm.chartScope = 'global'
    await (vm as unknown as { search: () => Promise<void> }).search()

    expect(getTracks).toHaveBeenCalledWith(expect.objectContaining({ op: 'charts', country: '' }))
  })

  it('sends the country for a country chart', async () => {
    const getTracks = vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([])
    stubSearch([])

    const { vm } = await openDialog()
    vm.chartScope = 'country'
    vm.country = 'Spain'
    await (vm as unknown as { search: () => Promise<void> }).search()

    expect(getTracks).toHaveBeenCalledWith(
      expect.objectContaining({ op: 'charts', country: 'Spain' }),
    )
  })

  it('offers the bundled Last.fm country names, not the directory spelling', async () => {
    // geo.getTopTracks takes a country name, but its accepted spellings are
    // its own: the station directory calls the same country "The United
    // States Of America" and Last.fm rejects that. The picker sends the
    // bundled `value`, never the ISO code or the directory's name.
    stubSearch([])
    const { wrapper } = await openDialog()

    const picker = wrapper.findComponent({ name: 'VAutocomplete' })
    const items = picker.props('items') as { name: string; value: string; code: string }[]
    expect(items.find((item) => item.code === 'US')).toMatchObject({
      name: 'United States',
      value: 'United States',
    })
    expect(picker.props('itemValue')).toBe('value')
  })

  it('pins countries picked before above the rest', async () => {
    // The same list the radio station directory keeps, so a country
    // picked there is one glance away here too.
    localStorage.setItem('beacon.radioDiscoverRecentCountries', JSON.stringify(['ES']))
    stubSearch([])
    const { wrapper } = await openDialog()

    const items = wrapper.findComponent({ name: 'VAutocomplete' }).props('items') as {
      name?: string
      type?: string
    }[]
    expect(items[0]?.name).toBe('Spain')
    expect(items[1]?.type).toBe('divider')
    // The rest stays alphabetical, and the pinned country is *moved*
    // rather than copied - so it never turns up twice.
    expect(items.filter((item) => item.name === 'Spain')).toHaveLength(1)
    expect(items.findIndex((item) => item.name === 'Germany')).toBeGreaterThan(1)
  })

  it('remembers the country it actually searched with', async () => {
    stubSearch([])
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([])
    const { vm } = await openDialog()

    vm.chartScope = 'country'
    vm.country = 'Germany'
    await (vm as unknown as { search: () => Promise<void> }).search()

    // Stored as the ISO code, which is what the radio dialog's list holds.
    expect(JSON.parse(localStorage.getItem('beacon.radioDiscoverRecentCountries') ?? '[]')).toEqual(
      ['DE'],
    )
  })

  it('does not remember a country for a worldwide chart', async () => {
    // The field can still hold a name from before the scope was switched.
    stubSearch([])
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([])
    const { vm } = await openDialog()

    vm.country = 'Germany'
    vm.chartScope = 'global'
    await (vm as unknown as { search: () => Promise<void> }).search()

    expect(localStorage.getItem('beacon.radioDiscoverRecentCountries')).toBeNull()
  })

  it('survives the country field being cleared', async () => {
    stubSearch([])
    const { vm } = await openDialog()
    vm.countryValue = 'Germany'
    vm.countryValue = null

    expect(vm.country).toBe('')
    expect(vm.canSearch).toBe(false)
  })

  it('reports how much of the list the library has', async () => {
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
      { title: 'Believe', artist: 'Cher', mbid: '' },
      { title: 'Nothing Here', artist: 'Nobody', mbid: '' },
    ])
    // Only the first has a match in the library.
    const search3 = vi.fn(async (query: string) =>
      query.startsWith('Cher')
        ? { songs: [makeSong('s1', { title: 'Believe', artist: 'Cher' })] }
        : { songs: [] },
    )
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      search3,
    } as unknown as SubsonicClient)

    const { vm } = await openDialog()
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    expect(vm.foundCount).toBe(1)
    expect(dialogText()).toContain('not in library')
  })

  it('copies one missing track as an "Artist - Title" line', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
      { title: 'Believe', artist: 'Cher', mbid: '' },
      { title: 'Missing One', artist: 'Nobody', mbid: '' },
    ])
    const search3 = vi.fn(async (query: string) =>
      query.startsWith('Cher')
        ? { songs: [makeSong('s1', { title: 'Believe', artist: 'Cher' })] }
        : { songs: [] },
    )
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      search3,
    } as unknown as SubsonicClient)

    const { vm } = await openDialog()
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    const resolved = vm.resolved as { track: { artist: string; title: string } }[]
    await (
      vm as unknown as { copyTrack: (entry: unknown, index: number) => Promise<void> }
    ).copyTrack(resolved[1], 1)

    expect(writeText).toHaveBeenCalledWith('Nobody - Missing One')
    // The row's button flips to a checkmark, which is the only feedback.
    expect(vm.copiedIndex).toBe(1)
  })

  it('does not write a Last.fm name typed in the builder back to settings', async () => {
    const store = useLastfmStore()
    store.setUsername('settings-name')
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
      { title: 'Anything', artist: 'Anyone', mbid: '' },
    ])
    stubSearch([])

    const { vm } = await openDialog()
    ;(vm as unknown as { open: (source: string) => void }).open('lastfm')
    vm.op = 'mytop'
    vm.username = 'someone-else'
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    expect(store.username).toBe('settings-name')
  })

  it('does not write a ListenBrainz name typed in the builder back to settings', async () => {
    // The settings value also fills Home's "Recommended for you" shelf, so
    // looking at someone else's charts from here must not repoint it.
    const store = useListenbrainzStore()
    store.setUsername('settings-name')
    vi.spyOn(listenbrainzApi, 'getListenbrainzTracks').mockResolvedValue([
      { title: 'Anything', artist: 'Anyone', mbid: '', album: '', coverArtUrl: '', duration: 0 },
    ])
    stubSearch([])

    const { vm } = await openDialog()
    ;(vm as unknown as { open: (source: string) => void }).open('listenbrainz')
    vm.op = 'mytop'
    vm.username = 'someone-else'
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    expect(store.username).toBe('settings-name')
  })

  it('numbers every entry by chart position, gaps included', async () => {
    // Renumbering around the misses would claim a ranking Last.fm never
    // gave: the third chart entry stays 3 even if the library lacks 1.
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
      { title: 'Missing One', artist: 'Nobody', mbid: '' },
      { title: 'Missing Two', artist: 'Nobody', mbid: '' },
      { title: 'Believe', artist: 'Cher', mbid: '' },
    ])
    const search3 = vi.fn(async (query: string) =>
      query.startsWith('Cher')
        ? { songs: [makeSong('s1', { title: 'Believe', artist: 'Cher' })] }
        : { songs: [] },
    )
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      search3,
    } as unknown as SubsonicClient)

    const { vm } = await openDialog()
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    expect(rowTexts('.track__rank')).toEqual(['1', '2', '3'])
  })

  it('puts the library song next to the Last.fm one, with its album', async () => {
    // The whole point of the comparison: a close match is either
    // recognised as the right song here, or spotted as the wrong one.
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
      { title: 'Believe', artist: 'Cher', mbid: '' },
    ])
    const search3 = vi.fn(async () => ({
      songs: [
        makeSong('s1', {
          title: 'Believe - Radio Edit',
          artist: 'Cher',
          album: 'The Greatest Hits',
          coverArtId: 'cover-1',
        }),
      ],
    }))
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      search3,
    } as unknown as SubsonicClient)

    const { wrapper, vm } = await openDialog()
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    const found = rowTexts('.track__side--found').join(' ')
    expect(found).toContain('Believe - Radio Edit')
    // A distinct album name, so this cannot pass on the title alone.
    expect(found).toContain('The Greatest Hits')
    // The artwork is what makes a wrong match obvious at a glance. Read
    // off the component tree, which the teleport leaves intact.
    expect(wrapper.findComponent({ name: 'CoverArt' }).props('coverArtId')).toBe('cover-1')
  })

  it('opens the song menu for the matched song on right-click', async () => {
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
      { title: 'Believe', artist: 'Cher', mbid: '' },
      { title: 'Strong Enough', artist: 'Cher', mbid: '' },
    ])
    const search3 = vi.fn(async (query: string) => ({
      songs: query.includes('Strong')
        ? [makeSong('s2', { title: 'Strong Enough', artist: 'Cher' })]
        : [makeSong('s1', { title: 'Believe', artist: 'Cher' })],
    }))
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      search3,
    } as unknown as SubsonicClient)

    const { wrapper, vm } = await openDialog()
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    const rows = document.querySelectorAll('.track__side--found')
    rows[1]!.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))
    await flushPromises()

    const menu = wrapper.findComponent({ name: 'SongContextMenu' })
    expect(menu.props('song')).toMatchObject({ id: 's2' })
    expect(dialogText()).toContain(i18n.global.t('library.playNext'))
  })

  it('shows the Last.fm side even for a track the library does not have', async () => {
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
      { title: 'Obscurity', artist: 'Nobody', mbid: '' },
    ])
    stubSearch([])

    const { vm } = await openDialog()
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    expect(dialogText()).toContain('Obscurity')
    expect(rowTexts('.track__side--missing')).toHaveLength(1)
    expect(rowTexts('.track__side--found')).toHaveLength(0)
  })

  it('labels the two columns, so which side is which is not a guess', async () => {
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
      { title: 'Believe', artist: 'Cher', mbid: '' },
    ])
    stubSearch([makeSong('s1', { title: 'Believe', artist: 'Cher' })])

    const { wrapper, vm } = await openDialog()
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    const head = document.querySelector('.tracks-head')?.textContent ?? ''
    expect(head).toContain('Last.fm')
    expect(head).toContain(wrapper.vm.$t('lastfm.columnLibrary'))
  })

  it('creates the playlist with the matched song ids only', async () => {
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
      { title: 'Believe', artist: 'Cher', mbid: '' },
      { title: 'Nothing Here', artist: 'Nobody', mbid: '' },
    ])
    const search3 = vi.fn(async (query: string) =>
      query.startsWith('Cher')
        ? { songs: [makeSong('s1', { title: 'Believe', artist: 'Cher' })] }
        : { songs: [] },
    )
    const createPlaylist = vi.fn().mockResolvedValue(undefined)
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      search3,
      createPlaylist,
    } as unknown as SubsonicClient)

    const { vm } = await openDialog()
    vm.chartScope = 'global'
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()
    await (vm as unknown as { create: () => Promise<void> }).create()

    expect(createPlaylist).toHaveBeenCalledWith(expect.any(String), ['s1'])
  })

  it('sends the found tracks to the queue instead of saving a playlist', async () => {
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
      { title: 'Believe', artist: 'Cher', mbid: '' },
      { title: 'Nothing Here', artist: 'Nobody', mbid: '' },
    ])
    const search3 = vi.fn(async (query: string) =>
      query.startsWith('Cher')
        ? { songs: [makeSong('s1', { title: 'Believe', artist: 'Cher' })] }
        : { songs: [] },
    )
    const createPlaylist = vi.fn().mockResolvedValue(undefined)
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      search3,
      createPlaylist,
    } as unknown as SubsonicClient)
    const playSongList = vi.spyOn(usePlaybackStore(), 'playSongList').mockResolvedValue(undefined)

    const { vm } = await openDialog()
    vm.chartScope = 'global'
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()
    await (vm as unknown as { play: () => Promise<void> }).play()

    // Only the one the library has, and nothing was written as a playlist.
    expect(playSongList).toHaveBeenCalledWith(
      [expect.objectContaining({ id: 's1' })],
      0,
      false,
      false,
    )
    expect(createPlaylist).not.toHaveBeenCalled()
    expect(vm.visible).toBe(false)
  })

  it('appends the found tracks to the queue without replacing it', async () => {
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
      { title: 'Believe', artist: 'Cher', mbid: '' },
      { title: 'Nothing Here', artist: 'Nobody', mbid: '' },
    ])
    const search3 = vi.fn(async (query: string) =>
      query.startsWith('Cher')
        ? { songs: [makeSong('s1', { title: 'Believe', artist: 'Cher' })] }
        : { songs: [] },
    )
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      search3,
    } as unknown as SubsonicClient)
    const addToQueue = vi.spyOn(usePlaybackStore(), 'addToQueue').mockImplementation(() => {})

    const { vm } = await openDialog()
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()
    ;(vm as unknown as { appendQueue: () => void }).appendQueue()

    // Only the one the library has, and the queue is appended to rather
    // than replaced.
    expect(addToQueue).toHaveBeenCalledWith([expect.objectContaining({ id: 's1' })])
    expect(vm.visible).toBe(false)
  })

  it('offers genre suggestions but takes a tag that is not among them', async () => {
    const getTracks = vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([])
    stubSearch([])

    const { wrapper, vm } = await openDialog()
    vm.op = 'genre'
    await wrapper.vm.$nextTick()

    const combobox = wrapper.findComponent({ name: 'VCombobox' })
    expect(combobox.props('items')).toContain('Trance')
    // Last.fm has a tag for nearly anything, so the list must not be the
    // only thing that can be searched for.
    vm.genreTag = 'vaporwave'
    await (vm as unknown as { search: () => Promise<void> }).search()

    expect(getTracks).toHaveBeenCalledWith(expect.objectContaining({ tag: 'vaporwave' }))
  })

  it('survives the genre field being cleared', async () => {
    // v-combobox emits null when its field is cleared, and every trim()
    // downstream would throw on it.
    const { vm } = await openDialog()
    vm.op = 'genre'
    vm.genreTag = 'Trance'
    vm.genreTag = null

    expect(vm.tag).toBe('')
    expect(vm.canSearch).toBe(false)
  })

  it('sends the picked library song as the seed for a similar-tracks list', async () => {
    const getTracks = vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([])
    stubSearch([])

    const { vm } = await openDialog()
    vm.op = 'similar'
    vm.seedSong = makeSong('s1', { title: 'Roads', artist: 'Portishead' })
    await (vm as unknown as { search: () => Promise<void> }).search()

    expect(getTracks).toHaveBeenCalledWith(
      expect.objectContaining({ op: 'similar', artist: 'Portishead', track: 'Roads' }),
    )
  })

  it('cannot search for similar tracks until a seed song is picked', async () => {
    stubSearch([])
    const { vm } = await openDialog()
    vm.op = 'similar'

    expect(vm.canSearch).toBe(false)
    vm.seedSong = makeSong('s1', { title: 'Roads', artist: 'Portishead' })
    expect(vm.canSearch).toBe(true)
  })

  describe('an existing playlist of the same name', () => {
    /** Runs a search that finds two songs, with `playlists` already in the
     * store, and returns the dialog ready at the result step. */
    async function searchWithPlaylists(playlists: { id: string; name: string }[]) {
      vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
        { title: 'Believe', artist: 'Cher', mbid: '' },
        { title: 'Roads', artist: 'Portishead', mbid: '' },
      ])
      const search3 = vi.fn(async (query: string) =>
        query.startsWith('Cher')
          ? { songs: [makeSong('s1', { title: 'Believe', artist: 'Cher' })] }
          : { songs: [makeSong('s2', { title: 'Roads', artist: 'Portishead' })] },
      )
      const store = useLibraryStore()
      vi.spyOn(store, 'client').mockReturnValue({ search3 } as unknown as SubsonicClient)
      store.playlists = playlists as never

      const { wrapper, vm } = await openDialog()
      await (vm as unknown as { search: () => Promise<void> }).search()
      await flushPromises()
      return { wrapper, vm, store }
    }

    it('creates a new playlist when the name is not taken', async () => {
      const { vm, store } = await searchWithPlaylists([])
      const createPlaylist = vi.spyOn(store, 'createPlaylist').mockResolvedValue(undefined)

      vm.playlistName = 'Something New'
      await (vm as unknown as { create: () => Promise<void> }).create()

      expect(createPlaylist).toHaveBeenCalledWith('Something New', ['s1', 's2'])
    })

    it('offers the choice only once the name really is an existing one', async () => {
      const { vm } = await searchWithPlaylists([{ id: 'p1', name: 'Weekly Charts' }])

      vm.playlistName = 'Something New'
      expect(vm.existingPlaylist).toBeNull()

      vm.playlistName = 'Weekly Charts'
      expect((vm.existingPlaylist as { id: string }).id).toBe('p1')
    })

    it('matches the name regardless of case and padding', async () => {
      // Creating a second playlist differing only in case is never what
      // was meant, and reads as a duplicate in the list.
      const { vm } = await searchWithPlaylists([{ id: 'p1', name: 'Weekly Charts' }])

      vm.playlistName = '  weekly CHARTS '
      expect((vm.existingPlaylist as { id: string }).id).toBe('p1')
    })

    it('replaces the contents when asked to', async () => {
      const { vm, store } = await searchWithPlaylists([{ id: 'p1', name: 'Weekly Charts' }])
      const restore = vi.spyOn(store, 'restorePlaylistSongs').mockResolvedValue(undefined)

      vm.playlistName = 'Weekly Charts'
      vm.updateMode = 'replace'
      await (vm as unknown as { create: () => Promise<void> }).create()

      expect(restore).toHaveBeenCalledWith('p1', ['s1', 's2'])
    })

    it('adds only the songs the playlist does not already hold', async () => {
      // A chart overlaps heavily with the one imported last week; adding
      // it wholesale would duplicate every song already in there.
      const { vm, store } = await searchWithPlaylists([{ id: 'p1', name: 'Weekly Charts' }])
      vi.spyOn(store, 'fetchPlaylist').mockResolvedValue({
        id: 'p1',
        name: 'Weekly Charts',
        songs: [makeSong('s1')],
      } as never)
      const addTo = vi.spyOn(store, 'addToPlaylist').mockResolvedValue(undefined)

      vm.playlistName = 'Weekly Charts'
      vm.updateMode = 'append'
      await (vm as unknown as { create: () => Promise<void> }).create()

      expect(addTo).toHaveBeenCalledWith('p1', ['s2'])
    })

    it('writes nothing when the playlist already holds everything', async () => {
      const { vm, store } = await searchWithPlaylists([{ id: 'p1', name: 'Weekly Charts' }])
      vi.spyOn(store, 'fetchPlaylist').mockResolvedValue({
        id: 'p1',
        name: 'Weekly Charts',
        songs: [makeSong('s1'), makeSong('s2')],
      } as never)
      const addTo = vi.spyOn(store, 'addToPlaylist').mockResolvedValue(undefined)

      vm.playlistName = 'Weekly Charts'
      await (vm as unknown as { create: () => Promise<void> }).create()

      expect(addTo).not.toHaveBeenCalled()
    })

    it('defaults to adding rather than replacing', async () => {
      // The destructive one is never the default.
      const { vm } = await searchWithPlaylists([{ id: 'p1', name: 'Weekly Charts' }])
      expect(vm.updateMode).toBe('append')
    })

    it('says on the button what it is about to do', async () => {
      const { wrapper, vm } = await searchWithPlaylists([{ id: 'p1', name: 'Weekly Charts' }])

      vm.playlistName = 'Something New'
      expect(vm.createLabel).toBe(wrapper.vm.$t('common.create'))

      vm.playlistName = 'Weekly Charts'
      expect(vm.createLabel).toBe(wrapper.vm.$t('lastfm.appendAction'))

      vm.updateMode = 'replace'
      expect(vm.createLabel).toBe(wrapper.vm.$t('lastfm.replaceAction'))
    })

    it('offers the existing playlist names to pick from', async () => {
      const { vm } = await searchWithPlaylists([{ id: 'p1', name: 'Weekly Charts' }])
      expect(vm.playlistNames).toContain('Weekly Charts')
    })

    it('does not offer a playlist it cannot write to, such as a smart one', async () => {
      const { vm } = await searchWithPlaylists([
        { id: 'p1', name: 'Weekly Charts', readonly: true } as { id: string; name: string },
      ])

      vm.playlistName = 'Weekly Charts'
      expect(vm.existingPlaylist).toBeNull()
      expect(vm.playlistNames).not.toContain('Weekly Charts')
    })

    it('survives the name field being cleared', async () => {
      const { vm } = await searchWithPlaylists([{ id: 'p1', name: 'Weekly Charts' }])
      vm.playlistNameValue = null

      expect(vm.playlistName).toBe('')
      expect(vm.existingPlaylist).toBeNull()
    })
  })

  it('shows the backend reason for a failed lookup and stays on the form', async () => {
    const { ConnectApiError } = await import('@/services/connect/http')
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockRejectedValue(
      new ConnectApiError('failed', { detail: 'User not found' }),
    )
    stubSearch([])

    const { vm } = await openDialog()
    vm.op = 'mytop'
    vm.username = 'nobody'
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    expect(vm.error).toBe('User not found')
    expect(vm.step).toBe('form')
  })

  it("explains a key without Last.fm Pro in the user's language", async () => {
    const { ConnectApiError } = await import('@/services/connect/http')
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockRejectedValue(
      new ConnectApiError('failed', { detail: 'lastfm_pro_required' }),
    )
    stubSearch([])

    const { vm } = await openDialog()
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    expect(vm.error).toBe(i18n.global.t('lastfm.proRequired'))
  })

  it('says so when Last.fm returned nothing rather than opening an empty result', async () => {
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([])
    stubSearch([])

    const { vm } = await openDialog()
    vm.chartScope = 'global'
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    expect(vm.step).toBe('form')
    expect(vm.error).toBeTruthy()
  })

  it('stops searching when the dialog is closed mid-run', async () => {
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue(
      Array.from({ length: 30 }, (_, i) => ({ title: `T${i}`, artist: 'A', mbid: '' })),
    )
    const { vm } = await openDialog()
    const search3 = vi.fn(async () => {
      // Close the dialog as soon as the first lookup goes out.
      vm.visible = false
      return { songs: [] }
    })
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      search3,
    } as unknown as SubsonicClient)

    vm.chartScope = 'global'
    await (vm as unknown as { search: () => Promise<void> }).search()
    await flushPromises()

    expect(search3.mock.calls.length).toBeLessThan(30)
  })

  describe('choosing the service', () => {
    function mountDialog() {
      const wrapper = mount(PlaylistBuilderDialog, { global: globalOptions })
      const vm = wrapper.vm as unknown as Record<string, unknown> & {
        open: (s?: string) => void
        search: () => Promise<void>
      }
      return { wrapper, vm }
    }

    function providerButtons(): string[] {
      return rowTexts('[role="radio"]')
    }

    it('opens on Deezer the first time and asks it for the chart', async () => {
      const getTracks = vi.spyOn(deezerApi, 'getDeezerTracks').mockResolvedValue([
        {
          title: 'Dai Dai',
          artist: 'Shakira',
          mbid: '',
          album: '',
          coverArtUrl: '',
          duration: 0,
          deezerId: 0,
        },
      ])
      stubSearch([makeSong('s1', { title: 'Dai Dai', artist: 'Shakira' })])

      const { vm } = mountDialog()
      vm.open()
      await flushPromises()
      await vm.search()
      await flushPromises()

      expect(getTracks).toHaveBeenCalledWith(expect.objectContaining({ op: 'charts', genre: 0 }))
      expect(document.querySelector('.tracks-head')?.textContent).toContain('Deezer')
      expect(vm.playlistName).toBe(i18n.global.t('deezer.nameCharts'))
    })

    it('reopens on the service picked last time', async () => {
      stubSearch([])
      const first = mountDialog()
      first.vm.open()
      await flushPromises()
      first.vm.source = 'listenbrainz'
      await flushPromises()
      first.wrapper.unmount()

      const second = mountDialog()
      second.vm.open()
      await flushPromises()
      expect(second.vm.source).toBe('listenbrainz')
    })

    it('leaves Last.fm out, and off a remembered pick, without a key', async () => {
      useLastfmStore().configured = false
      localStorage.setItem('beacon.playlist-builder-provider', 'lastfm')
      stubSearch([])

      const { vm } = mountDialog()
      vm.open()
      await flushPromises()

      expect(providerButtons()).toEqual(['Deezer', 'ListenBrainz'])
      expect(vm.source).toBe('deezer')
    })

    it('drops a source the new service does not have, and keeps one it has', async () => {
      stubSearch([])
      const { vm } = mountDialog()
      vm.open('lastfm')
      await flushPromises()

      vm.op = 'artist'
      vm.source = 'deezer'
      await flushPromises()
      expect(vm.op).toBe('artist')

      vm.source = 'lastfm'
      vm.op = 'similar'
      await flushPromises()
      vm.source = 'deezer'
      await flushPromises()
      expect(vm.op).toBe('charts')
    })

    it('brings in the listening-history name of the service switched to', async () => {
      useListenbrainzStore().setUsername('lb-name')
      useLastfmStore().username = 'lf-name'
      stubSearch([])
      const { vm } = mountDialog()
      vm.open('lastfm')
      await flushPromises()
      expect(vm.username).toBe('lf-name')

      vm.source = 'listenbrainz'
      await flushPromises()
      expect(vm.username).toBe('lb-name')
    })

    it('sends the Deezer genre and names the playlist after it', async () => {
      vi.mocked(deezerApi.getDeezerGenres).mockResolvedValue([
        { id: 0, name: 'All' },
        { id: 116, name: 'Rap/Hip Hop' },
      ])
      const getTracks = vi.spyOn(deezerApi, 'getDeezerTracks').mockResolvedValue([
        {
          title: 'Song',
          artist: 'Someone',
          mbid: '',
          album: '',
          coverArtUrl: '',
          duration: 0,
          deezerId: 0,
        },
      ])
      stubSearch([makeSong('s1', { title: 'Song', artist: 'Someone' })])

      const { vm } = mountDialog()
      vm.open('deezer')
      await flushPromises()
      vm.deezerGenre = 116
      await vm.search()
      await flushPromises()

      expect(getTracks).toHaveBeenCalledWith(expect.objectContaining({ genre: 116 }))
      expect(vm.playlistName).toBe(
        i18n.global.t('deezer.nameGenreCharts', { genre: 'Rap/Hip Hop' }),
      )
    })

    it('names the service in a failure', async () => {
      vi.spyOn(deezerApi, 'getDeezerTracks').mockRejectedValue(new Error('offline'))
      stubSearch([])
      const { vm } = mountDialog()
      vm.open('deezer')
      await flushPromises()
      await vm.search()
      await flushPromises()

      expect(vm.error).toBe(i18n.global.t('builder.failed', { provider: 'Deezer' }))
    })
  })

  describe('Deezer radio and playlists', () => {
    const playlist = {
      id: 77,
      title: 'Deep House',
      owner: 'Deezer Editor',
      trackCount: 100,
      pictureUrl: '',
    }

    async function openDeezer() {
      const wrapper = mount(PlaylistBuilderDialog, { global: globalOptions })
      const vm = wrapper.vm as unknown as Record<string, unknown> & {
        open: (s?: string) => void
        search: () => Promise<void>
        onPlaylistSearch: (value: string) => void
        searchPlaylists: () => Promise<void>
      }
      vm.open('deezer')
      await flushPromises()
      return { wrapper, vm }
    }

    function dzTrack(title: string, artist: string) {
      return { title, artist, mbid: '', album: '', coverArtUrl: '', duration: 0, deezerId: 0 }
    }

    it('asks for an artist radio and names the playlist after it', async () => {
      const getTracks = vi
        .spyOn(deezerApi, 'getDeezerTracks')
        .mockResolvedValue([dzTrack('Chase', 'Giorgio Moroder')])
      stubSearch([makeSong('s1', { title: 'Chase', artist: 'Giorgio Moroder' })])

      const { vm } = await openDeezer()
      vm.op = 'radio'
      vm.artist = 'Daft Punk'
      await vm.search()
      await flushPromises()

      expect(getTracks).toHaveBeenCalledWith(
        expect.objectContaining({ op: 'radio', artist: 'Daft Punk' }),
      )
      expect(vm.playlistName).toBe(i18n.global.t('deezer.nameRadio', { artist: 'Daft Punk' }))
    })

    it('opens the playlist picker on the popular playlists', async () => {
      const search = vi.spyOn(deezerApi, 'searchDeezerPlaylists').mockResolvedValue([playlist])
      stubSearch([])

      const { vm } = await openDeezer()
      vm.op = 'playlist'
      await flushPromises()

      expect(search).toHaveBeenCalledWith('')
      expect(vm.playlistOptions).toEqual([playlist])
      // Nothing picked yet, so there is nothing to search with.
      expect(vm.canSearch).toBe(false)
    })

    it('picks the playlist behind a pasted link straight away', async () => {
      vi.spyOn(deezerApi, 'searchDeezerPlaylists').mockResolvedValue([playlist])
      stubSearch([])

      const { vm } = await openDeezer()
      vm.op = 'playlist'
      await flushPromises()
      vm.onPlaylistSearch('https://www.deezer.com/playlist/77')
      await vm.searchPlaylists()

      expect(vm.deezerPlaylist).toEqual(playlist)
    })

    it('does not pick the only result of a typed search on its own', async () => {
      vi.spyOn(deezerApi, 'searchDeezerPlaylists').mockResolvedValue([playlist])
      stubSearch([])

      const { vm } = await openDeezer()
      vm.op = 'playlist'
      await flushPromises()
      vm.onPlaylistSearch('deep house')
      await vm.searchPlaylists()

      expect(vm.deezerPlaylist).toBeNull()
    })

    it('fetches the picked playlist whole and names the result after it', async () => {
      vi.spyOn(deezerApi, 'searchDeezerPlaylists').mockResolvedValue([playlist])
      const getTracks = vi
        .spyOn(deezerApi, 'getDeezerTracks')
        .mockResolvedValue([dzTrack('Song', 'Someone')])
      stubSearch([makeSong('s1', { title: 'Song', artist: 'Someone' })])

      const { vm } = await openDeezer()
      vm.op = 'playlist'
      await flushPromises()
      // The track count belongs to the other sources - a playlist has none.
      expect(document.querySelector('.limit')).toBeNull()
      vm.deezerPlaylist = playlist
      await vm.search()
      await flushPromises()

      expect(getTracks).toHaveBeenCalledWith(
        expect.objectContaining({ op: 'playlist', playlist: 77 }),
      )
      expect(vm.playlistName).toBe('Deep House')
    })
  })

  describe('previews', () => {
    /** A result step with one track the library does not have. */
    async function resultWithMissingTrack(track: Record<string, unknown> = { deezerId: 42 }) {
      vi.spyOn(deezerApi, 'getDeezerTracks').mockResolvedValue([
        {
          title: 'Song',
          artist: 'Someone',
          mbid: '',
          album: 'An Album',
          coverArtUrl: '',
          duration: 0,
          deezerId: 0,
          ...track,
        },
      ])
      stubSearch([])
      const wrapper = mount(PlaylistBuilderDialog, { global: globalOptions })
      const vm = wrapper.vm as unknown as Record<string, unknown> & {
        open: (s?: string) => void
        search: () => Promise<void>
      }
      vm.open('deezer')
      await flushPromises()
      await vm.search()
      await flushPromises()
      return { wrapper, vm }
    }

    function previewButton(): HTMLButtonElement {
      return document.querySelector('.track__preview') as HTMLButtonElement
    }

    it('plays it the way an album preview plays, by its Deezer id', async () => {
      const find = vi.spyOn(deezerApi, 'findDeezerPreview').mockResolvedValue(42)
      const start = vi.spyOn(usePlaybackStore(), 'startTracksPreview').mockResolvedValue()
      await resultWithMissingTrack()

      previewButton().click()
      await flushPromises()

      expect(find).toHaveBeenCalledWith({ artist: 'Someone', title: 'Song', id: 42 })
      expect(start).toHaveBeenCalledWith([
        expect.objectContaining({ id: 'deezer:42', title: 'Song', artist: 'Someone' }),
      ])
    })

    it('looks a track from another service up by its name', async () => {
      const find = vi.spyOn(deezerApi, 'findDeezerPreview').mockResolvedValue(7)
      vi.spyOn(usePlaybackStore(), 'startTracksPreview').mockResolvedValue()
      await resultWithMissingTrack({ deezerId: undefined })

      previewButton().click()
      await flushPromises()

      expect(find).toHaveBeenCalledWith({ artist: 'Someone', title: 'Song', id: undefined })
    })

    it('stops its own preview on a second click', async () => {
      vi.spyOn(deezerApi, 'findDeezerPreview').mockResolvedValue(42)
      const playback = usePlaybackStore()
      vi.spyOn(playback, 'startTracksPreview').mockImplementation(async (songs) => {
        playback.preview = { songs, picks: [0], index: 0, resumeAt: 0, whole: false }
      })
      const end = vi.spyOn(playback, 'endPreview').mockImplementation(() => {})
      await resultWithMissingTrack()

      previewButton().click()
      await flushPromises()
      expect(end).not.toHaveBeenCalled()
      previewButton().click()
      await flushPromises()

      expect(end).toHaveBeenCalledTimes(1)
    })

    it('marks a track Deezer has no preview for, without playing anything', async () => {
      vi.spyOn(deezerApi, 'findDeezerPreview').mockResolvedValue(null)
      const start = vi.spyOn(usePlaybackStore(), 'startTracksPreview').mockResolvedValue()
      await resultWithMissingTrack()

      previewButton().click()
      await flushPromises()

      expect(start).not.toHaveBeenCalled()
      expect(previewButton().disabled).toBe(true)
    })

    it('is not offered while party guests would hear it', async () => {
      const party = usePartyStore()
      party.enabled = true
      party.hostedHere = true
      await resultWithMissingTrack()

      expect(previewButton().disabled).toBe(true)
    })
  })

  // The ListenBrainz half shares the matcher, the result step and the
  // playlist creation with Last.fm — these only pin what is genuinely
  // different: which backend is asked, and which sources are offered.
  describe('opened for ListenBrainz', () => {
    async function openWith(source: 'lastfm' | 'listenbrainz') {
      const wrapper = mount(PlaylistBuilderDialog, { global: globalOptions })
      const vm = wrapper.vm as unknown as Record<string, unknown> & {
        open: (s?: string) => void
      }
      vm.open(source)
      await flushPromises()
      return { wrapper, vm }
    }

    function lbTrack(title: string, artist: string) {
      return { title, artist, mbid: '', album: '', coverArtUrl: '', duration: 0 }
    }

    it('offers the ListenBrainz sources, not the Last.fm ones', async () => {
      stubSearch([])
      const { vm } = await openWith('listenbrainz')

      const values = (vm.sourceOptions as { value: string }[]).map((option) => option.value)
      expect(values).toEqual(['charts', 'genre', 'artist', 'mytop', 'recommended'])
    })

    it('asks ListenBrainz for the chart and labels the column with it', async () => {
      const getTracks = vi
        .spyOn(listenbrainzApi, 'getListenbrainzTracks')
        .mockResolvedValue([lbTrack('Believe', 'Cher')])
      stubSearch([makeSong('s1', { title: 'Believe', artist: 'Cher' })])

      const { vm } = await openWith('listenbrainz')
      await (vm as unknown as { search: () => Promise<void> }).search()
      await flushPromises()

      expect(getTracks).toHaveBeenCalledWith(
        expect.objectContaining({ op: 'charts', period: 'month' }),
      )
      const head = document.querySelector('.tracks-head')?.textContent ?? ''
      expect(head).toContain('ListenBrainz')
    })

    it('has no country picker — ListenBrainz has no per-country charts', async () => {
      stubSearch([])
      const { wrapper } = await openWith('listenbrainz')
      expect(wrapper.findComponent({ name: 'VAutocomplete' }).exists()).toBe(false)
    })

    it('sends the username and range for a listening history', async () => {
      const getTracks = vi.spyOn(listenbrainzApi, 'getListenbrainzTracks').mockResolvedValue([])
      stubSearch([])

      const { vm } = await openWith('listenbrainz')
      vm.op = 'mytop'
      vm.username = 'listener'
      vm.lbPeriod = 'year'
      await (vm as unknown as { search: () => Promise<void> }).search()

      expect(getTracks).toHaveBeenCalledWith(
        expect.objectContaining({ op: 'mytop', username: 'listener', period: 'year' }),
      )
    })

    it('sends the recommended op for the personalized feed', async () => {
      const getTracks = vi.spyOn(listenbrainzApi, 'getListenbrainzTracks').mockResolvedValue([])
      stubSearch([])

      const { vm } = await openWith('listenbrainz')
      vm.op = 'recommended'
      vm.username = 'listener'
      await (vm as unknown as { search: () => Promise<void> }).search()

      expect(getTracks).toHaveBeenCalledWith(
        expect.objectContaining({ op: 'recommended', username: 'listener' }),
      )
    })

    it('sends the tag for a ListenBrainz genre', async () => {
      const getTracks = vi.spyOn(listenbrainzApi, 'getListenbrainzTracks').mockResolvedValue([])
      stubSearch([])

      const { vm } = await openWith('listenbrainz')
      vm.op = 'genre'
      vm.genreTag = 'vaporwave'
      await (vm as unknown as { search: () => Promise<void> }).search()

      expect(getTracks).toHaveBeenCalledWith(
        expect.objectContaining({ op: 'genre', tag: 'vaporwave' }),
      )
    })
  })
  describe('AudioMuse', () => {
    type Vm = Record<string, unknown> & {
      open: (s?: string) => void
      search: () => Promise<void>
      create: () => Promise<void>
    }

    async function openAudioMuse(): Promise<Vm> {
      vi.spyOn(audiomuseApi, 'getAudioMuseStatus').mockResolvedValue({ available: true })
      vi.spyOn(audiomuseApi, 'getSonicMoods').mockResolvedValue(['happy', 'sad', 'unnamed'])
      vi.spyOn(audiomuseApi, 'getSonicThemes').mockResolvedValue(['onTheRoad'])
      await useAudioMuseStore().ensure()
      const wrapper = mount(PlaylistBuilderDialog, { global: globalOptions })
      const vm = wrapper.vm as unknown as Vm
      vm.open('audiomuse')
      await flushPromises()
      return vm
    }

    const roads = makeSong('a', { title: 'Roads', artist: 'Portishead' })
    const teardrop = makeSong('b', { title: 'Teardrop', artist: 'Massive Attack' })
    const angel = makeSong('c', { title: 'Angel', artist: 'Massive Attack' })

    it('is only offered while AudioMuse answers', async () => {
      const wrapper = mount(PlaylistBuilderDialog, { global: globalOptions })
      const vm = wrapper.vm as unknown as Vm
      vm.open('audiomuse')
      await flushPromises()

      expect(rowTexts('[role="radio"]')).not.toContain('AudioMuse')
      expect(vm.source).toBe('deezer')
    })

    it('offers only the moods it has a name for', async () => {
      const vm = await openAudioMuse()

      expect(vm.op).toBe('mood')
      expect((vm.moodItems as { value: string }[]).map((item) => item.value)).toEqual([
        'happy',
        'sad',
      ])
    })

    it('saves the songs AudioMuse picked without matching them', async () => {
      const mood = vi.spyOn(audiomuseApi, 'sonicMood').mockResolvedValue([roads, teardrop])
      const { search3, createPlaylist } = stubSearch([])
      const vm = await openAudioMuse()
      vm.sonicMood = 'happy'
      vm.limit = 30
      await vm.search()
      await vm.create()

      expect(mood).toHaveBeenCalledWith('happy', 30)
      expect(search3).not.toHaveBeenCalled()
      expect(createPlaylist).toHaveBeenCalledWith(
        i18n.global.t('builder.nameMood', { mood: i18n.global.t('home.moods.happy') }),
        ['a', 'b'],
      )
    })

    it('walks a path from the first song to the second, start included', async () => {
      const path = vi.spyOn(audiomuseApi, 'sonicPath').mockResolvedValue([teardrop, angel])
      const { createPlaylist } = stubSearch([])
      const vm = await openAudioMuse()
      vm.op = 'path'
      vm.seedSong = roads
      vm.pathEnd = roads
      expect(vm.canSearch).toBe(false)
      vm.pathEnd = angel
      expect(vm.canSearch).toBe(true)
      vm.limit = 150
      await vm.search()
      await vm.create()

      expect(path).toHaveBeenCalledWith('a', 'c', 150)
      expect(createPlaylist).toHaveBeenCalledWith(expect.any(String), ['a', 'b', 'c'])
    })

    it('starts a discovery mix with its seed and keeps the seed out of the mix', async () => {
      const mix = vi.spyOn(audiomuseApi, 'sonicMix').mockResolvedValue([teardrop])
      const { createPlaylist } = stubSearch([])
      const vm = await openAudioMuse()
      vm.op = 'discovery'
      vm.seedSong = roads
      vm.limit = 20
      await vm.search()
      await vm.create()

      expect(mix).toHaveBeenCalledWith({
        method: 'discovery',
        add: [{ id: 'a' }],
        n: 19,
        exclude: ['a'],
      })
      expect(createPlaylist).toHaveBeenCalledWith(expect.any(String), ['a', 'b'])
    })

    it('blends a few of the most played songs for "Sounds like you"', async () => {
      const mix = vi.spyOn(audiomuseApi, 'sonicMix').mockResolvedValue([angel])
      stubSearch([])
      const library = useLibraryStore()
      library.allSongs = Array.from({ length: 8 }, (_, i) =>
        makeSong(`p${i}`, { albumId: `a${i}`, playCount: 10 + i }),
      )
      const vm = await openAudioMuse()
      vm.op = 'soundsLikeYou'
      expect(vm.canSearch).toBe(true)
      await vm.search()

      const request = mix.mock.calls[0]![0]
      expect(request.method).toBe('blend')
      expect(request.add).toHaveLength(5)
      expect(request.add.every((item) => item.id.startsWith('p'))).toBe(true)
    })

    it('cannot blend without any played songs', async () => {
      stubSearch([])
      const vm = await openAudioMuse()
      vm.op = 'soundsLikeYou'

      expect(vm.canSearch).toBe(false)
    })
  })
})
