import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useLibraryStore } from '@/stores/library'
import { useLibraryFoldersStore } from '@/stores/libraryFolders'
import type { Album, Artist, Song } from '@/types/library'
import type { ChartItem, ChartKind } from '@/components/stats/StatsCharts.vue'
import * as playHistory from '@/services/connect/playHistory'
import { useAuthStore } from '@/stores/auth'
import { useLastfmStore } from '@/stores/lastfm'
import { useListenbrainzStore } from '@/stores/listenbrainz'
import { usePlaybackStore } from '@/stores/playback'
import { emitter } from '@/emitter'
import { makeSong } from '@/stores/__tests__/fixtures'
import StatsView from '../StatsView.vue'

const vuetify = createVuetify({ components, directives })

/** The computed rankings and totals these tests read. Everything on this
 * view is derived from libraryStore.allSongs — there is no local state. */
interface StatsVm {
  readonly totalSongs: number
  readonly totalArtists: number
  readonly totalAlbums: number
  readonly totalGenres: number
  readonly libraryDuration: number
  readonly totalPlays: number
  readonly listeningTime: number
  readonly topSongs: ChartItem[]
  readonly topArtists: ChartItem[]
  readonly topAlbums: ChartItem[]
  readonly topGenres: ChartItem[]
  readonly formatBreakdown: ChartItem[]
  readonly decadeBreakdown: ChartItem[]
  readonly qualityBreakdown: ChartItem[]
  readonly storageBytes: number
  readonly playedCount: number
  readonly ratings: { count: number; average: number }
  formatBigDuration(totalSeconds: number): string
  formatShare(part: number, whole: number): string
}

vi.mock('@/services/connect/playHistory', () => ({
  recordListen: vi.fn(),
  getPlayHistorySummary: vi.fn(),
  getPlayHistoryCharts: vi.fn(),
  getPlayHistoryPlays: vi.fn(),
  getPlayHistoryAccounts: vi.fn(),
  saveMilestones: vi.fn(),
  getImportStatus: vi.fn(),
  startImport: vi.fn(),
  uploadListenbrainzExport: vi.fn(),
}))

function summary(
  over: Partial<playHistory.PlayHistorySummary> = {},
): playHistory.PlayHistorySummary {
  return {
    available: true,
    total: 0,
    timestamps: [],
    live_since: null,
    recent_plays: {},
    top: { songs: [], artists: [], albums: [], genres: [] },
    milestones: { plays: 0, hours: 0, streak: 0 },
    ...over,
  }
}

function charts(
  period: playHistory.PlayHistoryPeriod = 'week',
  over: Partial<playHistory.PlayHistoryCharts> = {},
): playHistory.PlayHistoryCharts {
  return {
    period,
    total: 0,
    top: { songs: [], artists: [], albums: [], genres: [] },
    ...over,
  }
}

const STUBS = {
  StatsHero: true,
  StatsCharts: true,
  StatsYear: true,
  StatsDay: true,
  StatsCollection: true,
  StatsMoment: true,
  PageLoader: true,
}

function mountView(
  songs: Song[],
  artists: Artist[] = [],
  stubs: Record<string, boolean | object> = STUBS,
): VueWrapper {
  const store = useLibraryStore()
  // created() kicks all three off; the tests supply the state directly.
  store.fetchAllSongs = vi.fn()
  store.allSongsLoaded = true
  store.fetchStarred = vi.fn()
  store.fetchArtists = vi.fn()
  store.fetchAlbums = vi.fn()
  store.allSongs = songs
  store.artists = artists
  return mount(StatsView, { global: { plugins: [vuetify, i18n], stubs } })
}

function mountStats(songs: Song[], artists: Artist[] = []): StatsVm {
  return mountView(songs, artists).vm as unknown as StatsVm
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  vi.mocked(playHistory.getPlayHistorySummary).mockResolvedValue(summary())
  vi.mocked(playHistory.getPlayHistoryCharts).mockResolvedValue(charts())
  vi.mocked(playHistory.getPlayHistoryAccounts).mockResolvedValue([])
  vi.mocked(playHistory.getImportStatus).mockResolvedValue({ status: 'done' })
  vi.mocked(playHistory.saveMilestones).mockResolvedValue({})
  vi.mocked(playHistory.getPlayHistoryPlays).mockResolvedValue({ items: [], more: false })
  useLastfmStore().configured = true
})

describe('StatsView with several libraries', () => {
  it('counts the collection in the chosen libraries, the plays in all of them', () => {
    const folders = useLibraryFoldersStore()
    folders.setFolders([
      { id: '1', name: 'Official' },
      { id: '2', name: 'Live' },
    ])
    folders.adopt(['2'])
    useLibraryStore().folderMembership = [
      { id: '1', albumIds: ['al-official'], artistIds: [] },
      { id: '2', albumIds: ['al-live'], artistIds: [] },
    ]
    const vm = mountStats([
      makeSong('o', { albumId: 'al-official', playCount: 5, duration: 100, size: 10 }),
      makeSong('l', { albumId: 'al-live', playCount: 2, duration: 60, size: 4 }),
    ])

    expect(vm.totalSongs).toBe(1)
    expect(vm.libraryDuration).toBe(60)
    expect(vm.storageBytes).toBe(4)
    expect(vm.totalPlays).toBe(7)
  })
})

