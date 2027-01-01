import { beforeEach, afterEach, describe, expect, it, onTestFinished, vi } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { usePlaybackStore } from '@/stores/playback'
import { useDrawersStore } from '@/stores/drawers'
import { useConnectStore } from '@/stores/connect'
import { useLyricsStore } from '@/stores/lyrics'
import { useAuthStore } from '@/stores/auth'
import { useAutoplayStore } from '@/stores/autoplay'
import { useAppearanceStore } from '@/stores/appearance'
import NowPlayingView from '../NowPlayingView.vue'
import NowPlayingPresentation from '@/components/now-playing/NowPlayingPresentation.vue'
import MilkdropVisualizer from '@/components/milkdrop/MilkdropVisualizer.vue'
import { BUILTIN_PRESETS } from '@/services/milkdrop/presets'
import { useMilkdropStore } from '@/stores/milkdrop'
import { getAudioEngine } from '@/services/audioEngine'
import { getLogLevel, type LogLevel } from '@/services/connect/logLevel'
import { getArtistArt } from '@/services/connect/fanart'
import { preloadImage } from '@/services/preloadImage'
import { extractDominantColor } from '@/services/colorExtractor'
import { useFanartStore } from '@/stores/fanart'
import { DEFAULT_APP_ACCENT, appAccent, themeAccent } from '@/services/appAccent'
import { makeSong } from '@/stores/__tests__/fixtures'
import type { Song } from '@/types/library'
import type { NowPlayingPanel } from '@/components/now-playing/source'
import type { MixTransition } from '@/services/connect/types'
import { useRadioMetadataStore } from '@/stores/radioMetadata'
import { reportForegroundPicture } from '@/services/lights/pictureReport'
import { useLightsStore } from '@/stores/lights'

// The view asks the engine whether a local analyser exists at all — jsdom
// has no AudioContext, so a real one would always answer no and every
// visualizer case below would be testing the wrong branch.
vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))

// The toolbar's debug button asks the backend for its log level on mount.
// Mocked rather than left to a failing fetch so each test can say which
// answer it is testing against.
vi.mock('@/services/connect/logLevel', () => ({ getLogLevel: vi.fn() }))

// The artist background is a per-song network lookup; a real one would fail
// (or hit the network) in every test that isn't about it.
vi.mock('@/services/connect/fanart', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/services/connect/fanart')>()),
  getArtistArt: vi.fn().mockResolvedValue(null),
}))

// The real one brings WebGL, which jsdom has none of. Its props are what
// these tests read.
vi.mock('@/components/milkdrop/MilkdropVisualizer.vue', () => ({
  __esModule: true,
  default: {
    name: 'MilkdropVisualizer',
    props: ['playing', 'preset', 'accent'],
    template: '<div class="milkdrop-stub" />',
  },
}))

// connect's list of uploaded presets; none unless a test says otherwise.
vi.mock('@/services/connect/milkdropPresets', () => ({
  listMilkdropPresets: vi.fn().mockResolvedValue([]),
  getMilkdropPreset: vi.fn(),
  putMilkdropPreset: vi.fn(),
  deleteMilkdropPreset: vi.fn(),
}))

vi.mock('@/services/lights/pictureReport', () => ({ reportForegroundPicture: vi.fn() }))

// jsdom never fires an image's load event, so the real one would leave the
// background waiting forever.
vi.mock('@/services/preloadImage', () => ({ preloadImage: vi.fn().mockResolvedValue(undefined) }))

// The real sampler needs a canvas jsdom does not implement; mocked so a
// background's colour is deterministic.
vi.mock('@/services/colorExtractor', () => ({ extractDominantColor: vi.fn() }))

/** Stands in for a build where the graph came up (desktop, desktop
 * browser); `false` is a phone, where it deliberately never does. */
function withAnalyser(available: boolean): void {
  vi.mocked(getAudioEngine).mockReturnValue({
    hasAnalyser: available,
  } as unknown as ReturnType<typeof getAudioEngine>)
}

const vuetify = createVuetify({ components, directives })

function makeRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/artists/:id', component: { template: '<div />' } },
      { path: '/albums/:id', component: { template: '<div />' } },
      { path: '/m/albums/:id', component: { template: '<div />' } },
    ],
  })
}

async function mountView(props: Record<string, unknown> = {}) {
  const router = makeRouter()
  await router.push('/')
  await router.isReady()
  const host = mount(
    {
      components: { NowPlayingView },
      props: ['viewProps'],
      template: '<v-app><now-playing-view v-bind="viewProps" /></v-app>',
    },
    {
      props: { viewProps: props },
      global: {
        plugins: [vuetify, i18n, router],
        stubs: {
          // Each of these pulls in canvas/image-loading/CORS-fetch
          // machinery this view doesn't itself own — CoverArt.vue's own
          // <img>, LyricsPanel.vue's fetch-backed content, VisualizerBars'
          // canvas. Stubbing keeps these tests about
          // NowPlayingView's own conditionals, not their internals.
          CoverArt: true,
          LyricsPanel: true,
          VisualizerBars: true,
        },
      },
    },
  )
  const wrapper = host.findComponent(NowPlayingView)
  return { wrapper, host, router }
}

