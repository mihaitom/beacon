import type { Component, InjectionKey } from 'vue'
import type { RadioFaviconRequest } from '@/services/connect/radio'
import type { RadioTitleEntry } from '@/services/connect/radioMetadata'
import type { VisualizerFrame } from '@/services/connect/types'
import type { LyricLine } from '@/services/lyrics/parseLrc'
import type { MilkdropCover } from '@/services/milkdrop/textures'
import type { BeatNow } from '@/services/milkdrop/beatSignal'
import type { LyricNow } from '@/services/milkdrop/lyricLayer'
import type { ThemePreference } from '@/plugins/theme'

/** A song as the Now Playing presentation needs it - the app's own Song
 * trimmed to what is shown, plus a ready image URL for the guest page, which
 * has no library store to build one from. */
export interface NowPlayingSong {
  id: string
  title: string
  artist: string
  album: string
  artistId: string
  albumId: string
  /** The app's own cover id, resolved (and batched) by CoverArt. */
  coverArtId: string | null
  /** A ready image URL, used as-is instead of coverArtId (the guest page).
   * Never goes through the app's cover batch, which needs the app token. */
  coverUrl: string | null
  /** Who wished for it (party only). */
  wishedBy?: string | null
  /** A favourite of the listener's (the app only). */
  starred?: boolean
}

export interface NowPlayingRadio {
  name: string
  /** The station's ICY "now playing" tag, while it sends one. */
  nowPlaying: string | null
  /** The app's batched favicon request; null for guests. */
  favicon: RadioFaviconRequest | null
  /** A ready logo URL, used as-is (the guest page). */
  logoUrl: string | null
  /** The station's log, as the log panel renders it; empty for guests
   * (capabilities.titleLog is off then). */
  titleLog: RadioTitleEntry[]
  titleLogComplete: boolean
  searchQuery: string
  searchPending: boolean
  hasActiveSearch: boolean
}

export interface NowPlayingLyrics {
  lines: LyricLine[]
  synced: boolean
  /** Seconds to shift the lines by (positive is later). */
  offset: number
  songKey: string | null
  loading: boolean
  /** A line to show where there are no lines yet / none found, or null. */
  status: string | null
  sourceLabel: string | null
  sourceUrl: string | null
  /** Picked by somebody else on the media server. */
  shared: boolean
  credits: string[]
}

export interface NowPlayingBackdrop {
  /** What the full-bleed image shows: the artist background, else the cover. */
  source: string | null
  isArtist: boolean
  /** Every background to step through; a guest steps on its own. */
  backgrounds: string[]
}

export interface NowPlayingVisualizer {
  available: boolean
  active: boolean
  /** "r, g, b" - the bars' colour. */
  color: string
  /** How far each bar moves toward its target per frame - lower is
   * smoother. Local analysis updates every frame, cast roughly every 23ms. */
  smoothing: number
  /** What the bars read each frame: the audio engine during local playback,
   * the backend's frames while casting, the guest page's own SSE feed. */
  sample: () => number[] | null
  /** The debug payload of the latest frame, where the backend sends one. */
  debug: VisualizerFrame['debug'] | null
}

/** Milkdrop in place of the backdrop picture. Its sound comes from this
 * device's own Web Audio graph, or - while casting, and always on the
 * party guest page - from the waveform connect sends. */
