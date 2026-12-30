import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AudioEngine, getAudioEngine } from '@/services/audioEngine'
import { EQ_FREQUENCIES, EQ_Q, biquadCoefficients, headroomDb } from '@/services/equalizer'

/** Stands in for the real TimeRanges a browser reports on `audio.buffered`
 * — enough of the interface for reportBuffered() to walk. */
class FakeTimeRanges {
  constructor(private readonly ranges: [number, number][]) {}

  get length(): number {
    return this.ranges.length
  }

  start(i: number): number {
    return this.ranges[i]![0]
  }

  end(i: number): number {
    return this.ranges[i]![1]
  }
}

/** Stands in for the <audio> element the engine builds in its constructor.
 * `dropWritesBeforeMetadata` is the whole point of it: Safari discards a
 * currentTime written before 'loadedmetadata' (the desktop browsers buffer
 * and apply it instead), and that difference is what load()'s retry exists
 * for — so both behaviours have to be reproducible here. */
class FakeAudio extends EventTarget {
  static last: FakeAudio

  preload = ''
  crossOrigin: string | null = null
  volume = 1
  paused = true
  ended = false
  error: { message: string; code?: number } | null = null
  duration = Number.NaN
  buffered: FakeTimeRanges = new FakeTimeRanges([])

  setBuffered(ranges: [number, number][]): void {
    this.buffered = new FakeTimeRanges(ranges)
  }

  dropWritesBeforeMetadata = false
  metadataLoaded = false
  readyState = 0
  /** Built fresh per call so start()'s catch is attached in the same tick a
   * rejection is created — a pre-built rejected promise would surface as an
   * unhandled rejection before the engine ever gets to it. */
  playImpl: () => Promise<void> = () => Promise.resolve()

  play = vi.fn(() => this.playImpl())
  pause = vi.fn()
  load = vi.fn()
  removeAttribute = vi.fn()

  private time = 0
  private source = ''

  constructor() {
    super()
    FakeAudio.last = this
  }

  get src(): string {
    return this.source
  }

  /** Assigning a source resets the playhead, same as a browser loading a
   * new one does. That reset is the whole difference the two reconnect
   * paths turn on: a song is seeked back to where it dropped, a live
   * stream is not (it has nowhere to seek to) and carries its reported
   * elapsed across the gap in the engine instead — see liveOffset. */
  set src(value: string) {
    this.source = value
    this.time = 0
  }

  get currentTime(): number {
    return this.time
  }

  set currentTime(value: number) {
    if (this.dropWritesBeforeMetadata && !this.metadataLoaded) return
    this.time = value
  }

  /** Bypasses the setter above, standing in for the browser landing a seek
   * on a nearby decodable point rather than the exact second asked for. */
  settleAt(value: number): void {
    this.time = value
  }

  emitLoadedMetadata(): void {
    this.metadataLoaded = true
    this.dispatchEvent(new Event('loadedmetadata'))
  }
}

class FakeAnalyser {
  fftSize = 0
  smoothingTimeConstant = 0
  minDecibels = 0
  maxDecibels = 0
  connect = vi.fn()
}

class FakeGain {
  gain = {
    value: 1,
    cancelScheduledValues: vi.fn(),
    setTargetAtTime: vi.fn(),
    setValueCurveAtTime: vi.fn(),
  }
  connect = vi.fn()
  disconnect = vi.fn()
}

class FakeIIR {
  constructor(
    readonly feedforward: number[],
    readonly feedback: number[],
  ) {}
  connect = vi.fn()
  disconnect = vi.fn()
}

class FakeBiquad {
  type = ''
  frequency = { value: 0 }
  Q = { value: 0 }
  gain = { value: 0, setTargetAtTime: vi.fn() }
  connect = vi.fn()
}

class FakeAudioContext {
  static last: FakeAudioContext

  state: 'running' | 'suspended' = 'running'
  currentTime = 0
  destination = {}
  analyser = new FakeAnalyser()
  /** setupAnalyser() builds these in order: ReplayGain first, the
   * listener's volume second, the equalizer's headroom third, then the element's
   * own way in. */
  gain = new FakeGain()
  volume = new FakeGain()
  headroom = new FakeGain()
  fade = new FakeGain()
  bands: FakeBiquad[] = []
  /** The head of each chain of other filters, then the filters. */
  entries: FakeGain[] = []
  filters: FakeIIR[] = []
  sampleRate = 44100
  source = { connect: vi.fn() }

  createMediaElementSource = vi.fn(() => this.source)
  createAnalyser = vi.fn(() => this.analyser)
  createGain = vi.fn(() => {
    const fixed = [this.gain, this.volume, this.headroom, this.fade][
      this.createGain.mock.calls.length - 1
    ]
    if (fixed) return fixed
    const entry = new FakeGain()
    this.entries.push(entry)
    return entry
  })
  createIIRFilter = vi.fn((feedforward: number[], feedback: number[]) => {
    const filter = new FakeIIR(feedforward, feedback)
    this.filters.push(filter)
    return filter
  })
  createBiquadFilter = vi.fn(() => {
    const band = new FakeBiquad()
    this.bands.push(band)
    return band
  })
  // Both track the state the way a real context does, so a test can play,
  // pause and play again and have each call see the right one.
  resume = vi.fn(() => {
    this.state = 'running'
    return Promise.resolve()
  })
  suspend = vi.fn(() => {
    this.state = 'suspended'
    return Promise.resolve()
  })

  constructor() {
    FakeAudioContext.last = this
  }
}

function domError(name: string, message: string): DOMException {
  return new DOMException(message, name)
}