describe('StatsView rankings', () => {
  it('sums plays across every song of the same artist', () => {
    const vm = mountStats([
      makeSong('1', { artistId: 'a', artist: 'A', playCount: 3 }),
      makeSong('2', { artistId: 'a', artist: 'A', playCount: 4 }),
      makeSong('3', { artistId: 'b', artist: 'B', playCount: 5 }),
    ])

    // A totals 7 and must outrank B's single 5 — a ranking that compared
    // per-song counts would put B first.
    expect(vm.topArtists.map((i) => [i.label, i.value])).toEqual([
      ['A', 7],
      ['B', 5],
    ])
  })

  it('leaves out songs with no grouping key instead of making a null bucket', () => {
    const vm = mountStats([
      makeSong('1', { artistId: '', artist: '', playCount: 9 }),
      makeSong('2', { artistId: 'a', artist: 'A', playCount: 1 }),
    ])

    expect(vm.topArtists).toHaveLength(1)
    expect(vm.topArtists[0]?.label).toBe('A')
  })

  it('leaves out groups nobody ever played', () => {
    const vm = mountStats([
      makeSong('1', { artistId: 'a', artist: 'A', playCount: 0 }),
      makeSong('2', { artistId: 'b', artist: 'B', playCount: 2 }),
    ])

    // A never-played artist is not a "top" artist with value 0; the list
    // should simply be shorter.
    expect(vm.topArtists.map((i) => i.label)).toEqual(['B'])
  })

  it('ranks songs by their own play count and links to the album', () => {
    const vm = mountStats([
      makeSong('quiet', { playCount: 0 }),
      makeSong('loud', { playCount: 12, albumId: 'alb-9' }),
    ])

    expect(vm.topSongs).toHaveLength(1)
    expect(vm.topSongs[0]?.id).toBe('loud')
    // There is no standalone song page in this app.
    expect(vm.topSongs[0]?.to).toBe('/albums/alb-9')
  })

  it('escapes a genre name in the link it builds', () => {
    const vm = mountStats([makeSong('1', { genre: 'Drum & Bass/Jungle', playCount: 4 })])

    // An unescaped name would produce a path segment with a stray slash,
    // routing to /genres/Drum & Bass/Jungle instead of the genre.
    expect(vm.topGenres[0]?.to).toBe('/genres/Drum%20%26%20Bass%2FJungle')
  })
})

describe('StatsView artist artwork', () => {
  const artist = (id: string, over: Partial<Artist> = {}): Artist =>
    ({ id, name: id, coverArtId: `cover-${id}`, imageUrl: null, ...over }) as Artist

  it('takes artist art from the artist, not from one of their albums', () => {
    const vm = mountStats(
      [makeSong('1', { artistId: 'a', artist: 'A', playCount: 2, coverArtId: 'album-cover' })],
      [artist('a')],
    )

    // A song's cover is its *album's* art — showing that next to an
    // artist's name would be misleading.
    expect(vm.topArtists[0]?.coverArtId).toBe('cover-a')
  })

  it('names the artist, not the full credit of a song with features', () => {
    const songs = [
      makeSong('1', { artistId: 'a', artist: 'A, B & C', playCount: 2 }),
      makeSong('2', { artistId: 'a', artist: 'A', playCount: 1 }),
    ]
    const vm = mountStats(songs, [artist('a', { name: 'A' })])

    expect(vm.topArtists[0]?.label).toBe('A')
  })

  it('uses null, not undefined, while the artist list is still loading', () => {
    const vm = mountStats([makeSong('1', { artistId: 'a', artist: 'A', playCount: 2 })], [])

    // null keeps the chart's art column reserved; undefined would drop
    // it and make the whole row reflow once artists arrive.
    expect(vm.topArtists[0]?.coverArtId).toBeNull()
    expect(vm.topArtists[0]?.imageUrl).toBeNull()
  })

  it('carries album art on albums but not on genres', () => {
    const vm = mountStats([
      makeSong('1', {
        albumId: 'alb',
        album: 'Alb',
        genre: 'Rock',
        playCount: 3,
        coverArtId: 'c1',
      }),
    ])

    expect(vm.topAlbums[0]?.coverArtId).toBe('c1')
    // A genre has no artwork of its own to show.
    expect(vm.topGenres[0]?.coverArtId).toBeUndefined()
  })
})

describe('StatsView record label', () => {
  type LabelVm = { recordLabel: string | null }

  it('plays the song that is on', async () => {
    const wrapper = mountView([])
    usePlaybackStore().setQueue([makeSong('1', { coverArtId: 'on-now' })], 0)
    await flushPromises()

    expect((wrapper.vm as unknown as LabelVm).recordLabel).toContain('on-now')
  })

  it('has nothing of its own with nothing on', () => {
    expect((mountStats([]) as unknown as LabelVm).recordLabel).toBeNull()
  })

  it("keeps away from another account's page", async () => {
    const wrapper = mountView([])
    usePlaybackStore().setQueue([makeSong('1', { coverArtId: 'on-now' })], 0)
    await wrapper.setData({ viewedAccount: 'bob' })

    expect((wrapper.vm as unknown as LabelVm).recordLabel).toBeNull()
  })
})

describe('StatsView genre crate', () => {
  it('stands the number one genre on its records, the most played in front', () => {
    const vm = mountStats([
      makeSong('1', { genre: 'Rock', coverArtId: 'quiet', playCount: 1 }),
      makeSong('2', { genre: 'Rock', coverArtId: 'loud', playCount: 9 }),
      makeSong('3', { genre: 'Rock', coverArtId: 'quiet', playCount: 1 }),
      makeSong('4', { genre: 'Jazz', coverArtId: 'other', playCount: 2 }),
    ]) as StatsVm & { charts: Record<ChartKind, ChartItem[]> }

    expect(vm.charts.genres[0]?.covers).toEqual(['loud', 'quiet'])
    expect(vm.charts.genres[1]?.covers).toBeUndefined()
  })
})

