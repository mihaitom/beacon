import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useRemoteControlStore } from '../remoteControl'
import { usePlaybackStore } from '../playback'
import { useConnectStore } from '../connect'
import { useGroupVolumeStore } from '../groupVolume'
import { useAutoplayStore } from '../autoplay'
import * as remoteHttp from '@/services/remoteControl/http'
import * as commands from '@/services/remoteControl/commands'
import { RemoteAgentEventSource } from '@/services/remoteControl/agent'
import { makeSong, makeStatus } from './fixtures'
import { useRadioMetadataStore } from '../radioMetadata'
import { usePartyStore } from '../party'
import { useLyricsStore } from '../lyrics'
import { useAppearanceStore } from '../appearance'

vi.mock('@/services/remoteControl/http', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/remoteControl/http')>()
  return {
    ...actual,
    enableRemoteControl: vi.fn(),
    disableRemoteControl: vi.fn(),
    getRemoteControlStatus: vi.fn(),
    sendRemoteKeepalive: vi.fn(),
    pushRemoteState: vi.fn(),
    respondToRemoteQuery: vi.fn(),
    respondToRemoteCommand: vi.fn(),
  }
})

// The dispatch table itself (routing a command/query to the right store
// action) is commands.test.ts's own responsibility — this file only checks
// that the agent's onCommand/onQuery callbacks actually reach it.
vi.mock('@/services/remoteControl/commands', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/remoteControl/commands')>()
  return {
    ...actual,
    handleRemoteCommand: vi.fn().mockResolvedValue(undefined),
    resolveRemoteQuery: vi.fn().mockResolvedValue({ ok: true }),
  }
})

// A fake EventSource-backed agent — real SSE has no place in a unit test.
// Exposes the same start()/stop()/onCommand/onQuery surface as the real
// class so startAgent()'s wiring can be exercised directly.
class FakeAgent {
  static instances: FakeAgent[] = []
  onCommand:
    | ((message: { request_id: string; type: string; payload: Record<string, unknown> }) => void)
    | null = null
  onQuery:
    | ((message: { request_id: string; type: string; payload: Record<string, unknown> }) => void)
    | null = null
  started = false
  stopped = false
  constructor(
    public connectUrl: string,
    public connectToken: string,
  ) {
    FakeAgent.instances.push(this)
  }
  start() {
    this.started = true
  }
  stop() {
    this.stopped = true
  }
}

vi.mock('@/services/remoteControl/agent', () => ({
  RemoteAgentEventSource: vi.fn(),
}))

