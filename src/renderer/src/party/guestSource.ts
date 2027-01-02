import {
  computed,
  defineAsyncComponent,
  markRaw,
  reactive,
  ref,
  watch,
  type ComputedRef,
  type WatchStopHandle,
} from 'vue'
import GuestCover from './components/GuestCover.vue'
import GuestMilkdropButton from './components/GuestMilkdropButton.vue'
import { i18n } from '@/i18n'
import { extractDominantColor } from '@/services/colorExtractor'
import { fanartImageWidth } from '@/services/connect/fanartWidth'
import { resampleBands } from '@/services/visualizerBands'
import { visualizerBarColor } from '@/services/visualizerColor'
import { BUILTIN_PRESETS } from '@/services/milkdrop/presets'
import { forgetTooHeavy } from '@/services/milkdrop/deviceLimits'
import { pickDrawablePreset } from '@/services/milkdrop/presetRotation'
import { canShowMilkdrop, visualizerFeed, type VisualizerFeed } from '@/services/visualizerControl'
import type { MilkdropCover } from '@/services/milkdrop/textures'
import { decodeWaveform } from '@/services/milkdrop/waveform'
import type { GuestRadio, GuestSong } from './api'
import { closingLine, hasWords, SongEntry, titleLine } from '@/services/milkdrop/lyricTitle'
import { BACKDROP_URL, LISTEN_VISUALIZER_URL, VISUALIZER_URL } from './api'
import { usePartyGuestStore } from './store'
import type {
  NowPlayingPanel,
  NowPlayingRadio,
  NowPlayingSong,
  NowPlayingSource,
} from '@/components/now-playing/source'

// The app's amber, as NowPlayingView falls back to it.
const FALLBACK_COLOR = '245, 169, 78'

// The app's cast smoothing (see NowPlayingView's SMOOTHING_CAST): the
// guest's feed is the same ~23ms backend frames.
const SMOOTHING_CAST = 0.3

// Listening along: frames older than this behind what is heard are of no
// more use, and the newest are kept only as far ahead as a guest's buffer
// can plausibly be.
const LISTEN_FRAMES_BEHIND_SECONDS = 1
const LISTEN_FRAMES_AHEAD_SECONDS = 30

// Stream time, bands, and for Milkdrop the samples (base64 as sent,
// decoded in place the first time a frame is shown).
type ListenFrame = [number, number[], (string | Uint8Array)?]

/** The latest frame at or before `time`, dropping the ones before it. */
export function takeListenFrame(frames: ListenFrame[], time: number): ListenFrame | null {
  let index = -1
  for (let i = 0; i < frames.length && frames[i]![0] <= time; i++) index = i
  if (index < 0) return null
  const frame = frames[index]!
  const stale = frames.findIndex((frame) => frame[0] >= time - LISTEN_FRAMES_BEHIND_SECONDS)
  frames.splice(0, Math.min(stale < 0 ? frames.length : stale, index))
  return frame
}

function frameWaveform(frame: ListenFrame | null): Uint8Array | null {
  const wave = frame?.[2]
  if (wave === undefined) return null
  if (typeof wave === 'string') frame![2] = decodeWaveform(wave)
  return frame![2] as Uint8Array
}

/** The song's cover for Milkdrop, the same URL the page shows it from (so
 * usually from the browser's cache): same-origin bytes, which WebGL may
 * read. */
function guestMilkdropCover(url: string | null): MilkdropCover | null {
  if (!url) return null
  return {
    key: url,
    async load(signal) {
      const response = await fetch(url, { credentials: 'include', signal })
      return response.ok ? response.blob() : null
    },
  }
}

// How long before a track ends the corner starts announcing the next one,
// matching NowPlayingView's own NEXT_UP_SECONDS.
const NEXT_UP_SECONDS = 15

type Preference = 'showLyrics' | 'showVisualizer' | 'largeArtwork' | 'milkdrop'
const PREFERENCE_KEY = 'beacon_party_view'

function readPreferences(): Partial<Record<Preference, boolean>> {
  try {
    return JSON.parse(localStorage.getItem(PREFERENCE_KEY) ?? '{}')
  } catch {
    return {}
  }
}

function readPreference(name: Preference, fallback: boolean): boolean {
  return readPreferences()[name] ?? fallback
}

function toNowPlayingSong(song: GuestSong | null): NowPlayingSong | null {
  if (!song) return null
  return {
    id: song.id,
    title: song.title,
    artist: song.artist ?? '',
    album: song.album ?? '',
    artistId: '',
    albumId: '',
    coverArtId: null,
    coverUrl: song.cover,
    wishedBy: song.wished_by ?? null,
  }
}

