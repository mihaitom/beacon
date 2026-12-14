import { beforeEach, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { DIAGNOSTICS_SECTIONS, describeDevice, diagnosticsReport } from '../diagnosticsReport'
import type { ConnectDiagnostics } from '@/services/connect/diagnostics'
import { useAuthStore } from '@/stores/auth'
import { useLinkedServersStore } from '@/stores/linkedServers'

beforeEach(() => setActivePinia(createPinia()))

it('names types and states, and nothing that says whose servers they are', () => {
  useAuthStore().$patch({
    serverType: 'plex',
    serverUrl: 'https://music.example',
    username: 'alice',
  })
  useLinkedServersStore().servers = [
    {
      key: 'k3f9',
      name: 'Attic',
      server_type: 'subsonic',
      url: 'https://attic.example',
      username: 'sam',
      is_admin: true,
      software: 'navidrome',
      has_access: true,
      moved_in: 0,
      state: 'unreachable',
    },
  ]
  const report = diagnosticsReport()
  expect(report).toContain('Main server: plex')
  expect(report).toMatch(/Linked server 1: subsonic \(navidrome\), unreachable, behind/)
  expect(report).not.toMatch(/example|alice|sam|Attic|k3f9/)
})

const CONNECT: ConnectDiagnostics = {
  servers: { main_version: '1.41.3', linked_versions: { k3f9: '0.58.0' } },
  speakers: {
    sonos: ['Sonos One', 'Sonos One', ''],
    airplay: [],
    chromecast: ['Chromecast Audio'],
    dlna: [],
  },
  install: {
    docker: true,
    os: 'Linux x86_64',
    python: '3.13.1',
    ffmpeg: '7.1',
    log_level: 'INFO',
    trusted_proxies_custom: true,
    audiomuse: false,
    lastfm: true,
    fanart_key: false,
  },
}

function linkedServer() {
  useAuthStore().$patch({
    serverType: 'plex',
    serverUrl: 'https://music.example',
    username: 'alice',
  })
  useLinkedServersStore().servers = [
    {
      key: 'k3f9',
      name: 'Attic',
      server_type: 'subsonic',
      url: 'https://attic.example',
      username: 'sam',
      is_admin: true,
      software: 'navidrome',
      has_access: false,
      moved_in: 0,
      state: 'ok',
    },
  ]
}

it('leaves out every part that is not ticked', () => {
  linkedServer()
  const report = diagnosticsReport(['speakers'], CONNECT)

  expect(report).toContain('Sonos')
  expect(report).not.toContain('Main server')
  expect(report).not.toContain('Transitions')
  expect(report).not.toContain('Backend')
  expect(report).not.toContain('Device:')
})

it('puts each server next to its own version', () => {
  linkedServer()
  const report = diagnosticsReport(['servers'], CONNECT)

  expect(report).toContain('Main server: plex 1.41.3')
  expect(report).toContain('Linked server 1: subsonic (navidrome) 0.58.0, ok')
})

it('counts speaker models, unknown ones included', () => {
  const report = diagnosticsReport(['speakers'], CONNECT)

  expect(report).toContain('2 × Sonos One, 1 × unknown model')
  expect(report).toContain('1 × Chromecast Audio')
  expect(report).not.toContain('AirPlay')
})

it('says what is still missing while connect has not answered', () => {
  const report = diagnosticsReport(['speakers', 'setup'], null)

  expect(report).toMatch(/Speakers: \(still being asked\)/)
  expect(report).toMatch(/Backend: \(still being asked\)/)
})

it('says nothing that names whose setup it is, with every part ticked', () => {
  linkedServer()
  const report = diagnosticsReport(DIAGNOSTICS_SECTIONS, CONNECT)

  expect(report).not.toMatch(/example|alice|sam|Attic|k3f9/)
})

it.each([
  [
    'Mozilla/5.0 (iPhone; CPU iPhone OS 18_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.2 Mobile/15E148 Safari/604.1',
    true,
    true,
    'Device: iPhone 18.2, Safari 18, added to the home screen',
  ],
  [
    'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15',
    false,
    true,
    'Device: iPad, Safari 18',
  ],
  [
    'Mozilla/5.0 (Linux; Android 15; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36',
    false,
    true,
    'Device: Android 15, Chrome 131',
  ],
  [
    'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0',
    true,
    false,
    'Device: Windows, Edge 131, installed as an app',
  ],
  [
    'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) beacon/1.15.0 Chrome/138.0.0.0 Electron/37.2.0 Safari/537.36',
    false,
    false,
    'Device: Linux, desktop app (Electron 37)',
  ],
])('describes %s', (userAgent, standalone, touch, expected) => {
  expect(describeDevice(userAgent, standalone, touch)).toBe(expected)
})