describe('StatsView chart period', () => {
  type PeriodVm = {
    chartPeriod: playHistory.PlayHistoryPeriod
    periodAvailable: boolean
    periodLoading: boolean
    charts: Record<ChartKind, ChartItem[]>
  }

  function admin(accounts: string[]): void {
    const auth = useAuthStore()
    auth.username = 'me'
    auth.isAdmin = true
    vi.mocked(playHistory.getPlayHistoryAccounts).mockResolvedValue(accounts)
  }

  it('keeps the all-time charts from the media server until a window is picked', async () => {
    const wrapper = mountView([makeSong('1', { albumId: 'alb', playCount: 3 })])
    await flushPromises()

    const vm = wrapper.vm as unknown as PeriodVm
    expect(vm.chartPeriod).toBe('all_time')
    expect(vm.charts.songs[0]?.value).toBe(3)
    expect(playHistory.getPlayHistoryCharts).not.toHaveBeenCalled()
  })

  it('reads the chosen window from the log instead', async () => {
    const line = {
      id: 'x',
      value: 4,
      label: 'Song',
      sublabel: 'Artist',
      album_id: 'alb',
      cover_art_id: 'c',
    }
    vi.mocked(playHistory.getPlayHistoryCharts).mockResolvedValue(
      charts('week', { total: 4, top: { ...charts().top, songs: [line] } }),
    )
    const wrapper = mountView([makeSong('1', { playCount: 99 })])
    await wrapper.setData({ chartPeriod: 'week' })
    await flushPromises()

    expect(playHistory.getPlayHistoryCharts).toHaveBeenCalledWith('week', undefined)
    const vm = wrapper.vm as unknown as PeriodVm
    expect(vm.charts.songs[0]).toMatchObject({
      label: 'Song',
      to: '/albums/alb',
      coverArtId: 'c',
      value: 4,
    })
  })

  it('hands a log line what the library has under it, for its right-click menu', async () => {
    const song = makeSong('1', { title: 'Song', artist: 'Artist', album: 'Record', albumId: 'alb' })
    const top = {
      ...charts().top,
      songs: [
        {
          id: 'x',
          value: 4,
          label: 'Song',
          sublabel: 'Artist',
          album_id: 'alb',
          cover_art_id: 'c',
        },
        { id: 'y', value: 2, label: 'Elsewhere', sublabel: 'Nobody' },
      ],
      albums: [
        {
          id: 'z',
          value: 4,
          label: 'Record',
          sublabel: 'Artist',
          album_id: 'alb',
          cover_art_id: 'c',
        },
      ],
    }
    vi.mocked(playHistory.getPlayHistoryCharts).mockResolvedValue(charts('week', { total: 6, top }))
    const wrapper = mountView([song])
    useLibraryStore().albums = [{ id: 'alb', name: 'Record' } as Album]
    await wrapper.setData({ chartPeriod: 'week' })
    await flushPromises()

    const vm = wrapper.vm as unknown as PeriodVm
    expect(vm.charts.songs[0]?.song?.id).toBe(song.id)
    expect(vm.charts.songs[1]?.song).toBeUndefined()
    expect(vm.charts.albums[0]?.album?.id).toBe('alb')
  })

  it("asks for the viewed account's own log", async () => {
    admin(['bob'])
    const wrapper = mountView([])
    await flushPromises()
    await wrapper.setData({ viewedAccount: 'bob' })
    await wrapper.setData({ chartPeriod: 'month' })
    await flushPromises()

    expect(playHistory.getPlayHistoryCharts).toHaveBeenCalledWith('month', 'bob')
  })

  it('marks the panel as loading and keeps it empty until the answer is in', async () => {
    let answer: (value: playHistory.PlayHistoryCharts) => void = () => {}
    vi.mocked(playHistory.getPlayHistoryCharts).mockReturnValue(
      new Promise((resolve) => (answer = resolve)),
    )
    const wrapper = mountView([makeSong('1', { playCount: 2 })])
    await wrapper.setData({ chartPeriod: 'week' })

    const vm = wrapper.vm as unknown as PeriodVm
    expect(vm.periodLoading).toBe(true)
    expect(vm.charts.songs).toEqual([])

    answer(
      charts('week', {
        top: {
          ...charts().top,
          songs: [{ id: 'x', value: 1, label: 'Loaded' }],
        },
      }),
    )
    await flushPromises()

    expect(vm.periodLoading).toBe(false)
    expect(vm.charts.songs[0]?.label).toBe('Loaded')
  })

  it('drops a late answer for a window no longer chosen', async () => {
    let answer: (value: playHistory.PlayHistoryCharts) => void = () => {}
    vi.mocked(playHistory.getPlayHistoryCharts).mockReturnValue(
      new Promise((resolve) => (answer = resolve)),
    )
    const wrapper = mountView([makeSong('1', { albumId: 'alb', playCount: 2 })])
    await wrapper.setData({ chartPeriod: 'week' })
    await wrapper.setData({ chartPeriod: 'all_time' })

    answer(
      charts('week', {
        top: { ...charts().top, songs: [{ id: 'late', value: 9, label: 'Late' }] },
      }),
    )
    await flushPromises()

    const vm = wrapper.vm as unknown as PeriodVm
    expect(vm.charts.songs[0]?.id).not.toBe('late')
  })

  it('offers the picker only once the log has plays in it', async () => {
    vi.mocked(playHistory.getPlayHistorySummary).mockResolvedValue(summary({ total: 0 }))
    const empty = mountView([])
    await flushPromises()
    expect((empty.vm as unknown as PeriodVm).periodAvailable).toBe(false)

    vi.mocked(playHistory.getPlayHistorySummary).mockResolvedValue(summary({ total: 5 }))
    const populated = mountView([])
    await flushPromises()
    expect((populated.vm as unknown as PeriodVm).periodAvailable).toBe(true)
  })
})

