import { computed, defineAsyncComponent, markRaw, reactive, ref } from 'vue'
import ArtistCredit from '@/components/library/ArtistCredit.vue'
import CoverArt from '@/components/library/CoverArt.vue'
import RadioTitleLog from '@/components/radio/RadioTitleLog.vue'
import LyricsCandidateList from '@/components/lyrics/LyricsCandidateList.vue'
import CastStreamDebugOverlay from '@/components/player/CastStreamDebugOverlay.vue'
import VisualizerDebugOverlay from '@/components/player/VisualizerDebugOverlay.vue'
import EqualizerButton from '@/components/equalizer/EqualizerButton.vue'
import LightsButton from '@/components/lights/LightsButton.vue'
import MilkdropButton from '@/components/milkdrop/MilkdropButton.vue'
import type { Song, RadioStation } from '@/types/library'
import type { RadioFaviconRequest } from '@/services/connect/radio'
import type { RadioTitleEntry } from '@/services/connect/radioMetadata'
import type { VisualizerFrame } from '@/services/connect/types'
import { NoCoverArtError, fetchCoverArtBatched } from '@/services/connect/coverArtBatch'
import { getAudioEngine } from '@/services/audioEngine'
import { COVER_SIZE, type MilkdropCover } from '@/services/milkdrop/textures'
import type { BeatNow } from '@/services/milkdrop/beatSignal'
import { chorusLines } from '@/services/milkdrop/lyricChorus'
import { songLooks } from '@/services/milkdrop/lyricLooks'
import type { LyricNow } from '@/services/milkdrop/lyricLayer'
import type { LyricLine, SungFrom } from '@/services/lyrics/parseLrc'
import { closingLine, hasWords, SongEntry, titleLine } from '@/services/milkdrop/lyricTitle'
import { lyricsHintSeen, rememberLyricsHint } from '@/services/milkdrop/lyricsHint'
import { playbackClock } from '@/services/lights/stagePreview'
import { activeLineIndex, leadLines } from '@/services/lyrics/activeLine'
import { FILE_SOURCE, useLyricsStore } from '@/stores/lyrics'
import { useMilkdropStore } from '@/stores/milkdrop'
import { useAppearanceStore } from '@/stores/appearance'
import { lyricsPageUrl } from '@/services/lyrics/providerUrl'
import { i18n } from '@/i18n'
import type {
  NowPlayingPanel,
  NowPlayingRadio,
  NowPlayingSong,
  NowPlayingSource,
  LyricsPlace,
} from './source'

/** A song's cover for Milkdrop, through the app's cover cache. */
function milkdropCover(coverArtId: string | null): MilkdropCover | null {
  if (!coverArtId) return null
  return {
    key: coverArtId,
    async load(signal) {
      try {
        return await fetchCoverArtBatched(coverArtId, COVER_SIZE, signal)
      } catch (error) {
        if (error instanceof NoCoverArtError) return null
        throw error
      }
    },
  }
}

/** The slice of NowPlayingView the host source is built from. The view keeps
 * owning all of it (the stores, the Fanart.tv lookups, the colour
 * extraction); this only re-shapes it for the presentation, so no stage,
 * toolbar or lyrics panel has to import a store. */
export interface HostNowPlayingApi {
  currentSong: Song | null
  radioStation: RadioStation | null
  radioFavicon: RadioFaviconRequest | null
  localPosition: number
  glowColor: string
  ambientStyle: Record<string, string>
  backdropSource: string | null
  backdropIsArtist: boolean
  artistBackgrounds: string[]
  visualizerAvailable: boolean
  visualizerActive: boolean
  visualizerColor: string
  visualizerSmoothing: number
  visualizerSample: () => number[] | null
  visualizerDebug: VisualizerFrame['debug'] | null
  milkdropAvailable: boolean
  milkdropActive: boolean
  milkdropPreset: string | null
  milkdropMode: 'local' | 'cast'
  milkdropCoverArtId: string | null
  milkdropLogo: string | null | undefined
  milkdropNextLogo: string | null
  milkdropWaveform: () => Uint8Array | null
  milkdropBeat: () => BeatNow | null
  milkdropBeatsBetween: (from: number, to: number) => number[]
  isPlaying: boolean
  showLyrics: boolean
  showVisualizer: boolean
  artworkHidden: boolean
  cornerPanels: NowPlayingPanel[]
  titleLogEntries: RadioTitleEntry[]
  radioNowPlaying: string | null
  radioTitleLogComplete: boolean
  radioSearchQuery: string
  radioSearchPending: boolean
  radioHasActiveSearch: boolean
  autoplayEnabled: boolean
  /** Whether the server can top up the queue at all (song radio). */
  autoplayAvailable: boolean
  favoriteAvailable: boolean
  songMenuAvailable: boolean
  /** Casting: a phone plays without a Web Audio graph, so the speaker's
   * curve is the only one there is to set. */
  equalizerAvailable: boolean
  debugEnabled: boolean

