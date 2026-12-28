/**
 * The listener's audio-quality setting for this device's own player, and
 * what it means for one track (plan()). Per device: the phone on mobile
 * data and the desktop on the LAN have no reason to agree. Speakers have
 * no such setting - connect decides from what each one plays
 * (stores/deviceFormats.ts).
 */

import { accountScopedKey } from '@/services/accountKey'
import { isCoarsePointer } from '@/services/coarsePointer'

export type StreamFormat = 'original' | 'mp3' | 'aac' | 'opus'

/** The formats that name an encoder, as connect's PlayRequest types them. */
export type TranscodeFormat = Exclude<StreamFormat, 'original'>

export interface StreamQuality {
  format: StreamFormat
  /** kbps. Ignored — and hidden in the UI — when format is 'original'. */
  bitrate: number
}

/** What a plan can name: a setting's formats, and 'flac', which nobody
 * picks - Original falls back to it for a source this browser cannot
 * decode (see losslessRescue()). */
export type LocalPlanFormat = StreamFormat | 'flac'

export interface LocalStreamQuality {
  format: LocalPlanFormat
  /** kbps, and 0 where the format carries no such number — 'original' and
   * 'flac' both. */
  bitrate: number
}

/** Bitrates offered per format. Must stay within connect's
 * ALLOWED_BITRATES (routes/local_stream.py), which answers anything else
 * with a 400. */
export const BITRATES: Record<TranscodeFormat, number[]> = {
  mp3: [320, 256, 192, 128, 96],
  aac: [256, 192, 128, 96],
  opus: [192, 128, 96, 64],
}

/** The formats the local player can offer. Not only mp3 any more: a seek
 * is a fresh request from that second (audioEngine's playFrom()), so no
 * format has to hit its bitrate exactly. Opus at 96k sounds like the
 * others at 192k, which matters on a phone away from home - where the
 * browser decodes Ogg (localFormats()). */
const ALL_LOCAL_FORMATS: StreamFormat[] = ['original', 'mp3', 'aac', 'opus']

/** The media type to ask the browser about, per format - asked, not read
 * off the user agent: Safari has no Ogg demuxer, so no Opus. */
const CAN_PLAY_TYPE: Record<TranscodeFormat, string> = {
  mp3: 'audio/mpeg',
  // ADTS, which is what connect's aac output is muxed into (see
  // _LOSSY_ENCODERS in core/streamer.py).
  aac: 'audio/aac',
  opus: 'audio/ogg; codecs="opus"',
}

/** The local formats this browser can play. An empty answer for mp3 means
 * the question cannot be asked here (jsdom), so then all are offered. */
export function localFormats(): StreamFormat[] {
  let probe: HTMLAudioElement
  try {
    probe = document.createElement('audio')
    if (!probe.canPlayType?.(CAN_PLAY_TYPE.mp3)) return [...ALL_LOCAL_FORMATS]
  } catch {
    return [...ALL_LOCAL_FORMATS]
  }
  return ALL_LOCAL_FORMATS.filter(
    (format) => format === 'original' || !!probe.canPlayType(CAN_PLAY_TYPE[format]),
  )
}

/**
 * Whether a transcode should reach this browser as HLS rather than as one
 * stream with no length - see connect/core/hls.py for why WebKit needs it:
 * Safari fetches such a stream in blocks, re-fetches each block from byte 0
 * and appends it, so the song jumps back to its start every ~45 seconds.
 *
 * Asked of the engine rather than of HLS support alone. Chromium plays HLS
 * too (Electron 44 answers "maybe"), but refuses mp3 segments of either
 * kind, while its plain stream has always played. `navigator.vendor` is
 * Apple's on every WebKit browser - iOS's Chrome and Firefox included - and
 * on no other engine; canPlayType keeps a WebKit without HLS, and jsdom,
 * which reports the same vendor, on the plain stream.
 */
export function prefersHls(): boolean {
  try {
    if (navigator.vendor !== 'Apple Computer, Inc.') return false
    return !!document.createElement('audio').canPlayType?.('application/vnd.apple.mpegurl')
  } catch {
    return false
  }
}

/** Where a format lands when the current bitrate is not among its own
 * (mp3 320 -> aac). */
const DEFAULT_BITRATE: Record<TranscodeFormat, number> = {
  mp3: 192,
  aac: 192,
  opus: 128,
}

/** Where a format this browser cannot play lands, best first. */
const FORMAT_FALLBACK_ORDER: TranscodeFormat[] = ['aac', 'mp3']

/** Untouched audio: the one setting that is never wrong for anyone. */
const DEFAULTS = {
  local: { format: 'original' as StreamFormat, bitrate: 192 },
}