describe('AudioEngine', () => {
  let audio: FakeAudio
  let context: FakeAudioContext
  let engine: AudioEngine

  /** The one query webAudioAllowed() asks. jsdom's own matchMedia stub
   * (see __tests__/setup.ts) answers false to everything, which is the
   * desktop answer — this is how a test says "touch device" instead. */
  function pretendTouchDevice(): void {
    vi.stubGlobal('matchMedia', (query: string) => ({
      matches: query.includes('coarse'),
      media: query,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }))
  }

  beforeEach(() => {
    vi.stubGlobal('Audio', FakeAudio)
    vi.stubGlobal('AudioContext', FakeAudioContext)
    engine = new AudioEngine()
    audio = FakeAudio.last
    context = FakeAudioContext.last
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  describe('a crossfade by hand', () => {
    function playing(url = 'a'): FakeAudio {
      engine.play(url)
      const element = FakeAudio.last
      element.paused = false
      element.dispatchEvent(new Event('playing'))
      return element
    }

    it('starts the next song beside the one playing, which is let go of at the end', () => {
      vi.useFakeTimers()
      const old = playing()
      engine.crossfadeNext(4)
      engine.play('b')
      const next = FakeAudio.last

      expect(next).not.toBe(old)
      expect(next.src).toBe('b')
      expect(old.pause).not.toHaveBeenCalled()
      // However long the next one takes to arrive.
      vi.advanceTimersByTime(10_000)
      expect(old.pause).not.toHaveBeenCalled()

      next.dispatchEvent(new Event('playing'))
      expect(context.fade.gain.setValueCurveAtTime).toHaveBeenCalledOnce()
      vi.advanceTimersByTime(4000)
      expect(old.pause).toHaveBeenCalledOnce()
      vi.useRealTimers()
    })

    it('hears nothing more from the song on its way out', () => {
      const old = playing()
      const ended = (engine.onEnded = vi.fn())
      const position = (engine.onTimeUpdate = vi.fn())
      engine.crossfadeNext(4)
      engine.play('b')

      old.dispatchEvent(new Event('timeupdate'))
      old.dispatchEvent(new Event('ended'))

      expect(ended).not.toHaveBeenCalled()
      expect(position).not.toHaveBeenCalled()
    })

    it('cuts on a second skip, and fades again once a song was heard', () => {
      const old = playing()
      engine.crossfadeNext(4)
      engine.play('b')
      const next = FakeAudio.last
      next.paused = false

      engine.crossfadeNext(4)
      engine.play('c')

      expect(old.pause).toHaveBeenCalledOnce()
      expect(next.src).toBe('c')

      next.dispatchEvent(new Event('playing'))
      engine.crossfadeNext(4)
      engine.play('d')
      expect(old.src).toBe('d')
    })

    it.each([
      ['while paused', () => engine.pause()],
      ['out of a station', () => engine.playLive('fm')],
    ])('does not fade %s', (_when, before) => {
      const old = playing()
      before()
      engine.crossfadeNext(4)
      engine.play('b')
      expect(FakeAudio.last).toBe(old)
      expect(old.src).toBe('b')
    })

    it('goes silent on both when paused', () => {
      const old = playing()
      engine.crossfadeNext(4)
      engine.play('b')
      const next = FakeAudio.last
      engine.pause()
      expect(old.pause).toHaveBeenCalled()
      expect(next.pause).toHaveBeenCalled()
    })
  })

  describe('the analyser graph', () => {
    it('taps the element as a same-origin source, so the visualizer reads real samples and not silence', () => {
      expect(audio.crossOrigin).toBe('anonymous')
      expect(context.createMediaElementSource).toHaveBeenCalledWith(audio)
    })

    it('routes the tapped signal back to the speakers', () => {
      // Without the last hop the element's audio would be consumed by the
      // graph and never reach the output at all.
      expect(context.source.connect).toHaveBeenCalledWith(context.fade)
      expect(context.fade.connect).toHaveBeenCalledWith(context.analyser)
      expect(context.analyser.connect).toHaveBeenCalledWith(context.gain)
      expect(context.gain.connect).toHaveBeenCalledWith(context.headroom)
      expect(context.headroom.connect).toHaveBeenCalledWith(context.bands[0])
      for (let i = 1; i < context.bands.length; i++) {
        expect(context.bands[i - 1]!.connect).toHaveBeenCalledWith(context.bands[i])
      }
      // Through the (for now empty) chain an imported profile's filters go in.
      expect(context.bands.at(-1)!.connect).toHaveBeenCalledWith(context.entries[0])
      expect(context.entries[0]!.connect).toHaveBeenCalledWith(context.volume)
      expect(context.volume.connect).toHaveBeenCalledWith(context.destination)
    })

    it('builds it at construction, before anything has ever played', () => {
      // Doing it later reroutes a live element and is audible as a dropout,
      // which is why this cannot move back into getAnalyser().
      expect(context.createMediaElementSource).toHaveBeenCalledOnce()
      expect(audio.src).toBe('')
    })

    it('wakes a context the autoplay policy started suspended', () => {
      context.state = 'suspended'

      engine.getAnalyser()

      expect(context.resume).toHaveBeenCalledOnce()
    })

    it('leaves a running context alone', () => {
      engine.getAnalyser()

      expect(context.resume).not.toHaveBeenCalled()
    })

    it('wakes it on play, not only once someone opens the visualizer', () => {
      // The graph is built at startup, without a user gesture, so Safari
      // starts it suspended — and since the element's whole output runs
      // through it, that means silence rather than just a missing
      // visualizer. Chromium wakes it by itself after the first gesture,
      // which is why only the mobile web build ever went quiet.
      context.state = 'suspended'

      engine.play('song.mp3')

      expect(context.resume).toHaveBeenCalledOnce()
      expect(audio.play).toHaveBeenCalledOnce()
    })

    it('wakes it when resuming a paused song too', () => {
      context.state = 'suspended'

      engine.resume()

      expect(context.resume).toHaveBeenCalledOnce()
    })

    it('does not wake a context that is already running on every play', () => {
      engine.play('song.mp3')

      expect(context.resume).not.toHaveBeenCalled()
    })

    it('is not built on a phone, where it would cost playback at the lock screen', () => {
      // WebKit suspends a context on lock, and an element routed through
      // one goes with it — see webAudioAllowed(). A plain element keeps
      // playing, which matters more on a phone than the visualizer does.
      pretendTouchDevice()

      const mobile = new AudioEngine()

      expect(mobile.hasAnalyser).toBe(false)
      // The element itself is untouched, so playback is exactly as usual.
      expect(() => mobile.play('song.mp3', 30)).not.toThrow()
      expect(FakeAudio.last.src).toBe('song.mp3')
      expect(FakeAudio.last.currentTime).toBe(30)
    })

    it('is built for a desktop browser, narrow window and all', () => {
      // A resized desktop window is still a mouse-driven desktop browser
      // with no lock screen to lose playback to.
      vi.stubGlobal('matchMedia', (query: string) => ({
        matches: false,
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      }))

      expect(new AudioEngine().hasAnalyser).toBe(true)
    })

    it('is built in the desktop app whatever the pointer says', () => {
      // A touchscreen laptop running the installed app has no reason to
      // lose the visualizer.
      pretendTouchDevice()
      vi.stubGlobal('api', {})

      expect(new AudioEngine().hasAnalyser).toBe(true)
    })

    it('keeps plain playback working where Web Audio setup fails outright', () => {
      const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
      vi.stubGlobal(
        'AudioContext',
        class {
          constructor() {
            throw new Error('Web Audio unavailable')
          }
        },
      )

      const degraded = new AudioEngine()

      expect(logged).toHaveBeenCalled()
      expect(degraded.hasAnalyser).toBe(false)
      // Only the visualizer and ReplayGain are lost — the element still plays.
      expect(() => degraded.getAnalyser()).toThrow(/unavailable/)
      expect(() => degraded.setReplayGain(0.5)).not.toThrow()
      expect(() => degraded.setEqualizer([{ frequency: 62, gain: 6, q: 1.41 }])).not.toThrow()
      expect(() => degraded.play('song.mp3')).not.toThrow()
      // And volume falls back to the element, rather than being lost too.
      degraded.setVolume(0.25)
      expect(FakeAudio.last.volume).toBe(0.25)
      expect(() => degraded.pause()).not.toThrow()
      expect(() => degraded.stop()).not.toThrow()
    })
  })

  describe('the equalizer', () => {
    function targetOf(param: { setTargetAtTime: ReturnType<typeof vi.fn> }): number {
      return param.setTargetAtTime.mock.calls.at(-1)![0] as number
    }

    it('has a peaking band at every frequency, flat until told otherwise', () => {
      expect(context.bands.map((b) => [b.type, b.frequency.value, b.gain.value])).toEqual(
        EQ_FREQUENCIES.map((f) => ['peaking', f, 0]),
      )
    })

    it('sets each band and lowers the whole curve by its headroom', () => {
      const bands = [
        { frequency: 62, gain: 6, q: EQ_Q },
        { frequency: 8000, gain: -3, q: EQ_Q },
      ]
      engine.setEqualizer(bands)

      const byFrequency = Object.fromEntries(
        context.bands.map((b) => [b.frequency.value, targetOf(b.gain)]),
      )
      expect(byFrequency[62]).toBe(6)
      expect(byFrequency[8000]).toBe(-3)
      expect(byFrequency[1000]).toBe(0)
      expect(targetOf(context.headroom.gain)).toBeCloseTo(10 ** (-headroomDb(bands) / 20), 6)
    })

    describe("an imported profile's own filters", () => {
      const profile = [
        { frequency: 105, gain: 6.5, q: 0.7, type: 'lowshelf' as const },
        { frequency: 1000, gain: 3, q: EQ_Q },
        // At a fixed band's frequency, but not of its shape.
        { frequency: 62, gain: 4.1, q: 2.2 },
        { frequency: 16000, gain: -2, q: EQ_Q, type: 'highshelf' as const },
        // A second filter where a fixed band already went.
        { frequency: 1000, gain: -1, q: EQ_Q },
      ]

      it('plays what the fixed bands cannot as filters of the exact shape', () => {
        engine.setEqualizer(profile)

        // The first 1000 Hz band is one of the fixed ones and goes there.
        const fixed = Object.fromEntries(
          context.bands.map((b) => [b.frequency.value, targetOf(b.gain)]),
        )
        expect(fixed[1000]).toBe(3)
        expect(fixed[62]).toBe(0)
        expect(fixed[16000]).toBe(0)
        expect(context.filters.map((f) => [f.feedforward, f.feedback])).toEqual(
          [profile[0]!, profile[2]!, profile[3]!, profile[4]!].map((band) => {
            const c = biquadCoefficients(band, context.sampleRate)
            return [c.feedforward, c.feedback]
          }),
        )
        expect(targetOf(context.headroom.gain)).toBeCloseTo(10 ** (-headroomDb(profile) / 20), 6)
      })

      it('fades the new chain in over the old one, then lets the old one go', () => {
        vi.useFakeTimers()
        try {
          engine.setEqualizer(profile)
          const [bypass, chain] = context.entries
          expect(targetOf(bypass!.gain)).toBe(0)
          expect(chain!.gain.value).toBe(0)
          expect(targetOf(chain!.gain)).toBe(1)
          expect(bypass!.disconnect).not.toHaveBeenCalled()
          vi.advanceTimersByTime(1000)
          expect(bypass!.disconnect).toHaveBeenCalled()
          expect(chain!.disconnect).not.toHaveBeenCalled()
        } finally {
          vi.useRealTimers()
        }
      })

      it('keeps the chain it has while the profile stays the same', () => {
        engine.setEqualizer(profile)
        engine.setEqualizer(profile.map((band) => ({ ...band })))
        expect(context.entries).toHaveLength(2)
      })
    })

    it('goes back to flat and unity for no curve', () => {
      engine.setEqualizer([{ frequency: 62, gain: 6, q: EQ_Q }])
      engine.setEqualizer([])
      expect(context.bands.every((b) => targetOf(b.gain) === 0)).toBe(true)
      expect(targetOf(context.headroom.gain)).toBe(1)
    })
  })

  describe('a pause the browser made on its own', () => {
    function playThenSystemPause(): ReturnType<typeof vi.fn> {
      const onExternalPause = vi.fn()
      engine.onExternalPause = onExternalPause
      engine.play('song.mp3')
      audio.paused = true
      audio.dispatchEvent(new Event('pause'))
      return onExternalPause
    }

    it('is reported, so the app stops showing the song as playing', () => {
      expect(playThenSystemPause()).toHaveBeenCalledOnce()
    })

    it('is not reported for a pause the app asked for', () => {
      const onExternalPause = vi.fn()
      engine.onExternalPause = onExternalPause
      engine.play('song.mp3')
      engine.pause()
      audio.paused = true
      audio.dispatchEvent(new Event('pause'))
      expect(onExternalPause).not.toHaveBeenCalled()
    })

    it('is not reported when the track simply ended', () => {
      const onExternalPause = vi.fn()
      engine.onExternalPause = onExternalPause
      engine.play('song.mp3')
      audio.paused = true
      audio.ended = true
      audio.dispatchEvent(new Event('pause'))
      expect(onExternalPause).not.toHaveBeenCalled()
    })

    it('leaves a later drop for the next play rather than reconnecting into sound', () => {
      vi.useFakeTimers()
      try {
        playThenSystemPause()
        audio.play.mockClear()
        audio.error = { message: 'network', code: 2 }
        audio.dispatchEvent(new Event('error'))
        vi.advanceTimersByTime(60_000)
        expect(audio.play).not.toHaveBeenCalled()
      } finally {
        vi.useRealTimers()
      }
    })
  })

  describe('preload', () => {
    it('hints the browser to buffer ahead rather than the bare minimum', () => {
      // Left to some browsers' own default (mobile Chrome on cellular in
      // particular), a bigger buffer than the connection strictly needs
      // right now is exactly what rides out a brief reception gap.
      expect(audio.preload).toBe('auto')
    })
  })

  describe('buffered reporting', () => {
    it('reports the end of the buffered range that actually contains the playhead', () => {
      const onBufferedChange = vi.fn()
      engine.play('song.mp3')
      onBufferedChange.mockClear() // load()'s own initial 0 report
      engine.onBufferedChange = onBufferedChange
      audio.settleAt(10)
      audio.setBuffered([[0, 30]])

      audio.dispatchEvent(new Event('progress'))

      expect(onBufferedChange).toHaveBeenCalledWith(30)
    })

    it('ignores a stale range the playhead has already moved past', () => {
      const onBufferedChange = vi.fn()
      engine.play('song.mp3')
      engine.onBufferedChange = onBufferedChange
      audio.settleAt(50)
      // The first range is left over from before a seek — reporting its
      // end (20) would draw the buffered band behind the playhead.
      audio.setBuffered([
        [0, 20],
        [45, 80],
      ])

      audio.dispatchEvent(new Event('progress'))

      expect(onBufferedChange).toHaveBeenCalledWith(80)
    })

    it('reports 0 when nothing covers the current position yet', () => {
      const onBufferedChange = vi.fn()
      engine.play('song.mp3')
      engine.onBufferedChange = onBufferedChange
      audio.settleAt(50)
      audio.setBuffered([[0, 20]])

      audio.dispatchEvent(new Event('progress'))

      expect(onBufferedChange).toHaveBeenCalledWith(0)
    })

    it('updates on a seek into an already-buffered stretch, which fires no progress event of its own', () => {
      const onBufferedChange = vi.fn()
      engine.play('song.mp3')
      engine.onBufferedChange = onBufferedChange
      audio.setBuffered([[0, 100]])
      audio.settleAt(60)

      audio.dispatchEvent(new Event('seeked'))

      expect(onBufferedChange).toHaveBeenCalledWith(100)
    })

    it('resets to 0 the moment a new track loads, before anything of it is buffered', () => {
      engine.play('first.mp3')
      audio.setBuffered([[0, 200]])
      const onBufferedChange = vi.fn()
      engine.onBufferedChange = onBufferedChange

      engine.play('second.mp3')

      expect(onBufferedChange).toHaveBeenCalledWith(0)
    })
  })

  describe('connection drop', () => {
    // MediaError.MEDIA_ERR_NETWORK — the only code the engine treats as
    // worth an automatic reconnect (see the module's own constant).
    const NETWORK_ERROR_CODE = 2

    beforeEach(() => {
      vi.useFakeTimers()
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    function dropConnection(): void {
      audio.error = { message: 'network error', code: NETWORK_ERROR_CODE }
      audio.dispatchEvent(new Event('error'))
    }

    it('reconnects from the last reported position instead of reporting an error straight away', async () => {
      const onError = vi.fn()
      engine.onError = onError
      engine.play('song.mp3')
      audio.settleAt(42)
      audio.dispatchEvent(new Event('timeupdate'))
      audio.play.mockClear()

      dropConnection()
      expect(onError).not.toHaveBeenCalled()

      await vi.advanceTimersByTimeAsync(1000)

      expect(audio.src).toBe('song.mp3')
      expect(audio.currentTime).toBe(42)
      expect(audio.play).toHaveBeenCalledOnce()
    })

    it('reports the buffer as empty again once a reconnect actually retries', async () => {
      const onBufferedChange = vi.fn()
      engine.play('song.mp3')
      audio.setBuffered([[0, 200]])
      engine.onBufferedChange = onBufferedChange

      dropConnection()
      await vi.advanceTimersByTimeAsync(1000)

      expect(onBufferedChange).toHaveBeenCalledWith(0)
    })

    it('backs off between attempts instead of hammering the server', async () => {
      engine.play('song.mp3')
      audio.play.mockClear()

      dropConnection()
      await vi.advanceTimersByTimeAsync(999)
      expect(audio.play).not.toHaveBeenCalled()

      await vi.advanceTimersByTimeAsync(1)
      expect(audio.play).toHaveBeenCalledOnce()
    })

    it('gives up after repeated drops and reports a real error', async () => {
      const onError = vi.fn()
      engine.onError = onError
      engine.play('song.mp3')

      // Six attempts, each covered by its own (growing, capped) backoff —
      // none of them a real reconnect, since the fake never fires 'playing'.
      for (let i = 0; i < 6; i++) {
        dropConnection()
        await vi.advanceTimersByTimeAsync(8000)
      }
      expect(onError).not.toHaveBeenCalled()

      dropConnection()
      expect(onError).toHaveBeenCalledWith('Playback error: connection lost')
    })

    it('takes a retry the server answers with an error for the same outage', async () => {
      const onUnplayable = vi.fn()
      engine.onUnplayable = onUnplayable
      engine.play('song.mp3')
      dropConnection()
      await vi.advanceTimersByTimeAsync(1000)
      audio.play.mockClear()

      audio.error = { code: 4, message: '' } as MediaError
      audio.dispatchEvent(new Event('error'))
      await vi.advanceTimersByTimeAsync(2000)

      expect(onUnplayable).not.toHaveBeenCalled()
      expect(audio.play).toHaveBeenCalledOnce()
    })

    it('counts as failed once it gives up, until something new is loaded', async () => {
      engine.play('song.mp3')
      for (let i = 0; i < 6; i++) {
        dropConnection()
        await vi.advanceTimersByTimeAsync(8000)
      }
      expect(engine.failed).toBe(false)

      dropConnection()
      expect(engine.failed).toBe(true)

      engine.play('song.mp3', 30)
      expect(engine.failed).toBe(false)
    })

    it('says so each time the element starts producing sound', () => {
      const onPlaying = vi.fn()
      engine.onPlaying = onPlaying
      engine.play('song.mp3')

      audio.dispatchEvent(new Event('playing'))

      expect(onPlaying).toHaveBeenCalledOnce()
    })

    it('resets the attempt count once a reconnect actually succeeds', async () => {
      const onError = vi.fn()
      engine.onError = onError
      engine.play('song.mp3')

      dropConnection()
      await vi.advanceTimersByTimeAsync(1000)
      audio.dispatchEvent(new Event('playing'))

      // A fresh set of six attempts, not one more on top of the first —
      // still no error, where four extra attempts on the same budget would
      // have exhausted it.
      for (let i = 0; i < 6; i++) {
        dropConnection()
        await vi.advanceTimersByTimeAsync(8000)
      }
      expect(onError).not.toHaveBeenCalled()
    })

    it('reports a non-network error immediately, without retrying', () => {
      const onError = vi.fn()
      engine.onError = onError
      engine.play('song.mp3')
      audio.play.mockClear()

      // MediaError.MEDIA_ERR_DECODE — retrying gets the same failure again.
      audio.error = { message: 'decode failed', code: 3 }
      audio.dispatchEvent(new Event('error'))

      expect(onError).toHaveBeenCalledWith('decode failed')
      expect(audio.play).not.toHaveBeenCalled()
      expect(engine.failed).toBe(true)
    })

    describe('a source that cannot be played', () => {
      function fail(code: number): void {
        audio.error = { message: 'failed', code }
        audio.dispatchEvent(new Event('error'))
      }

      it.each([3, 4])('is reported as such (MediaError %i)', (code) => {
        const onUnplayable = vi.fn()
        engine.onUnplayable = onUnplayable
        engine.play('song.mp3')
        fail(code)

        expect(onUnplayable).toHaveBeenCalledOnce()
      })

      it('is not while only loaded or paused, where moving on would start sound', () => {
        const onUnplayable = vi.fn()
        engine.onUnplayable = onUnplayable
        engine.load('song.mp3')
        fail(4)
        engine.play('other.mp3')
        engine.pause()
        fail(3)

        expect(onUnplayable).not.toHaveBeenCalled()
      })

      it('does not report its rejected play() against the song started instead', async () => {
        const onError = vi.fn()
        let reject: (error: unknown) => void = () => {}
        audio.playImpl = () => new Promise((_, r) => (reject = r))
        engine.play('broken.mp3')
        const rejectBroken = reject
        engine.onUnplayable = () => engine.play('next.mp3')
        fail(4)
        engine.onError = onError

        rejectBroken(new DOMException('no supported source', 'NotSupportedError'))
        await Promise.resolve()
        await Promise.resolve()

        expect(onError).not.toHaveBeenCalled()
      })
    })

    describe('a decode error at the very end of a song', () => {
      let onError: ReturnType<typeof vi.fn<(message: string) => void>>
      let onEnded: ReturnType<typeof vi.fn<() => void>>

      beforeEach(() => {
        onError = vi.fn<(message: string) => void>()
        onEnded = vi.fn<() => void>()
        engine.onError = onError
        engine.onEnded = onEnded
      })

      function failDecodingAt(position: number, duration: number): void {
        audio.duration = duration
        audio.currentTime = position
        audio.error = { message: 'decode failed', code: 3 }
        audio.dispatchEvent(new Event('error'))
      }

      it('counts as the song ending', () => {
        engine.play('song.m4a')
        failDecodingAt(222.19, 222.4)

        expect(onEnded).toHaveBeenCalledOnce()
        expect(onError).not.toHaveBeenCalled()
        // What play goes by on the last song of a queue: start it over.
        expect(engine.hasEnded).toBe(true)
      })

      it('measures a transcode against the length of the whole song', () => {
        engine.playFrom((s) => `song?start=${s}`, 180, 1, 222)
        failDecodingAt(41.8, Number.POSITIVE_INFINITY)

        expect(onEnded).toHaveBeenCalledOnce()
      })

      it('stays an error earlier in the song', () => {
        engine.play('song.m4a')
        failDecodingAt(120, 222.4)

        expect(onError).toHaveBeenCalledWith('decode failed')
        expect(onEnded).not.toHaveBeenCalled()
        expect(engine.hasEnded).toBe(false)
      })

      it('stays an error for a file that never played, however short', () => {
        engine.play('blip.m4a')
        failDecodingAt(0, 0.5)

        expect(onError).toHaveBeenCalledOnce()
        expect(onEnded).not.toHaveBeenCalled()
      })

      it('stays an error in a mix, whose stream is not one song', () => {
        engine.play('mix.m3u8', 0, 1, { mix: true })
        failDecodingAt(222.19, 222.4)

        expect(onError).toHaveBeenCalledOnce()
      })

      it('is no longer the end once the listener seeks back, but needs a reload', () => {
        engine.play('song.m4a')
        failDecodingAt(222.19, 222.4)
        engine.seek(60)

        expect(engine.hasEnded).toBe(false)
        expect(engine.failed).toBe(true)
      })

      it('is forgotten with the next song', () => {
        engine.play('song.m4a')
        failDecodingAt(222.19, 222.4)
        engine.play('next.m4a')

        expect(engine.hasEnded).toBe(false)
        expect(engine.failed).toBe(false)
      })
    })

    it('does not resurrect playback a pause already stopped', async () => {
      engine.play('song.mp3')
      dropConnection()
      engine.pause()
      audio.play.mockClear()

      await vi.advanceTimersByTimeAsync(10_000)

      expect(audio.play).not.toHaveBeenCalled()
    })

    // What a cast ending leaves behind (prepareLocalPlayback()): a stream
    // loaded but not played, whose connection the far end drops after a
    // while. Reconnecting it used to start the sound with it.
    it('does not start a loaded stream whose connection drops', async () => {
      engine.loadFrom((s) => `mix?from=${s}`, 0, 1, Number.POSITIVE_INFINITY)
      dropConnection()

      await vi.advanceTimersByTimeAsync(60_000)

      expect(audio.play).not.toHaveBeenCalled()
      expect(engine.failed).toBe(false)
    })

    it('fetches a stream that dropped while paused again on the next play', async () => {
      engine.loadFrom((s) => `mix?from=${s}`, 0, 1, Number.POSITIVE_INFINITY)
      audio.settleAt(12)
      audio.dispatchEvent(new Event('timeupdate'))
      dropConnection()
      await vi.advanceTimersByTimeAsync(60_000)

      engine.resume()

      expect(audio.src).toBe('mix?from=12')
      expect(audio.play).toHaveBeenCalledOnce()
    })

    it('fetches the stream again on resume when a pause cut its retry short', async () => {
      engine.play('song.mp3')
      audio.settleAt(42)
      audio.dispatchEvent(new Event('timeupdate'))
      dropConnection()
      engine.pause()
      audio.src = 'dead'

      engine.resume()

      expect(audio.src).toBe('song.mp3')
      expect(audio.currentTime).toBe(42)
    })

    it('does not resurrect playback once stop() moved on', async () => {
      engine.play('song.mp3')
      dropConnection()
      engine.stop()
      audio.play.mockClear()

      await vi.advanceTimersByTimeAsync(10_000)

      expect(audio.play).not.toHaveBeenCalled()
    })

    it('does not carry a reconnect over to the next track', async () => {
      engine.play('first.mp3')
      dropConnection()
      engine.play('second.mp3')
      audio.play.mockClear()

      await vi.advanceTimersByTimeAsync(10_000)

      expect(audio.play).not.toHaveBeenCalled()
      expect(audio.src).toBe('second.mp3')
    })

    // onReconnectStateChange - what stores/playback.ts's own
    // onReconnectStateChange wiring turns into radioBuffering for a local
    // radio station (see that file's own comment for why this stayed
    // unreported until now: a dropped connection used to retry in complete
    // silence, same as it still deliberately does for a song).
    describe('onReconnectStateChange', () => {
      it('fires true as soon as a drop starts retrying, before the retry lands', () => {
        const onReconnectStateChange = vi.fn()
        engine.onReconnectStateChange = onReconnectStateChange
        engine.play('song.mp3')

        dropConnection()

        expect(onReconnectStateChange).toHaveBeenCalledWith(true)
      })

      it('fires false once a reconnect actually succeeds', async () => {
        const onReconnectStateChange = vi.fn()
        engine.onReconnectStateChange = onReconnectStateChange
        engine.play('song.mp3')

        dropConnection()
        await vi.advanceTimersByTimeAsync(1000)
        onReconnectStateChange.mockClear()
        audio.dispatchEvent(new Event('playing'))

        expect(onReconnectStateChange).toHaveBeenCalledWith(false)
      })

      it('fires false once it gives up, alongside onError', async () => {
        const onReconnectStateChange = vi.fn()
        engine.onReconnectStateChange = onReconnectStateChange
        engine.play('song.mp3')

        for (let i = 0; i < 6; i++) {
          dropConnection()
          await vi.advanceTimersByTimeAsync(8000)
        }
        onReconnectStateChange.mockClear()
        dropConnection()

        expect(onReconnectStateChange).toHaveBeenCalledWith(false)
      })

      it('fires false when a pause cancels a pending retry', () => {
        const onReconnectStateChange = vi.fn()
        engine.onReconnectStateChange = onReconnectStateChange
        engine.play('song.mp3')

        dropConnection()
        onReconnectStateChange.mockClear()
        engine.pause()

        expect(onReconnectStateChange).toHaveBeenCalledWith(false)
      })

      it('does not fire on an ordinary play with nothing to reconnect from', () => {
        const onReconnectStateChange = vi.fn()
        engine.onReconnectStateChange = onReconnectStateChange

        engine.play('song.mp3')
        audio.dispatchEvent(new Event('playing'))

        // Still called - 'playing' unconditionally reports "not
        // reconnecting" (see the engine's own comment) - but never with
        // true, since nothing ever dropped.
        expect(onReconnectStateChange).toHaveBeenCalledWith(false)
        expect(onReconnectStateChange).not.toHaveBeenCalledWith(true)
      })
    })
  })

  // playLive() — radio. What separates it from a song is not one setting
  // but four (see the method's own docstring); these cover the three that
  // are behaviour rather than plumbing.
  describe('live streams', () => {
    // MediaError.MEDIA_ERR_NETWORK — see the 'connection drop' block above.
    const NETWORK_ERROR_CODE = 2

    beforeEach(() => {
      vi.useFakeTimers()
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    /** Puts the fake into the state a station actually playing produces:
     * not paused, and reporting a position that moves. */
    function playing(position: number): void {
      audio.paused = false
      audio.settleAt(position)
      audio.dispatchEvent(new Event('timeupdate'))
    }

    // The whole reason the watchdog exists: a station's characteristic
    // failure is a connection that stays open and stops delivering, which
    // fires no 'error' event at all, so nothing in the engine would ever
    // have noticed it.
    it('reconnects a stream whose playhead stops advancing, with no error event to go on', async () => {
      engine.playLive('http://station/stream')
      playing(3)
      audio.play.mockClear()

      // Four seconds of standing still, then the first backoff step.
      await vi.advanceTimersByTimeAsync(5000)

      expect(audio.play).toHaveBeenCalledOnce()
      expect(audio.src).toBe('http://station/stream')
    })

    // 'ended' and 'error' can both land for the same failed load, and
    // neither handler guards against it the way the watchdog does. Each
    // scheduled its own retry, and the second overwrote the first's timer
    // without cancelling it — so both fired, and the element opened two
    // connections a fraction of a second apart.
    it('opens one connection when a drop reaches it through two events at once', async () => {
      engine.playLive('http://station/stream')
      playing(3)
      audio.play.mockClear()

      audio.dispatchEvent(new Event('ended'))
      audio.error = { message: 'network error', code: NETWORK_ERROR_CODE }
      audio.dispatchEvent(new Event('error'))

      // Past both backoff steps (1s and 2s), short of the stall watchdog's
      // own four seconds, which would otherwise start a retry of its own.
      await vi.advanceTimersByTimeAsync(3000)

      expect(audio.play).toHaveBeenCalledOnce()
    })

    // Three of the five ways into a reconnect used to say nothing at all,
    // which left the two most common ones on a phone to be reconstructed
    // from the backend's timestamps.
    it('says why it is reconnecting on the paths that used to be silent', async () => {
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      engine.playLive('http://station/stream')
      playing(3)

      audio.dispatchEvent(new Event('ended'))
      expect(warn).toHaveBeenCalled()

      warn.mockClear()
      await vi.advanceTimersByTimeAsync(3000)
      audio.error = { message: 'network error', code: NETWORK_ERROR_CODE }
      audio.dispatchEvent(new Event('error'))

      expect(warn).toHaveBeenCalled()
    })

    // Only Beacon's own endpoint is Beacon's to add parameters to. A
    // station fetched straight from its own server is somebody else's
    // address, and an unexpected parameter on it is a request they never
    // agreed to answer.
    it('leaves a station reconnected directly at its own address untouched', async () => {
      engine.playLive('http://station/stream?listen=1')
      playing(3)

      audio.dispatchEvent(new Event('ended'))
      await vi.advanceTimersByTimeAsync(1000)

      expect(audio.src).toBe('http://station/stream?listen=1')
    })

    it('leaves a stream alone for as long as it keeps advancing', async () => {
      engine.playLive('http://station/stream')
      audio.play.mockClear()

      // Ten seconds of ordinary playback, reported the way a browser
      // reports it — well past the stall threshold, but never standing
      // still for it.
      for (let second = 1; second <= 10; second++) {
        await vi.advanceTimersByTimeAsync(1000)
        playing(second)
      }

      expect(audio.play).not.toHaveBeenCalled()
    })

    // A paused element's playhead stands still for a reason that is not a
    // fault, and reconnecting one would start sound the listener stopped.
    it('does not treat a pause as a stall', async () => {
      engine.playLive('http://station/stream')
      playing(3)
      engine.pause()
      audio.paused = true
      audio.play.mockClear()

      await vi.advanceTimersByTimeAsync(30_000)

      expect(audio.play).not.toHaveBeenCalled()
    })

    // The watchdog is live-only: a song has a real buffer behind it, is
    // legitimately allowed to sit still while it fills, and has the
    // element's own 'error' event in front of it.
    it('does not watch a song for stalls', async () => {
      engine.play('song.mp3')
      audio.paused = false
      audio.settleAt(3)
      audio.dispatchEvent(new Event('timeupdate'))
      audio.play.mockClear()

      await vi.advanceTimersByTimeAsync(30_000)

      expect(audio.play).not.toHaveBeenCalled()
    })

    // A live stream has nowhere to seek to. Writing the elapsed listening
    // time onto one as a start position asks for a point in the stream
    // that does not exist.
    it('reconnects at the edge instead of seeking to the elapsed time', async () => {
      engine.playLive('http://station/stream')
      playing(120)

      audio.error = { message: 'network error', code: 2 }
      audio.dispatchEvent(new Event('error'))
      await vi.advanceTimersByTimeAsync(1000)

      expect(audio.currentTime).toBe(0)
    })

    // ...but the elapsed readout is listening time, not an offset into
    // anything, so it survives the gap rather than dropping back to 0:00.
    it('carries the elapsed time across a reconnect', async () => {
      const onTimeUpdate = vi.fn()
      engine.onTimeUpdate = onTimeUpdate
      engine.playLive('http://station/stream')
      playing(120)

      audio.error = { message: 'network error', code: 2 }
      audio.dispatchEvent(new Event('error'))
      await vi.advanceTimersByTimeAsync(1000)
      // The reconnected stream starts from its own beginning again.
      playing(5)

      expect(onTimeUpdate).toHaveBeenLastCalledWith(125)
    })

    // A station's connection being closed cleanly, by the station or by
    // Beacon's relay restarting under it. The watchdog cannot cover this
    // one: a browser reports an ended element as paused, and a paused
    // element is exactly what must not be reconnected.
    it('treats the stream ending as a drop rather than an end', async () => {
      const onEnded = vi.fn()
      engine.onEnded = onEnded
      engine.playLive('http://station/stream')
      playing(30)
      audio.play.mockClear()

      audio.ended = true
      audio.paused = true
      audio.dispatchEvent(new Event('ended'))
      await vi.advanceTimersByTimeAsync(1000)

      expect(onEnded).not.toHaveBeenCalled()
      expect(audio.play).toHaveBeenCalledOnce()
    })

    it('still reports a song reaching its end', () => {
      const onEnded = vi.fn()
      engine.onEnded = onEnded
      engine.play('song.mp3')

      audio.dispatchEvent(new Event('ended'))

      expect(onEnded).toHaveBeenCalledOnce()
    })

    // holdsConnection — a station relayed by Beacon's own backend rather
    // than fetched from its own server.
    describe('silence', () => {
      it('reports how long the sound was gone once it is back', async () => {
        const onSilence = vi.fn()
        engine.onSilence = onSilence
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)

        await vi.advanceTimersByTimeAsync(9500)
        playing(3.25)

        expect(onSilence).toHaveBeenCalledOnce()
        expect(onSilence.mock.calls[0]![0]).toBeCloseTo(9.25)
      })

      it('says nothing about a station playing normally', async () => {
        const onSilence = vi.fn()
        engine.onSilence = onSilence
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        for (let i = 0; i < 20; i++) {
          playing(3 + i * 0.25)
          await vi.advanceTimersByTimeAsync(250)
        }

        expect(onSilence).not.toHaveBeenCalled()
      })

      it('does not count a pause', async () => {
        const onSilence = vi.fn()
        engine.onSilence = onSilence
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)

        engine.pause()
        await vi.advanceTimersByTimeAsync(30_000)
        engine.resume()
        playing(3.25)

        expect(onSilence).not.toHaveBeenCalled()
      })

      it('does not count a pause that did not come from the app', async () => {
        const onSilence = vi.fn()
        engine.onSilence = onSilence
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)

        // Headphones unplugged, say: the element pauses by itself.
        audio.paused = true
        await vi.advanceTimersByTimeAsync(30_000)
        engine.resume()
        playing(3.25)

        expect(onSilence).not.toHaveBeenCalled()
      })

      it('does not count the wait for a station to start', async () => {
        const onSilence = vi.fn()
        engine.onSilence = onSilence
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })

        await vi.advanceTimersByTimeAsync(3000)
        playing(0.25)
        playing(0.5)

        expect(onSilence).not.toHaveBeenCalled()
      })

      it('counts a reconnect, which is silence too', async () => {
        const onSilence = vi.fn()
        engine.onSilence = onSilence
        engine.playLive('http://station/stream')
        playing(3)

        // Four seconds standing still, the first one-second backoff, and
        // the new connection's first quarter second of audio.
        await vi.advanceTimersByTimeAsync(6000)
        playing(0.25)

        expect(onSilence).toHaveBeenCalledOnce()
        expect(onSilence.mock.calls[0]![0]).toBeCloseTo(5.75)
      })

      it('is not measured for a song', async () => {
        const onSilence = vi.fn()
        engine.onSilence = onSilence
        engine.play('http://server/song.mp3')
        playing(3)

        await vi.advanceTimersByTimeAsync(9500)
        playing(3.25)

        expect(onSilence).not.toHaveBeenCalled()
      })
    })

    describe('a held connection', () => {
      it('reports the stall but leaves the connection standing', async () => {
        const onReconnectStateChange = vi.fn()
        engine.onReconnectStateChange = onReconnectStateChange
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)
        audio.play.mockClear()

        await vi.advanceTimersByTimeAsync(15_000)

        // The relay is still fetching the station and queueing what this
        // device is missing; tearing the connection down would throw that
        // queue away and resume at the live edge instead of filling the
        // gap.
        expect(audio.play).not.toHaveBeenCalled()
        expect(onReconnectStateChange).toHaveBeenCalledWith(true)
      })

      it('picks straight back up when the audio resumes', async () => {
        const onReconnectStateChange = vi.fn()
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)
        await vi.advanceTimersByTimeAsync(15_000)
        engine.onReconnectStateChange = onReconnectStateChange

        // The queued seconds arriving at once, then ordinary playback.
        playing(9)
        audio.dispatchEvent(new Event('playing'))
        await vi.advanceTimersByTimeAsync(2000)

        expect(onReconnectStateChange).toHaveBeenCalledWith(false)
        expect(onReconnectStateChange).not.toHaveBeenCalledWith(true)
      })

      // The same recovery, without the element saying anything about it.
      // 'playing' only fires when the *element* was stalled, and the
      // watchdog also reports stalls it never noticed — a process that was
      // suspended, an audio sink that stopped consuming. Reported live
      // 2026-09-08: the buffering bar stayed on a station that had been
      // playing cleanly for hours, and only a reload cleared it.
      it('clears the stall when the playhead moves again, with no playing event to go on', async () => {
        const onReconnectStateChange = vi.fn()
        engine.onReconnectStateChange = onReconnectStateChange
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)
        await vi.advanceTimersByTimeAsync(15_000)
        expect(onReconnectStateChange).toHaveBeenLastCalledWith(true)

        playing(9)

        expect(onReconnectStateChange).toHaveBeenLastCalledWith(false)
      })

      // The other end of the same scale. A phone throttles a backgrounded
      // tab's timers as a matter of course, so a tick a few seconds late is
      // routine there — and the relay has spent those seconds queueing
      // exactly what was missed. Reconnecting through one discards them,
      // which is the stutter rather than the cure.
      it('waits out a short absence instead of throwing the queued seconds away', async () => {
        const onReconnectStateChange = vi.fn()
        engine.onReconnectStateChange = onReconnectStateChange
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)
        audio.play.mockClear()

        // Timers stood still for eight seconds; the playhead did not move
        // either, which on a held stream says nothing yet.
        vi.setSystemTime(Date.now() + 8000)
        await vi.advanceTimersByTimeAsync(3000)

        expect(audio.play).not.toHaveBeenCalled()
        expect(onReconnectStateChange).toHaveBeenCalledWith(true)
      })

      // A watchdog tick that arrives a lunch break late timed the machine
      // being asleep, not the stream: nothing was asked of the connection
      // in all that time, so neither conclusion the ordinary budget
      // reaches can be drawn from it.
      //
      // What the element itself says is the deciding evidence. Here the
      // playhead has not moved, so the connection did not survive - and a
      // held one has nothing worth waiting for either, since the seconds
      // it kept are an hour old. Reconnecting is what gets the sound back.
      it('reconnects rather than giving up when the watchdog itself was suspended', async () => {
        const onConnectionLost = vi.fn()
        engine.onConnectionLost = onConnectionLost
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)
        audio.play.mockClear()

        // Wall clock jumps; nothing ran while it did.
        vi.setSystemTime(Date.now() + 90_000)
        await vi.advanceTimersByTimeAsync(1000)

        expect(onConnectionLost).not.toHaveBeenCalled()

        // The first backoff step of an ordinary reconnect, not another
        // minute of waiting.
        await vi.advanceTimersByTimeAsync(1000)

        expect(audio.play).toHaveBeenCalledOnce()
        // The same endpoint; what it now carries alongside is the subject
        // of 'reporting the reason to the backend' below.
        expect(audio.src).toContain('http://beacon/stream/radio-local')
      })

      // The element can be paused with the watchdog still armed - the
      // browser pausing one on its own, or the moment between a
      // reconnect's src assignment and its play() landing. Whatever the
      // gap was, waking up is not somebody pressing play.
      it('does not start sound again on a paused element after a gap', async () => {
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)
        audio.paused = true
        audio.play.mockClear()

        vi.setSystemTime(Date.now() + 90_000)
        await vi.advanceTimersByTimeAsync(3000)

        expect(audio.play).not.toHaveBeenCalled()
      })

      // The other half of the same evidence: a stream that kept playing
      // through a gap in this process's own timers is not to be touched.
      it('leaves a stream that played on through the gap alone', async () => {
        const onConnectionLost = vi.fn()
        const onReconnectStateChange = vi.fn()
        engine.onConnectionLost = onConnectionLost
        engine.onReconnectStateChange = onReconnectStateChange
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)
        audio.play.mockClear()

        // The element is 90s further along by the time anything here runs
        // again - read straight off it, without a 'timeupdate' of its own.
        vi.setSystemTime(Date.now() + 90_000)
        audio.settleAt(93)
        await vi.advanceTimersByTimeAsync(2000)

        expect(audio.play).not.toHaveBeenCalled()
        expect(onConnectionLost).not.toHaveBeenCalled()
        expect(onReconnectStateChange).not.toHaveBeenCalledWith(true)
      })

      // A browser console is unreadable on the device that produces most
      // of these, so the reconnect says on its way out what caused it —
      // the request is going to Beacon regardless.
      describe('reporting the reason to the backend', () => {
        it('names what caused the attempt, and which attempt it is', async () => {
          engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
          playing(3)

          audio.dispatchEvent(new Event('ended'))
          await vi.advanceTimersByTimeAsync(1000)

          expect(audio.src).toBe('http://beacon/stream/radio-local?reconnect=ended&attempt=1')
        })

        it('appends to a relay URL that already carries settings', async () => {
          engine.playLive('http://beacon/stream/radio-local?url=http%3A%2F%2Fstation&format=aac', {
            holdsConnection: true,
          })
          playing(3)

          audio.dispatchEvent(new Event('ended'))
          await vi.advanceTimersByTimeAsync(1000)

          expect(audio.src).toContain('&reconnect=ended')
        })

        it('counts the attempts up while the retries keep failing', async () => {
          engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
          playing(3)

          audio.dispatchEvent(new Event('ended'))
          await vi.advanceTimersByTimeAsync(1000)
          audio.error = { message: 'network error', code: NETWORK_ERROR_CODE }
          audio.dispatchEvent(new Event('error'))
          await vi.advanceTimersByTimeAsync(2000)

          // An attempt that never reaches Beacon leaves no line, so the
          // count is what says how many did not arrive.
          expect(audio.src).toContain('attempt=2')
        })
      })

      // Holding only pays while the same TCP connection is alive. From a
      // work network it was not: a dropped NAT entry left the socket open
      // on this side with nothing ever arriving on it, and the hold ended
      // in the Reconnect button without a single reconnect attempted.
      it('reconnects once waiting has stopped being worth it', async () => {
        const onConnectionLost = vi.fn()
        engine.onConnectionLost = onConnectionLost
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)
        audio.play.mockClear()

        await vi.advanceTimersByTimeAsync(19_000)
        expect(audio.play).not.toHaveBeenCalled()

        await vi.advanceTimersByTimeAsync(3000)

        expect(audio.play).toHaveBeenCalledOnce()
        expect(audio.src).toBe('http://beacon/stream/radio-local?reconnect=stalled&attempt=1')
        expect(onConnectionLost).not.toHaveBeenCalled()
      })

      // A reconnect that is accepted and then delivers nothing either is
      // the same dead link, and gets the same answer.
      it('keeps reconnecting while the new connections stay silent too', async () => {
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)

        await vi.advanceTimersByTimeAsync(21_000)
        await vi.advanceTimersByTimeAsync(23_000)

        expect(audio.src).toContain('attempt=2')
      })

      // A connection that actually failed is gone whoever was holding it,
      // and the relay it pointed at is still there to reconnect to.
      it('still reconnects on a real error', async () => {
        engine.playLive('http://beacon/stream/radio-local', { holdsConnection: true })
        playing(3)
        audio.play.mockClear()

        audio.error = { message: 'network error', code: 2 }
        audio.dispatchEvent(new Event('error'))
        await vi.advanceTimersByTimeAsync(1000)

        expect(audio.play).toHaveBeenCalledOnce()
      })

      // The station's own server holds nothing for anyone.
      it('does not hold a station fetched directly', async () => {
        engine.playLive('http://station/stream')
        playing(3)
        audio.play.mockClear()

        await vi.advanceTimersByTimeAsync(5000)

        expect(audio.play).toHaveBeenCalledOnce()
      })
    })

    function dropConnection(): void {
      audio.error = { message: 'network error', code: NETWORK_ERROR_CODE }
      audio.dispatchEvent(new Event('error'))
    }

    // Away from home an outage routinely outlasts any short ladder - a VPN
    // coming back, a laptop changing networks - and a station has nothing
    // else to fall back to.
    it('keeps trying well past the point where a song gives up', async () => {
      const onConnectionLost = vi.fn()
      engine.onConnectionLost = onConnectionLost
      engine.playLive('http://station/stream')
      playing(3)

      // Five minutes of every attempt failing straight away.
      for (let elapsed = 0; elapsed < 300_000; elapsed += 5000) {
        dropConnection()
        await vi.advanceTimersByTimeAsync(5000)
      }

      expect(onConnectionLost).not.toHaveBeenCalled()
    })

    it('slows down to one attempt every half minute once the quick ones are used up', async () => {
      engine.playLive('http://station/stream')
      playing(3)
      // The quick steps: 1, 2, 4, 8, 15, 15.
      for (let i = 0; i < 6; i++) {
        dropConnection()
        await vi.advanceTimersByTimeAsync(15_000)
      }
      audio.play.mockClear()

      dropConnection()
      await vi.advanceTimersByTimeAsync(29_000)
      expect(audio.play).not.toHaveBeenCalled()

      await vi.advanceTimersByTimeAsync(1000)
      expect(audio.play).toHaveBeenCalledOnce()
    })

    // Sound coming back an hour after it went is the app deciding to play,
    // not the station the listener asked for.
    it('hands the decision to the listener once the window has passed', async () => {
      const onConnectionLost = vi.fn()
      const onError = vi.fn()
      engine.onConnectionLost = onConnectionLost
      engine.onError = onError
      engine.playLive('http://station/stream')
      playing(3)

      for (let elapsed = 0; elapsed <= 600_000; elapsed += 30_000) {
        dropConnection()
        await vi.advanceTimersByTimeAsync(30_000)
      }

      expect(onConnectionLost).toHaveBeenCalledOnce()
      expect(onError).toHaveBeenCalledWith('Playback error: connection lost')
    })

    // The window is per outage: one that recovered does not count against
    // the next.
    it('starts the window again once a reconnect has actually played', async () => {
      const onConnectionLost = vi.fn()
      engine.onConnectionLost = onConnectionLost
      engine.playLive('http://station/stream')
      playing(3)

      for (let elapsed = 0; elapsed < 540_000; elapsed += 30_000) {
        dropConnection()
        await vi.advanceTimersByTimeAsync(30_000)
      }
      audio.dispatchEvent(new Event('playing'))
      for (let elapsed = 0; elapsed < 120_000; elapsed += 30_000) {
        dropConnection()
        await vi.advanceTimersByTimeAsync(30_000)
      }

      expect(onConnectionLost).not.toHaveBeenCalled()
    })

    // Nothing is retrying any more, so nothing should still be ticking
    // either. Asserted as "no timer is left", not as "no reconnect
    // happens": the guards inside checkForStall() already make a watchdog
    // that keeps running harmless, which is exactly why one left behind
    // would go unnoticed — a station played for an afternoon and given up
    // on would tick once a second until the app was closed.
    it('leaves nothing ticking once it has given up', async () => {
      engine.playLive('http://station/stream')
      playing(3)
      for (let elapsed = 0; elapsed <= 600_000; elapsed += 30_000) {
        dropConnection()
        await vi.advanceTimersByTimeAsync(30_000)
      }

      expect(vi.getTimerCount()).toBe(0)
    })

    describe('the network coming back', () => {
      it('runs a retry that is waiting out its backoff right away', async () => {
        engine.playLive('http://station/stream')
        playing(3)
        for (let i = 0; i < 6; i++) {
          dropConnection()
          await vi.advanceTimersByTimeAsync(15_000)
        }
        dropConnection()
        audio.play.mockClear()

        await vi.advanceTimersByTimeAsync(2000)
        window.dispatchEvent(new Event('online'))

        expect(audio.play).toHaveBeenCalledOnce()
        // And only once: the timer it jumped ahead of is gone.
        await vi.advanceTimersByTimeAsync(30_000)
        expect(audio.play).toHaveBeenCalledOnce()
      })

      it('starts nothing when no retry is waiting', () => {
        engine.playLive('http://station/stream')
        playing(3)
        audio.play.mockClear()

        window.dispatchEvent(new Event('online'))

        expect(audio.play).not.toHaveBeenCalled()
      })

      it('does not resume a station the listener paused', async () => {
        engine.playLive('http://station/stream')
        playing(3)
        dropConnection()
        engine.pause()
        audio.play.mockClear()

        window.dispatchEvent(new Event('online'))

        expect(audio.play).not.toHaveBeenCalled()
      })
    })
  })

  describe('element events', () => {
    it('reports the position as it advances', () => {
      const onTimeUpdate = vi.fn()
      engine.onTimeUpdate = onTimeUpdate
      audio.settleAt(12.5)

      audio.dispatchEvent(new Event('timeupdate'))

      expect(onTimeUpdate).toHaveBeenCalledWith(12.5)
    })

    it('reports the end of a track', () => {
      const onEnded = vi.fn()
      engine.onEnded = onEnded

      audio.dispatchEvent(new Event('ended'))

      expect(onEnded).toHaveBeenCalledOnce()
    })

    it('passes the element error through where there is one to report', () => {
      const onError = vi.fn()
      engine.onError = onError
      audio.error = { message: 'MEDIA_ELEMENT_ERROR: Format error' }

      audio.dispatchEvent(new Event('error'))

      expect(onError).toHaveBeenCalledWith('MEDIA_ELEMENT_ERROR: Format error')
    })

    it('still reports an error the element describes as nothing at all', () => {
      const onError = vi.fn()
      engine.onError = onError

      audio.dispatchEvent(new Event('error'))

      expect(onError).toHaveBeenCalledWith('Playback error')
    })

    it('reports a duration once the element knows one', () => {
      const onDurationChange = vi.fn()
      engine.onDurationChange = onDurationChange
      audio.duration = 240

      audio.dispatchEvent(new Event('durationchange'))

      expect(onDurationChange).toHaveBeenCalledWith(240)
    })

    it("never takes a whole mix's length for the song's", () => {
      const onDurationChange = vi.fn()
      engine.onDurationChange = onDurationChange
      engine.load('mix.m3u8', 0, 1, { hls: true, mix: true })
      audio.duration = 1800

      audio.dispatchEvent(new Event('durationchange'))

      expect(onDurationChange).not.toHaveBeenCalled()
      // ...and the next song loaded on its own reports its own again.
      engine.load('song.mp3')
      audio.dispatchEvent(new Event('durationchange'))
      expect(onDurationChange).toHaveBeenCalledWith(1800)
    })

    it('says nothing about the endless duration of a live radio stream', () => {
      const onDurationChange = vi.fn()
      engine.onDurationChange = onDurationChange
      audio.duration = Number.POSITIVE_INFINITY

      audio.dispatchEvent(new Event('durationchange'))

      expect(onDurationChange).not.toHaveBeenCalled()
    })
  })

  describe('start position', () => {
    it('writes it straight away, as the desktop path has always relied on', () => {
      engine.load('song.mp3', 30)

      expect(audio.currentTime).toBe(30)
    })

    it('leaves an applied position alone once metadata arrives', () => {
      engine.load('song.mp3', 30)
      audio.emitLoadedMetadata()

      expect(audio.currentTime).toBe(30)
    })

    it('does not fight the browser rounding a seek to a nearby point', () => {
      engine.load('song.mp3', 30)
      audio.settleAt(30.2)
      audio.emitLoadedMetadata()

      expect(audio.currentTime).toBe(30.2)
    })

    it('re-applies it from metadata where the early write was dropped', () => {
      audio.dropWritesBeforeMetadata = true

      engine.load('song.mp3', 30)
      expect(audio.currentTime).toBe(0)

      audio.emitLoadedMetadata()
      expect(audio.currentTime).toBe(30)
    })

    it('survives an element that rejects the early write outright', () => {
      audio.dropWritesBeforeMetadata = true
      const failing = vi.spyOn(audio, 'currentTime', 'set').mockImplementationOnce(() => {
        throw domError('InvalidStateError', 'The object is in an invalid state.')
      })

      expect(() => engine.load('song.mp3', 30)).not.toThrow()
      failing.mockRestore()

      audio.emitLoadedMetadata()
      expect(audio.currentTime).toBe(30)
    })

    it('applies the newer load(), not the one it replaced', () => {
      audio.dropWritesBeforeMetadata = true

      engine.load('first.mp3', 30)
      engine.load('second.mp3', 90)
      audio.emitLoadedMetadata()

      expect(audio.currentTime).toBe(90)
    })

    it('stays at 0 when the newer load() asks for the start of a song', () => {
      audio.dropWritesBeforeMetadata = true

      engine.load('first.mp3', 30)
      engine.load('second.mp3')
      audio.emitLoadedMetadata()

      expect(audio.currentTime).toBe(0)
    })

    it('lets a seek made before metadata stand', () => {
      engine.load('song.mp3', 30)
      engine.seek(90)
      audio.emitLoadedMetadata()

      expect(audio.currentTime).toBe(90)
    })

    it('lets a seek before metadata stand where the browser drops it', () => {
      // An iPhone loads nothing for a paused element, so a song restored at
      // startup has no metadata until play is pressed.
      audio.dropWritesBeforeMetadata = true
      engine.load('song.mp3', 30)

      engine.seek(90)
      audio.emitLoadedMetadata()

      expect(audio.currentTime).toBe(90)
    })

    it('survives a seek the element rejects before metadata', () => {
      audio.dropWritesBeforeMetadata = true
      engine.load('song.mp3', 30)
      const failing = vi.spyOn(audio, 'currentTime', 'set').mockImplementationOnce(() => {
        throw domError('InvalidStateError', 'The object is in an invalid state.')
      })

      expect(() => engine.seek(90)).not.toThrow()
      failing.mockRestore()

      audio.emitLoadedMetadata()
      expect(audio.currentTime).toBe(90)
    })

    it('takes a seek back to the start before metadata too', () => {
      audio.dropWritesBeforeMetadata = true
      engine.load('song.mp3', 30)

      engine.seek(0)
      audio.settleAt(30)
      audio.emitLoadedMetadata()

      expect(audio.currentTime).toBe(0)
    })

    describe('as HLS', () => {
      // Safari's own HLS player hangs on a seek made before it holds media,
      // so the position waits for 'canplay'.
      function canPlay(): void {
        audio.readyState = 3
        audio.dispatchEvent(new Event('canplay'))
      }

      it('holds the start position back until the player has media', () => {
        engine.load('index.m3u8', 164.8, 1, { hls: true })
        audio.emitLoadedMetadata()
        expect(audio.currentTime).toBe(0)

        canPlay()

        expect(audio.currentTime).toBe(164.8)
      })

      it('holds a seek back the same way', () => {
        engine.load('index.m3u8', 0, 1, { hls: true })
        audio.emitLoadedMetadata()

        engine.seek(90)
        expect(audio.currentTime).toBe(0)
        canPlay()

        expect(audio.currentTime).toBe(90)
      })

      it('seeks straight away once the player has media', () => {
        engine.load('index.m3u8', 0, 1, { hls: true })
        canPlay()

        engine.seek(90)

        expect(audio.currentTime).toBe(90)
      })

      it('goes back to writing early for a file loaded after it', () => {
        engine.load('index.m3u8', 0, 1, { hls: true })
        engine.load('song.mp3', 30)

        expect(audio.currentTime).toBe(30)
      })
    })

    it('does not resurrect a position on an element that was stopped', () => {
      audio.dropWritesBeforeMetadata = true

      engine.load('song.mp3', 30)
      engine.stop()
      audio.emitLoadedMetadata()

      expect(audio.currentTime).toBe(0)
    })
  })

  describe('play() rejections', () => {
    it('reports a blocked autoplay instead of silently playing nothing', async () => {
      const onError = vi.fn()
      engine.onError = onError
      audio.playImpl = () =>
        Promise.reject(domError('NotAllowedError', 'play() failed: permission denied'))

      engine.play('song.mp3')
      await vi.waitFor(() => expect(onError).toHaveBeenCalledOnce())
    })

    it('reports one from resume() the same way', async () => {
      const onError = vi.fn()
      engine.onError = onError
      audio.playImpl = () => Promise.reject(domError('NotAllowedError', 'blocked'))

      engine.resume()
      await vi.waitFor(() => expect(onError).toHaveBeenCalledWith('blocked'))
    })

    it('falls back to a generic message for a rejection carrying none', async () => {
      const onError = vi.fn()
      engine.onError = onError
      audio.playImpl = () => Promise.reject(new Error())

      engine.play('song.mp3')
      await vi.waitFor(() => expect(onError).toHaveBeenCalledWith('Playback error'))
    })

    it('stays quiet about the abort a quick skip to the next song causes', async () => {
      const onError = vi.fn()
      engine.onError = onError
      audio.playImpl = () =>
        Promise.reject(
          domError('AbortError', 'The play() request was interrupted by a new load request.'),
        )

      engine.play('song.mp3')
      await vi.waitFor(() => expect(audio.play).toHaveBeenCalledOnce())
      await Promise.resolve()

      expect(onError).not.toHaveBeenCalled()
    })
  })

  describe('transport', () => {
    it('loads, positions and starts a song in one go', () => {
      engine.play('song.mp3', 30, 0.5)

      expect(audio.src).toBe('song.mp3')
      expect(audio.currentTime).toBe(30)
      expect(context.gain.gain.value).toBe(0.5)
      expect(audio.play).toHaveBeenCalledOnce()
    })

    it('loads a song without starting it, so a restored pause stays paused', () => {
      engine.load('song.mp3', 30)

      expect(audio.src).toBe('song.mp3')
      expect(audio.play).not.toHaveBeenCalled()
    })

    it('leaves the element loaded on pause, so resuming needs no reload', () => {
      engine.play('song.mp3')
      engine.pause()

      expect(audio.pause).toHaveBeenCalledOnce()
      expect(audio.src).toBe('song.mp3')
    })

    it('stops the graph on pause, instead of leaving it rendering from a stopped source', () => {
      // A renderer left in that position may repeat the last block it got —
      // heard on iOS as the final half-second looping after pause.
      engine.play('song.mp3')
      engine.pause()

      expect(context.suspend).toHaveBeenCalledOnce()
      expect(context.state).toBe('suspended')
    })

    it('brings it back on the next play', () => {
      engine.play('song.mp3')
      engine.pause()
      context.resume.mockClear()

      engine.resume()

      expect(context.resume).toHaveBeenCalledOnce()
      expect(context.state).toBe('running')
    })

    it('leaves an already-stopped graph alone', () => {
      context.state = 'suspended'

      engine.pause()

      expect(context.suspend).not.toHaveBeenCalled()
    })

    it('detaches the source on stop, so nothing keeps buffering in the background', () => {
      engine.play('song.mp3')
      engine.stop()

      expect(audio.pause).toHaveBeenCalledOnce()
      expect(audio.removeAttribute).toHaveBeenCalledWith('src')
      expect(audio.load).toHaveBeenCalledOnce()
      expect(context.suspend).toHaveBeenCalledOnce()
    })

    it('reports what the element itself says about being paused or finished', () => {
      audio.paused = false
      audio.ended = false
      expect(engine.isPaused).toBe(false)
      expect(engine.hasEnded).toBe(false)

      audio.paused = true
      audio.ended = true
      expect(engine.isPaused).toBe(true)
      expect(engine.hasEnded).toBe(true)
    })

    it('sets the volume through the graph, which iOS lets it change', () => {
      // The element's own `volume` is read-only there, so writing it is
      // ignored without any error and the slider moves for nothing.
      engine.setVolume(0.4)

      expect(context.volume.gain.setTargetAtTime).toHaveBeenCalledWith(0.4, 0, expect.any(Number))
      // Not both: the two would multiply and halve the level twice over.
      expect(audio.volume).toBe(1)
    })

    it('keeps the volume within range', () => {
      engine.setVolume(2)
      engine.setVolume(-1)

      const applied = context.volume.gain.setTargetAtTime.mock.calls.map((call) => call[0])
      expect(applied).toEqual([1, 0])
    })

    it('ramps rather than steps, so dragging the slider does not click', () => {
      engine.setVolume(0.5)

      expect(context.volume.gain.cancelScheduledValues).toHaveBeenCalled()
      expect(context.volume.gain.setTargetAtTime).toHaveBeenCalled()
    })

    it('keeps the ReplayGain factor on its own node, out of the volume', () => {
      engine.setVolume(0.5)
      engine.setReplayGain(0.7)

      // Sharing one node would mean each write wiping out the other.
      expect(context.gain.gain.value).toBe(0.7)
      expect(context.volume.gain.setTargetAtTime).toHaveBeenCalledWith(0.5, 0, expect.any(Number))
    })

    it('defaults the ReplayGain multiplier per song rather than carrying the last one over', () => {
      engine.play('loud.mp3', 0, 0.3)
      expect(context.gain.gain.value).toBe(0.3)

      // A radio stream has nothing to normalize and passes no gain.
      engine.play('stream.mp3')
      expect(context.gain.gain.value).toBe(1)
    })

    it('applies a ReplayGain change to the song already playing', () => {
      engine.play('song.mp3')

      engine.setReplayGain(0.7)

      expect(context.gain.gain.value).toBe(0.7)
    })
  })

  /** A transcode from playFrom(): served from a chosen second, with no
   * length of its own (connect/routes/local_stream.py). Everything here is
   * about the two things that follow from having no length — the element's
   * clock starts at 0 while the listener is minutes into a song, and a
   * connection that goes away is not reported as one. */
  describe('a stream that starts partway in', () => {
    const urlFor = (seconds: number): string => `stream?start=${seconds.toFixed(3)}`
    const NETWORK_ERROR_CODE = 2

    beforeEach(() => {
      vi.useFakeTimers()
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    /** Plays `duration`-second track from 180s in, with 20s of it heard. */
    function playingAt(duration: number | null = 600): void {
      engine.playFrom(urlFor, 180, 1, duration)
      audio.paused = false
      audio.settleAt(20)
      audio.dispatchEvent(new Event('timeupdate'))
    }

    function dropConnection(): void {
      audio.error = { message: 'network error', code: NETWORK_ERROR_CODE }
      audio.dispatchEvent(new Event('error'))
    }

    it('reports the position as the track position, not the stream position', () => {
      const onTimeUpdate = vi.fn()
      engine.onTimeUpdate = onTimeUpdate
      playingAt()

      expect(onTimeUpdate).toHaveBeenLastCalledWith(200)
    })

    it('asks for the same audio again from where it dropped', async () => {
      playingAt()

      dropConnection()
      await vi.advanceTimersByTimeAsync(1000)

      // A different URL, not a seek: there is nothing to seek within.
      expect(audio.src).toBe('stream?start=200.000')
      expect(audio.currentTime).toBe(0)
    })

    it('keeps reporting track positions after reconnecting', async () => {
      const onTimeUpdate = vi.fn()
      playingAt()
      dropConnection()
      await vi.advanceTimersByTimeAsync(1000)

      engine.onTimeUpdate = onTimeUpdate
      audio.settleAt(5)
      audio.dispatchEvent(new Event('timeupdate'))

      expect(onTimeUpdate).toHaveBeenLastCalledWith(205)
    })

    it('draws no buffered band, however much the element claims to hold', () => {
      // A length-less stream's `buffered` describes how far the demuxer
      // has parsed, not what the browser is holding — a flat couple of
      // seconds while the real buffer is minutes deep. See
      // reportBuffered().
      const onBufferedChange = vi.fn()
      playingAt()
      engine.onBufferedChange = onBufferedChange
      audio.setBuffered([[0, 45]])

      audio.dispatchEvent(new Event('progress'))

      expect(onBufferedChange).toHaveBeenLastCalledWith(0)
    })

    it('ignores the length the element works out for itself', () => {
      // What it eventually reports is the length of what it was *sent* —
      // a track resumed at 3:00 reports 1:10 — which would rescale the
      // seek bar at the very end of the song.
      const onDurationChange = vi.fn()
      engine.onDurationChange = onDurationChange
      playingAt()

      audio.duration = 70
      audio.dispatchEvent(new Event('durationchange'))

      expect(onDurationChange).not.toHaveBeenCalled()
    })

    describe('a stream that ends before the track does', () => {
      it('picks the connection back up instead of ending the song', async () => {
        // Without a length, a connection going away mid-track reaches the
        // element as a stream that simply finished. The track is 600s long
        // and this stopped at 200.
        const onEnded = vi.fn()
        engine.onEnded = onEnded
        playingAt(600)

        audio.dispatchEvent(new Event('ended'))
        await vi.advanceTimersByTimeAsync(1000)

        expect(onEnded).not.toHaveBeenCalled()
        expect(audio.src).toBe('stream?start=200.000')
      })

      it('ends the song when the stream really did reach the end', async () => {
        const onEnded = vi.fn()
        engine.onEnded = onEnded
        engine.playFrom(urlFor, 180, 1, 202)
        audio.settleAt(20)
        audio.dispatchEvent(new Event('timeupdate'))

        audio.dispatchEvent(new Event('ended'))

        expect(onEnded).toHaveBeenCalledOnce()
      })

      it('ends the song when there is no length to judge against', () => {
        const onEnded = vi.fn()
        engine.onEnded = onEnded
        playingAt(null)

        audio.dispatchEvent(new Event('ended'))

        expect(onEnded).toHaveBeenCalledOnce()
      })

      it('gives up on a stream that keeps ending straight away', async () => {
        // A server handing out a moment of audio and hanging up each time:
        // every attempt "succeeds" enough to reset the reconnect ladder, so
        // this needs a count of its own or it retries forever.
        const onEnded = vi.fn()
        engine.onEnded = onEnded
        playingAt(600)

        for (let i = 0; i < 5; i++) {
          audio.dispatchEvent(new Event('ended'))
          await vi.advanceTimersByTimeAsync(8000)
          audio.dispatchEvent(new Event('playing'))
        }
        audio.dispatchEvent(new Event('ended'))

        expect(onEnded).toHaveBeenCalledOnce()
      })

      it('keeps trying for a track that plays on between drops', async () => {
        // The same six attempts, reset by playback actually getting
        // somewhere — a long track on a flaky connection is not a broken
        // one.
        const onEnded = vi.fn()
        engine.onEnded = onEnded
        playingAt(600)

        for (let i = 0; i < 8; i++) {
          audio.dispatchEvent(new Event('ended'))
          await vi.advanceTimersByTimeAsync(8000)
          audio.dispatchEvent(new Event('playing'))
          // Twenty seconds of music between each drop, which is what tells
          // this apart from a stream that never gets anywhere.
          audio.settleAt(20)
          audio.dispatchEvent(new Event('timeupdate'))
        }

        expect(onEnded).not.toHaveBeenCalled()
      })
    })

    it('treats a playhead that has stood still for too long as a drop', async () => {
      // Same failure a station has: a held response whose far end goes
      // quiet produces no error at all. Far longer than a station's four
      // seconds — see TRANSCODE_STALL_SECONDS.
      playingAt()
      audio.play.mockClear()

      await vi.advanceTimersByTimeAsync(14_000)
      expect(audio.play).not.toHaveBeenCalled()

      await vi.advanceTimersByTimeAsync(2_000)
      await vi.advanceTimersByTimeAsync(1_000)
      expect(audio.src).toBe('stream?start=200.000')
    })

    it('leaves a plain file to the browser', async () => {
      // A file has a real buffer behind it and the element's own error
      // event in front of it; a watchdog here would only fight rebuffering.
      engine.play('song.mp3')
      audio.paused = false
      audio.settleAt(42)
      audio.dispatchEvent(new Event('timeupdate'))
      audio.play.mockClear()

      await vi.advanceTimersByTimeAsync(60_000)

      expect(audio.play).not.toHaveBeenCalled()
    })

    it('can still reconnect after a pause and a resume', async () => {
      // A pause used to clear the reconnect target outright, so a drop
      // after resuming was reported as an error instead — worst for a
      // transcode, which is exactly what a long pause kills at the far end.
      playingAt()
      const onError = vi.fn()
      engine.onError = onError

      engine.pause()
      engine.resume()
      dropConnection()
      await vi.advanceTimersByTimeAsync(1000)

      expect(onError).not.toHaveBeenCalled()
      expect(audio.src).toBe('stream?start=200.000')
    })

    it('still drops a retry that was already waiting when the pause came', async () => {
      playingAt()
      audio.play.mockClear()

      dropConnection()
      engine.pause()
      await vi.advanceTimersByTimeAsync(8000)

      // The one thing the pause has to prevent: sound resuming by itself.
      expect(audio.play).not.toHaveBeenCalled()
    })

    it('does not reconnect through the previous track once another loads', async () => {
      playingAt()
      dropConnection()

      engine.playFrom((s) => `other?start=${s.toFixed(3)}`, 0, 1, 300)
      await vi.advanceTimersByTimeAsync(8000)

      expect(audio.src).toBe('other?start=0.000')
    })
  })

  describe('getAudioEngine()', () => {
    it('hands every caller the one element actually making sound', () => {
      // A second instance would hold its own silent <audio>, leaving whoever
      // got it driving nothing (see the module's HMR guard).
      expect(getAudioEngine()).toBe(getAudioEngine())
    })
  })
})