function toNowPlayingRadio(radio: GuestRadio | null): NowPlayingRadio | null {
  if (!radio) return null
  return {
    name: radio.name,
    nowPlaying: radio.now_playing,
    favicon: null,
    logoUrl: radio.logo,
    titleLog: [],
    titleLogComplete: true,
    searchQuery: '',
    searchPending: false,
    hasActiveSearch: false,
  }
}

/** The guest page's Now Playing source: the party snapshot through
 * `party/store.ts`, plus the guest's own view preferences, colour
 * extraction and visualizer feed. The app's presentation renders it exactly
 * as it renders the host's. */
export function useGuestNowPlayingSource(
  opts: { isCompact?: () => boolean; isOnScreen?: () => boolean } = {},
): {
  source: NowPlayingSource
  dispose: () => void
} {
  const store = usePartyGuestStore()
  // A phone has no room for a second card, as in the app.
  const isCompact = opts.isCompact ?? (() => false)
  // The source outlives the presentation (a phone shows one tab at a time),
  // so the visualizer feed has to ask whether anyone is looking.
  const isOnScreen = opts.isOnScreen ?? (() => true)

  const showLyrics = ref(readPreference('showLyrics', true))
  const showVisualizer = ref(readPreference('showVisualizer', true))
  const largeArtwork = ref(readPreference('largeArtwork', false))
  const coverColor = ref<string | null>(null)
  const backdropColor = ref<string | null>(null)
  // Which of the artist's backgrounds this guest stepped to; null is the
  // host's.
  const backdropIndex = ref<number | null>(null)
  const showMilkdrop = ref(readPreference('milkdrop', false))
  const milkdropPreset = ref<string | null>(null)
  const bands = ref<number[] | null>(null)
  // Milkdrop's samples from the cast feed: plain, read every frame.
  let castWaveform: Uint8Array | null = null
  let visualizerEvents: EventSource | null = null
  // Listening along: the stream's own frames, by stream time, shown once
  // this guest hears them. Plain, not reactive - sampled per animation frame.
  let listenFrames: ListenFrame[] = []
  let listenVisualizerEvents: EventSource | null = null

  function persist(name: Preference, value: boolean): void {
    try {
      localStorage.setItem(PREFERENCE_KEY, JSON.stringify({ ...readPreferences(), [name]: value }))
    } catch {
      // Not remembered, still switched for now.
    }
  }

  // While listening along, the song this guest hears, a few seconds behind
  // the host (see party/store.ts's displaySong).
  const song: ComputedRef<NowPlayingSong | null> = computed(() =>
    toNowPlayingSong(store.displaySong),
  )
  const radio: ComputedRef<NowPlayingRadio | null> = computed(() =>
    toNowPlayingRadio(store.snapshot?.radio ?? null),
  )
  const playing = computed(() => store.displayPlaying)
  const duration = computed(() => store.displayDuration)
  const artworkLarge = computed(() => largeArtwork.value || !store.snapshot?.backdrop)
  // Under Milkdrop the song sits small in the corner, as in the app
  // (NowPlayingView's artworkHidden): the picture is the visualization.
  const artworkHidden = computed(
    () => milkdropActive.value || (Boolean(store.snapshot?.backdrop) && !artworkLarge.value),
  )

  const backdropSource = computed<string | null>(() => {
    const snap = store.snapshot
    if (snap?.backdrop && snap.current_song) {
      // Keyed by artist so a new artist's picture is a new URL; the host's
      // pick until this guest steps on.
      const params = new URLSearchParams({ artist: snap.current_song.artist ?? '' })
      if (backdropIndex.value !== null) params.set('index', String(backdropIndex.value))
      const width = fanartImageWidth()
      if (width) params.set('w', String(width))
      return `${BACKDROP_URL}?${params.toString()}`
    }
    // A station logo is no backdrop, as in the app.
    return snap?.current_song?.cover ?? null
  })

  const accentColor = computed(() => coverColor.value ?? FALLBACK_COLOR)
  const ambientStyle = computed<Record<string, string>>(() => {
    if (artworkHidden.value) return { background: 'none' }
    if (store.snapshot?.backdrop) return { background: 'rgba(18, 20, 28, 0.55)' }
    return {
      background: `radial-gradient(ellipse 65% 55% at 50% 32%, rgba(${accentColor.value}, 0.35), rgba(18, 20, 28, 0) 70%), rgba(18, 20, 28, 0.55)`,
    }
  })
  const glowColor = computed(
    () =>
      `radial-gradient(circle, rgba(${accentColor.value}, 0.55) 0%, rgba(${accentColor.value}, 0) 70%)`,
  )

  const next = computed<NowPlayingSong | null>(() => {
    if (radio.value) return null
    const upcoming = store.snapshot?.upcoming?.[0]
    return toNowPlayingSong(upcoming ?? null)
  })
  /** Whether the corner should announce the next song: a wide screen, the
   * artwork hidden (where the small cover + labels live), a next one, and
   * the current track within NEXT_UP_SECONDS of its end. */
  const nextUpActive = computed(() => {
    if (isCompact() || !artworkHidden.value || !next.value || !playing.value) return false
    const total = duration.value
    return total > 0 && total - store.position <= NEXT_UP_SECONDS
  })

  const lyrics = computed(() => store.currentLyrics)
  const entry = new SongEntry()
  // While listening along the bars come from the stream itself, so they
  // exist during the host's local playback too.
  const visualizerAvailable = computed(() =>
    Boolean((store.listening || store.snapshot?.casting) && song.value),
  )
  // Not under Milkdrop, as in the app: the picture is the visualization.
  const visualizerActive = computed(
    () =>
      showVisualizer.value && visualizerAvailable.value && playing.value && !milkdropActive.value,
  )
  // Always a shipped preset - the host's uploads are theirs.
  const milkdropAvailable = computed(() => canShowMilkdrop(visualizerAvailable.value, isCompact()))
  const milkdropActive = computed(() => showMilkdrop.value && milkdropAvailable.value)
  const builtinKeys = BUILTIN_PRESETS.map((entry) => entry.key)
  function pickMilkdropPreset(): void {
    milkdropPreset.value = pickDrawablePreset(builtinKeys, milkdropPreset.value)
  }
  /** Which feed the page needs: Milkdrop's takes the samples along, and
   * keeps coming while the bars themselves are switched off. */
  const feedKind = computed<VisualizerFeed>(() =>
    visualizerFeed(
      isOnScreen() && playing.value && visualizerAvailable.value,
      milkdropActive.value,
      visualizerActive.value,
    ),
  )
  const visualizerColor = computed(() =>
    visualizerBarColor(store.snapshot?.backdrop ? backdropColor.value : coverColor.value),
  )

  const eyebrow = computed(() => {
    if (radio.value) return i18n.global.t('home.radioEyebrow')
    return playing.value ? i18n.global.t('home.nowPlaying') : i18n.global.t('home.paused')
  })

  const panels = computed<NowPlayingPanel[]>(() => {
    const list: NowPlayingPanel[] = []
    const current = song.value
    if (current) {
      list.push({
        key: current.id,
        kind: 'song',
        song: current,
        eyebrow: eyebrow.value,
        title: current.title,
        radioTag: null,
      })
    } else if (radio.value) {
      const station = radio.value
      list.push({
        key: 'radio',
        kind: 'song',
        song: null,
        eyebrow: eyebrow.value,
        title: station.nowPlaying ?? station.name,
        radioTag: station.nowPlaying ? station.name : null,
      })
    }
    const upcoming = next.value
    if (nextUpActive.value && upcoming) {
      list.push({
        key: 'chevrons',
        kind: 'chevrons',
        song: null,
        eyebrow: '',
        title: '',
        radioTag: null,
      })
      list.push({
        key: upcoming.id,
        kind: 'song',
        song: upcoming,
        eyebrow: i18n.global.t('home.nextUp'),
        title: upcoming.title,
        radioTag: null,
      })
    }
    return list
  })

  function feedUrl(url: string, waveform: boolean): string {
    return waveform ? `${url}?waveform=1` : url
  }

  function openVisualizer(waveform: boolean): void {
    if (visualizerEvents) return
    visualizerEvents = new EventSource(feedUrl(VISUALIZER_URL, waveform), {
      withCredentials: true,
    })
    visualizerEvents.onmessage = (event: MessageEvent<string>) => {
      const frame = JSON.parse(event.data) as { bands: number[]; waveform?: string }
      bands.value = frame.bands
      castWaveform = frame.waveform ? decodeWaveform(frame.waveform) : null
    }
  }

  function closeVisualizer(): void {
    visualizerEvents?.close()
    visualizerEvents = null
    bands.value = null
    castWaveform = null
  }

  function openListenVisualizer(waveform: boolean): void {
    if (listenVisualizerEvents) return
    listenFrames = []
    listenVisualizerEvents = new EventSource(feedUrl(LISTEN_VISUALIZER_URL, waveform), {
      withCredentials: true,
    })
    listenVisualizerEvents.onmessage = (event: MessageEvent<string>) => {
      const data = JSON.parse(event.data) as { frames: ListenFrame[] }
      listenFrames.push(...data.frames)
      const heard = store.heardTimeNow()
      const newest = listenFrames.at(-1)?.[0] ?? 0
      const floor = (heard ?? newest) - LISTEN_FRAMES_AHEAD_SECONDS
      if ((listenFrames[0]?.[0] ?? 0) < floor) {
        listenFrames = listenFrames.filter((frame) => frame[0] >= floor)
      }
    }
  }

  function closeListenVisualizer(): void {
    listenVisualizerEvents?.close()
    listenVisualizerEvents = null
    listenFrames = []
  }

  function sampleBands(): number[] | null {
    if (!store.listening) return resampleBands(bands.value)
    const heard = store.heardTimeNow()
    if (heard === null) return null
    return resampleBands(takeListenFrame(listenFrames, heard)?.[1] ?? null)
  }

  function milkdropWaveform(): Uint8Array | null {
    if (!store.listening) return castWaveform
    const heard = store.heardTimeNow()
    return heard === null ? null : frameWaveform(takeListenFrame(listenFrames, heard))
  }

  async function loadColor(url: string, target: 'coverColor' | 'backdropColor'): Promise<void> {
    const rgb = await extractDominantColor(url, 'high')
    // The song or the picture may have changed while this loaded.
    const current = target === 'coverColor' ? song.value?.coverUrl : backdropSource.value
    if (url !== current) return
    const value = rgb ? rgb.join(', ') : null
    if (target === 'coverColor') coverColor.value = value
    else backdropColor.value = value
  }

  const stops: WatchStopHandle[] = [
    // The song's cover only: the app keeps its amber for a station, which
    // is also what keeps a dark logo readable against the glow.
    watch(
      () => song.value?.coverUrl,
      (url) => {
        coverColor.value = null
        if (url) void loadColor(url, 'coverColor')
      },
      { immediate: true },
    ),
    // immediate: the picture already there when the page opens needs its
    // colour as much as the next one.
    // On the URL alone: every snapshot is a new object, and resetting the
    // colour on each one flashed the bars and the app accent to amber.
    watch(
      backdropSource,
      (url) => {
        backdropColor.value = null
        if (url && store.snapshot?.backdrop) void loadColor(url, 'backdropColor')
      },
      { immediate: true },
    ),
    watch(
      () => song.value?.artist,
      () => {
        backdropIndex.value = null
      },
    ),
    // A change of kind opens the feed again: its URL says which it is.
    watch(
      () => (store.listening ? 'none' : feedKind.value),
      (kind) => {
        closeVisualizer()
        if (kind !== 'none') openVisualizer(kind === 'waveform')
      },
      { immediate: true },
    ),
    watch(
      () => (store.listening ? feedKind.value : 'none'),
      (kind) => {
        closeListenVisualizer()
        if (kind !== 'none') openListenVisualizer(kind === 'waveform')
      },
      { immediate: true },
    ),
    // A new preset with every song, the app's own default.
    watch(
      () => (milkdropActive.value ? (song.value?.id ?? null) : null),
      (id) => {
        if (id !== null) pickMilkdropPreset()
      },
      { immediate: true },
    ),
  ]

  const source: NowPlayingSource = reactive({
    song,
    radio,
    position: computed(() => store.position),
    playing,
    glowColor,
    ambientStyle,
    backdrop: reactive({
      source: backdropSource,
      isArtist: computed(() => Boolean(store.snapshot?.backdrop)),
      // The guest steps through the artist's backgrounds on its own; only
      // the count is known, which is what the toolbar's cycle button checks.
      backgrounds: computed(() => {
        const count = store.snapshot?.backdrop_count ?? 0
        return count > 0 ? Array.from<string>({ length: count }).fill('') : []
      }),
    }),
    lyrics: reactive({
      lines: computed(() => lyrics.value?.lines ?? []),
      synced: computed(() => lyrics.value?.synced ?? false),
      offset: computed(() => lyrics.value?.offset ?? 0),
      songKey: computed(() => lyrics.value?.song_id ?? null),
      loading: computed(() => store.lyricsLoading),
      status: computed(() => {
        if (lyrics.value?.lines.length || !song.value) return null
        return store.lyricsLoading
          ? i18n.global.t('lyrics.searching')
          : i18n.global.t('lyrics.notFound')
      }),
      sourceLabel: null,
      sourceUrl: null,
      shared: false,
      credits: [],
    }),
    visualizer: reactive({
      available: visualizerAvailable,
      active: visualizerActive,
      color: visualizerColor,
      smoothing: SMOOTHING_CAST,
      sample: sampleBands,
      debug: null,
    }),
    // Always from the feed connect sends: the page's own <audio> (listening
    // along) is never tapped, as the bars never tap it either.
    milkdrop: reactive({
      available: milkdropAvailable,
      active: milkdropActive,
      playing,
      preset: milkdropPreset,
      mode: 'cast' as const,
      cover: computed(() => guestMilkdropCover(song.value?.coverUrl ?? null)),
      // The page has no way to Fanart.tv; the title is lettered instead.
      logo: null,
      nextLogo: null,
      waveform: milkdropWaveform,
      beat: () => null,
      lyric: () => null,
      hintAtLyrics: () => false,
      title: () => {
        if (!song.value) return null
        const from = entry.at(song.value.id, store.position, performance.now())
        const repeats = !hasWords(lyrics.value?.lines ?? [])
        return (
          closingLine(song.value, store.position, duration.value) ??
          titleLine(song.value, store.position, undefined, {
            duration: duration.value,
            from,
            repeats,
          })
        )
      },
      analyser: null,
    }),
    // Always Beacon: the listener's own theme on this same origin is not
    // the guest's, and this page's Vuetify has only Beacon's definitions.
    appearance: { preference: { theme: 'beacon', customThemes: [] }, adaptiveAccent: true },
    capabilities: reactive({
      fullscreen: true,
      artistLinks: false,
      titleLog: false,
      autoplay: false,
      debug: false,
      lyricsTools: false,
      favorite: false,
      songMenu: false,
      equalizer: false,
    }),
    // Store-free, so the shared presentation never pulls the app's library
    // store (CoverArt's own imports) into the guest bundle.
    cover: markRaw(GuestCover),
    titleLogComponent: null,
    lyricsCandidateComponent: null,
    debugOverlayComponent: null,
    streamDebugComponent: null,
    artistCreditComponent: null,
    equalizerComponent: null,
    lightsComponent: null,
    // Async, so Butterchurn and the presets stay out of the page until a
    // guest switches Milkdrop on.
    milkdropComponent: markRaw(
      defineAsyncComponent(() => import('@/components/milkdrop/MilkdropVisualizer.vue')),
    ),
    milkdropMenuComponent: markRaw(GuestMilkdropButton),
    ui: reactive({
      lyricsOpen: computed(() => showLyrics.value),
      lyricsPlace: null,
      lyricsHinted: false,
      showVisualizer: computed(() => showVisualizer.value),
      artworkHidden,
    }),
    panels,
    searchTitles: () => {},
    loadOlderTitles: () => {},
    milkdropLyricsHint: () => {},
    switchLyrics: () => {
      showLyrics.value = !showLyrics.value
      persist('showLyrics', showLyrics.value)
    },
    toggleVisualizer: () => {
      showVisualizer.value = !showVisualizer.value
      persist('showVisualizer', showVisualizer.value)
    },
    toggleArtwork: () => {
      largeArtwork.value = !largeArtwork.value
      persist('largeArtwork', largeArtwork.value)
    },
    cycleBackground: () => {
      const count = store.snapshot?.backdrop_count ?? 0
      if (count < 2) return
      const current = backdropIndex.value ?? store.snapshot?.backdrop_index ?? 0
      backdropIndex.value = (current + 1) % count
    },
    toggleMilkdrop: () => {
      showMilkdrop.value = !showMilkdrop.value
      persist('milkdrop', showMilkdrop.value)
    },
    nextMilkdropPreset: pickMilkdropPreset,
    chooseMilkdropPreset: (key: string) => {
      forgetTooHeavy(key)
      milkdropPreset.value = key
    },
    milkdropTooHeavy: (key: string) => {
      if (milkdropPreset.value === key) pickMilkdropPreset()
    },
    seek: () => {},
    setLyricsOffset: () => {},
    resetLyricsOffset: () => {},
    loadLyricsCandidates: () => {},
    clearLyricsCandidates: () => {},
    toggleAutoplay: () => {},
    autoplayEnabled: () => false,
    toggleFavorite: () => {},
    openSongMenu: () => {},
    addDebugTitle: () => {},
  }) as NowPlayingSource

  return {
    source,
    dispose: () => {
      stops.forEach((stop) => stop())
      closeVisualizer()
      closeListenVisualizer()
    },
  }
}