describe('StatsView day of the listening year', () => {
  type DayVm = {
    selectedDay: Date | null
    dayLoading: boolean
    dayPlays: import('@/components/stats/StatsDay.vue').DayPlay[]
  }

  function play(over: Partial<playHistory.PlayHistoryPlay> = {}): playHistory.PlayHistoryPlay {
    return {
      id: 'p1',
      ts: new Date(2026, 10, 8, 21, 15).getTime() / 1000,
      source: 'beacon',
      song_id: '',
      title: 'Song',
      artist: 'Artist',
      artist_id: '',
      album: '',
      album_id: '',
      cover_art_id: '',
      genre: '',
      duration: 0,
      ...over,
    }
  }

  it("asks for the clicked day's plays from local midnight to midnight", async () => {
    vi.mocked(playHistory.getPlayHistoryPlays).mockResolvedValue({ items: [], more: false })
    const wrapper = mountView([])
    await wrapper.setData({ selectedDay: new Date(2026, 10, 8) })
    await flushPromises()

    expect(playHistory.getPlayHistoryPlays).toHaveBeenCalledWith(
      new Date(2026, 10, 8).getTime() / 1000,
      new Date(2026, 10, 9).getTime() / 1000,
      undefined,
    )
  })

  it('fills an imported play in from the library', async () => {
    const song = makeSong('lib', {
      title: 'Song',
      artist: 'Artist',
      album: 'Record',
      albumId: 'alb',
      coverArtId: 'cov',
      duration: 200,
    })
    vi.mocked(playHistory.getPlayHistoryPlays).mockResolvedValue({
      items: [play({ source: 'lastfm' }), play({ id: 'p2', title: 'Unknown', artist: 'Nobody' })],
      more: false,
    })
    const wrapper = mountView([song])
    await wrapper.setData({ selectedDay: new Date(2026, 10, 8) })
    await flushPromises()

    const [found, missing] = (wrapper.vm as unknown as DayVm).dayPlays
    expect(found).toMatchObject({
      albumId: 'alb',
      coverArtId: 'cov',
      album: 'Record',
      duration: 200,
      source: 'lastfm',
    })
    expect(found?.song?.id).toBe('lib')
    expect(missing?.song).toBeUndefined()
    expect(missing?.albumId).toBeUndefined()
  })

  it('drops a late answer for a day no longer chosen', async () => {
    let answer: (value: playHistory.PlayHistoryPlays) => void = () => {}
    vi.mocked(playHistory.getPlayHistoryPlays).mockReturnValueOnce(
      new Promise((resolve) => (answer = resolve)),
    )
    vi.mocked(playHistory.getPlayHistoryPlays).mockResolvedValue({ items: [], more: false })
    const wrapper = mountView([])
    await wrapper.setData({ selectedDay: new Date(2026, 10, 8) })
    await wrapper.setData({ selectedDay: new Date(2026, 10, 9) })
    await flushPromises()

    answer({ items: [play()], more: false })
    await flushPromises()

    const vm = wrapper.vm as unknown as DayVm
    expect(vm.dayPlays).toEqual([])
    expect(vm.dayLoading).toBe(false)
  })

  it("lists today's plays without a click", async () => {
    vi.mocked(playHistory.getPlayHistoryPlays).mockResolvedValue({ items: [], more: false })
    const wrapper = mountView([])
    await flushPromises()

    const today = new Date()
    const midnight = new Date(today.getFullYear(), today.getMonth(), today.getDate())
    expect((wrapper.vm as unknown as DayVm).selectedDay).toEqual(midnight)
    expect(playHistory.getPlayHistoryPlays).toHaveBeenCalledWith(
      midnight.getTime() / 1000,
      expect.any(Number),
      undefined,
    )
  })

  it('goes back to today when another account is picked', async () => {
    const auth = useAuthStore()
    auth.username = 'me'
    auth.isAdmin = true
    vi.mocked(playHistory.getPlayHistoryAccounts).mockResolvedValue(['bob'])
    vi.mocked(playHistory.getPlayHistoryPlays).mockResolvedValue({ items: [], more: false })
    const wrapper = mountView([])
    await flushPromises()
    await wrapper.setData({ selectedDay: new Date(2020, 10, 8) })
    await wrapper.setData({ viewedAccount: 'bob' })
    await flushPromises()

    const today = new Date()
    expect((wrapper.vm as unknown as DayVm).selectedDay).toEqual(
      new Date(today.getFullYear(), today.getMonth(), today.getDate()),
    )
    expect(playHistory.getPlayHistoryPlays).toHaveBeenLastCalledWith(
      expect.any(Number),
      expect.any(Number),
      'bob',
    )
  })
})

describe('StatsView library composition', () => {
  it('folds formats together case-insensitively', () => {
    const vm = mountStats([
      makeSong('1', { format: 'flac' }),
      makeSong('2', { format: 'FLAC' }),
      makeSong('3', { format: 'mp3' }),
    ])

    expect(vm.formatBreakdown.map((i) => [i.label, i.value])).toEqual([
      ['FLAC', 2],
      ['MP3', 1],
    ])
  })

  it('labels an untagged format rather than dropping the song', () => {
    const vm = mountStats([makeSong('1', { format: '' })])

    expect(vm.formatBreakdown[0]?.label).toBe('—')
    expect(vm.formatBreakdown[0]?.valueLabel).toBe('100%')
  })

  it('groups years into decades', () => {
    const vm = mountStats([
      makeSong('1', { year: 1999 }),
      makeSong('2', { year: 1990 }),
      makeSong('3', { year: 2000 }),
    ])

    const byLabel = vm.decadeBreakdown.map((i) => [i.id, i.value])
    // 1999 belongs to the 1990s, 2000 starts the next one.
    expect(byLabel).toEqual([
      ['1990', 2],
      ['2000', 1],
    ])
  })

  it('omits untagged years instead of inventing an unknown decade', () => {
    const vm = mountStats([makeSong('1', { year: 1985 }), makeSong('2', { year: 0 })])

    // A bucket sized by tagging gaps would say nothing about the music.
    expect(vm.decadeBreakdown).toHaveLength(1)
    expect(vm.decadeBreakdown[0]?.id).toBe('1980')
  })

  it('reports percentages against the whole library, not just the ranked rows', () => {
    const vm = mountStats([
      makeSong('1', { format: 'flac' }),
      makeSong('2', { format: 'flac' }),
      makeSong('3', { format: 'mp3' }),
      makeSong('4', { format: 'aac' }),
    ])

    expect(vm.formatBreakdown[0]?.valueLabel).toBe('50%')
  })

  it('survives an empty library without dividing by zero', () => {
    const vm = mountStats([])

    expect(vm.formatBreakdown).toEqual([])
    expect(vm.decadeBreakdown).toEqual([])
    expect(vm.totalSongs).toBe(0)
    expect(vm.listeningTime).toBe(0)
  })
})