export interface NowPlayingMilkdrop {
  /** Whether it can run here at all - the toolbar's switch shows then. */
  available: boolean
  /** Switched on, and available: it is on screen. */
  active: boolean
  /** Frames only advance while the music plays. */
  playing: boolean
  /** Which preset to show (services/milkdrop/presets.ts's keys); null
   * until one is picked. */
  preset: string | null
  /** The song's cover, which Beacon's own presets work into the picture. */
  cover: MilkdropCover | null
  /** The address of the artist's logo: null for none, undefined while it is
   * being looked up. */
  logo: string | null | undefined
  /** The next song's, as far as it is known. */
  nextLogo: string | null
  /** Where the sound comes from: this device's own audio graph, or while
   * casting the waveform connect sends along with the bars' frames. */
  mode: 'local' | 'cast'
  /** The latest cast waveform, read every frame; null locally and until
   * the first frame arrives. */
  waveform: () => Uint8Array | null
  /** This device's audio graph, for mode 'local'; null where there is none
   * (the guest page). */
  analyser: (() => AnalyserNode) | null
  /** The song's analysed beat right now, read every frame; null where
   * there is none (and always on the guest page), which leaves the preset
   * to its own detection. */
  beat: () => BeatNow | null
  /** The line to draw into the picture right now, read every frame; null
   * for none (and always on the guest page, which has no switch for it). */
  lyric: () => LyricNow | null
  /** The song's title while it is time to show it, for a preset that letters
   * words (services/milkdrop/lyricTitle.ts). */
  title: () => LyricNow | null
  /** Whether to hint that the song's lyrics can be put into the picture. */
  hintAtLyrics: () => boolean
}

/** What a given host allows the presentation to do. The app turns everything
 * on; the guest page turns all of it off except fullscreen. */
export interface NowPlayingCapabilities {
  fullscreen: boolean
  /** Turn artist/album names into links to their pages. */
  artistLinks: boolean
  /** A station's title log in place of the lyrics. */
  titleLog: boolean
  /** The autoplay toggle (only ever shown in fullscreen), where the server
   * can do song radio at all. */
  autoplay: boolean
  /** The toolbar's made-up-title button, only where the backend is at
   * DEBUG/TRACE. */
  debug: boolean
  /** The lyrics toolbar: calibrate, sync offset, match picker, and
   * clicking a line to seek. */
  lyricsTools: boolean
  /** A heart beside the phone's title, where the server has favourites.
   * The desktop has its own in the player bar. */
  favorite: boolean
  /** Whether the song playing has a menu on the phone: it needs the
   * library, which a guest and a preview are not in. */
  songMenu: boolean
  /** The speaker's equalizer in the phone's toolbar, while casting. The
   * desktop has its own in the player bar. */
  equalizer: boolean
}

/** Where the lyrics are while Milkdrop is on: nowhere, drawn into its
 * picture, or in the panel beside it. */
export type LyricsPlace = 'off' | 'picture' | 'panel'

export interface NowPlayingUi {
  lyricsOpen: boolean
  /** What the lyrics button steps through; null where it only opens and
   * closes the panel. */
  lyricsPlace: LyricsPlace | null
  /** Milkdrop is pointing at the lyrics button. */
  lyricsHinted: boolean
  showVisualizer: boolean
  artworkHidden: boolean
}

/** One card in the corner stack. Resolved to display values so the panel
 * component stays presentational. */
export interface NowPlayingPanel {
  key: string
  kind: 'song' | 'chevrons'
  song: NowPlayingSong | null
  eyebrow: string
  title: string
  /** The station name, shown as the secondary line only when an ICY tag is
   * what the title shows. Null otherwise. */
  radioTag: string | null
  /** On the next song's panel: how it comes in, beside the eyebrow. */
  transition?: NextUpTransition | null
  /** With the artwork shown, on the one panel there is: the next song as
   * the line under it, once it is due. */
  nextUp?: { title: string; artist: string; transition: NextUpTransition | null } | null
}

/** A crossfade or a beatmix, as announced beside "Next up" - for a
 * crossfade with why it is not a beatmix, shown on hover. */
export interface NextUpTransition {
  label: string
  hint: string | null
}

/** Everything the Now Playing presentation reads, so no part of it has to
 * import the host's stores. Built by `hostSource.ts` for the app and
 * `party/guestSource.ts` for the party guests. */
/** The theme Now Playing draws in and lends its colour to. */
export interface NowPlayingAppearance {
  preference: ThemePreference
  /** Whether the bars' colour is lent to the whole page while this is
   * open (Settings -> Appearance). */
  adaptiveAccent: boolean
}