/** Per device and per account (accountScopedKey()): two people sharing a
 * device keep their own choice, and it survives a logout. */
const STORAGE_KEY = 'beacon.quality'

export interface StreamQualitySettings {
  local: StreamQuality
}

function sanitize(
  value: unknown,
  fallback: StreamQuality,
  available: StreamFormat[],
): StreamQuality {
  const raw = value as Partial<StreamQuality> | undefined
  const format = raw?.format
  if (format === 'original') return { format, bitrate: fallback.bitrate }
  if (format !== 'mp3' && format !== 'aac' && format !== 'opus') return { ...fallback }
  const bitrate = BITRATES[format].includes(raw?.bitrate as number)
    ? (raw!.bitrate as number)
    : DEFAULT_BITRATE[format]
  // Saved on a browser that decodes more than this one: the next format
  // down, not 'original', which would undo the ceiling.
  if (!available.includes(format)) {
    const substitute = FORMAT_FALLBACK_ORDER.find((candidate) => available.includes(candidate))
    if (!substitute) return { format: 'original', bitrate: fallback.bitrate }
    return { format: substitute, bitrate: bitrateFor(substitute, bitrate) }
  }
  return { format, bitrate }
}

export function load(): StreamQualitySettings {
  try {
    const raw = localStorage.getItem(accountScopedKey(STORAGE_KEY))
    const parsed = raw ? JSON.parse(raw) : {}
    return {
      // A `cast` half stored by older versions is left to lie unread.
      local: sanitize(parsed?.local, DEFAULTS.local, localFormats()),
    }
  } catch {
    // Untouched audio: never wrong, at worst larger than wanted.
    return { local: { ...DEFAULTS.local } }
  }
}

export function save(settings: StreamQualitySettings): void {
  try {
    localStorage.setItem(accountScopedKey(STORAGE_KEY), JSON.stringify(settings))
  } catch {
    // Still applies for this session.
  }
}

/** The bitrate to use when switching to `format`, keeping the current one
 * where that format offers it. */
export function bitrateFor(format: StreamFormat, current: number): number {
  if (format === 'original') return current
  return BITRATES[format].includes(current) ? current : DEFAULT_BITRATE[format]
}

/** The media type to ask the browser about, per source suffix. A source it
 * cannot decode is converted whatever the setting says - Safari plays none
 * of the Ogg lines. A yes for `m4a` is not the whole answer: it can hold
 * ALAC, see hidesUndecodableAlac(). */
const SOURCE_MEDIA_TYPE: Record<string, string | undefined> = {
  mp3: 'audio/mpeg',
  flac: 'audio/flac',
  wav: 'audio/wav',
  ogg: 'audio/ogg',
  oga: 'audio/ogg',
  opus: 'audio/ogg; codecs="opus"',
  m4a: 'audio/mp4',
  mp4: 'audio/mp4',
  aac: 'audio/aac',
}

/** Whether this browser decodes `type`; yes where it cannot be asked
 * (nothing to `audio/mpeg` either), so nothing converts everything. */
function browserDecodes(type: string): boolean {
  try {
    const probe = document.createElement('audio')
    if (!probe.canPlayType?.(CAN_PLAY_TYPE.mp3)) return true
    return !!probe.canPlayType(type)
  } catch {
    return true
  }
}

/** Whether this browser plays a source with that suffix. An unknown one
 * (APE, WavPack) is no. */
function browserPlays(suffix: string): boolean {
  const type = SOURCE_MEDIA_TYPE[suffix]
  return type ? browserDecodes(type) : false
}

/** Suffixes that hide their codec: `.m4a` is mostly AAC but also ALAC, and
 * every browser says yes to the container. No server says "alac" -
 * Navidrome sends the extension, Jellyfin and Plex the container. */
const AMBIGUOUS_SUFFIXES = new Set(['m4a', 'mp4'])

/** The media type to ask about ALAC specifically. Safari decodes it,
 * Chrome and Firefox refuse it. */
const ALAC_MEDIA_TYPE = 'audio/mp4; codecs="alac"'

/** Above this many kbps an `.m4a` is ALAC, not AAC: AAC-LC tops out
 * around 320, ALAC of real music runs 600-1000. Wrong either way is mild -
 * an AAC repacked to FLAC, or a very quiet ALAC left silent as before. */
const AMBIGUOUS_SUFFIX_MAX_LOSSY_KBPS = 400

/** Whether an ambiguous suffix hides ALAC this browser cannot decode
 * (Safari can). Without a reported bitrate the source is left alone. */