describe('StatsView totals', () => {
  it('counts distinct artists, albums and genres', () => {
    const vm = mountStats([
      makeSong('1', { artistId: 'a', albumId: 'x', genre: 'Rock' }),
      makeSong('2', { artistId: 'a', albumId: 'y', genre: 'Rock' }),
      makeSong('3', { artistId: 'b', albumId: 'y', genre: 'Jazz' }),
    ])

    expect(vm.totalArtists).toBe(2)
    expect(vm.totalAlbums).toBe(2)
    expect(vm.totalGenres).toBe(2)
  })

  it('does not count a missing id or genre as its own entry', () => {
    const vm = mountStats([
      makeSong('1', { artistId: 'a', genre: 'Rock' }),
      makeSong('2', { artistId: '', genre: null }),
    ])

    expect(vm.totalArtists).toBe(1)
    expect(vm.totalGenres).toBe(1)
  })

  it('estimates listening time as duration times plays', () => {
    const vm = mountStats([
      makeSong('1', { duration: 100, playCount: 3 }),
      makeSong('2', { duration: 50, playCount: 2 }),
    ])

    expect(vm.listeningTime).toBe(400)
    // Shelf length is the plain sum, unaffected by how often it was played.
    expect(vm.libraryDuration).toBe(150)
    expect(vm.totalPlays).toBe(5)
  })

  it('treats fields a server left out as zero rather than producing NaN', () => {
    // Not every backend fills every field; the view guards each sum with
    // `|| 0` and this is what that guard is for.
    const partial = { ...makeSong('1'), duration: undefined, playCount: undefined }
    const vm = mountStats([
      partial as unknown as Song,
      makeSong('2', { duration: 60, playCount: 1 }),
    ])

    expect(vm.libraryDuration).toBe(60)
    expect(vm.totalPlays).toBe(1)
    expect(vm.listeningTime).toBe(60)
  })
})

describe('StatsView duration wording', () => {
  it('switches unit as the total grows', () => {
    const vm = mountStats([])

    const minutes = vm.formatBigDuration(90 * 60)
    const hours = vm.formatBigDuration(5 * 3600)
    const days = vm.formatBigDuration(50 * 3600)

    // Each step has to actually change wording — an always-minutes label
    // would read "3000 minutes" for two days of music.
    expect(minutes).not.toBe(hours)
    expect(hours).not.toBe(days)
    expect(days).toContain('2')
  })

  it('switches to days at the first full day, not the second', () => {
    const vm = mountStats([])

    // Compared against the rendered message rather than a substring: an
    // off-by-one at this boundary falls through to the hours wording,
    // which for 25h reads "1h 0m" and still contains a "1".
    expect(vm.formatBigDuration(25 * 3600)).toBe(i18n.global.t('stats.days', { days: 1, hours: 1 }))
    expect(vm.formatBigDuration(23 * 3600)).toBe(
      i18n.global.t('stats.hours', { hours: 23, minutes: 0 }),
    )
  })

  it('rounds down to whole minutes rather than showing seconds', () => {
    const vm = mountStats([])

    expect(vm.formatBigDuration(59)).toContain('0')
    expect(vm.formatBigDuration(119)).toContain('1')
  })
})

describe('StatsView audio quality', () => {
  const quality = (vm: StatsVm) =>
    Object.fromEntries(vm.qualityBreakdown.map((i) => [i.id, i.value]))

  it('splits lossless into CD and Hi-Res by bit depth and sample rate', () => {
    const vm = mountStats([
      makeSong('cd', { format: 'flac', bitDepth: 16, sampleRate: 44100 }),
      makeSong('deep', { format: 'flac', bitDepth: 24, sampleRate: 44100 }),
      makeSong('fast', { format: 'flac', bitDepth: 16, sampleRate: 96000 }),
      // 48 kHz is DVD/studio standard, not Hi-Res on its own.
      makeSong('dvd', { format: 'flac', bitDepth: 16, sampleRate: 48000 }),
      makeSong('mp3', { format: 'mp3', bitRate: 320 }),
    ])

    expect(quality(vm)).toEqual({ lossless: 2, hires: 2, lossy: 1 })
  })

  it('tells ALAC from AAC inside .m4a by bitrate', () => {
    const vm = mountStats([
      makeSong('aac', { format: 'm4a', bitRate: 256 }),
      makeSong('alac', { format: 'm4a', bitRate: 900 }),
    ])

    expect(quality(vm)).toEqual({ lossy: 1, lossless: 1 })
  })

  it('counts DSD as Hi-Res and leaves out songs with no format', () => {
    const vm = mountStats([makeSong('dsd', { format: 'dsf' }), makeSong('x', { format: null })])

    expect(quality(vm)).toEqual({ hires: 1 })
  })
})

describe('StatsView listening facts', () => {
  it('reports how much of the library was ever played', () => {
    const vm = mountStats([
      makeSong('1', { playCount: 5 }),
      makeSong('2', { playCount: 0 }),
      makeSong('3', { playCount: 0 }),
      makeSong('4', { playCount: 1 }),
    ])

    // Songs, not plays: five plays of one song still count once.
    expect(vm.playedCount).toBe(2)
    expect(vm.formatShare(vm.playedCount, 4)).toBe('50%')
  })

  it('never rounds a share to a figure that says something else', () => {
    const vm = mountStats([])

    // 50 of 19,529 heard is not "0%" - that reads as nothing at all.
    expect(vm.formatShare(50, 19529)).toBe('< 1%')
    expect(vm.formatShare(19500, 19529)).toBe('> 99%')
    expect(vm.formatShare(0, 19529)).toBe('0%')
    expect(vm.formatShare(19529, 19529)).toBe('100%')
  })

  it('averages ratings over rated songs only', () => {
    const vm = mountStats([
      makeSong('1', { rating: 5 }),
      makeSong('2', { rating: 3 }),
      makeSong('3', { rating: 0 }),
    ])

    // Unrated songs are 0 in the model; counting them would drag this to 2.7.
    expect(vm.ratings).toEqual({ count: 2, average: 4 })
  })

  it('sums file sizes and ignores songs without one', () => {
    const vm = mountStats([makeSong('1', { size: 1000 }), makeSong('2', { size: null })])

    expect(vm.storageBytes).toBe(1000)
  })

  it('survives an empty library', () => {
    const vm = mountStats([])

    expect(vm.playedCount).toBe(0)
    expect(vm.ratings.count).toBe(0)
    expect(vm.qualityBreakdown).toEqual([])
  })
})