  setLyricsOpen(open: boolean): void
  toggleVisualizer(): void
  toggleArtwork(): void
  cycleArtistBackground(): void
  toggleMilkdrop(): void
  nextMilkdropPreset(): void
  milkdropTooHeavy(key: string): void
  searchTitleLog(query: string): void
  loadOlderTitles(): void
  setLyricsOffset(offset: number): void
  seek(seconds: number): void
  loadLyricsCandidates(): void
  clearLyricsCandidates(): void
  toggleAutoplay(): void
  toggleFavorite(): void
  openSongMenu(): void
  addDebugTitle(): void
}

/** Maps the app's Song to the presentation shape. Exported so NowPlayingView
 * can build its corner panels with the same shape the source carries. */
export function toNowPlayingSong(song: Song | null): NowPlayingSong | null {
  if (!song) return null
  return {
    id: song.id,
    title: song.title,
    artist: song.artist,
    album: song.album,
    artistId: song.artistId,
    albumId: song.albumId,
    coverArtId: song.coverArtId,
    coverUrl: null,
    wishedBy: null,
    starred: song.starred,
  }
}

/** What to say when there are no lyric lines to show, or null when there
 * are. Exported so tests can build a source without the whole view.
 *
 * "Looking" covers two cases: a lookup that is running, and a song the
 * store has no answer about yet - the beat between the panel appearing and
 * the lookup starting. "None found" there would claim an outcome nobody has
 * looked for. */
export function lyricsStatus(currentSongId: string | null): string | null {
  const lyrics = useLyricsStore()
  if (lyrics.loading) return i18n.global.t('lyrics.searching')
  // Lines win: a message hiding real lyrics would be worse than one a
  // moment out of date.
  if (!lyrics.error && lyrics.lines.length > 0) return null
  if (currentSongId !== null && lyrics.songId !== currentSongId) {
    return i18n.global.t('lyrics.searching')
  }
  return i18n.global.t(lyrics.turnedOff ? 'lyrics.turnedOff' : 'lyrics.notFound')
}

export function lyricsSourceLabel(): string | null {
  const { source, turnedOff } = useLyricsStore()
  if (!source || turnedOff) return null
  return source === FILE_SOURCE ? i18n.global.t('lyrics.sourceFile') : source
}

export function lyricsSourceUrl(): string | null {
  const lyrics = useLyricsStore()
  return lyricsPageUrl(lyrics.source, lyrics.remoteId)
}

// A line leaves the picture for the next one. Word by word it would go
// unfinished if it is sung on for longer than this.
const SUNG_ON_SECONDS = 0.5

/** A line's word times, counted from its own start. */
function wordsFromStart(line: LyricLine, next?: LyricLine): SungFrom[] | undefined {
  const last = line.words?.at(-1)
  if (last && next && last.time > next.time + SUNG_ON_SECONDS) return undefined
  return line.words?.map(({ from, time }) => ({ from, time: time - line.time }))
}

const BEFORE_SINGING: LyricLine = { time: 0, text: '' }

/** The line for Milkdrop to draw: none while the lyrics panel shows them
 * already, or without timestamps. */
