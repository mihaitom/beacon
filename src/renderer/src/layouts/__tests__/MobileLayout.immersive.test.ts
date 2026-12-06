import { afterEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { VAppBar } from 'vuetify/components'
import { i18n } from '@/i18n'
import { PHONE_LANDSCAPE_QUERY } from '@/composables/phoneLandscape'
import { usePlaybackStore } from '@/stores/playback'
import { makeSong } from '@/stores/__tests__/fixtures'
import MobileLayout from '../MobileLayout.vue'

const vuetify = createVuetify({ components, directives })
const realMatchMedia = window.matchMedia
const wrappers: VueWrapper[] = []

// Each shell listens on the window; one left mounted answers the next
// test's events too.
afterEach(() => {
  while (wrappers.length) wrappers.pop()?.unmount()
})

/** jsdom has no orientation to turn, so the one query that asks is answered
 * here; everything else stays unmatched. */
function holdPhone(sideways: boolean, { touch = false } = {}) {
  window.matchMedia = vi.fn((query: string) => ({
    matches:
      (sideways && query === PHONE_LANDSCAPE_QUERY) || (touch && query === '(pointer: coarse)'),
    media: query,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    addListener: vi.fn(),
    removeListener: vi.fn(),
    onchange: null,
    dispatchEvent: vi.fn(),
  })) as unknown as typeof window.matchMedia
}

function mountLayout(routeName: string) {
  setActivePinia(createPinia())
  const route = reactive({ name: routeName })
  const router = {
    push: vi.fn(async (to: { name: string }) => {
      route.name = to.name
    }),
    back: vi.fn(),
  }
  const wrapper = mount(MobileLayout, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $route: route, $router: router },
      stubs: {
        RouterView: true,
        MobileTabBar: true,
        MobilePlayerBar: true,
        MobileTopBarSearch: true,
        CastTakeoverConfirmDialog: true,
        PartyModeDialog: true,
      },
    },
  })
  wrappers.push(wrapper)
  return Object.assign(wrapper, { route, router })
}

describe('the mobile shell on a phone held sideways', () => {
  afterEach(() => {
    window.matchMedia = realMatchMedia
  })

  it('hands Now Playing the whole screen', () => {
    holdPhone(true)
    const wrapper = mountLayout('m-now-playing')

    expect(wrapper.getComponent(VAppBar).props('modelValue')).toBe(false)
    expect(wrapper.getComponent({ name: 'MobileTabBar' }).props('active')).toBe(false)
  })

  it('keeps both bars on every other page, where they are the way around', () => {
    holdPhone(true)
    const wrapper = mountLayout('m-library')

    expect(wrapper.getComponent(VAppBar).props('modelValue')).toBe(true)
    expect(wrapper.getComponent({ name: 'MobileTabBar' }).props('active')).toBe(true)
  })

  it('keeps both bars on Now Playing held upright', () => {
    holdPhone(false)
    const wrapper = mountLayout('m-now-playing')

    expect(wrapper.getComponent(VAppBar).props('modelValue')).toBe(true)
    expect(wrapper.getComponent({ name: 'MobileTabBar' }).props('active')).toBe(true)
  })
})

describe('the mobile shell after the phone turns', () => {
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('scrolls the document back to its top, once straight away and once it has settled', () => {
    // The installed iOS app keeps the upright status bar's offset as the
    // document's scroll after a rotation, which only a scroll resets - see
    // resetDocumentScroll.
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'requestAnimationFrame'] })
    const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    mountLayout('m-now-playing')

    window.dispatchEvent(new Event('resize'))
    vi.advanceTimersToNextFrame()
    expect(scrollTo).toHaveBeenCalledTimes(1)
    expect(scrollTo).toHaveBeenLastCalledWith(0, 0)

    vi.advanceTimersByTime(1000)
    expect(scrollTo).toHaveBeenCalledTimes(2)
  })

  it('stops listening once the shell is gone', () => {
    const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'requestAnimationFrame'] })
    mountLayout('m-library').unmount()
    wrappers.length = 0

    window.dispatchEvent(new Event('resize'))
    vi.advanceTimersByTime(1000)
    expect(scrollTo).not.toHaveBeenCalled()
  })
})

describe('turning the phone sideways', () => {
  afterEach(() => {
    window.matchMedia = realMatchMedia
  })

  function play() {
    const playback = usePlaybackStore()
    playback.queue = [makeSong('1')]
    playback.currentIndex = 0
  }

  async function turn(wrapper: ReturnType<typeof mountLayout>, sideways: boolean) {
    ;(
      wrapper.vm as unknown as { onPhoneLandscapeChange(e: { matches: boolean }): void }
    ).onPhoneLandscapeChange({ matches: sideways })
    await wrapper.vm.$nextTick()
    await wrapper.vm.$nextTick()
  }

  it('opens Now Playing from any page, and goes back once upright again', async () => {
    holdPhone(false, { touch: true })
    const wrapper = mountLayout('m-library')
    play()

    await turn(wrapper, true)
    expect(wrapper.router.push).toHaveBeenCalledWith({ name: 'm-now-playing' })
    expect(wrapper.getComponent(VAppBar).props('modelValue')).toBe(false)

    await turn(wrapper, false)
    expect(wrapper.router.back).toHaveBeenCalledOnce()
  })

  it('stays put with nothing playing', async () => {
    holdPhone(false, { touch: true })
    const wrapper = mountLayout('m-library')

    await turn(wrapper, true)
    expect(wrapper.router.push).not.toHaveBeenCalled()
  })

  it('ignores a short desktop window, which has no turn to make', async () => {
    holdPhone(false)
    const wrapper = mountLayout('m-library')
    play()

    await turn(wrapper, true)
    expect(wrapper.router.push).not.toHaveBeenCalled()
  })

  it('leaves Now Playing alone when it was open before the turn', async () => {
    holdPhone(false, { touch: true })
    const wrapper = mountLayout('m-now-playing')
    play()

    await turn(wrapper, true)
    await turn(wrapper, false)
    expect(wrapper.router.push).not.toHaveBeenCalled()
    expect(wrapper.router.back).not.toHaveBeenCalled()
  })

  it('does not go back once the user has been to another page in between', async () => {
    holdPhone(false, { touch: true })
    const wrapper = mountLayout('m-library')
    play()

    await turn(wrapper, true)
    wrapper.route.name = 'm-queue'
    await wrapper.vm.$nextTick()
    wrapper.route.name = 'm-now-playing'
    await wrapper.vm.$nextTick()
    await turn(wrapper, false)
    expect(wrapper.router.back).not.toHaveBeenCalled()
  })
})