describe('StatsView milestones', () => {
  // A hundred hours in all.
  const thousandPlays = [makeSong('1', { playCount: 1000, duration: 360 })]

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  function moment(wrapper: VueWrapper): unknown {
    return (wrapper.vm as unknown as { moment: unknown }).moment
  }

  async function settle(): Promise<void> {
    await flushPromises()
    vi.advanceTimersByTime(2100)
    await flushPromises()
  }

  it('celebrates a milestone passed since the last visit', async () => {
    const wrapper = mountView(thousandPlays)
    await settle()

    expect(moment(wrapper)).toMatchObject({ kind: 'hours', value: 100 })
    expect(playHistory.saveMilestones).toHaveBeenCalledWith({
      plays: 1000,
      hours: 100,
      streak: 0,
      records: 2,
    })
  })

  it('marks the round numbers on the record without a moment', async () => {
    vi.mocked(playHistory.getPlayHistorySummary).mockResolvedValue(
      summary({ milestones: { plays: 0, hours: 0, streak: 0, records: 2 } }),
    )
    const wrapper = mountView([makeSong('1', { playCount: 1000, duration: 60 })])
    await settle()

    expect(moment(wrapper)).toBeNull()
    expect(wrapper.findComponent({ name: 'StatsHero' }).props('passedPlays')).toBe(1000)
  })

  it('stays silent the first time and only sets the baseline', async () => {
    vi.mocked(playHistory.getPlayHistorySummary).mockResolvedValue(summary({ milestones: null }))
    const wrapper = mountView(thousandPlays)
    await settle()

    expect(moment(wrapper)).toBeNull()
    expect(playHistory.saveMilestones).toHaveBeenCalledWith({
      plays: 1000,
      hours: 100,
      streak: 0,
      records: 2,
    })
  })

  it('waits for the whole library before comparing', async () => {
    vi.mocked(playHistory.getPlayHistorySummary).mockResolvedValue(
      summary({ milestones: { plays: 1000, hours: 0, streak: 0, records: 0 } }),
    )
    const wrapper = mountView([makeSong('1', { playCount: 1800, duration: 60 })])
    useLibraryStore().allSongsLoaded = false
    await settle()

    expect(moment(wrapper)).toBeNull()
    expect(playHistory.saveMilestones).not.toHaveBeenCalled()
  })

  describe('debug buttons', () => {
    const debugButtons = (wrapper: VueWrapper) => wrapper.findAll('.stats-page__debug button')

    afterEach(() => {
      vi.unstubAllEnvs()
    })

    it('play a moment without marking anything as seen', async () => {
      vi.mocked(playHistory.getPlayHistorySummary).mockResolvedValue(
        summary({ milestones: { plays: 1000, hours: 0, streak: 0, records: 2 } }),
      )
      const wrapper = mountView([makeSong('1', { playCount: 1000, duration: 60 })])
      await settle()

      await debugButtons(wrapper)[0]?.trigger('click')

      expect(moment(wrapper)).toMatchObject({ kind: 'hours', value: 100 })
      expect(playHistory.saveMilestones).not.toHaveBeenCalled()
    })

    it('land a moment on the figure it is about', async () => {
      const FIGURE = { x: 1, y: 2, size: 3 }
      const LABEL = { x: 4, y: 5, size: 6 }
      const hero = {
        template: '<div />',
        methods: { figureRect: () => FIGURE, labelRect: () => LABEL, shelfRect: () => null },
      }
      const wrapper = mountView([makeSong('1', { playCount: 10, duration: 60 })], [], {
        ...STUBS,
        StatsHero: hero,
      })
      await settle()
      const vm = wrapper.vm as unknown as {
        playDebugMoment(moment: unknown): void
        momentTarget(): unknown
      }

      vm.playDebugMoment({ kind: 'streak', value: 30, size: 'm' })
      expect(vm.momentTarget()).toEqual(FIGURE)
      vm.playDebugMoment({ kind: 'pressing', value: 99, size: 'l', tier: 'diamond' })
      expect(vm.momentTarget()).toEqual(LABEL)
    })

    it('are not there in a build', async () => {
      vi.stubEnv('DEV', false)
      const wrapper = mountView([makeSong('1', { playCount: 10, duration: 60 })])
      await settle()

      expect(debugButtons(wrapper)).toHaveLength(0)
    })
  })

  it('announces a new pressing when another record is full', async () => {
    vi.mocked(playHistory.getPlayHistorySummary).mockResolvedValue(
      summary({ milestones: { plays: 1000, hours: 0, streak: 0, records: 0 } }),
    )
    const wrapper = mountView([makeSong('1', { playCount: 600, duration: 60 })])
    await settle()

    expect(moment(wrapper)).toMatchObject({ kind: 'pressing', value: 1 })
  })

  it('takes on the count silently when what was saved has none', async () => {
    vi.mocked(playHistory.getPlayHistorySummary).mockResolvedValue(
      summary({ milestones: { plays: 2000, hours: 0, streak: 0 } }),
    )
    const wrapper = mountView([makeSong('1', { playCount: 2500, duration: 60 })])
    await settle()

    expect(moment(wrapper)).toBeNull()
    expect(playHistory.saveMilestones).toHaveBeenCalledWith(expect.objectContaining({ records: 4 }))
  })

  it('takes on the streak silently after an import and still shows the rest', async () => {
    vi.mocked(playHistory.getPlayHistorySummary).mockResolvedValue(
      summary({ milestones: { plays: 0, hours: 0, records: 0 } }),
    )
    const wrapper = mountView([makeSong('1', { playCount: 600, duration: 60 })])
    await settle()

    expect(moment(wrapper)).toMatchObject({ kind: 'pressing', value: 1 })
    expect(playHistory.saveMilestones).toHaveBeenCalledWith(
      expect.objectContaining({ streak: expect.any(Number) }),
    )
  })

  it('saves the streak again even when there is nothing to celebrate', async () => {
    vi.mocked(playHistory.getPlayHistorySummary).mockResolvedValue(
      summary({ milestones: { plays: 1000, hours: 100, records: 2 } }),
    )
    const wrapper = mountView(thousandPlays)
    await settle()

    expect(moment(wrapper)).toBeNull()
    expect(playHistory.saveMilestones).toHaveBeenCalledWith(
      expect.objectContaining({ streak: expect.any(Number) }),
    )
  })

  it('does not show it while looking at another account', async () => {
    const wrapper = mountView(thousandPlays)
    await flushPromises()
    await wrapper.setData({ viewedAccount: 'bob' })
    await settle()

    expect(moment(wrapper)).toBeNull()
  })
})