export function milkdropLyric(
  api: Pick<
    HostNowPlayingApi,
    'currentSong' | 'showLyrics' | 'localPosition' | 'milkdropBeatsBetween'
  >,
  /** The position as it runs on between the steps the app reports. */
  heard = api.localPosition,
): LyricNow | null {
  if (!useMilkdropStore().settings.lyrics || api.showLyrics) return null
  const lyrics = useLyricsStore()
  if (!lyrics.synced || !api.currentSong || lyrics.songId !== api.currentSong.id) return null
  const position = heard - lyrics.offset
  // One line at a time has room in the picture.
  const lines = leadLines(lyrics.lines)
  const index = activeLineIndex(lines, position)
  // Before the first line there is nothing sung, but that one to prepare.
  const line = lines[index] ?? (index < 0 && lines.length ? BEFORE_SINGING : null)
  if (!line) return null
  const starts = line.time + lyrics.offset
  const looks = songLooks(lines, api.currentSong.title)
  const next = lines[index + 1]
  const now: LyricNow = {
    key: `${lyrics.songId}:${index}`,
    text: line.text,
    into: position - line.time,
    chorus: chorusLines(lines).has(index),
    title: api.currentSong.title,
    look: looks[index],
    words: wordsFromStart(line, next),
    beats: (seconds) =>
      api.milkdropBeatsBetween(starts, starts + seconds).map((beat) => beat - starts),
  }
  // An empty line marks the end of the singing: nothing comes after it.
  if (next?.text) {
    const then = lines[index + 2]
    now.next = {
      text: next.text,
      in: next.time - position,
      after: next.time - line.time,
      lasts: then && then.time - next.time,
      look: looks[index + 1],
      words: wordsFromStart(next, then),
    }
  }
  return now
}

type LyricsSwitchApi = Pick<
  HostNowPlayingApi,
  'currentSong' | 'milkdropActive' | 'showLyrics' | 'setLyricsOpen'
>

/** Whether the picture can show this song's lyrics, or may once they are
 * loaded. */
function picturable(song: Song): boolean {
  const lyrics = useLyricsStore()
  return lyrics.songId !== song.id || lyrics.loading || lyrics.synced
}

export function lyricsPlace(api: Omit<LyricsSwitchApi, 'setLyricsOpen'>): LyricsPlace | null {
  if (!api.milkdropActive || !api.currentSong) return null
  if (api.showLyrics) return 'panel'
  return useMilkdropStore().settings.lyrics && picturable(api.currentSong) ? 'picture' : 'off'
}

/** Off, in the picture, in the panel, and round again. Lyrics without times
 * only have the panel; what was chosen for the picture stays as it is then,
 * for the next song. */
export function switchLyrics(api: LyricsSwitchApi): void {
  const place = lyricsPlace(api)
  const picture = place !== null && picturable(api.currentSong!)
  if (picture && place !== 'picture') useMilkdropStore().set({ lyrics: place === 'off' })
  api.setLyricsOpen(picture ? place === 'picture' : !api.showLyrics)
}

/** Whether pressing the lyrics button would bring lyrics into the picture,
 * and nobody was told so yet. */
export function hintAtLyrics(api: Omit<LyricsSwitchApi, 'setLyricsOpen'>): boolean {
  const lyrics = useLyricsStore()
  const place = lyricsPlace(api)
  const timed = lyrics.synced && lyrics.songId === api.currentSong?.id
  return timed && place !== null && place !== 'picture' && !lyricsHintSeen()
}

/** For Milkdrop being switched on: lyrics open in the panel move into its
 * picture, where it can show them. */
export function moveLyricsIntoPicture(
  api: Pick<HostNowPlayingApi, 'currentSong' | 'showLyrics' | 'setLyricsOpen'>,
): void {
  if (!api.showLyrics || !api.currentSong || !picturable(api.currentSong)) return
  useMilkdropStore().set({ lyrics: true })
  api.setLyricsOpen(false)
}

/** And the way back, before it is switched off: lyrics on screen stay there.
 * Milkdrop keeps them in its picture for the next time. */
export function moveLyricsOutOfPicture(api: LyricsSwitchApi): void {
  if (lyricsPlace(api) === 'picture') api.setLyricsOpen(true)
}

// An intro shorter than this is no time to read the title in.
const LEAST_INTRO = 4
// Nor to see the artist's logo drawn, with this much left of it.
const LEAST_FOR_LOGO = 3
// A last line without an end of its own is taken to be over after this long.
const LAST_LINE_SECONDS = 6

function sungUntil(lines: readonly LyricLine[]): number {
  let last = lines.length - 1
  while (last >= 0 && !lines[last]!.text) last--
  if (last < 0) return 0
  return lines[last + 1]?.time ?? lines[last]!.time + LAST_LINE_SECONDS
}

