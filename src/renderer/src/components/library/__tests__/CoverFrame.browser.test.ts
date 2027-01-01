// Real-browser test for how a cover arrives. jsdom loads and decodes no
// images and applies no scoped styles, so that nothing blinks, that it fades
// and that it fills its box are all unanswerable there.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import 'vuetify/styles'
import CoverFrame from '../CoverFrame.vue'

const vuetify = createVuetify({ components, directives })
let wrapper: VueWrapper

function picture(color: string, width = 300, height = 300): string {
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const context = canvas.getContext('2d')!
  context.fillStyle = color
  context.fillRect(0, 0, width, height)
  return canvas.toDataURL()
}

function mountFrame(props: Record<string, unknown>) {
  wrapper = mount(CoverFrame, {
    props: { size: 100, ...props },
    attachTo: document.body,
    global: { plugins: [vuetify] },
  })
  return wrapper
}

const image = () => document.querySelector<HTMLImageElement>('img:not(.cover-image--preview)')!
const opacity = () => Number(getComputedStyle(image()).opacity)
const skeleton = () => document.querySelector('.v-skeleton-loader')

/** What the image's opacity was in every frame until `done`. */
async function framesUntil(done: () => boolean): Promise<number[]> {
  const seen: number[] = []
  await vi.waitFor(
    () =>
      new Promise<void>((resolve, reject) =>
        requestAnimationFrame(() => {
          if (image()) seen.push(opacity())
          if (done()) resolve()
          else reject(new Error('not done'))
        }),
      ),
    { timeout: 4000, interval: 1 },
  )
  return seen
}

/** Holds every image in its decoding until released. */
function holdDecoding(): () => void {
  let release = () => {}
  const gate = new Promise<void>((resolve) => (release = resolve))
  vi.spyOn(HTMLImageElement.prototype, 'decode').mockReturnValue(gate)
  return release
}

describe('a cover arriving', () => {
  afterEach(() => {
    wrapper.unmount()
    document.body.innerHTML = ''
    vi.restoreAllMocks()
  })

  // One loaded before loads again within the frame it is mounted in.
  it.each([
    ['for the first time', 'green', false],
    ['from memory', 'blue', true],
  ])('fades in %s, and takes its skeleton away with it', async (_how, color, warm) => {
    const src = picture(color)
    if (warm) await Object.assign(new Image(), { src }).decode()
    mountFrame({ src, pending: true })

    const seen = await framesUntil(() => !skeleton())

    expect(seen.some((value) => value > 0 && value < 1)).toBe(true)
    await expect.poll(opacity).toBe(1)
  })

  it('keeps the skeleton while the image decodes', async () => {
    const release = holdDecoding()
    mountFrame({ src: picture('red'), pending: true })
    await expect.poll(() => vi.mocked(image().decode).mock.calls.length).toBe(1)
    expect(opacity()).toBe(0)
    expect(getComputedStyle(skeleton()!).opacity).toBe('1')

    release()

    await expect.poll(opacity).toBe(1)
  })

  it('is there at once when it is instant', async () => {
    mountFrame({ src: picture('orange'), pending: true, instant: true })

    const seen = await framesUntil(() => opacity() === 1)

    expect(seen.filter((value) => value > 0 && value < 1)).toEqual([])
    expect(skeleton()).toBeNull()
  })

  it('never goes blank while a larger copy takes its place', async () => {
    mountFrame({ src: picture('red'), pending: true })
    await expect.poll(skeleton).toBeNull()
    const element = image()
    const larger = picture('red', 1200, 1200)

    await wrapper.setProps({ src: larger })
    const seen = await framesUntil(() => image().naturalWidth === 1200)

    expect(image()).toBe(element)
    // Painted with the frame it arrives in, not decoded after it.
    expect(element.decoding).toBe('sync')
    expect(new Set(seen)).toEqual(new Set([1]))
    expect(skeleton()).toBeNull()
  })

  it('leaves the smaller copy up until the real one is decoded', async () => {
    const release = holdDecoding()
    mountFrame({ src: null, lazySrc: picture('red', 30, 30) })
    const small = document.querySelector('img')!

    await wrapper.setProps({ src: picture('red') })
    await expect.poll(() => vi.mocked(image().decode).mock.calls.length).toBe(1)
    expect(small.isConnected).toBe(true)
    expect(getComputedStyle(small).opacity).toBe('1')
    expect(skeleton()).toBeNull()

    release()
    await expect.poll(() => small.isConnected).toBe(false)
    await expect.poll(opacity).toBe(1)
  })

  it('reports an image that is none, without ever showing it', async () => {
    mountFrame({ src: 'data:image/png;base64,AAAA', pending: true })

    await expect.poll(() => wrapper.emitted('error')?.length).toBe(1)

    expect(opacity()).toBe(0)
    expect(skeleton()).not.toBeNull()
  })

  it.each([
    [{ rounded: false, contain: false }, 'cover'],
    [{ rounded: false, contain: true }, 'contain'],
    [{ rounded: true, contain: false }, 'cover'],
    [{ rounded: true, contain: true }, 'contain'],
  ])('fills its box: %o', async (props, fit) => {
    mountFrame({ src: picture('red', 300, 100), ...props })

    const box = image().getBoundingClientRect()

    expect([box.width, box.height]).toEqual([100, 100])
    expect(getComputedStyle(image()).objectFit).toBe(fit)
    const own = (wrapper.element as HTMLElement).getBoundingClientRect()
    expect([box.x, box.y, own.width, own.height]).toEqual([own.x, own.y, 100, 100])
  })

  // Last: the page counts as scrolling for a moment longer.
  it('is there at once while something is scrolled, a box inside the page too', async () => {
    const box = document.createElement('div')
    document.body.append(box)
    const release = holdDecoding()
    mountFrame({ src: picture('purple'), pending: true })
    await vi.waitFor(() => expect(image().complete).toBe(true))
    box.dispatchEvent(new Event('scroll'))
    release()

    const seen = await framesUntil(() => !skeleton())

    expect(seen.filter((value) => value > 0 && value < 1)).toEqual([])
    expect(opacity()).toBe(1)
  })
})