describe('StatsView other accounts', () => {
  function admin(accounts: string[]): void {
    const auth = useAuthStore()
    auth.username = 'me'
    auth.isAdmin = true
    vi.mocked(playHistory.getPlayHistoryAccounts).mockResolvedValue(accounts)
  }

  it('offers the picker to an administrator, without listing them twice', async () => {
    admin(['bob', 'me'])
    const wrapper = mountView([])
    await flushPromises()

    const items = (wrapper.vm as unknown as { accountItems: { value: string | null }[] })
      .accountItems
    expect(items.map((item) => item.value)).toEqual([null, 'bob'])
  })

  it('does not ask for accounts as a regular user', async () => {
    useAuthStore().isAdmin = false
    mountView([])
    await flushPromises()

    expect(playHistory.getPlayHistoryAccounts).not.toHaveBeenCalled()
  })

  it("shows the other account's log, and the own library's plays no longer", async () => {
    admin(['bob'])
    const line = { id: 'x', value: 4, label: 'Song', album_id: 'alb', cover_art_id: 'c' }
    vi.mocked(playHistory.getPlayHistorySummary).mockImplementation(async (name) =>
      name === 'bob'
        ? summary({ total: 4, timestamps: [1000], top: { ...summary().top, songs: [line] } })
        : summary(),
    )
    const wrapper = mountView([makeSong('1', { playCount: 99 })])
    await flushPromises()
    await wrapper.setData({ viewedAccount: 'bob' })
    await flushPromises()

    const vm = wrapper.vm as unknown as {
      heroPlays: number
      charts: Record<ChartKind, ChartItem[]>
    }
    expect(vm.heroPlays).toBe(4)
    expect(vm.charts.songs[0]).toMatchObject({ label: 'Song', to: '/albums/alb', coverArtId: 'c' })
  })

  it('does not link a line that came from an import', async () => {
    admin(['bob'])
    const line = { id: 'x', value: 4, label: 'Song', album_id: '', cover_art_id: '' }
    vi.mocked(playHistory.getPlayHistorySummary).mockResolvedValue(
      summary({ top: { ...summary().top, songs: [line] } }),
    )
    const wrapper = mountView([])
    await wrapper.setData({ viewedAccount: 'bob' })
    await flushPromises()

    const { charts } = wrapper.vm as unknown as { charts: Record<ChartKind, ChartItem[]> }
    expect(charts.songs[0]?.to).toBeUndefined()
  })

  it('finds the cover and link of an imported line in the library', async () => {
    const imported = (label: string, sublabel: string) => ({
      id: label,
      value: 4,
      label,
      sublabel,
      album_id: '',
      cover_art_id: '',
      artist_id: '',
    })
    vi.mocked(playHistory.getPlayHistoryCharts).mockResolvedValue(
      charts('week', {
        top: {
          songs: [imported('Song', 'Band'), imported('Unknown', 'Nobody')],
          artists: [{ ...imported('Band', '') }],
          albums: [imported('Record', 'Band')],
          genres: [],
        },
      }),
    )
    const wrapper = mountView(
      [
        makeSong('1', {
          title: 'Song',
          artist: 'Band',
          album: 'Record',
          albumId: 'alb',
          coverArtId: 'c',
        }),
      ],
      [{ id: 'art', name: 'Band', coverArtId: 'face' } as Artist],
    )
    await wrapper.setData({ chartPeriod: 'week' })
    await flushPromises()

    const { charts: shown } = wrapper.vm as unknown as { charts: Record<ChartKind, ChartItem[]> }
    expect(shown.songs[0]).toMatchObject({ to: '/albums/alb', coverArtId: 'c' })
    expect(shown.songs[1]).toMatchObject({ to: undefined, coverArtId: null })
    expect(shown.albums[0]).toMatchObject({ to: '/albums/alb', coverArtId: 'c' })
    expect(shown.artists[0]).toMatchObject({ to: '/artists/art', coverArtId: 'face' })
  })

  it('keeps a late answer for one account off the page of another', async () => {
    admin(['bob', 'eve'])
    let answerBob: (value: playHistory.PlayHistorySummary) => void = () => {}
    vi.mocked(playHistory.getPlayHistorySummary).mockImplementation((name) => {
      if (name === 'bob') return new Promise((resolve) => (answerBob = resolve))
      return Promise.resolve(summary({ total: name === 'eve' ? 7 : 0 }))
    })
    const wrapper = mountView([])
    await wrapper.setData({ viewedAccount: 'bob' })
    await wrapper.setData({ viewedAccount: 'eve' })
    await flushPromises()
    answerBob(summary({ total: 1 }))
    await flushPromises()

    expect((wrapper.vm as unknown as { heroPlays: number }).heroPlays).toBe(7)
  })
})