/** The song's title for Milkdrop: once the song has the picture (`from`), as
 * its last picture, and in between only for one without any lyrics. */
export function milkdropTitle(
  api: Pick<
    HostNowPlayingApi,
    'currentSong' | 'showLyrics' | 'localPosition' | 'milkdropBeatsBetween'
  >,
  heard = api.localPosition,
  from = 0,
): LyricNow | null {
  const song = api.currentSong
  if (!song || api.showLyrics) return null
  const lyrics = useLyricsStore()
  const repeats = lyrics.songId !== song.id || !hasWords(lyrics.lines)
  const when = { duration: song.duration, from, repeats }
  if (useMilkdropStore().settings.lyrics && lyrics.synced && !repeats) {
    const first = lyrics.lines.find((line) => line.text)
    const over = sungUntil(lyrics.lines) + lyrics.offset
    const closing = closingLine(song, heard, song.duration, over, api.milkdropBeatsBetween)
    if (closing) return closing
    const sung = first ? first.time + lyrics.offset : Infinity
    if (sung - from < LEAST_INTRO || heard >= sung) return null
    const title = titleLine(song, heard, api.milkdropBeatsBetween, when)
    if (!title) return null
    const room = sung - heard + (title.into ?? 0)
    return { ...title, room, opens: title.opens && room >= LEAST_FOR_LOGO }
  }
  return (
    closingLine(song, heard, song.duration, 0, api.milkdropBeatsBetween) ??
    titleLine(song, heard, api.milkdropBeatsBetween, when)
  )
}

function hostRadio(api: HostNowPlayingApi): NowPlayingRadio | null {
  const station = api.radioStation
  if (!station) return null
  return {
    name: station.name,
    nowPlaying: api.radioNowPlaying,
    favicon: api.radioFavicon,
    logoUrl: null,
    titleLog: api.titleLogEntries,
    titleLogComplete: api.radioTitleLogComplete,
    searchQuery: api.radioSearchQuery,
    searchPending: api.radioSearchPending,
    hasActiveSearch: api.radioHasActiveSearch,
  }
}

/** Builds the app's Now Playing source around a live NowPlayingView. Every
 * field is a computed over the view's own state, so the injected object is
 * reactive without the view having to copy anything. */