describe('NowPlayingView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    withAnalyser(true)
    // The borrowed accent is module state; a test that leaves the view
    // mounted must not colour the next one.
    appAccent.value = DEFAULT_APP_ACCENT
    // What a normal install answers, so the debug button below stays away
    // in every test that isn't about it.
    vi.mocked(getLogLevel).mockResolvedValue({ level: 'INFO', levels: [] })
    vi.mocked(getArtistArt).mockReset().mockResolvedValue(null)
    // extractDominantColor()/hasTransparency() only ever run when a song
    // has coverArtId or a radio station has a homePageUrl — every fixture
    // below leaves both unset, so neither the canvas-based color sampler
    // nor a real fetch() ever fires.
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  describe('nothing playing', () => {
    it('shows the placeholder instead of artwork/info', async () => {
      const { wrapper } = await mountView()

      expect(wrapper.text()).toContain('Nothing is playing right now.')
      expect(wrapper.find('.now-playing__title').exists()).toBe(false)
    })
  })

  describe('a song is playing', () => {
    async function mountWithSong(overrides: Parameters<typeof makeSong>[1] = {}) {
      const mounted = await mountView()
      const playback = usePlaybackStore()
      playback.setQueue(
        [makeSong('a', { title: 'Track A', artist: 'Artist A', album: 'Album A', ...overrides })],
        0,
      )
      await mounted.wrapper.vm.$nextTick()
      return { ...mounted, playback }
    }

    it('renders title, artist link and album link', async () => {
      const { wrapper } = await mountWithSong()

      expect(wrapper.get('.now-playing__title').text()).toBe('Track A')
      const artistLink = wrapper.get('.now-playing__artist-link a')
      expect(artistLink.text()).toBe('Artist A')
      expect(artistLink.attributes('href')).toBe('/artists/artist-1')
      const albumLink = wrapper.get('.now-playing__album-link')
      expect(albumLink.text()).toBe('Album A')
      expect(albumLink.attributes('href')).toBe('/albums/album-1')
    })

    it('shows the "now playing" eyebrow while playing and "paused" while not', async () => {
      const { wrapper, playback } = await mountWithSong()
      playback.isPlaying = true
      await wrapper.vm.$nextTick()
      expect(wrapper.get('.eyebrow-label').text()).toBe('Now playing')

      playback.isPlaying = false
      await wrapper.vm.$nextTick()
      expect(wrapper.get('.eyebrow-label').text()).toBe('Pause')
    })

    it('preloads lyrics for the current song and again for the next one', async () => {
      const { playback } = await mountWithSong()
      const lyrics = useLyricsStore()
      const ensureLoadedSpy = vi.spyOn(lyrics, 'ensureLoaded').mockResolvedValue()

      const b = makeSong('b', { title: 'Track B' })
      playback.setQueue([playback.currentSong!, b], 1)
      await flushPromises()

      expect(ensureLoadedSpy).toHaveBeenCalledWith(expect.objectContaining({ id: 'b' }))
    })

    /** Reported live 2026-09-06: clicking a title in a station's log
     * navigates to search, and coming back with the Back arrow found the
     * panel gone. This view is unmounted while the user is away, so the
     * panel cannot be remembered in it - it lives in the drawers store
     * (which is also where the flag it used to share with a slide-out
     * lyrics drawer has been left alone since that drawer was removed). */
    it('still has its panel open when the view is mounted again', async () => {
      const { wrapper, host } = await mountWithSong()
      useDrawersStore().lyricsPanelOpen = true
      await wrapper.vm.$nextTick()
      expect((wrapper.vm as unknown as { showLyrics: boolean }).showLyrics).toBe(true)

      // Away, and back.
      host.unmount()
      const again = await mountWithSong()

      expect((again.wrapper.vm as unknown as { showLyrics: boolean }).showLyrics).toBe(true)
    })

    it('turns showLyrics off again when switching away to no song', async () => {
      const { wrapper, playback } = await mountWithSong()
      useDrawersStore().lyricsPanelOpen = true
      await wrapper.vm.$nextTick()
      expect((wrapper.vm as unknown as { showLyrics: boolean }).showLyrics).toBe(true)

      playback.setQueue([], -1)
      await wrapper.vm.$nextTick()

      expect((wrapper.vm as unknown as { showLyrics: boolean }).showLyrics).toBe(false)
    })
  })

  describe('radio', () => {
    it('shows the station name and the radio eyebrow, without artist/album links', async () => {
      const { wrapper } = await mountView()
      const playback = usePlaybackStore()
      playback.radioStation = {
        id: '',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      await wrapper.vm.$nextTick()

      expect(wrapper.get('.now-playing__title').text()).toBe('Chill FM')
      expect(wrapper.get('.eyebrow-label').text()).toBe('Radio')
      expect(wrapper.find('.now-playing__artist-link').exists()).toBe(false)
      expect(wrapper.find('.now-playing__album-link').exists()).toBe(false)
    })

    it("shows the station's own now-playing tag as the title, station name in place of the artist link", async () => {
      const { wrapper } = await mountView()
      const playback = usePlaybackStore()
      playback.radioStation = {
        id: '',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      useRadioMetadataStore().nowPlaying = 'Artist - Track'
      await wrapper.vm.$nextTick()

      expect(wrapper.get('.now-playing__title').text()).toBe('Artist - Track')
      expect(wrapper.get('.now-playing__radio-tag').text()).toBe('Chill FM')
    })

    /** The logo reports its transparency once, when it loads; a new title
     * from the station is not a new logo and must not put the card back. */
    it("keeps a transparent logo's treatment when the station's title changes", async () => {
      const { wrapper } = await mountView()
      usePlaybackStore().radioStation = {
        id: '',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: 'https://chill.example',
      }
      await wrapper.vm.$nextTick()
      const logo = wrapper.findComponent({ name: 'CoverArt' })
      logo.vm.$emit('transparency', true)
      await wrapper.vm.$nextTick()
      expect(logo.classes()).toContain('radio-cover-art--transparent')

      useRadioMetadataStore().nowPlaying = 'Artist - Track'
      await wrapper.vm.$nextTick()

      expect(logo.classes()).toContain('radio-cover-art--transparent')
    })
  })

  describe('visualizer availability', () => {
    it('stays off on a phone held sideways, switched on or not', async () => {
      // Its bars only read as a floor along the screen's bottom edge, which
      // the controls take there - and no bars means no feed to keep open.
      const sideways = await mountView({ compact: true, landscape: true })
      const upright = await mountView({ compact: true })
      usePlaybackStore().setQueue([makeSong('a', { title: 'Track A' })], 0)
      await sideways.wrapper.vm.$nextTick()

      const active = (mounted: typeof sideways) =>
        (mounted.wrapper.vm as unknown as { visualizerActive: boolean }).visualizerActive
      expect(active(upright)).toBe(true)
      expect(active(sideways)).toBe(false)
    })

    it('is available during local (non-casting) playback', async () => {
      const { wrapper } = await mountWithSongFor()
      expect((wrapper.vm as unknown as { visualizerAvailable: boolean }).visualizerAvailable).toBe(
        true,
      )
    })

    it('is unavailable locally on a device with no audio graph to read', async () => {
      // A phone plays without one so that playback survives the screen
      // locking (see webAudioAllowed() in services/audioEngine.ts), which
      // leaves nothing to visualize.
      withAnalyser(false)

      const { wrapper } = await mountWithSongFor()

      expect((wrapper.vm as unknown as { visualizerAvailable: boolean }).visualizerAvailable).toBe(
        false,
      )
    })

    it('is available while casting even with no local graph, its data coming from the backend', async () => {
      withAnalyser(false)
      const { wrapper } = await mountWithSongFor()
      const connect = useConnectStore()
      connect.status = statusWithTargets([{ name: 'Living Room', type: 'sonos' }])
      await wrapper.vm.$nextTick()

      expect((wrapper.vm as unknown as { visualizerAvailable: boolean }).visualizerAvailable).toBe(
        true,
      )
    })

    it('feeds Milkdrop the waveform from connect while casting', async () => {
      // No local graph needed: the speaker plays, connect decodes alongside.
      withAnalyser(false)
      vi.stubGlobal(
        'EventSource',
        class {
          close(): void {}
        },
      )
      onTestFinished(() => {
        vi.unstubAllGlobals()
        // Switching it on persists, and would carry into the tests after.
        localStorage.removeItem('beacon.nowPlayingMilkdrop')
      })
      const { wrapper } = await mountWithSongFor()
      const vm = wrapper.vm as unknown as {
        milkdropEnabled: boolean
        milkdropActive: boolean
        castFeed: string
      }
      useConnectStore().status = statusWithTargets([{ name: 'Living Room', type: 'sonos' }])
      usePlaybackStore().isPlaying = true
      await wrapper.vm.$nextTick()
      expect(vm.castFeed).toBe('bands')

      vm.milkdropEnabled = true
      await wrapper.vm.$nextTick()

      expect(vm.milkdropActive).toBe(true)
      expect(vm.castFeed).toBe('waveform')
    })

    it('keeps the lyrics on screen when Milkdrop comes on and goes off again', async () => {
      withAnalyser(false)
      vi.stubGlobal(
        'EventSource',
        class {
          close(): void {}
        },
      )
      onTestFinished(() => {
        vi.unstubAllGlobals()
        localStorage.removeItem('beacon.nowPlayingMilkdrop')
      })
      const { wrapper } = await mountWithSongFor()
      useConnectStore().status = statusWithTargets([{ name: 'Living Room', type: 'sonos' }])
      useLyricsStore().$patch({ songId: 'a', synced: true, loading: false })
      const vm = wrapper.vm as unknown as { toggleMilkdrop(): void; showLyrics: boolean }
      vm.showLyrics = true

      vm.toggleMilkdrop()
      await wrapper.vm.$nextTick()
      expect(vm.showLyrics).toBe(false)

      vm.toggleMilkdrop()
      expect(vm.showLyrics).toBe(true)
    })

    it('offers no Milkdrop on a phone, cast or not', async () => {
      const { wrapper } = await mountView({ compact: true })
      usePlaybackStore().setQueue([makeSong('a')], 0)
      useConnectStore().status = statusWithTargets([{ name: 'Living Room', type: 'sonos' }])
      await wrapper.vm.$nextTick()

      expect((wrapper.vm as unknown as { milkdropAvailable: boolean }).milkdropAvailable).toBe(
        false,
      )
    })

    it('is available casting to AirPlay only', async () => {
      // AirPlay used to be excluded here (see connect/core/audio_analysis.py's
      // module docstring for why that no longer holds) - the backend analyzes
      // it like any other cast target now, so the frontend no longer needs its
      // own AirPlay-specific check on top of should_analyze().
      const { wrapper } = await mountWithSongFor()
      const connect = useConnectStore()
      connect.status = statusWithTargets([{ name: 'Living Room', type: 'airplay' }])
      await wrapper.vm.$nextTick()

      expect((wrapper.vm as unknown as { visualizerAvailable: boolean }).visualizerAvailable).toBe(
        true,
      )
    })

    it('is available casting to a non-AirPlay target', async () => {
      const { wrapper } = await mountWithSongFor()
      const connect = useConnectStore()
      connect.status = statusWithTargets([{ name: 'Kitchen', type: 'sonos' }])
      await wrapper.vm.$nextTick()

      expect((wrapper.vm as unknown as { visualizerAvailable: boolean }).visualizerAvailable).toBe(
        true,
      )
    })

    it('is unavailable casting radio to Sonos, which reports no position for it', async () => {
      // The one cast type that stays out with RADIO_VISUALIZER_ENABLED on.
      // delivery/sonos.py rewrites a Beacon-hosted station onto Sonos's own
      // x-rincon-mp3radio:// scheme (its docstring has why: IcyMuxer alone
      // did not stop Sonos-only dropouts while relayed), and a Sonos
      // dispatched that way reports a flat 0.00s for the whole run. So the
      // backend answers supports_radio_position: false for it — the same
      // decision made in one place there (core/state.py's
      // _class_supports_radio_position, which depends on the URL for
      // exactly this reason) rather than in a device-type list here.
      const { wrapper } = await mountView()
      const playback = usePlaybackStore()
      const connect = useConnectStore()
      playback.radioStation = {
        id: '',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      connect.status = statusWithTargets([
        { name: 'Kitchen', type: 'sonos', supports_radio_position: false },
      ])
      await wrapper.vm.$nextTick()

      expect((wrapper.vm as unknown as { visualizerAvailable: boolean }).visualizerAvailable).toBe(
        false,
      )
    })

    it('is unavailable casting radio to AirPlay (no position to poll at all)', async () => {
      const { wrapper } = await mountView()
      const playback = usePlaybackStore()
      const connect = useConnectStore()
      playback.radioStation = {
        id: '',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      connect.status = statusWithTargets([{ name: 'Living Room', type: 'airplay' }])
      await wrapper.vm.$nextTick()

      expect((wrapper.vm as unknown as { visualizerAvailable: boolean }).visualizerAvailable).toBe(
        false,
      )
    })

    it('is unavailable casting radio to Chromecast, capable though it is', async () => {
      // The device half of the answer is yes: a Chromecast reports a real,
      // stable position for radio (measured 2026-09-02, see
      // connect/core/radio_position.py) and nothing rewrites its URL the
      // way Sonos's is, so the backend sets the flag. RADIO_VISUALIZER_
      // ENABLED overrides it — off again after the 2026-09-07 measurements
      // found the picture drawn from the live edge while the device plays
      // ~13s behind it, which no clock correction can close. See the
      // flag's own comment in stores/connect.ts.
      const { wrapper } = await mountView()
      const playback = usePlaybackStore()
      const connect = useConnectStore()
      playback.radioStation = {
        id: '',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      connect.status = statusWithTargets([
        { name: 'Living Room', type: 'chromecast', supports_radio_position: true },
      ])
      await wrapper.vm.$nextTick()

      expect((wrapper.vm as unknown as { visualizerAvailable: boolean }).visualizerAvailable).toBe(
        false,
      )
    })

    it('is unavailable casting radio to DLNA, which reports one too', async () => {
      const { wrapper } = await mountView()
      const playback = usePlaybackStore()
      const connect = useConnectStore()
      playback.radioStation = {
        id: '',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      connect.status = statusWithTargets([
        { name: 'TV', type: 'dlna', supports_radio_position: true },
      ])
      await wrapper.vm.$nextTick()

      expect((wrapper.vm as unknown as { visualizerAvailable: boolean }).visualizerAvailable).toBe(
        false,
      )
    })

    it('stays unavailable casting radio even where one of several targets is position-capable', async () => {
      // Multi-target casting can mix protocols (e.g. AirPlay and a
      // Chromecast at once) — the backend picks the first position-capable
      // delivery as its reference (core/state.py's
      // first_radio_position_delivery()), which would otherwise be enough
      // to offer the visualizer. The flag overrides that for every type,
      // Chromecast included.
      const { wrapper } = await mountView()
      const playback = usePlaybackStore()
      const connect = useConnectStore()
      playback.radioStation = {
        id: '',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      connect.status = statusWithTargets([
        { name: 'Living Room', type: 'airplay' },
        { name: 'Kitchen', type: 'chromecast', supports_radio_position: true },
      ])
      await wrapper.vm.$nextTick()

      expect((wrapper.vm as unknown as { visualizerAvailable: boolean }).visualizerAvailable).toBe(
        false,
      )
    })

    async function mountWithSongFor() {
      const mounted = await mountView()
      usePlaybackStore().setQueue([makeSong('a', { title: 'Track A' })], 0)
      await mounted.wrapper.vm.$nextTick()
      return mounted
    }

    // supports_radio_position is the backend's own answer per target (see
    // connect/core/state.py) and is what decides the radio visualizer here,
    // so these tests set it rather than letting a device type imply it.
    function statusWithTargets(
      targets: { name: string; type: string; supports_radio_position?: boolean }[],
    ) {
      return {
        current_song: null,
        stream_info: {
          label: 'mp3-192k (fallback)',
          content_type: 'audio/mpeg',
          transcoding: true,
          source_codec: null,
          source_sample_rate: null,
          source_bit_depth: null,
          source_bitrate_kbps: null,
          source_channels: null,
          target_sample_rate: null,
          target_bit_depth: null,
          target_channels: null,
          target_bitrate_kbps: null,
          transcode_reason: null,
          active_connections: 0,
          loop_lag: 0,
        },
        queue: [],
        current_song_index: -1,
        original_queue: [],
        shuffle: false,
        repeat_mode: 'off' as const,
        autoplay_enabled: false,
        next_locked: false,
        transitions: [],
        preview: null,
        elapsed: 0,
        ended: false,
        song_starts: 0,
        paused: false,
        radio: null,
        radio_buffering: false,
        streaming: false,
        targets: targets as never,
        total_songs: 0,
        displaced: false,
        interrupted: false,
        orphaned: false,
        delivery_error: null,
      }
    }
  })

  describe('toolbar buttons', () => {
    // One rule across the whole app (see the toolbar's own comment):
    // color="primary" — amber — means the thing behind the button is on.
    // These four each used to state it differently, or not at all.
    async function mountToolbar(props: Record<string, unknown> = {}) {
      const mounted = await mountView(props)
      usePlaybackStore().setQueue([makeSong('a')], 0)
      // Autoplay's button is behind the same capability gate PlayerBar's is.
      useAuthStore().capabilities.songRadio = true
      await mounted.wrapper.vm.$nextTick()
      return mounted
    }

    /** The rendered button carrying `icon`, by its mdi class. */
    function button(wrapper: VueWrapper, icon: string) {
      return wrapper.get(`.now-playing__toolbar .${icon}`).element.closest('button')!
    }

    function isAmber(wrapper: VueWrapper, icon: string): boolean {
      return button(wrapper, icon).classList.contains('text-primary')
    }

    /** Autoplay's button is fullscreen-only here: the ordinary desktop
     * window has PlayerBar.vue's own copy, and the phone has one in its
     * transport row (MobileTransportControls.vue). */
    // Fullscreen is the presentation's own concern, so its state lives
    // there (see NowPlayingPresentation.vue) rather than on the host view.
    function presentation(wrapper: VueWrapper) {
      return wrapper.findComponent(NowPlayingPresentation).vm as unknown as {
        isFullscreen: boolean
        toggleFullscreen(): Promise<void>
      }
    }

    async function enterFullscreen(wrapper: VueWrapper): Promise<void> {
      presentation(wrapper).isFullscreen = true
      await wrapper.vm.$nextTick()
    }

    it.each([
      ['desktop', {}],
      ['mobile (compact)', { compact: true }],
    ])('colors the lyrics button while lyrics are showing, on %s', async (_name, props) => {
      const { wrapper } = await mountToolbar(props)
      expect(isAmber(wrapper, 'mdi-script-text-outline')).toBe(false)

      useDrawersStore().lyricsPanelOpen = true
      await wrapper.vm.$nextTick()

      expect(isAmber(wrapper, 'mdi-script-text-outline')).toBe(true)
    })

    /** It used to be here only on the phone and in fullscreen, standing in
     * for PlayerBar's own copy. That copy is gone along with the drawer it
     * opened, so this is the switch for lyrics everywhere - including the
     * ordinary desktop window, which is exactly where it was missing. */
    it('shows the lyrics button on the plain desktop view, not only in fullscreen', async () => {
      const { wrapper } = await mountToolbar()

      expect(wrapper.find('.now-playing__toolbar .mdi-script-text-outline').exists()).toBe(true)
    })

    /** Radio has no lyrics; the same button opens that station's title log
     * and says so with its own icon. */
    it('offers the title log instead while a station is playing', async () => {
      const { wrapper } = await mountToolbar()
      const playback = usePlaybackStore()
      playback.setQueue([], -1)
      playback.radioStation = {
        id: '',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      await wrapper.vm.$nextTick()

      expect(wrapper.find('.now-playing__toolbar .mdi-history').exists()).toBe(true)
      expect(wrapper.find('.now-playing__toolbar .mdi-script-text-outline').exists()).toBe(false)
    })

    /** Autoplay tops the queue up as it runs out, and a live stream never
     * does - the same reason CenterControls.vue greys out shuffle, repeat
     * and skip on a station. The lit state goes with it, so the button
     * cannot advertise something it has no effect on. */
    it('greys out the autoplay button on a station, and drops its lit state', async () => {
      const { wrapper } = await mountToolbar()
      await enterFullscreen(wrapper)
      useAutoplayStore().enabled = true
      await wrapper.vm.$nextTick()
      expect(isAmber(wrapper, 'mdi-infinity')).toBe(true)
      expect(button(wrapper, 'mdi-infinity').disabled).toBe(false)

      const playback = usePlaybackStore()
      playback.setQueue([], -1)
      playback.radioStation = {
        id: '',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      await wrapper.vm.$nextTick()

      expect(button(wrapper, 'mdi-infinity').disabled).toBe(true)
      expect(isAmber(wrapper, 'mdi-infinity')).toBe(false)
    })

    it('colors the autoplay button while autoplay is on', async () => {
      const { wrapper } = await mountToolbar()
      await enterFullscreen(wrapper)
      expect(isAmber(wrapper, 'mdi-infinity')).toBe(false)

      useAutoplayStore().enabled = true
      await wrapper.vm.$nextTick()

      expect(isAmber(wrapper, 'mdi-infinity')).toBe(true)
    })

    it('leaves autoplay away where the server cannot do song radio', async () => {
      const { wrapper } = await mountToolbar()
      useAuthStore().capabilities.songRadio = false
      await enterFullscreen(wrapper)

      expect(wrapper.find('.now-playing__toolbar .mdi-infinity').exists()).toBe(false)
    })

    it.each([
      ['desktop', {}],
      // The mobile web UI renders this same toolbar — MobileNowPlayingView.vue
      // is a thin wrapper around <now-playing-view compact />.
      ['mobile (compact)', { compact: true }],
    ])('colors the visualizer button while it is showing, on %s', async (_name, props) => {
      const { wrapper } = await mountToolbar(props)
      const vm = wrapper.vm as unknown as { showVisualizer: boolean }
      vm.showVisualizer = false
      await wrapper.vm.$nextTick()
      expect(isAmber(wrapper, 'mdi-equalizer')).toBe(false)

      vm.showVisualizer = true
      await wrapper.vm.$nextTick()

      expect(isAmber(wrapper, 'mdi-equalizer')).toBe(true)
      // The outline/filled icon swap it used to rely on instead is gone —
      // the state is the color's job now, same as every other toggle.
      expect(wrapper.find('.now-playing__toolbar .mdi-equalizer-outline').exists()).toBe(false)
    })

    it('colors the lyrics button on mobile too, where it is the only way to reach lyrics', async () => {
      const { wrapper } = await mountToolbar({ compact: true })

      useDrawersStore().lyricsPanelOpen = true
      await wrapper.vm.$nextTick()

      expect(isAmber(wrapper, 'mdi-script-text-outline')).toBe(true)
    })

    it('colors the fullscreen button while fullscreen, and still swaps its icon', async () => {
      const { wrapper } = await mountToolbar()
      expect(isAmber(wrapper, 'mdi-fullscreen')).toBe(false)

      presentation(wrapper).isFullscreen = true
      await wrapper.vm.$nextTick()

      // The icon swap stays: unlike the others, it describes what clicking
      // does (leave fullscreen), not just the state the color carries.
      expect(isAmber(wrapper, 'mdi-fullscreen-exit')).toBe(true)
    })
  })

  describe('visualizer toggle', () => {
    it('persists the preference to localStorage', async () => {
      const setItemSpy = vi.spyOn(Storage.prototype, 'setItem')
      const { wrapper } = await mountView()
      const vm = wrapper.vm as unknown as { showVisualizer: boolean }
      expect(vm.showVisualizer).toBe(true) // default when never toggled before

      vm.showVisualizer = false
      await wrapper.vm.$nextTick()

      expect(setItemSpy).toHaveBeenCalledWith('beacon.showVisualizer', 'false')
    })
  })

  describe('Milkdrop', () => {
    // Both switches persist, and the tests before these flip them.
    beforeEach(() => localStorage.clear())

    async function mountPlaying() {
      const mounted = await mountView()
      usePlaybackStore().setQueue([makeSong('a'), makeSong('b')], 0)
      await flushPromises()
      return mounted
    }

    function lavaLamp(wrapper: VueWrapper) {
      return wrapper.find('.now-playing__toolbar .mdi-lava-lamp')
    }

    async function switchOn(wrapper: VueWrapper) {
      await lavaLamp(wrapper).element.closest('button')!.click()
      await flushPromises()
    }

    it('takes the place of the bars once switched on', async () => {
      const { wrapper } = await mountPlaying()
      const vm = wrapper.vm as unknown as { visualizerActive: boolean }
      expect(vm.visualizerActive).toBe(true)
      expect(wrapper.find('.milkdrop-stub').exists()).toBe(false)

      await switchOn(wrapper)

      expect(wrapper.find('.milkdrop-stub').exists()).toBe(true)
      expect(vm.visualizerActive).toBe(false)
      expect(wrapper.find('.now-playing__toolbar .mdi-equalizer').exists()).toBe(false)
    })

    it('hides the album artwork and its switch, since the presets draw the cover', async () => {
      // Asked to show the artwork, which still must not double up with the
      // cover Milkdrop draws.
      localStorage.setItem('beacon.nowPlayingHideArtwork', 'false')
      const { wrapper } = await mountPlaying()
      expect(wrapper.find('.now-playing__art-wrap').exists()).toBe(true)

      await switchOn(wrapper)

      expect(wrapper.find('.now-playing__art-wrap').exists()).toBe(false)
      expect(wrapper.find('.now-playing__toolbar .mdi-album').exists()).toBe(false)
    })

    it('is not offered without a local audio graph', async () => {
      withAnalyser(false)
      const { wrapper } = await mountPlaying()

      expect(lavaLamp(wrapper).exists()).toBe(false)
    })

    function shownPreset(wrapper: VueWrapper): string | null {
      return wrapper.findComponent(MilkdropVisualizer).props('preset') as string | null
    }

    async function nextSong() {
      usePlaybackStore().setQueue([makeSong('b'), makeSong('c')], 0)
      await flushPromises()
    }

    it('starts on a preset and gets a new one with the next song and on request', async () => {
      const { wrapper } = await mountPlaying()
      await switchOn(wrapper)
      const first = shownPreset(wrapper)
      expect(BUILTIN_PRESETS.map((entry) => entry.key)).toContain(first)

      await nextSong()
      const second = shownPreset(wrapper)
      expect(second).not.toBe(first)

      await wrapper
        .get('.now-playing__toolbar .mdi-shuffle-variant')
        .element.closest('button')!
        .click()
      await flushPromises()
      expect(shownPreset(wrapper)).not.toBe(second)
    })

    it('draws in the colour Now Playing takes from the picture, or the theme colour when that is off', async () => {
      useAppearanceStore().setAdaptiveAccent(true)
      const { wrapper } = await mountPlaying()
      await switchOn(wrapper)
      const visualizer = () => wrapper.findComponent(MilkdropVisualizer)
      expect(visualizer().props('accent')).toMatch(/^\d+, \d+, \d+$/)

      useAppearanceStore().setAdaptiveAccent(false)
      await flushPromises()
      expect(visualizer().props('accent')).toBeNull()
    })

    it('picks only from the preferred presets', async () => {
      const [a, b] = BUILTIN_PRESETS.slice(3, 5).map((entry) => entry.key)
      useMilkdropStore().set({ preferred: [a!, b!] })
      const { wrapper } = await mountPlaying()
      await switchOn(wrapper)
      for (let i = 0; i < 4; i++) {
        expect([a, b]).toContain(shownPreset(wrapper))
        await nextSong()
      }
    })

    it('keeps a fixed preset through a change of song', async () => {
      const key = BUILTIN_PRESETS[7]!.key
      useMilkdropStore().set({ switchMode: 'fixed', preset: key })
      const { wrapper } = await mountPlaying()
      await switchOn(wrapper)
      expect(shownPreset(wrapper)).toBe(key)

      await nextSong()
      expect(shownPreset(wrapper)).toBe(key)
    })

    it('shows another preset when the fixed one is no longer shipped', async () => {
      useMilkdropStore().set({ switchMode: 'fixed', preset: 'builtin:retired-preset' })
      const { wrapper } = await mountPlaying()
      await switchOn(wrapper)
      expect(BUILTIN_PRESETS.map((entry) => entry.key)).toContain(shownPreset(wrapper))
    })

    it('moves into a pool of favourites taken over from another device', async () => {
      const { wrapper } = await mountPlaying()
      await switchOn(wrapper)
      const favourite = BUILTIN_PRESETS.find((entry) => entry.key !== shownPreset(wrapper))!.key
      useMilkdropStore().adopt({ ...useMilkdropStore().settings, preferred: [favourite] })
      await flushPromises()
      expect(shownPreset(wrapper)).toBe(favourite)
    })

    it('shows a fixed preset taken over from another device', async () => {
      useMilkdropStore().set({ switchMode: 'fixed' })
      const { wrapper } = await mountPlaying()
      await switchOn(wrapper)
      const other = BUILTIN_PRESETS.find((entry) => entry.key !== shownPreset(wrapper))!.key
      useMilkdropStore().adopt({ ...useMilkdropStore().settings, preset: other })
      await flushPromises()
      expect(shownPreset(wrapper)).toBe(other)
    })

    it('passes over a fixed preset this device could not draw, leaving the choice on the account', async () => {
      const key = BUILTIN_PRESETS[7]!.key
      useMilkdropStore().set({ switchMode: 'fixed', preset: key })
      localStorage.setItem('beacon.milkdrop.tooHeavy', JSON.stringify([key]))
      const { wrapper } = await mountPlaying()
      await switchOn(wrapper)
      expect(shownPreset(wrapper)).not.toBeNull()
      expect(shownPreset(wrapper)).not.toBe(key)
      expect(useMilkdropStore().settings.preset).toBe(key)
    })

    it('moves on from a preset the picture gave up on', async () => {
      // A pool of two: without the device's list, every other pick would
      // land on the heavy one again.
      const [a, b] = BUILTIN_PRESETS.slice(3, 5).map((entry) => entry.key)
      useMilkdropStore().set({ preferred: [a!, b!] })
      const { wrapper } = await mountPlaying()
      await switchOn(wrapper)
      const heavy = shownPreset(wrapper)!
      localStorage.setItem('beacon.milkdrop.tooHeavy', JSON.stringify([heavy]))
      wrapper.findComponent(MilkdropVisualizer).vm.$emit('too-heavy', heavy)
      await flushPromises()
      expect(shownPreset(wrapper)).not.toBe(heavy)
      for (let i = 0; i < 6; i++) {
        await nextSong()
        expect(shownPreset(wrapper)).not.toBe(heavy)
      }
    })

    it('shows a preset picked in the menu at once', async () => {
      const { wrapper } = await mountPlaying()
      await switchOn(wrapper)
      await nextSong()
      const key = BUILTIN_PRESETS.find((entry) => entry.key !== shownPreset(wrapper))!.key

      useMilkdropStore().choose(key)
      await flushPromises()
      expect(shownPreset(wrapper)).toBe(key)
    })

    it('changes on the timer only while the music plays', async () => {
      vi.useFakeTimers()
      onTestFinished(() => {
        vi.useRealTimers()
      })
      useMilkdropStore().set({ switchMode: 'time', intervalSeconds: 30 })
      const { wrapper } = await mountPlaying()
      await switchOn(wrapper)
      const first = shownPreset(wrapper)

      await nextSong()
      expect(shownPreset(wrapper)).toBe(first)
      await vi.advanceTimersByTimeAsync(31_000)
      expect(shownPreset(wrapper)).toBe(first)

      usePlaybackStore().isPlaying = true
      await flushPromises()
      await vi.advanceTimersByTimeAsync(31_000)
      expect(shownPreset(wrapper)).not.toBe(first)
    })

    it('remembers being switched on', async () => {
      const setItemSpy = vi.spyOn(Storage.prototype, 'setItem')
      const { wrapper } = await mountPlaying()
      await switchOn(wrapper)

      expect(setItemSpy).toHaveBeenCalledWith('beacon.nowPlayingMilkdrop', 'true')
    })
  })

  describe('fullscreen toggle', () => {
    it('requests fullscreen on the root element and tracks state via fullscreenchange', async () => {
      const { wrapper } = await mountView()
      const rootEl = wrapper.element as HTMLElement
      const requestFullscreen = vi.fn().mockImplementation(function (this: HTMLElement) {
        Object.defineProperty(document, 'fullscreenElement', {
          value: this,
          configurable: true,
        })
        document.dispatchEvent(new Event('fullscreenchange'))
        return Promise.resolve()
      })
      rootEl.requestFullscreen = requestFullscreen as unknown as typeof rootEl.requestFullscreen

      const vm = wrapper.findComponent(NowPlayingPresentation).vm as unknown as {
        toggleFullscreen(): Promise<void>
        isFullscreen: boolean
      }
      await vm.toggleFullscreen()

      expect(requestFullscreen).toHaveBeenCalledOnce()
      expect(vm.isFullscreen).toBe(true)

      Object.defineProperty(document, 'fullscreenElement', { value: null, configurable: true })
    })
  })

  describe('compact prop', () => {
    async function mountCompactWithSong() {
      const mounted = await mountView({ compact: true })
      usePlaybackStore().setQueue(
        [makeSong('a', { title: 'Track A', artist: 'Artist A', album: 'Album A' })],
        0,
      )
      await mounted.wrapper.vm.$nextTick()
      return mounted
    }

    it('applies the compact modifier class', async () => {
      const { wrapper } = await mountView({ compact: true })

      expect(wrapper.classes()).toContain('now-playing--compact')
    })

    // The mobile shell has its own album and artist pages. Sending either
    // tap to the desktop route left a table with no phone layout and no way
    // back.
    it('sends the album to the mobile shell own page', async () => {
      const { wrapper } = await mountCompactWithSong()

      expect(wrapper.get('.now-playing__album-link').attributes('href')).toBe('/m/albums/album-1')
    })

    it("sends the artist to the mobile shell's own page", async () => {
      const { wrapper } = await mountCompactWithSong()
      const link = wrapper.get('.now-playing__artist-link a')

      expect(link.attributes('href')).toMatch(/^\/m\/artists\//)
      expect(link.text()).toBe('Artist A')
    })
  })
})

/** A test bench for the title log's entrance animation, and the one thing
 * about it that genuinely matters: it must not exist for anyone who has
 * not turned the backend's log level up. */
describe('NowPlayingView radio debug button', () => {
  const station = {
    id: '',
    name: 'Chill FM',
    streamUrl: 'https://stream.example/chill',
    homePageUrl: null,
  }

  async function mountWithRadio(level: LogLevel) {
    vi.mocked(getLogLevel).mockResolvedValue({ level, levels: [] })
    const mounted = await mountView()
    const playback = usePlaybackStore()
    playback.radioStation = station
    useRadioMetadataStore().titleLog = [{ title: 'Artist - Real', at: 1_757_000_000 }]
    useDrawersStore().lyricsPanelOpen = true
    await flushPromises()
    return { ...mounted, playback }
  }

  function debugButton(wrapper: VueWrapper) {
    return wrapper.find('.now-playing__toolbar .mdi-playlist-plus')
  }

  it('is not there on a normal install', async () => {
    const { wrapper } = await mountWithRadio('INFO')

    expect(debugButton(wrapper).exists()).toBe(false)
  })

  it('is not there off a station, even with debug logging on', async () => {
    vi.mocked(getLogLevel).mockResolvedValue({ level: 'DEBUG', levels: [] })
    const { wrapper } = await mountView()
    usePlaybackStore().setQueue([makeSong('a')], 0)
    await flushPromises()

    expect(debugButton(wrapper).exists()).toBe(false)
  })

  it('adds a made-up title to the top of the log, and only in the browser', async () => {
    const { wrapper } = await mountWithRadio('DEBUG')
    expect(wrapper.findAll('.title-log__item')).toHaveLength(1)

    await debugButton(wrapper).element.closest('button')!.click()
    await flushPromises()

    const items = wrapper.findAll('.title-log__item')
    expect(items).toHaveLength(2)
    expect(items[0]!.text()).toContain('Lorem Ipsum')
    // The station's own log is untouched: nothing here is sent anywhere or
    // stored, it only rides along on the prop.
    expect(useRadioMetadataStore().titleLog).toHaveLength(1)
  })

  it('drops its made-up titles when the station changes', async () => {
    const { wrapper, playback } = await mountWithRadio('DEBUG')
    await debugButton(wrapper).element.closest('button')!.click()
    await flushPromises()
    expect(wrapper.findAll('.title-log__item')).toHaveLength(2)

    playback.radioStation = { ...station, name: 'Other FM', streamUrl: 'https://x/other' }
    await flushPromises()

    expect(wrapper.findAll('.title-log__item')).toHaveLength(1)
  })
})

describe('NowPlayingView artist background', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    withAnalyser(true)
    appAccent.value = DEFAULT_APP_ACCENT
    vi.mocked(getArtistArt).mockReset().mockResolvedValue(null)
    vi.mocked(extractDominantColor).mockReset().mockResolvedValue(null)
  })

  function backgroundOf(wrapper: VueWrapper): string | null {
    return (wrapper.vm as unknown as { artistBackground: string | null }).artistBackground
  }

  function artworkToggle(wrapper: VueWrapper) {
    return wrapper
      .findAllComponents({ name: 'VBtn' })
      .find((button) => button.props('icon') === 'mdi-album')
  }

  function backgroundCycle(wrapper: VueWrapper) {
    return wrapper
      .findAllComponents({ name: 'VBtn' })
      .find((button) => button.props('icon') === 'mdi-wallpaper')
  }

  async function mountWithBackground() {
    vi.mocked(getArtistArt).mockResolvedValue({
      banner: null,
      background: 'https://assets.fanart.tv/bg.jpg',
      backgrounds: ['https://assets.fanart.tv/bg.jpg', 'https://assets.fanart.tv/bg2.jpg'],
      logo: null,
    })
    const mounted = await mountView()
    usePlaybackStore().setQueue([makeSong('a', { artist: 'Artist A' })], 0)
    await flushPromises()
    return mounted
  }

  it('shows the artist background when Fanart.tv has one', async () => {
    vi.mocked(getArtistArt).mockResolvedValue({
      banner: null,
      background: 'https://assets.fanart.tv/bg.jpg',
      backgrounds: ['https://assets.fanart.tv/bg.jpg', 'https://assets.fanart.tv/bg2.jpg'],
      logo: null,
    })
    const { wrapper } = await mountView()
    usePlaybackStore().setQueue([makeSong('a', { artist: 'Artist A' })], 0)
    await flushPromises()

    expect(getArtistArt).toHaveBeenCalledWith('Artist A', undefined)
    expect(backgroundOf(wrapper)).toBe('https://assets.fanart.tv/bg.jpg')
  })

  it('tells a logo still being looked up from none, and knows the next one ahead', async () => {
    const art = (logo: string | null) => ({ banner: null, background: null, backgrounds: [], logo })
    let answer: (found: ReturnType<typeof art>) => void = () => {}
    vi.mocked(getArtistArt).mockImplementation((artist) =>
      artist === 'Artist A'
        ? new Promise((resolve) => (answer = resolve))
        : Promise.resolve(art(artist === 'Artist B' ? 'b.png' : null)),
    )
    const { wrapper } = await mountView()
    const view = wrapper.vm as unknown as {
      milkdropLogo: string | null | undefined
      milkdropNextLogo: string | null
    }
    const playback = usePlaybackStore()
    playback.setQueue(
      ['A', 'B', 'C'].map((name) => makeSong(name, { artist: `Artist ${name}` })),
      0,
    )
    await flushPromises()
    expect(view.milkdropLogo).toBeUndefined()
    expect(view.milkdropNextLogo).toBe('b.png')
    answer(art('a.png'))
    await flushPromises()
    expect(view.milkdropLogo).toBe('a.png')

    playback.currentIndex = 1
    await wrapper.vm.$nextTick()
    expect(view.milkdropLogo).toBe('b.png')
    playback.currentIndex = 2
    await flushPromises()
    expect(view.milkdropLogo).toBeNull()
  })

  it('tells the room lights which picture is in the foreground', async () => {
    const { wrapper } = await mountWithBackground()
    expect(reportForegroundPicture).toHaveBeenLastCalledWith('a', 'https://assets.fanart.tv/bg.jpg')
    await backgroundCycle(wrapper)!.trigger('click')
    await flushPromises()
    expect(reportForegroundPicture).toHaveBeenLastCalledWith(
      'a',
      'https://assets.fanart.tv/bg2.jpg',
    )
  })

  it('tells the room lights again when they are switched on mid-song', async () => {
    await mountWithBackground()
    const calls = vi.mocked(reportForegroundPicture).mock.calls.length
    useLightsStore().lights = {
      paired: true,
      enabled: true,
      area_id: 'area',
    } as ReturnType<typeof useLightsStore>['lights']
    await flushPromises()
    expect(vi.mocked(reportForegroundPicture).mock.calls.length).toBe(calls + 1)
    expect(reportForegroundPicture).toHaveBeenLastCalledWith('a', 'https://assets.fanart.tv/bg.jpg')
  })

  it('falls back to the blurred cover when there is no background', async () => {
    const { wrapper } = await mountView()
    usePlaybackStore().setQueue([makeSong('a', { artist: 'Artist A' })], 0)
    await flushPromises()

    expect(backgroundOf(wrapper)).toBeNull()
  })

  it('drops the previous artist image rather than showing it behind the next song', async () => {
    vi.mocked(getArtistArt).mockResolvedValue({
      banner: null,
      background: 'https://assets.fanart.tv/one.jpg',
      backgrounds: ['https://assets.fanart.tv/one.jpg'],
      logo: null,
    })
    const { wrapper } = await mountView()
    const playback = usePlaybackStore()
    playback.setQueue([makeSong('a', { artist: 'Artist A' })], 0)
    await flushPromises()
    expect(backgroundOf(wrapper)).toBe('https://assets.fanart.tv/one.jpg')

    // The next artist's lookup never resolves, so the old image must not
    // stay behind the new song.
    vi.mocked(getArtistArt).mockReturnValue(new Promise(() => {}))
    playback.setQueue([makeSong('b', { artist: 'Artist B' })], 0)
    await flushPromises()

    expect(backgroundOf(wrapper)).toBeNull()
  })

  it('offers to hide the artwork only once there is a background', async () => {
    const without = await mountView()
    usePlaybackStore().setQueue([makeSong('a', { artist: 'Artist A' })], 0)
    await flushPromises()
    expect(artworkToggle(without.wrapper)).toBeUndefined()

    const { wrapper } = await mountWithBackground()
    expect(artworkToggle(wrapper)).toBeDefined()
  })

  it('offers to cycle backgrounds only when the artist has more than one', async () => {
    const { wrapper } = await mountWithBackground()
    expect(backgroundCycle(wrapper)).toBeDefined()

    vi.mocked(getArtistArt).mockResolvedValue({
      banner: null,
      background: 'https://assets.fanart.tv/solo.jpg',
      backgrounds: ['https://assets.fanart.tv/solo.jpg'],
      logo: null,
    })
    const single = await mountView()
    usePlaybackStore().setQueue([makeSong('a', { artist: 'Artist A' })], 0)
    await flushPromises()

    expect(backgroundCycle(single.wrapper)).toBeUndefined()
  })

  it('steps to the next background and wraps back around', async () => {
    const { wrapper } = await mountWithBackground()
    expect(backgroundOf(wrapper)).toBe('https://assets.fanart.tv/bg.jpg')

    await backgroundCycle(wrapper)!.trigger('click')
    await flushPromises()
    expect(backgroundOf(wrapper)).toBe('https://assets.fanart.tv/bg2.jpg')

    await backgroundCycle(wrapper)!.trigger('click')
    await flushPromises()
    expect(backgroundOf(wrapper)).toBe('https://assets.fanart.tv/bg.jpg')
  })

  it('hides the artwork by default once a background is loaded, and shows it when asked', async () => {
    const { wrapper } = await mountWithBackground()

    const vm = wrapper.vm as unknown as {
      artworkHidden: boolean
      ambientStyle: { background: string }
    }
    // Default: hidden, so the artist background is what the screen is about.
    expect(vm.artworkHidden).toBe(true)
    expect(vm.ambientStyle.background).toBe('none')
    expect(wrapper.find('.now-playing__art-wrap').exists()).toBe(false)
    // The root class the corner-text and readable-lyrics CSS hang off.
    expect(wrapper.classes()).toContain('now-playing--artwork-hidden')
    // The button reads as "show the artwork", so it starts unlit and only
    // lights up once the artwork is actually what is on screen.
    expect(artworkToggle(wrapper)!.props('color')).toBeUndefined()

    await artworkToggle(wrapper)!.trigger('click')

    expect(vm.artworkHidden).toBe(false)
    expect(wrapper.find('.now-playing__art-wrap').exists()).toBe(true)
    expect(artworkToggle(wrapper)!.props('color')).toBe('primary')
    // Shown over the artist's photo, the wash only darkens: the cover's
    // colour on a sharp photo would read as a colour cast.
    expect(vm.ambientStyle.background).toBe('rgba(var(--v-theme-background), 0.55)')
  })

  it('does not hide the artwork when there is no background to reveal', async () => {
    // A preference left on from an artist Fanart.tv had a background for
    // must not blank the artwork for one it does not.
    localStorage.setItem('beacon.nowPlayingHideArtwork', 'true')
    const { wrapper } = await mountView()
    usePlaybackStore().setQueue([makeSong('a', { artist: 'Artist A' })], 0)
    await flushPromises()

    expect(artworkToggle(wrapper)).toBeUndefined()
    expect((wrapper.vm as unknown as { artworkHidden: boolean }).artworkHidden).toBe(false)
    expect(wrapper.find('.now-playing__art-wrap').exists()).toBe(true)
  })

  it('colours the visualizer bars with the background colour once it is loaded', async () => {
    vi.mocked(extractDominantColor).mockResolvedValue([200, 60, 60] as [number, number, number])
    const { wrapper } = await mountWithBackground()

    const color = (wrapper.vm as unknown as { visualizerColor: string }).visualizerColor
    const [r, g, b] = color.split(',').map((part) => Number(part.trim()))
    // Red-dominant and bright (visualizerBarColor lifts it), not the amber.
    expect(r).toBeGreaterThan(g!)
    expect(r).toBeGreaterThan(b!)
    expect(color).not.toBe('245, 169, 78')
  })

  it('colours the bars with the cover without a Fanart.tv background', async () => {
    vi.mocked(extractDominantColor).mockResolvedValue([60, 200, 60] as [number, number, number])
    const { wrapper } = await mountView()
    usePlaybackStore().setQueue([makeSong('a', { artist: 'Artist A', coverArtId: 'c1' })], 0)
    await flushPromises()

    const color = (wrapper.vm as unknown as { visualizerColor: string }).visualizerColor
    const [r, g, b] = color.split(',').map((part) => Number(part.trim()))
    expect(g).toBeGreaterThan(r!)
    expect(g).toBeGreaterThan(b!)
  })

  it("prefers the background's colour over the cover's for the bars", async () => {
    vi.mocked(extractDominantColor).mockImplementation(async (url: string) =>
      url.includes('fanart.tv') ? [200, 60, 60] : [60, 200, 60],
    )
    vi.mocked(getArtistArt).mockResolvedValue({
      banner: null,
      background: 'https://assets.fanart.tv/bg.jpg',
      backgrounds: ['https://assets.fanart.tv/bg.jpg'],
      logo: null,
    })
    const { wrapper } = await mountView()
    usePlaybackStore().setQueue([makeSong('a', { artist: 'Artist A', coverArtId: 'c1' })], 0)
    await flushPromises()

    const color = (wrapper.vm as unknown as { visualizerColor: string }).visualizerColor
    const [r, g] = color.split(',').map((part) => Number(part.trim()))
    expect(r).toBeGreaterThan(g!)
  })

  it('borrows the background colour as the app accent, and hands it back on unmount', async () => {
    vi.mocked(extractDominantColor).mockResolvedValue([200, 60, 60] as [number, number, number])
    const { wrapper, host } = await mountWithBackground()
    const borrowed = (wrapper.vm as unknown as { visualizerColor: string }).visualizerColor

    expect(appAccent.value).toBe(borrowed)
    expect(appAccent.value).not.toBe(DEFAULT_APP_ACCENT)

    host.unmount()
    expect(appAccent.value).toBe(DEFAULT_APP_ACCENT)
  })

  it('keeps the bars and the app accent in the theme when following the background is off', async () => {
    vi.mocked(extractDominantColor).mockResolvedValue([200, 60, 60] as [number, number, number])
    useAppearanceStore().setAdaptiveAccent(false)
    const { wrapper } = await mountWithBackground()

    expect((wrapper.vm as unknown as { visualizerColor: string }).visualizerColor).toBe(
      themeAccent.value,
    )
    expect(appAccent.value).toBe(DEFAULT_APP_ACCENT)
    // Nothing lent at all - not even the theme's accent run through the
    // contrast lift, which would still shift it over a light photo.
    const presentation = wrapper.findComponent({ name: 'NowPlayingPresentation' })
    expect((presentation.vm as unknown as { borrowedAccent: string | null }).borrowedAccent).toBe(
      null,
    )
  })

  it('does not look anything up when Fanart.tv is switched off', async () => {
    useFanartStore().enabled = false
    vi.mocked(getArtistArt).mockResolvedValue({
      banner: null,
      background: 'https://assets.fanart.tv/bg.jpg',
      backgrounds: ['https://assets.fanart.tv/bg.jpg', 'https://assets.fanart.tv/bg2.jpg'],
      logo: null,
    })
    const { wrapper } = await mountView()
    usePlaybackStore().setQueue([makeSong('a', { artist: 'Artist A' })], 0)
    await flushPromises()

    expect(getArtistArt).not.toHaveBeenCalled()
    expect(backgroundOf(wrapper)).toBeNull()
  })

  it('picks a fresh background on a new track by the same artist', async () => {
    const { wrapper } = await mountWithBackground()
    vi.mocked(getArtistArt).mockClear()

    usePlaybackStore().setQueue([makeSong('b', { artist: 'Artist A' })], 0)
    await flushPromises()

    expect(getArtistArt).toHaveBeenCalledWith('Artist A', undefined)
    expect(backgroundOf(wrapper)).toBe('https://assets.fanart.tv/bg.jpg')
  })

  it('keeps the current background while a same-artist change reloads', async () => {
    const { wrapper } = await mountWithBackground()
    vi.mocked(getArtistArt).mockReturnValue(new Promise(() => {}))

    usePlaybackStore().setQueue([makeSong('b', { artist: 'Artist A' })], 0)
    await flushPromises()

    // Not dropped to the cover while the new pick is in flight.
    expect(backgroundOf(wrapper)).toBe('https://assets.fanart.tv/bg.jpg')
  })
})

describe('NowPlayingView next up', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    withAnalyser(true)
    appAccent.value = DEFAULT_APP_ACCENT
    vi.mocked(getArtistArt).mockReset().mockResolvedValue(null)
    vi.mocked(extractDominantColor).mockReset().mockResolvedValue(null)
  })

  const first = () =>
    makeSong('a', { artist: 'Artist A', title: 'First Song', album: 'First Album' })
  const second = () =>
    makeSong('b', { artist: 'Artist B', title: 'Second Song', album: 'Second Album' })

  /** Mounts with a Fanart.tv background (so the artwork hides and the corner
   * exists) and a queue, already playing. */
  async function mountWithQueue(songs: Song[], compact = false) {
    vi.mocked(getArtistArt).mockImplementation(async (name: string) => ({
      banner: null,
      background: `https://assets.fanart.tv/${name}.jpg`,
      backgrounds: [`https://assets.fanart.tv/${name}.jpg`],
      logo: null,
    }))
    const mounted = await mountView({ compact })
    const playback = usePlaybackStore()
    playback.setQueue(songs, 0)
    playback.isPlaying = true
    await flushPromises()
    return { ...mounted, playback }
  }

  /** The stack's panel keys, left to right - `['a', 'chevrons', 'b']` when
   * the next track is announced, `['a']` otherwise. */
  function panelKeys(wrapper: VueWrapper): string[] {
    return (wrapper.vm as unknown as { cornerPanels: { key: string }[] }).cornerPanels.map(
      (panel) => panel.key,
    )
  }

  it('announces the next track in the corner near the end of the current one', async () => {
    const { wrapper, playback } = await mountWithQueue([first(), second()])
    playback.duration = 100

    playback.localPosition = 50
    await flushPromises()
    expect(panelKeys(wrapper)).toEqual(['a'])

    playback.localPosition = 92
    await flushPromises()
    // Current, the chevrons between, then the next track.
    expect(panelKeys(wrapper)).toEqual(['a', 'chevrons', 'b'])
    // The next panel's labels render (the current's are the first).
    expect(wrapper.findAll('.now-playing__title')[1]!.text()).toContain('Second Song')
  })

  /** The next panel's eyebrow, with how the next song comes in. */
  function nextEyebrow(wrapper: VueWrapper): string | undefined {
    const panels = (wrapper.vm as unknown as { cornerPanels: NowPlayingPanel[] }).cornerPanels
    const next = panels.at(-1)
    return next && [next.eyebrow, next.transition?.label].filter(Boolean).join(' · ')
  }

  /** What hovering the next panel's "Crossfade" tells. */
  function nextHint(wrapper: VueWrapper): string | null | undefined {
    const panels = (wrapper.vm as unknown as { cornerPanels: NowPlayingPanel[] }).cornerPanels
    return panels.at(-1)?.transition?.hint
  }
  const t = (key: string): string => i18n.global.t(key)

  function transition(over: Partial<MixTransition>): MixTransition {
    return {
      song_id: 'a',
      queue_index: 0,
      kind: 'crossfade',
      start: 175,
      change: 183,
      bpm: null,
      bpm_out: null,
      no_beatmix: null,
      next_song_id: 'b',
      next_queue_index: 1,
      end: 8,
      ...over,
    }
  }

  it('announces a crossfade NEXT_UP_SECONDS before the change, not before the end', async () => {
    const { wrapper, playback } = await mountWithQueue([first(), second()])
    playback.duration = 200
    playback.mixTransitions = [transition({})]

    playback.localPosition = 167
    await flushPromises()
    expect(panelKeys(wrapper)).toEqual(['a'])

    playback.localPosition = 169
    await flushPromises()
    expect(panelKeys(wrapper)).toEqual(['a', 'chevrons', 'b'])
    expect(nextEyebrow(wrapper)).toContain(t('home.nextUpCrossfade'))
  })

  it('tells on hover why a crossfade is not a beatmix', async () => {
    const { wrapper, playback } = await mountWithQueue([first(), second()])
    playback.duration = 200
    playback.mixTransitions = [transition({ no_beatmix: 'tempo_apart', bpm_out: 128, bpm: 98 })]
    playback.localPosition = 169
    await flushPromises()
    expect(nextHint(wrapper)).toContain(t('home.noBeatmix.tempoApart'))
    expect(nextHint(wrapper)).toContain('128')

    playback.mixTransitions = [transition({ no_beatmix: 'too_late' })]
    await flushPromises()
    expect(nextHint(wrapper)).toContain(t('home.noBeatmix.tooLate'))
    // A crossfade connect gives no reason for has nothing to hover.
    playback.mixTransitions = [transition({})]
    await flushPromises()
    expect(nextHint(wrapper)).toBeNull()
  })

  it('announces a beatmix from its ease into the next tempo, when that comes earlier', async () => {
    const { wrapper, playback } = await mountWithQueue([first(), second()])
    playback.duration = 200
    playback.mixTransitions = [transition({ kind: 'beatmix', start: 150, change: 175, bpm: 124 })]

    playback.localPosition = 151
    await flushPromises()
    expect(panelKeys(wrapper)).toEqual(['a', 'chevrons', 'b'])
    expect(nextEyebrow(wrapper)).toContain(t('home.nextUpBeatmix'))
    expect(nextEyebrow(wrapper)).toContain('124')
  })

  it('holds the previous song in the corner until it has faded away', async () => {
    const { wrapper, playback } = await mountWithQueue([first(), second()])
    playback.duration = 200
    playback.mixTransitions = [transition({})]
    // The change: the next song is the current one, the first still heard.
    playback.currentIndex = 1
    playback.localPosition = 4
    await flushPromises()
    expect(panelKeys(wrapper)).toEqual(['a', 'chevrons', 'b'])
    expect(nextEyebrow(wrapper)).toContain(t('home.nextUpCrossfade'))

    playback.localPosition = 8
    await flushPromises()
    expect(panelKeys(wrapper)).toEqual(['b'])
  })

  it('does not announce the change out of the last time the song played', async () => {
    const { wrapper, playback } = await mountWithQueue([first(), second()])
    playback.duration = 100
    playback.mixTransitions = [transition({ start: 22, change: 24, passed: true })]
    playback.localPosition = 29
    await flushPromises()
    expect(panelKeys(wrapper)).toEqual(['a'])
  })

  it("goes by the end again when the mix's transition is another song's", async () => {
    const { wrapper, playback } = await mountWithQueue([first(), second()])
    playback.duration = 100
    playback.mixTransitions = [transition({ song_id: 'z', start: 10, change: 20 })]

    playback.localPosition = 50
    await flushPromises()
    expect(panelKeys(wrapper)).toEqual(['a'])

    playback.localPosition = 92
    await flushPromises()
    expect(nextEyebrow(wrapper)).toBe(t('home.nextUp'))
  })

  it('with the artwork shown, announces the next song as a line under it', async () => {
    vi.mocked(getArtistArt).mockReset().mockResolvedValue(null)
    const { wrapper } = await mountView()
    const playback = usePlaybackStore()
    playback.setQueue([first(), second()], 0)
    playback.isPlaying = true
    playback.duration = 200
    playback.mixTransitions = [transition({})]
    playback.localPosition = 160
    await flushPromises()
    expect(wrapper.find('.now-playing__next-up-line').exists()).toBe(false)

    playback.localPosition = 169
    await flushPromises()
    const panels = (wrapper.vm as unknown as { cornerPanels: NowPlayingPanel[] }).cornerPanels
    // No second panel: the line belongs to the one under the artwork.
    expect(panels.map((panel) => panel.key)).toEqual(['a'])
    const line = wrapper.find('.now-playing__next-up-line').text()
    expect(line).toContain('Second Song')
    expect(line).toContain(t('home.nextUpCrossfade'))
  })

  it('keeps the current track when it is the last one', async () => {
    const { wrapper, playback } = await mountWithQueue([first()])
    playback.duration = 100
    playback.localPosition = 95
    await flushPromises()

    expect(panelKeys(wrapper)).toEqual(['a'])
  })

  it('announces nothing for radio, which has no next track', async () => {
    const { wrapper, playback } = await mountWithQueue([first(), second()])
    playback.radioStation = {
      id: 'r1',
      name: 'Chill FM',
      streamUrl: 'https://x/chill',
      homePageUrl: null,
    }
    playback.duration = 100
    playback.localPosition = 95
    await flushPromises()

    expect((wrapper.vm as unknown as { nextSong: Song | null }).nextSong).toBeNull()
    expect(panelKeys(wrapper)).toEqual(['radio'])
  })

  it('does not announce while paused', async () => {
    const { wrapper, playback } = await mountWithQueue([first(), second()])
    playback.isPlaying = false
    playback.duration = 100
    playback.localPosition = 95
    await flushPromises()

    expect(panelKeys(wrapper)).toEqual(['a'])
  })

  it('shows no next-up card on a phone, where there is no room', async () => {
    const { wrapper, playback } = await mountWithQueue([first(), second()], true)
    playback.duration = 100
    playback.localPosition = 92
    await flushPromises()

    expect(panelKeys(wrapper)).toEqual(['a'])
    // The preload still runs there - that is the part that matters on a phone.
    expect(getArtistArt).toHaveBeenCalledWith('Artist B', undefined)
  })

  it("preloads the next track's Fanart.tv background", async () => {
    await mountWithQueue([first(), second()])

    expect(getArtistArt).toHaveBeenCalledWith('Artist B', undefined)
    expect(preloadImage).toHaveBeenCalledWith('https://assets.fanart.tv/Artist B.jpg')
  })

  it('uses the preloaded answer on the change instead of looking it up again', async () => {
    const { wrapper, playback } = await mountWithQueue([first(), second()])
    expect(getArtistArt).toHaveBeenCalledWith('Artist B', undefined)
    vi.mocked(getArtistArt).mockClear()

    // The change to the next track: its artist was already preloaded, so
    // there is no second lookup and the backdrop is set straight away.
    playback.setQueue([first(), second()], 1)
    await flushPromises()

    expect(getArtistArt).not.toHaveBeenCalled()
    expect((wrapper.vm as unknown as { artistBackground: string | null }).artistBackground).toBe(
      'https://assets.fanart.tv/Artist B.jpg',
    )
  })
})
