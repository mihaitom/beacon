/** What a bug report has to say about the setup. Types, versions, models and
 * states only: it ends up in public, so no address, name or account. In
 * English whatever the app speaks, for whoever reads it there.
 *
 * Split into sections the user ticks one by one in Settings > System, so
 * they decide what to share. The connect half arrives separately and late
 * (`connect` is null until then); a section that needs it says so. */
import packageJson from '../../../../package.json'
import { useAuthStore } from '@/stores/auth'
import { useEqualizerStore } from '@/stores/equalizer'
import { useExternalSourceStore } from '@/stores/externalSource'
import { useLightsStore } from '@/stores/lights'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { usePlaybackStore } from '@/stores/playback'
import { useRadioSettingsStore } from '@/stores/radioSettings'
import { useTransitionsStore } from '@/stores/transitions'
import { isActive } from '@/services/equalizer'
import type { ConnectDiagnostics } from '@/services/connect/diagnostics'

export const DIAGNOSTICS_SECTIONS = ['servers', 'device', 'speakers', 'playback', 'setup'] as const
export type DiagnosticsSection = (typeof DIAGNOSTICS_SECTIONS)[number]

const STATES = { ok: 'ok', unreachable: 'unreachable', sign_in: 'needs a new login' }
const PENDING = '(still being asked)'

function named(type: string, software: string | null | undefined, version = ''): string {
  const label = software && software !== type ? `${type} (${software})` : type
  return version ? `${label} ${version}` : label
}

function servers(connect: ConnectDiagnostics | null): string[] {
  const auth = useAuthStore()
  const { servers: linked } = useLinkedServersStore()
  const versions = connect?.servers
  return [
    `Main server: ${named(auth.serverType, auth.health?.session_server_software, versions?.main_version)}`,
    ...linked.map((server, i) => {
      const access = server.has_access ? ', behind a login page or certificate' : ''
      const version = versions?.linked_versions[server.key] ?? ''
      return `Linked server ${i + 1}: ${named(server.server_type, server.software, version)}, ${STATES[server.state]}${access}`
    }),
  ]
}

/** The operating system and browser from the user agent: no more than any
 * web page it visits already sees. */
export function describeDevice(userAgent: string, standalone: boolean, touch: boolean): string {
  let os = 'unknown system'
  if (/iPhone/.test(userAgent)) os = 'iPhone'
  else if (/iPad/.test(userAgent) || (/Macintosh/.test(userAgent) && touch)) os = 'iPad'
  else if (/Android/.test(userAgent)) os = 'Android'
  else if (/Windows/.test(userAgent)) os = 'Windows'
  else if (/Mac OS X|Macintosh/.test(userAgent)) os = 'macOS'
  else if (/Linux|X11/.test(userAgent)) os = 'Linux'
  const ios = os === 'iPhone' || os === 'iPad'
  const osVersion = ios ? userAgent.match(/OS (\d+)[_.](\d+)/) : userAgent.match(/Android (\d+)/)
  if (osVersion) os += ` ${osVersion.slice(1).filter(Boolean).join('.')}`

  const browsers: [string, RegExp][] = [
    ['Beacon desktop app', /Electron\/(\d+)/],
    ['Edge', /Edg\w*\/(\d+)/],
    ['Firefox', /(?:Firefox|FxiOS)\/(\d+)/],
    ['Chrome', /(?:Chrome|CriOS)\/(\d+)/],
    ['Safari', /Version\/(\d+)[\d.]*.*Safari/],
  ]
  const found = browsers.find(([, pattern]) => pattern.test(userAgent))
  let browser = found ? `${found[0]} ${userAgent.match(found[1])![1]}` : 'unknown browser'
  if (found?.[0] === 'Beacon desktop app')
    browser = `desktop app (Electron ${userAgent.match(found[1])![1]})`
  // On iOS the home-screen app is its own WebKit mode with its own bugs.
  if (standalone) browser += ios ? ', added to the home screen' : ', installed as an app'
  return `Device: ${os}, ${browser}`
}

function device(): string[] {
  const standalone =
    window.matchMedia?.('(display-mode: standalone)').matches ||
    (navigator as Navigator & { standalone?: boolean }).standalone === true
  return [describeDevice(navigator.userAgent, standalone, navigator.maxTouchPoints > 1)]
}