export function hostNowPlayingSource(api: HostNowPlayingApi): NowPlayingSource {
  const lyricClock = playbackClock()
  const entry = new SongEntry()
  const lyricsHinted = ref(false)
  return reactive({
    song: computed(() => toNowPlayingSong(api.currentSong)),
    radio: computed(() => hostRadio(api)),
    position: computed(() => api.localPosition),
    playing: computed(() => api.isPlaying),
    glowColor: computed(() => api.glowColor),
    ambientStyle: computed(() => api.ambientStyle),
    backdrop: reactive({
      source: computed(() => api.backdropSource),
      isArtist: computed(() => api.backdropIsArtist),
      backgrounds: computed(() => api.artistBackgrounds),
    }),
    lyrics: reactive({
      lines: computed(() => useLyricsStore().lines),
      synced: computed(() => useLyricsStore().synced),
      offset: computed(() => useLyricsStore().offset),
      songKey: computed(() => useLyricsStore().songId),
      loading: computed(() => useLyricsStore().loading),
      status: computed(() => lyricsStatus(api.currentSong?.id ?? null)),
      sourceLabel: computed(() => lyricsSourceLabel()),
      sourceUrl: computed(() => lyricsSourceUrl()),
      shared: computed(() => useLyricsStore().shared),
      credits: computed(() => useLyricsStore().credits),
    }),
    visualizer: reactive({
      available: computed(() => api.visualizerAvailable),
      active: computed(() => api.visualizerActive),
      color: computed(() => api.visualizerColor),
      smoothing: computed(() => api.visualizerSmoothing),
      sample: () => api.visualizerSample(),
      debug: computed(() => api.visualizerDebug),
    }),
    milkdrop: reactive({
      available: computed(() => api.milkdropAvailable),
      active: computed(() => api.milkdropActive),
      playing: computed(() => api.isPlaying),
      preset: computed(() => api.milkdropPreset),
      mode: computed(() => api.milkdropMode),
      cover: computed(() => milkdropCover(api.milkdropCoverArtId)),
      logo: computed(() => api.milkdropLogo),
      nextLogo: computed(() => api.milkdropNextLogo),
      waveform: () => api.milkdropWaveform(),
      analyser: () => getAudioEngine().getAnalyser(),
      beat: () => api.milkdropBeat(),
      lyric: () =>
        milkdropLyric(api, lyricClock(performance.now(), api.localPosition, api.isPlaying)),
      hintAtLyrics: () => hintAtLyrics(api),
      title: () => {
        const now = performance.now()
        const heard = lyricClock(now, api.localPosition, api.isPlaying)
        return milkdropTitle(api, heard, entry.at(api.currentSong?.id ?? '', heard, now))
      },
    }),
    appearance: computed(() => {
      const appearance = useAppearanceStore()
      return { preference: appearance.$state, adaptiveAccent: appearance.adaptiveAccent }
    }),
    capabilities: reactive({
      fullscreen: true,
      artistLinks: true,
      titleLog: true,
      autoplay: computed(() => api.autoplayAvailable),
      debug: computed(() => api.debugEnabled),
      lyricsTools: true,
      favorite: computed(() => api.favoriteAvailable),
      songMenu: computed(() => api.songMenuAvailable),
      equalizer: computed(() => api.equalizerAvailable),
    }),
    // The app's batched cover component. Kept out of the shared
    // presentation's imports on purpose - it pulls in the library store.
    cover: markRaw(CoverArt),
    // Likewise the title log and the lyrics picker: store-reading, host-only
    // leaves the guest page never renders.
    titleLogComponent: markRaw(RadioTitleLog),
    lyricsCandidateComponent: markRaw(LyricsCandidateList),
    debugOverlayComponent: markRaw(VisualizerDebugOverlay),
    streamDebugComponent: markRaw(CastStreamDebugOverlay),
    artistCreditComponent: markRaw(ArtistCredit),
    equalizerComponent: markRaw(EqualizerButton),
    lightsComponent: markRaw(LightsButton),
    // Async, so Butterchurn and the presets' index stay out of the main
    // bundle until somebody switches Milkdrop on.
    milkdropComponent: markRaw(
      defineAsyncComponent(() => import('@/components/milkdrop/MilkdropVisualizer.vue')),
    ),
    milkdropMenuComponent: markRaw(MilkdropButton),
    ui: reactive({
      lyricsOpen: computed(() => api.showLyrics),
      lyricsPlace: computed(() => lyricsPlace(api)),
      lyricsHinted,
      showVisualizer: computed(() => api.showVisualizer),
      artworkHidden: computed(() => api.artworkHidden),
    }),
    panels: computed(() => api.cornerPanels),
    searchTitles: (query: string) => api.searchTitleLog(query),
    loadOlderTitles: () => api.loadOlderTitles(),
    switchLyrics: () => {
      lyricsHinted.value = false
      switchLyrics(api)
    },
    milkdropLyricsHint: () => {
      rememberLyricsHint()
      lyricsHinted.value = true
    },
    toggleVisualizer: () => api.toggleVisualizer(),
    toggleArtwork: () => api.toggleArtwork(),
    cycleBackground: () => api.cycleArtistBackground(),
    toggleMilkdrop: () => api.toggleMilkdrop(),
    nextMilkdropPreset: () => api.nextMilkdropPreset(),
    chooseMilkdropPreset: (key: string) => useMilkdropStore().choose(key),
    milkdropTooHeavy: (key: string) => api.milkdropTooHeavy(key),
    seek: (seconds: number) => api.seek(seconds),
    setLyricsOffset: (offset: number) => api.setLyricsOffset(offset),
    resetLyricsOffset: () => api.setLyricsOffset(0),
    loadLyricsCandidates: () => api.loadLyricsCandidates(),
    clearLyricsCandidates: () => api.clearLyricsCandidates(),
    toggleAutoplay: () => api.toggleAutoplay(),
    autoplayEnabled: () => api.autoplayEnabled,
    toggleFavorite: () => api.toggleFavorite(),
    openSongMenu: () => api.openSongMenu(),
    addDebugTitle: () => api.addDebugTitle(),
  }) as NowPlayingSource
}