export interface NowPlayingSource {
  song: NowPlayingSong | null
  radio: NowPlayingRadio | null
  /** Seconds, kept current. */
  position: number
  /** Whether the position is moving. */
  playing: boolean
  /** The halo behind the artwork, a CSS background. */
  glowColor: string
  ambientStyle: Record<string, string>
  backdrop: NowPlayingBackdrop
  lyrics: NowPlayingLyrics
  visualizer: NowPlayingVisualizer
  milkdrop: NowPlayingMilkdrop
  capabilities: NowPlayingCapabilities
  /** The listener's own in the app; Beacon, adaptive, for a guest. */
  appearance: NowPlayingAppearance
  /** The component the artwork and the corner panel render for a cover.
   * The app's batched CoverArt (which imports the library store, so it must
   * not reach the guest bundle), or the guest page's own store-free image.
   * The presentation hands it `coverArtId`, `radioFavicon` (CoverArt's) and
   * `src` (GuestCover's) alike, plus `size`, `contain` and `fallbackIcon`;
   * both emit `transparency` for a station logo. */
  cover: Component
  /** The app's title log (host only). Like `cover`, injected rather than
   * imported: it reads the library store, which must not reach the guest
   * bundle. Null for a guest, and only ever rendered where
   * `capabilities.titleLog` is on. */
  titleLogComponent: Component | null
  /** The lyrics match picker's list (host only), for the same reason. */
  lyricsCandidateComponent: Component | null
  /** The visualizer debug overlay (host only): it reaches the log-level
   * endpoint through the app's authenticated client, and a guest is never
   * chasing sync anyway. */
  debugOverlayComponent: Component | null
  /** The cast stream's diagnostics overlay (host only), for the same
   * reason: it polls connect through the app's authenticated client. */
  streamDebugComponent: Component | null
  /** The artist line split into one link per performer (host only): it
   * reads the library's artist list. */
  artistCreditComponent: Component | null
  /** The equalizer's button and dialog (host only): they read the cast
   * and equalizer stores. */
  equalizerComponent: Component | null
  /** The room lights' button and dialog (host only), on the phone: they
   * read the lights store. Shown only once connect has a bridge. */
  lightsComponent: Component | null
  /** The Milkdrop canvas (host only), loaded on first use: it brings
   * Butterchurn and reads the audio engine. */
  milkdropComponent: Component | null
  /** Milkdrop's settings button and dialog (host only): they read the
   * Milkdrop store. */
  milkdropMenuComponent: Component | null
  ui: NowPlayingUi
  /** The corner stack: the current song, then the next one near the end of
   * a track. The source decides when the next one shows. */
  panels: NowPlayingPanel[]
  /** The radio log's search, and its paging. */
  searchTitles(query: string): void
  loadOlderTitles(): void
  /** The lyrics button: to the next place, or the panel open or closed. */
  switchLyrics(): void
  milkdropLyricsHint(): void
  toggleVisualizer(): void
  toggleArtwork(): void
  cycleBackground(): void
  toggleMilkdrop(): void
  nextMilkdropPreset(): void
  /** Shows `key` now, as a pick from the Milkdrop menu. */
  chooseMilkdropPreset(key: string): void
  /** The picture gave up on `key` on this device (it is remembered there
   * already): another preset takes its place. */
  milkdropTooHeavy(key: string): void
  seek(seconds: number): void
  setLyricsOffset(seconds: number): void
  resetLyricsOffset(): void
  /** Host only: the match picker's candidates. */
  loadLyricsCandidates(): void
  clearLyricsCandidates(): void
  toggleAutoplay(): void
  autoplayEnabled(): boolean
  /** Host only: the current song's favourite. */
  toggleFavorite(): void
  openSongMenu(): void
  /** Host only: hand the title log a made-up title (the debug button). */
  addDebugTitle(): void
}

export const nowPlayingSourceKey: InjectionKey<NowPlayingSource> = Symbol('nowPlayingSource')