function hidesUndecodableAlac(suffix: string, bitRate: number | null): boolean {
  return (
    AMBIGUOUS_SUFFIXES.has(suffix) &&
    bitRate != null &&
    bitRate > AMBIGUOUS_SUFFIX_MAX_LOSSY_KBPS &&
    !browserDecodes(ALAC_MEDIA_TYPE)
  )
}

/** Always above a lossy ceiling - connect's _LOSSLESS_CODECS
 * (core/streamer.py), in suffixes. */
const LOSSLESS = new Set(['flac', 'wav', 'alac', 'ape', 'wv', 'aiff', 'aif', 'dsf', 'dff'])

/** Why a track is being converted, as a stream-info reason key. */
export type LocalTranscodeReason =
  'quality_limit' | 'browser_unsupported' | 'browser_seeking' | 'transitions'

export interface LocalStreamPlan {
  /** What to actually request. `original` means the untouched file, even
   * where the setting names a format — see plan(). */
  quality: LocalStreamQuality
  /** Every reason that on its own forces the conversion, weightiest first.
   * Empty while the file plays untouched. */
  reasons: LocalTranscodeReason[]
}

const PLAY_ORIGINAL: LocalStreamPlan = {
  quality: { format: 'original', bitrate: 0 },
  reasons: [],
}

/** Sources Safari plays but does not seek in correctly: it guesses the
 * place from the bitrate, seek table or not, and its clock then runs seconds
 * off the sound (docs/investigations/phone-and-browser/safari-seeks-to-the-wrong-place.md). */
const SAFARI_MISSEEKS = new Set(['flac'])

/** Whether `suffix` has to go out as HLS here to be seekable. iPhone and
 * iPad only: on a Mac the element runs through Web Audio (webAudioAllowed()
 * in services/audioEngine.ts), where WebKit plays HLS silently
 * (https://bugs.webkit.org/show_bug.cgi?id=180696). */
function needsHlsToSeek(suffix: string | null): boolean {
  return suffix != null && SAFARI_MISSEEKS.has(suffix) && prefersHls() && isCoarsePointer()
}

/** What Original asks for when the source cannot be decoded here: FLAC,
 * re-wrapped rather than re-encoded, so Original still holds. A lossy
 * format only where even FLAC is refused. */
function losslessRescue(): LocalStreamQuality {
  if (browserPlays('flac')) return { format: 'flac', bitrate: 0 }
  const available = localFormats()
  const substitute = FORMAT_FALLBACK_ORDER.find((candidate) => available.includes(candidate))
  return substitute
    ? { format: substitute, bitrate: DEFAULT_BITRATE[substitute] }
    : { format: 'mp3', bitrate: DEFAULT_BITRATE.mp3 }
}

/**
 * What to fetch for `source` under the listener's `setting`.
 *
 * The setting is a **ceiling**, not an instruction: a 128 kbps MP3 turned
 * into "MP3 320" would lose quality and grow. A source that fits is fetched
 * untouched, as is one whose bitrate the server does not report.
 *
 * Judged on the server's metadata, since it is answered synchronously while
 * a track starts; the displayed numbers come from connect's probe
 * (services/connect/localStreamInfo.ts).
 */
export function plan(
  source: { format: string | null; bitRate: number | null },
  setting: StreamQuality,
): LocalStreamPlan {
  const suffix = source.format?.toLowerCase() ?? null
  const undecodable =
    suffix != null && (!browserPlays(suffix) || hidesUndecodableAlac(suffix, source.bitRate))

  // Original too: untouched audio that plays nothing is not what anybody
  // chose. The rescue only changes the container (connect's
  // LOSSLESS_FORMAT, routes/local_stream.py).
  if (setting.format === 'original') {
    if (undecodable) return { quality: losslessRescue(), reasons: ['browser_unsupported'] }
    if (needsHlsToSeek(suffix)) {
      return { quality: losslessRescue(), reasons: ['browser_seeking'] }
    }
    return PLAY_ORIGINAL
  }

  const overLimit =
    (suffix != null && LOSSLESS.has(suffix)) ||
    (source.bitRate != null && source.bitRate > setting.bitrate)
  const reasons: LocalTranscodeReason[] = []
  if (undecodable) reasons.push('browser_unsupported')
  if (overLimit) reasons.push('quality_limit')
  return reasons.length > 0 ? { quality: { ...setting }, reasons } : PLAY_ORIGINAL
}

/**
 * What a mix (transitions on, see stores/transitions.ts) is fetched as. A
 * mix is always encoded - it is several songs blended into one stream - so
 * Original means the lossless encode rather than the untouched file, and
 * any other setting is taken as it is.
 */
export function mixQuality(setting: StreamQuality): LocalStreamQuality {
  if (setting.format === 'original') return losslessRescue()
  return { format: setting.format, bitrate: setting.bitrate }
}