describe('StatsView import', () => {
  function offered(wrapper: VueWrapper): unknown[] {
    return (wrapper.vm as unknown as { offeredImports: unknown[] }).offeredImports
  }

  beforeEach(() => {
    vi.mocked(playHistory.startImport).mockResolvedValue({ status: 'done' })
  })

  it('starts by itself with a single profile', async () => {
    useListenbrainzStore().username = 'me-lb'
    useLastfmStore().username = ''
    vi.mocked(playHistory.getImportStatus).mockResolvedValue({ status: 'none' })
    mountView([])
    await flushPromises()

    expect(playHistory.startImport).toHaveBeenCalledWith('listenbrainz', 'me-lb', false)
  })

  it('offers a finished import again and says so when starting it', async () => {
    useListenbrainzStore().username = 'me-lb'
    useLastfmStore().username = ''
    vi.mocked(playHistory.getImportStatus).mockResolvedValue({
      status: 'done',
      source: 'listenbrainz',
    })
    const wrapper = mountView([])
    await flushPromises()

    expect(playHistory.startImport).not.toHaveBeenCalled()
    expect(offered(wrapper)).toHaveLength(1)
    await (wrapper.vm as unknown as { beginImport(option: unknown): Promise<void> }).beginImport(
      offered(wrapper)[0],
    )
    expect(playHistory.startImport).toHaveBeenCalledWith('listenbrainz', 'me-lb', true)
  })

  it('waits for a choice with two profiles', async () => {
    useListenbrainzStore().username = 'me-lb'
    useLastfmStore().username = 'me-fm'
    vi.mocked(playHistory.getImportStatus).mockResolvedValue({ status: 'none' })
    const wrapper = mountView([])
    await flushPromises()

    expect(playHistory.startImport).not.toHaveBeenCalled()
    expect(offered(wrapper)).toHaveLength(2)
  })

  it('does nothing without a profile', async () => {
    useListenbrainzStore().username = ''
    useLastfmStore().username = ''
    vi.mocked(playHistory.getImportStatus).mockResolvedValue({ status: 'none' })
    const wrapper = mountView([])
    await flushPromises()

    expect(playHistory.startImport).not.toHaveBeenCalled()
    expect(offered(wrapper)).toEqual([])
  })

  it('says so when an import it started by itself fails', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const toasts: unknown[] = []
    const listen = (toast: unknown): void => void toasts.push(toast)
    emitter.on('toast', listen)
    useListenbrainzStore().username = ''
    useLastfmStore().username = 'me-fm'
    vi.spyOn(useLastfmStore(), 'checkConfigured').mockResolvedValue(true)
    vi.mocked(playHistory.getImportStatus).mockResolvedValueOnce({ status: 'none' })
    vi.mocked(playHistory.startImport).mockResolvedValue({
      status: 'running',
      source: 'lastfm',
      fetched: 0,
    })
    mountView([])
    await flushPromises()
    expect(toasts).toEqual([])

    vi.mocked(playHistory.getImportStatus).mockResolvedValue({
      status: 'failed',
      source: 'lastfm',
      error: 'pro_required',
    })
    vi.advanceTimersByTime(2100)
    await flushPromises()

    emitter.off('toast', listen)
    vi.useRealTimers()
    expect(toasts).toEqual([
      expect.objectContaining({ level: 'error', message: i18n.global.t('lastfm.proRequired') }),
    ])
  })

  it('does not ask a failed profile again on its own', async () => {
    useListenbrainzStore().username = 'me-lb'
    useLastfmStore().username = ''
    vi.mocked(playHistory.getImportStatus).mockResolvedValue({
      status: 'failed',
      source: 'listenbrainz',
      error: 'not_found',
    })
    const wrapper = mountView([])
    await flushPromises()

    expect(playHistory.startImport).not.toHaveBeenCalled()
    expect(offered(wrapper)).toHaveLength(1)
  })
})

describe('StatsView export upload', () => {
  function year(wrapper: VueWrapper) {
    return wrapper.findComponent({ name: 'StatsYear' })
  }

  it('offers the upload even without a profile, and hands the file to connect', async () => {
    useListenbrainzStore().username = ''
    useLastfmStore().username = ''
    vi.mocked(playHistory.getImportStatus).mockResolvedValue({ status: 'none' })
    vi.mocked(playHistory.uploadListenbrainzExport).mockResolvedValue({
      status: 'running',
      source: 'listenbrainz',
      fetched: 0,
    })
    const wrapper = mountView([])
    await flushPromises()
    expect(year(wrapper).props('canUpload')).toBe(true)

    const file = new File(['zip'], 'export.zip', { type: 'application/zip' })
    year(wrapper).vm.$emit('upload-export', file)
    await flushPromises()

    expect(playHistory.uploadListenbrainzExport).toHaveBeenCalledWith(file)
    expect(year(wrapper).props('importStatus')).toMatchObject({ status: 'running' })
  })

  it('says an export is on its way until connect has it', async () => {
    let answer: (status: playHistory.PlayHistoryImportStatus) => void = () => {}
    vi.mocked(playHistory.uploadListenbrainzExport).mockReturnValue(
      new Promise((resolve) => (answer = resolve)),
    )
    const wrapper = mountView([])
    await flushPromises()

    year(wrapper).vm.$emit('upload-export', new File(['zip'], 'export.zip'))
    await flushPromises()
    expect(year(wrapper).props('uploading')).toBe(true)
    answer({ status: 'done', source: 'listenbrainz' })
    await flushPromises()
    expect(year(wrapper).props('uploading')).toBe(false)
  })

  it('offers nothing while the import cannot be asked about', async () => {
    // A paired desktop whose server is away answers the status with an error.
    vi.mocked(playHistory.getImportStatus).mockRejectedValue(new Error('502'))
    const wrapper = mountView([])
    await flushPromises()

    expect(year(wrapper).props('canUpload')).toBe(false)
    expect(year(wrapper).props('options')).toEqual([])
  })
})

describe('StatsView when connect cannot answer', () => {
  it('still shows what the media server knows', async () => {
    vi.mocked(playHistory.getPlayHistorySummary).mockRejectedValue(new Error('down'))
    const vm = mountStats([makeSong('1', { playCount: 3 })])
    await flushPromises()

    expect(vm.totalPlays).toBe(3)
  })
})