const SPEAKER_TYPES = { sonos: 'Sonos', airplay: 'AirPlay', chromecast: 'Chromecast', dlna: 'DLNA' }

/** "2 × Sonos One, 1 unknown model", in the order first seen. */
function models(list: string[]): string {
  const counts = new Map<string, number>()
  for (const model of list)
    counts.set(model || 'unknown model', (counts.get(model || 'unknown model') ?? 0) + 1)
  return [...counts].map(([model, n]) => `${n} × ${model}`).join(', ')
}

function speakers(connect: ConnectDiagnostics | null): string[] {
  if (!connect) return [`Speakers: ${PENDING}`]
  const lines = Object.entries(SPEAKER_TYPES)
    .map(([type, label]) => {
      const list = connect.speakers[type as keyof typeof SPEAKER_TYPES] ?? []
      return list.length ? `Speakers, ${label}: ${models(list)}` : null
    })
    .filter((line): line is string => line !== null)
  return lines.length ? lines : ['Speakers: none found']
}

function quality(format: string, bitrate: number): string {
  return format === 'original' ? 'original' : `${format} ${bitrate} kbit/s`
}

function playback(): string[] {
  const playbackStore = usePlaybackStore()
  const transitions = useTransitionsStore()
  const equalizer = useEqualizerStore()
  const speakerCurves = Object.values(equalizer.speakers).filter(isActive).length
  const transition =
    transitions.mode === 'crossfade'
      ? `crossfade ${transitions.crossfadeSeconds} s`
      : transitions.mode
  return [
    `Quality on this device: ${quality(playbackStore.localQuality.format, playbackStore.localQuality.bitrate)}`,
    `Transitions: ${transition}, ReplayGain: ${playbackStore.replayGainMode}, preamp ${playbackStore.replayGainPreamp} dB`,
    `Equalizer: ${isActive(equalizer.local) ? 'on' : 'off'} here, on for ${speakerCurves} speaker(s)`,
    `Radio: ${useRadioSettingsStore().castDirectly ? 'cast straight from the station' : 'through Beacon'}`,
  ]
}

function onOff(value: boolean): string {
  return value ? 'yes' : 'no'
}

function setup(connect: ConnectDiagnostics | null): string[] {
  const lights = useLightsStore()
  const sources = useExternalSourceStore()
  const extras = [
    lights.lights
      ? `Hue lights: ${lights.active ? 'on' : lights.paired ? 'paired, off' : 'not set up'}`
      : null,
    sources.loaded ? `External sources: ${sources.sources.length}` : null,
  ].filter((line): line is string => line !== null)
  if (!connect) return [`Backend: ${PENDING}`, ...extras]
  const { install } = connect
  const where = install.docker ? 'Docker' : window.api ? 'desktop app' : 'not in Docker'
  return [
    `Backend: ${where}, ${install.os}, Python ${install.python}, ffmpeg ${install.ffmpeg || 'missing'}`,
    `Log level: ${install.log_level}, TRUSTED_PROXIES ${install.trusted_proxies_custom ? 'set' : 'default'}`,
    `AudioMuse: ${onOff(install.audiomuse)}, Last.fm key: ${onOff(install.lastfm)}, own Fanart.tv key: ${onOff(install.fanart_key)}`,
    ...extras,
  ]
}

/** The line every summary starts with, whatever is ticked. */
export function reportHeader(): string {
  return `Beacon ${packageJson.version}, ${window.api ? 'desktop app' : 'browser'}`
}

/** One part's lines, for showing each part beside its own checkbox. */
export function sectionLines(
  section: DiagnosticsSection,
  connect: ConnectDiagnostics | null = null,
): string[] {
  switch (section) {
    case 'servers':
      return servers(connect)
    case 'device':
      return device()
    case 'speakers':
      return speakers(connect)
    case 'playback':
      return playback()
    case 'setup':
      return setup(connect)
  }
}

export function diagnosticsReport(
  sections: readonly DiagnosticsSection[] = DIAGNOSTICS_SECTIONS,
  connect: ConnectDiagnostics | null = null,
): string {
  return [
    reportHeader(),
    ...DIAGNOSTICS_SECTIONS.filter((s) => sections.includes(s)).flatMap((s) =>
      sectionLines(s, connect),
    ),
  ].join('\n')
}