describe('remoteControl store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(remoteHttp.enableRemoteControl).mockReset()
    vi.mocked(remoteHttp.disableRemoteControl).mockReset()
    vi.mocked(remoteHttp.getRemoteControlStatus).mockReset()
    vi.mocked(remoteHttp.sendRemoteKeepalive).mockReset().mockResolvedValue(undefined)
    vi.mocked(remoteHttp.pushRemoteState).mockReset().mockResolvedValue(undefined)
    vi.mocked(remoteHttp.respondToRemoteQuery).mockReset().mockResolvedValue(undefined)
    vi.mocked(remoteHttp.respondToRemoteCommand).mockReset().mockResolvedValue(undefined)
    vi.mocked(commands.handleRemoteCommand).mockReset().mockResolvedValue(undefined)
    vi.mocked(commands.resolveRemoteQuery).mockClear()
    FakeAgent.instances = []
    // A plain `function`, not an arrow — mockImplementation() invokes this
    // with `new` (agent.ts does `new RemoteAgentEventSource(...)`), which
    // an arrow function can't be called with at all.
    vi.mocked(RemoteAgentEventSource).mockImplementation(function (
      this: unknown,
      url: string,
      token: string,
    ) {
      return new FakeAgent(url, token) as unknown as RemoteAgentEventSource
    })
  })

  afterEach(() => {
    // The relay's timers/agent connection live in plain module-level `let`s
    // (see remoteControl.ts's own comment on why — not Pinia state), so
    // they survive setActivePinia(createPinia()) above and would otherwise
    // leak into the next test (a stray keepalive/poll interval still
    // ticking, or startAgent() short-circuiting on an agent a previous test
    // already created).
    useRemoteControlStore().stopRelay()
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  describe('enable / disable', () => {
    it('enable() adopts the returned credentials and starts the relay', async () => {
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '123456',
        lan_ip: '192.168.1.5',
        port: 8080,
      })
      const store = useRemoteControlStore()

      await store.enable()

      expect(store.enabled).toBe(true)
      expect(store.password).toBe('secret')
      expect(store.pin).toBe('123456')
      expect(store.lanIp).toBe('192.168.1.5')
      expect(store.port).toBe(8080)
      expect(store.needsRegenerate).toBe(false)
      // startRelay()'s own startAgent() — the clearest externally-observable
      // sign the relay actually came up.
      expect(FakeAgent.instances).toHaveLength(1)
      expect(FakeAgent.instances[0]!.started).toBe(true)
    })

    it('disable() resets local state and stops the relay even if the backend call fails', async () => {
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '123456',
        lan_ip: '192.168.1.5',
        port: 8080,
      })
      vi.mocked(remoteHttp.disableRemoteControl).mockRejectedValue(new Error('network down'))
      const store = useRemoteControlStore()
      await store.enable()
      const agent = FakeAgent.instances[0]!

      await expect(store.disable()).rejects.toThrow('network down')

      expect(store.enabled).toBe(false)
      expect(store.password).toBeNull()
      expect(store.pin).toBeNull()
      expect(store.needsRegenerate).toBe(false)
      expect(agent.stopped).toBe(true)
    })
  })

  describe('refreshStatus', () => {
    it('does nothing when connect is unreachable', async () => {
      vi.mocked(remoteHttp.getRemoteControlStatus).mockRejectedValue(new Error('ECONNREFUSED'))
      const store = useRemoteControlStore()

      await store.refreshStatus()

      expect(store.enabled).toBe(false)
      expect(FakeAgent.instances).toHaveLength(0)
    })

    it('adopts a disabled status without starting the relay', async () => {
      vi.mocked(remoteHttp.getRemoteControlStatus).mockResolvedValue({
        enabled: false,
        pin: null,
        lan_ip: '',
        port: 0,
        phone_count: 0,
        integration: false,
      })
      const store = useRemoteControlStore()

      await store.refreshStatus()

      expect(store.enabled).toBe(false)
      expect(FakeAgent.instances).toHaveLength(0)
    })

    it('starts the relay for an enabled status, flagging needsRegenerate since this session never saw the password', async () => {
      vi.mocked(remoteHttp.getRemoteControlStatus).mockResolvedValue({
        enabled: true,
        pin: '654321',
        lan_ip: '10.0.0.9',
        port: 9000,
        phone_count: 0,
        integration: false,
      })
      const store = useRemoteControlStore()

      await store.refreshStatus()

      expect(store.enabled).toBe(true)
      expect(store.needsRegenerate).toBe(true)
      expect(FakeAgent.instances).toHaveLength(1)
    })

    it('does not need regenerating when this session already holds the password (e.g. right after enable())', async () => {
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '123456',
        lan_ip: '192.168.1.5',
        port: 8080,
      })
      const store = useRemoteControlStore()
      await store.enable()
      vi.mocked(remoteHttp.getRemoteControlStatus).mockResolvedValue({
        enabled: true,
        pin: '123456',
        lan_ip: '192.168.1.5',
        port: 8080,
        phone_count: 0,
        integration: false,
      })

      await store.refreshStatus()

      expect(store.needsRegenerate).toBe(false)
    })
  })

  describe('a device key that steers playback', () => {
    const credentials = { password: 'secret', pin: '123456', lan_ip: '192.168.1.5', port: 8080 }
    const status = {
      enabled: false,
      pin: null,
      lan_ip: '10.0.0.9',
      port: 9000,
      phone_count: 0,
      integration: true,
    }

    /** What making a key with the control right in Apps and devices does. */
    async function keyMade(store: ReturnType<typeof useRemoteControlStore>) {
      vi.mocked(remoteHttp.getRemoteControlStatus).mockResolvedValue(status)
      await store.deviceKeysChanged()
    }

    async function keyRevoked(store: ReturnType<typeof useRemoteControlStore>) {
      vi.mocked(remoteHttp.getRemoteControlStatus).mockResolvedValue({
        ...status,
        enabled: store.enabled,
        integration: false,
      })
      await store.deviceKeysChanged()
    }

    beforeEach(() => {
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue(credentials)
      vi.mocked(remoteHttp.disableRemoteControl).mockResolvedValue({ success: true })
    })

    it('switching phones off keeps the relay running for the integration', async () => {
      const store = useRemoteControlStore()
      await keyMade(store)
      await store.enable()

      await store.disable()

      expect(store.enabled).toBe(false)
      expect(FakeAgent.instances[0]!.stopped).toBe(false)
    })

    it('sends the snapshot again after phones are switched off, since connect dropped it', async () => {
      vi.useFakeTimers()
      const store = useRemoteControlStore()
      await keyMade(store)
      await store.enable()
      await vi.advanceTimersByTimeAsync(300)
      vi.mocked(remoteHttp.pushRemoteState).mockClear()

      await store.disable()
      await vi.advanceTimersByTimeAsync(300)

      expect(remoteHttp.pushRemoteState).toHaveBeenCalledTimes(1)
    })

    it('sends the snapshot again when phones are switched on while the relay already runs', async () => {
      vi.useFakeTimers()
      const store = useRemoteControlStore()
      await keyMade(store)
      await vi.advanceTimersByTimeAsync(300)
      vi.mocked(remoteHttp.pushRemoteState).mockClear()

      await store.enable()
      await vi.advanceTimersByTimeAsync(300)

      expect(remoteHttp.pushRemoteState).toHaveBeenCalledTimes(1)
    })

    it('tells the phone of a corrected lyrics timing, in a pause as well', async () => {
      vi.useFakeTimers()
      await keyMade(useRemoteControlStore())
      usePlaybackStore().setQueue([makeSong('a')], 0)
      const lyrics = useLyricsStore()
      lyrics.$patch({ songId: 'a', lines: [{ time: 1, text: 'oh no' }] })
      await vi.advanceTimersByTimeAsync(300)
      const sent = () =>
        vi.mocked(remoteHttp.pushRemoteState).mock.lastCall![0] as Record<string, unknown>
      const before = sent()
      expect(before.lyrics_key).toEqual(expect.any(String))
      // Guests are only told once connect has them.
      expect(before.party_lyrics_key).toBeNull()

      lyrics.offset = 1
      await vi.advanceTimersByTimeAsync(300)
      expect(sent().lyrics_key).not.toBe(before.lyrics_key)
    })

    it('tells the phone of a heart set on a song in a pause', async () => {
      vi.useFakeTimers()
      await keyMade(useRemoteControlStore())
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)
      await vi.advanceTimersByTimeAsync(300)

      playback.queue[1]!.starred = true
      await vi.advanceTimersByTimeAsync(300)

      const sent = vi.mocked(remoteHttp.pushRemoteState).mock.lastCall![0]
      expect(sent).toMatchObject({ queue: [{ starred: false }, { starred: true }] })
    })

    it('sends the phone the new colours when the theme changes here', async () => {
      vi.useFakeTimers()
      const store = useRemoteControlStore()
      await keyMade(store)
      await vi.advanceTimersByTimeAsync(300)
      vi.mocked(remoteHttp.pushRemoteState).mockClear()

      useAppearanceStore().setTheme('glacier')
      await vi.advanceTimersByTimeAsync(300)

      expect(remoteHttp.pushRemoteState).toHaveBeenCalledTimes(1)
      const snapshot = vi.mocked(remoteHttp.pushRemoteState).mock.calls[0]![0] as {
        theme: { accent: string }
      }
      expect(snapshot.theme.accent).toBe('#2E6BB0')
    })

    it('keeps the relay for a party this window hosts', () => {
      const store = useRemoteControlStore()
      store.startRelay()
      const party = usePartyStore()
      party.enabled = true
      party.hostedHere = true

      store.stopRelayUnlessNeeded()

      expect(FakeAgent.instances[0]!.stopped).toBe(false)
    })

    it('stops the relay once another window has taken the party over', () => {
      const store = useRemoteControlStore()
      store.startRelay()
      // Still running, just not answered from here any more.
      const party = usePartyStore()
      party.enabled = true
      party.hostedHere = false

      store.stopRelayUnlessNeeded()

      expect(FakeAgent.instances[0]!.stopped).toBe(true)
    })

    it('revoking the key keeps the relay running while phones are on', async () => {
      const store = useRemoteControlStore()
      await keyMade(store)
      await store.enable()

      await keyRevoked(store)

      expect(store.integration).toBe(false)
      expect(FakeAgent.instances[0]!.stopped).toBe(false)
    })

    it('revoking the key stops the relay once nothing else needs it', async () => {
      const store = useRemoteControlStore()
      await keyMade(store)

      await keyRevoked(store)

      expect(FakeAgent.instances[0]!.stopped).toBe(true)
    })

    it('refreshStatus starts the relay for a key alone, without asking to regenerate phone pairing', async () => {
      vi.mocked(remoteHttp.getRemoteControlStatus).mockResolvedValue({
        enabled: false,
        pin: null,
        lan_ip: '10.0.0.9',
        port: 9000,
        phone_count: 0,
        integration: true,
      })
      const store = useRemoteControlStore()

      await store.refreshStatus()

      expect(store.integration).toBe(true)
      expect(store.needsRegenerate).toBe(false)
      expect(FakeAgent.instances).toHaveLength(1)
    })

    it('runs the relay for a device key that steers playback, and stops it once that key is gone', async () => {
      const status = {
        enabled: false,
        pin: null,
        lan_ip: '10.0.0.9',
        port: 9000,
        phone_count: 0,
        integration: true,
      }
      vi.mocked(remoteHttp.getRemoteControlStatus).mockResolvedValue(status)
      const store = useRemoteControlStore()

      await store.deviceKeysChanged()
      expect(FakeAgent.instances[0]!.stopped).toBe(false)

      vi.mocked(remoteHttp.getRemoteControlStatus).mockResolvedValue({
        ...status,
        integration: false,
      })
      await store.deviceKeysChanged()
      expect(FakeAgent.instances[0]!.stopped).toBe(true)
    })
  })

  describe('startAgent', () => {
    it('is idempotent — a second call while already connected does not open another connection', async () => {
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '1',
        lan_ip: '',
        port: 0,
      })
      const store = useRemoteControlStore()
      await store.enable()

      store.startAgent()

      expect(FakeAgent.instances).toHaveLength(1)
    })

    it('routes an incoming command to handleRemoteCommand() and acks it', async () => {
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '1',
        lan_ip: '',
        port: 0,
      })
      const store = useRemoteControlStore()
      await store.enable()
      const agent = FakeAgent.instances[0]!

      agent.onCommand?.({ request_id: 'req-2', type: 'next', payload: { foo: 'bar' } })
      await Promise.resolve()
      await Promise.resolve()

      expect(commands.handleRemoteCommand).toHaveBeenCalledWith('next', { foo: 'bar' })
      expect(remoteHttp.respondToRemoteCommand).toHaveBeenCalledWith('req-2', { success: true })
    })

    it('acks a command with an error when handleRemoteCommand() rejects', async () => {
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '1',
        lan_ip: '',
        port: 0,
      })
      const store = useRemoteControlStore()
      await store.enable()
      const agent = FakeAgent.instances[0]!
      vi.mocked(commands.handleRemoteCommand).mockRejectedValueOnce(new Error('boom'))

      agent.onCommand?.({ request_id: 'req-3', type: 'next', payload: {} })
      await Promise.resolve()
      await Promise.resolve()

      expect(remoteHttp.respondToRemoteCommand).toHaveBeenCalledWith('req-3', {
        error: 'Error: boom',
      })
    })

    it('resolves an incoming query and posts the answer back', async () => {
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '1',
        lan_ip: '',
        port: 0,
      })
      const store = useRemoteControlStore()
      await store.enable()
      const agent = FakeAgent.instances[0]!
      vi.mocked(commands.resolveRemoteQuery).mockResolvedValue({ items: [1, 2] })

      agent.onQuery?.({ request_id: 'req-1', type: 'songs-request', payload: {} })
      await Promise.resolve()
      await Promise.resolve()

      expect(commands.resolveRemoteQuery).toHaveBeenCalledWith('songs-request', {})
      expect(remoteHttp.respondToRemoteQuery).toHaveBeenCalledWith('req-1', { items: [1, 2] })
    })
  })

  describe('startKeepalive', () => {
    it('sends one immediately, then repeats on the interval, swallowing failures either way', async () => {
      vi.useFakeTimers()
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '1',
        lan_ip: '',
        port: 0,
      })
      vi.mocked(remoteHttp.sendRemoteKeepalive).mockRejectedValue(new Error('down'))
      const store = useRemoteControlStore()

      await store.enable()
      await vi.advanceTimersByTimeAsync(0)
      expect(remoteHttp.sendRemoteKeepalive).toHaveBeenCalledTimes(1)

      await vi.advanceTimersByTimeAsync(20_000)
      expect(remoteHttp.sendRemoteKeepalive).toHaveBeenCalledTimes(2)
    })
  })

  describe('state push', () => {
    async function enableStore() {
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '1',
        lan_ip: '',
        port: 0,
      })
      const store = useRemoteControlStore()
      await store.enable()
      return store
    }

    it('pushes an initial snapshot immediately on relay start', async () => {
      await enableStore()

      expect(remoteHttp.pushRemoteState).toHaveBeenCalledOnce()
      const snapshot = vi.mocked(remoteHttp.pushRemoteState).mock.calls[0]![0]
      expect(snapshot).toMatchObject({
        playing: false,
        current_song: null,
        queue: [],
        queue_index: -1,
        casting: [],
        device_volume: null,
      })
    })

    it('sends a playing station with everything needed to resolve its logo', async () => {
      // The phone has no way of its own to find a station's logo — it can
      // only load the URL this snapshot hands it. Both halves matter: the
      // homepage to scrape, and Radio Browser's own favicon field for a
      // station played out of the discover dialog, which has no homepage
      // at all and used to arrive with nothing to show.
      await enableStore()
      vi.mocked(remoteHttp.pushRemoteState).mockClear()
      const playback = usePlaybackStore()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/live',
        homePageUrl: 'https://station.example',
        favicon: 'https://cdn.example/logo.png',
      }
      await vi.waitFor(() => expect(remoteHttp.pushRemoteState).toHaveBeenCalled())

      const calls = vi.mocked(remoteHttp.pushRemoteState).mock.calls
      const radio = (calls[calls.length - 1]![0] as { radio: Record<string, string> }).radio

      expect(radio.favicon_url).toContain(encodeURIComponent('https://station.example'))
      expect(radio.favicon_url).toContain(
        `hint=${encodeURIComponent('https://cdn.example/logo.png')}`,
      )
      // An integration builds the logo URL itself, with its own key.
      expect(radio).toMatchObject({
        home_page_url: 'https://station.example',
        favicon_hint: 'https://cdn.example/logo.png',
      })
    })

    /** The phone renders a station the way this app does — the ICY tag as
     * the prominent label and a live readout in place of a seek bar it has
     * no position for — and neither is derivable from what the snapshot
     * used to carry. See connect/static/remote/js/views/now-playing.js. */
    it('sends the station tag and buffering state the phone renders it with', async () => {
      await enableStore()
      vi.mocked(remoteHttp.pushRemoteState).mockClear()
      const playback = usePlaybackStore()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/live',
        homePageUrl: null,
      }
      useRadioMetadataStore().nowPlaying = 'Artist - Track'
      playback.radioBuffering = true
      await vi.waitFor(() => expect(remoteHttp.pushRemoteState).toHaveBeenCalled())

      const calls = vi.mocked(remoteHttp.pushRemoteState).mock.calls
      const radio = (
        calls[calls.length - 1]![0] as {
          radio: { now_playing: string | null; buffering: boolean }
        }
      ).radio

      expect(radio.now_playing).toBe('Artist - Track')
      expect(radio.buffering).toBe(true)
    })

    it('sends a new station tag on its own, without waiting for playback to change', async () => {
      const playback = usePlaybackStore()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/live',
        homePageUrl: null,
      }
      await enableStore()
      vi.mocked(remoteHttp.pushRemoteState).mockClear()

      useRadioMetadataStore().nowPlaying = 'Artist - Next Track'
      await vi.waitFor(() => expect(remoteHttp.pushRemoteState).toHaveBeenCalled())

      const calls = vi.mocked(remoteHttp.pushRemoteState).mock.calls
      const radio = (calls[calls.length - 1]![0] as { radio: { now_playing: string } }).radio
      expect(radio.now_playing).toBe('Artist - Next Track')
    })

    it('sends a station with no tag as an explicit absence, not a missing field', async () => {
      // So the phone never has to tell "this station sends no tag" apart
      // from "an older desktop that never sent one".
      await enableStore()
      vi.mocked(remoteHttp.pushRemoteState).mockClear()
      const playback = usePlaybackStore()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/live',
        homePageUrl: null,
      }
      await vi.waitFor(() => expect(remoteHttp.pushRemoteState).toHaveBeenCalled())

      const calls = vi.mocked(remoteHttp.pushRemoteState).mock.calls
      const radio = (calls[calls.length - 1]![0] as { radio: Record<string, unknown> }).radio

      expect(radio).toHaveProperty('now_playing', null)
      expect(radio).toHaveProperty('buffering', false)
    })

    it('debounces a burst of playback/connect/autoplay mutations into a single extra push', async () => {
      vi.useFakeTimers()
      await enableStore()
      vi.mocked(remoteHttp.pushRemoteState).mockClear()
      const playback = usePlaybackStore()
      const connect = useConnectStore()
      const autoplay = useAutoplayStore()

      playback.isPlaying = true
      connect.connected = true
      autoplay.enabled = true
      // Not yet — STATE_PUSH_DEBOUNCE_MS (300ms) hasn't elapsed.
      expect(remoteHttp.pushRemoteState).not.toHaveBeenCalled()

      await vi.advanceTimersByTimeAsync(300)

      expect(remoteHttp.pushRemoteState).toHaveBeenCalledOnce()
      const snapshot = vi.mocked(remoteHttp.pushRemoteState).mock.calls[0]![0] as Record<
        string,
        unknown
      >
      expect(snapshot.playing).toBe(true)
      expect(snapshot.autoplay).toBe(true)
    })

    it('includes the current song/queue in the pushed snapshot', async () => {
      const store = await enableStore()
      vi.mocked(remoteHttp.pushRemoteState).mockClear()
      const playback = usePlaybackStore()
      const song = makeSong('a', { title: 'Track A' })
      playback.setQueue([song], 0)
      store.reportDeviceVolume(0) // cheap way to force a push without fake timers below

      await vi.waitFor(() => expect(remoteHttp.pushRemoteState).toHaveBeenCalled())
      const snapshot = vi.mocked(remoteHttp.pushRemoteState).mock.calls.at(-1)![0] as Record<
        string,
        unknown
      >
      expect(snapshot.current_song).toMatchObject({ id: 'a', title: 'Track A' })
      expect(snapshot.queue).toEqual([expect.objectContaining({ id: 'a' })])
    })

    it('sends the song waiting to fade in beside the one heard, once it is known when', async () => {
      const store = await enableStore()
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b', { title: 'Picked' })], 1)
      const pushed = async () => {
        vi.mocked(remoteHttp.pushRemoteState).mockClear()
        store.reportDeviceVolume(0)
        await vi.waitFor(() => expect(remoteHttp.pushRemoteState).toHaveBeenCalled())
        return vi.mocked(remoteHttp.pushRemoteState).mock.calls.at(-1)![0]
      }

      playback.fadingOut = { song: makeSong('a'), startsIn: null }
      expect(await pushed()).toMatchObject({ fading_in: null })
      playback.fadingOut = { song: makeSong('a'), startsIn: 11.2 }
      expect(await pushed()).toMatchObject({
        current_song: { id: 'a' },
        fading_in: { title: 'Picked', starts_in: 11.2 },
        queue_index: 0,
        queue_position: 1,
      })
    })

    it('carries the read-only party status for Home Assistant', async () => {
      await enableStore()
      vi.mocked(remoteHttp.pushRemoteState).mockClear()
      const party = usePartyStore()
      party.enabled = true
      party.guests = [{ guest_id: 'g1', name: 'Guest', joined_at: 0, connected: true }]
      party.listeners = 2

      await vi.waitFor(() => expect(remoteHttp.pushRemoteState).toHaveBeenCalled())
      const snapshot = vi.mocked(remoteHttp.pushRemoteState).mock.calls.at(-1)![0] as Record<
        string,
        unknown
      >
      expect(snapshot.party).toEqual({ running: true, guests: 1, listeners: 2, listen_kbps: 0 })
    })
  })

  describe('device volume poll + reportDeviceVolume', () => {
    it('reportDeviceVolume() before the relay has ever started is a harmless no-op', () => {
      const store = useRemoteControlStore()
      expect(() => store.reportDeviceVolume(42)).not.toThrow()
    })

    it('polls the single active target and pushes a snapshot only when the value actually changes', async () => {
      vi.useFakeTimers()
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '1',
        lan_ip: '',
        port: 0,
      })
      const store = useRemoteControlStore()
      const connect = useConnectStore()
      connect.status = {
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
        repeat_mode: 'off',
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
        targets: [{ name: 'Kitchen', type: 'sonos', volume_push: true }],
        total_songs: 0,
        displaced: false,
        interrupted: false,
        orphaned: false,
        delivery_error: null,
      }
      const getVolumeSpy = vi.spyOn(connect, 'getDeviceVolume').mockResolvedValue(30)
      await store.enable()
      // The immediate poll() inside startDeviceVolumePoll() resolves
      // asynchronously and, since deviceVolumeCache started at null, its
      // first real value (30) is itself a "change" — schedulePushSnapshot()
      // queues its own 300ms-debounced push, on top of startStatePush()'s
      // own immediate seed push. Advancing past STATE_PUSH_DEBOUNCE_MS lets
      // that settle before mockClear(), instead of it firing later and
      // being mistaken for a push the "same value again" case below caused.
      await vi.advanceTimersByTimeAsync(300)
      vi.mocked(remoteHttp.pushRemoteState).mockClear()

      // Same value again — no new push.
      await vi.advanceTimersByTimeAsync(4000)
      expect(remoteHttp.pushRemoteState).not.toHaveBeenCalled()

      // Value changes — triggers a push, and reportDeviceVolume()'s own
      // "immediate update" path is exercised the same way commands.ts's
      // 'volume' command uses it, via the store action directly.
      getVolumeSpy.mockResolvedValue(45)
      await vi.advanceTimersByTimeAsync(4000)
      expect(remoteHttp.pushRemoteState).toHaveBeenCalledOnce()
      const snapshot = vi.mocked(remoteHttp.pushRemoteState).mock.calls[0]![0] as Record<
        string,
        unknown
      >
      expect(snapshot.device_volume).toBe(45)
    })

    /** The phone's own cast sheet ends with the same two lines the desktop
     * picker does, and is handed them ready-made rather than formatting
     * the raw fields a second time (see streamInfoLabels.ts). */
    it('sends what the speakers are being fed, as finished lines, while casting', async () => {
      vi.useFakeTimers()
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '1',
        lan_ip: '',
        port: 0,
      })
      const store = useRemoteControlStore()
      const connect = useConnectStore()
      connect.status = makeStatus({
        targets: [{ name: 'Kitchen', type: 'sonos' }],
        stream_info: {
          label: 'flac',
          content_type: 'audio/flac',
          transcoding: true,
          source_codec: 'flac',
          source_sample_rate: 96000,
          source_bit_depth: 24,
          source_bitrate_kbps: null,
          source_channels: null,
          target_sample_rate: 48000,
          target_bit_depth: null,
          target_channels: null,
          target_bitrate_kbps: null,
          transcode_reason: 'device_limit',
          active_connections: 1,
          loop_lag: 0,
        },
      })
      vi.spyOn(connect, 'getDeviceVolume').mockResolvedValue(null)

      await store.enable()
      await vi.advanceTimersByTimeAsync(300)

      const [snapshot] = vi.mocked(remoteHttp.pushRemoteState).mock.calls.at(-1)!
      expect((snapshot as Record<string, unknown>).stream_info).toEqual({
        transcoding: true,
        target: 'FLAC, 48 kHz',
        source: 'FLAC, 96 kHz / 24-bit',
      })
    })

    /** The phone's cast sheet shows the same switch, and has to follow it
     * being flipped here. */
    it('sends how the master moves several speakers, and again when that changes', async () => {
      vi.useFakeTimers()
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '1',
        lan_ip: '',
        port: 0,
      })
      const store = useRemoteControlStore()
      useConnectStore().status = makeStatus({ targets: [] })

      await store.enable()
      await vi.advanceTimersByTimeAsync(300)
      const first = vi.mocked(remoteHttp.pushRemoteState).mock.calls.at(-1)![0]
      expect((first as Record<string, unknown>).group_volume_mode).toBe('equal')

      useGroupVolumeStore().setMode('relative')
      await vi.advanceTimersByTimeAsync(300)

      const next = vi.mocked(remoteHttp.pushRemoteState).mock.calls.at(-1)![0]
      expect((next as Record<string, unknown>).group_volume_mode).toBe('relative')
    })

    it('leaves the stream lines out entirely when nothing is being cast', async () => {
      vi.useFakeTimers()
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '1',
        lan_ip: '',
        port: 0,
      })
      const store = useRemoteControlStore()
      useConnectStore().status = makeStatus({ targets: [] })

      await store.enable()
      await vi.advanceTimersByTimeAsync(300)

      const [snapshot] = vi.mocked(remoteHttp.pushRemoteState).mock.calls.at(-1)!
      expect((snapshot as Record<string, unknown>).stream_info).toBeNull()
    })

    it('reports device_volume as null once there is no longer exactly one active target', async () => {
      vi.useFakeTimers()
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '1',
        lan_ip: '',
        port: 0,
      })
      const store = useRemoteControlStore()
      const connect = useConnectStore()
      connect.status = {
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
        repeat_mode: 'off',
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
        targets: [{ name: 'Kitchen', type: 'sonos', volume_push: true }],
        total_songs: 0,
        displaced: false,
        interrupted: false,
        orphaned: false,
        delivery_error: null,
      }
      vi.spyOn(connect, 'getDeviceVolume').mockResolvedValue(30)
      await store.enable()
      // See the previous test's identical comment — settles the initial
      // poll's own debounced push (null -> 30) before mockClear(), so it
      // can't fire later and be mistaken for the one this test actually
      // means to assert on.
      await vi.advanceTimersByTimeAsync(300)
      vi.mocked(remoteHttp.pushRemoteState).mockClear()

      connect.status = { ...connect.status, targets: [] }
      await vi.advanceTimersByTimeAsync(4000)

      // Two independent triggers legitimately both fire here: connect's own
      // $subscribe reacts to the targets change immediately, and the next
      // poll() tick separately notices the cache itself is now stale and
      // resets it — not a bug, just two different signals ("targets
      // changed" vs. "the polled value changed") that happen to land in the
      // same window. Every push in it should already read device_volume as
      // null either way, since that's derived from activeTargets.length at
      // push time, not from whether the cache has caught up yet.
      expect(remoteHttp.pushRemoteState).toHaveBeenCalled()
      for (const [snapshot] of vi.mocked(remoteHttp.pushRemoteState).mock.calls) {
        expect((snapshot as Record<string, unknown>).device_volume).toBeNull()
      }
    })

    // Regression test: Sonos volume/mute reaches connectStore.status by
    // push (see connectStore.isVolumePushCapable()) - this poll used to
    // call getDeviceVolume() every tick regardless of type, one of several
    // surfaces that silently kept doing so after the device list's own
    // fix, caught live 2026-08-25.
    it('stops calling getDeviceVolume for a push-capable target once a pushed reading exists', async () => {
      vi.useFakeTimers()
      vi.mocked(remoteHttp.enableRemoteControl).mockResolvedValue({
        password: 'secret',
        pin: '1',
        lan_ip: '',
        port: 0,
      })
      const store = useRemoteControlStore()
      const connect = useConnectStore()
      connect.status = {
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
        repeat_mode: 'off',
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
        // No volume field yet — nothing pushed, so the first tick has to ask.
        targets: [{ name: 'Kitchen', type: 'sonos', volume_push: true }],
        total_songs: 0,
        displaced: false,
        interrupted: false,
        orphaned: false,
        delivery_error: null,
      }
      const getVolumeSpy = vi.spyOn(connect, 'getDeviceVolume').mockResolvedValue(30)
      await store.enable()
      await vi.advanceTimersByTimeAsync(300)
      expect(getVolumeSpy).toHaveBeenCalled()

      // A push now lands (e.g. someone changed it via the Sonos app).
      connect.status = {
        ...connect.status,
        targets: [{ name: 'Kitchen', type: 'sonos', volume: 55, volume_push: true }],
      }
      getVolumeSpy.mockClear()
      vi.mocked(remoteHttp.pushRemoteState).mockClear()
      await vi.advanceTimersByTimeAsync(4000)

      expect(getVolumeSpy).not.toHaveBeenCalled()
      const snapshot = vi.mocked(remoteHttp.pushRemoteState).mock.calls.at(-1)?.[0] as Record<
        string,
        unknown
      >
      expect(snapshot.device_volume).toBe(55)
    })
  })
})
