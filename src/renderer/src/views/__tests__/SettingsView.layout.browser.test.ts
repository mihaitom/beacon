// Real-browser layout tests for SettingsView.vue's panelled sections — run
// via `pnpm test:layout` (see vitest.browser.config.ts), not the default
// jsdom suite. The two things worth checking here are the two jsdom cannot
// answer at all: whether anything overflows a phone-width viewport, and
// whether the quality selects actually sit side by side when there is room
// and stack when there is not (flex-wrap resolution, which jsdom does not
// compute).
import { afterEach, describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { mount, type VueWrapper } from '@vue/test-utils'
import { h } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory, type Router } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
// Same order as main.ts: the app's own stylesheet first, which is what
// makes base.css's @layer declaration the authoritative one. Reversed,
// @layer base lands behind Vuetify's utility layer and its `* { margin: 0 }`
// reset silently cancels every mb-*/pa-* in the markup under test.
import '@/assets/main.css'
import 'vuetify/styles'
import '@mdi/font/css/materialdesignicons.css'
// Carries --beacon-hairline, which the panel and divider borders are drawn
// with. Without it those `border: 1px solid var(--beacon-hairline)`
// declarations are invalid at computed-value time and drop out whole, so
// every border measures 0px and the divider assertion below would pass no
// matter what the rule said.
import { emitter } from '@/emitter'
import { applyLocale, getLocale, i18n, SUPPORTED_LOCALES } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { useExternalSourceStore } from '@/stores/externalSource'
import { usePlaybackStore } from '@/stores/playback'
import SettingsView from '../SettingsView.vue'

const vuetify = createVuetify({ components, directives })

let currentWrapper: VueWrapper | null = null

let router: Router

/** Opened on General: on a phone (below 960px, the phone shell's
 * breakpoint) Settings without a tab in the address is the list of tabs.
 * `pageWidth` narrows the page inside a desktop window, the way the desktop
 * shell's sidebar and queue do. */
async function mountSettings(
  width: number,
  height = 900,
  { path = '/settings/general', pageWidth }: { path?: string; pageWidth?: number } = {},
) {
  if (currentWrapper) {
    currentWrapper.unmount()
    currentWrapper = null
  }
  await page.viewport(width, height)
  router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/settings/:tab?', name: 'settings', component: { template: '<div />' } }],
  })
  await router.push(path)
  await router.isReady()
  setActivePinia(createPinia())
  const auth = useAuthStore()
  auth.serverType = 'subsonic'
  auth.serverUrl = 'https://music.example.com'
  auth.username = 'someone'
  // Admin, so the sections that are capability-gated actually render and
  // get measured rather than being quietly absent.
  auth.isAdmin = true

  // h() rather than an inline template string: production Vue ships without
  // the runtime template compiler, same reason PlayerBar's own layout test
  // builds its wrapper this way.
  const wrapper = mount(
    {
      render: () =>
        h(components.VApp, null, {
          default: () =>
            pageWidth
              ? h('div', { style: { width: `${pageWidth}px` } }, h(SettingsView))
              : h(SettingsView),
        }),
    },
    {
      attachTo: document.body,
      global: {
        plugins: [vuetify, i18n, router],
        // The real bus main.ts installs; the sections subscribe to sync events.
        mocks: { $emitter: emitter },
      },
    },
  )
  currentWrapper = wrapper
  await wrapper.vm.$nextTick()
  await new Promise((resolve) => setTimeout(resolve, 100))
  return wrapper
}

function rects(selector: string): DOMRect[] {
  return [...document.querySelectorAll(selector)].map((el) =>
    (el as HTMLElement).getBoundingClientRect(),
  )
}

/** Bring a tab to the front. Every panel is mounted (`eager`), but only the
 * active one is laid out — an inactive tab's controls measure 0x0, so a
 * layout assertion has to select its tab first. */
async function showTab(name: string): Promise<void> {
  await router.push({ name: 'settings', params: { tab: name } })
  await currentWrapper!.vm.$nextTick()
}

describe('SettingsView layout', () => {
  afterEach(() => {
    currentWrapper?.unmount()
    currentWrapper = null
  })

  it('fits a phone viewport without anything spilling sideways', async () => {
    await mountSettings(390, 800)

    expect(document.documentElement.scrollWidth).toBeLessThanOrEqual(390)
    for (const panel of rects('.beacon-panel')) {
      expect(panel.right).toBeLessThanOrEqual(390)
      expect(panel.left).toBeGreaterThanOrEqual(0)
    }
  })

  it('keeps the account row inside the panel on a phone', async () => {
    // Its badge, two lines of text and a logout button are what run out of
    // width first, well before the panel itself is tight.
    await mountSettings(390, 800)
    await showTab('general')

    const strip = document.querySelector('.account-strip')!
    const panel = strip.closest('.beacon-panel')!.getBoundingClientRect()
    expect(strip.getBoundingClientRect().width).toBeGreaterThan(0)
    expect(strip.getBoundingClientRect().right).toBeLessThanOrEqual(panel.right + 1)
    expect(strip.getBoundingClientRect().left).toBeGreaterThanOrEqual(panel.left - 1)
  })

  it('keeps the external sources actions on one line', async () => {
    // The help and copy buttons are words, so how wide they are depends on
    // the language: French is the longest. Flex-wrap resolving that is
    // exactly what jsdom cannot answer.
    const original = getLocale()
    try {
      for (const locale of SUPPORTED_LOCALES) {
        applyLocale(locale)
        await mountSettings(1200)
        useExternalSourceStore().set({ may_configure: true, sources: [] })
        await showTab('library')

        // Until the page has settled: on a busy machine French has measured
        // as two lines right after the tab opened, with room for one.
        await vi.waitFor(
          () => {
            const actions = rects('.external-sources__actions .v-btn')
            expect(actions, locale).toHaveLength(4)
            const row = rects('.external-sources__actions')[0]!
            const widths = actions.map((action) => action.width.toFixed(1)).join(' + ')
            expect(
              new Set(actions.map((action) => Math.round(action.top))).size,
              `${locale}: ${widths} in ${row.width}, fonts ${document.fonts.status}`,
            ).toBe(1)
          },
          { timeout: 3000 },
        )
      }
    } finally {
      applyLocale(original)
    }
  })

  /** The format select carries the actual decision and the bitrate is a
   * number that needs no room, so they share a line where there is one. */
  it('puts format and bitrate side by side with room, and stacks them without', async () => {
    // The bitrate select only exists for a format that has one — the
    // default is "original", which is a single-control row with nothing to
    // lay out against.
    await mountSettings(1200)
    await showTab('playback')
    usePlaybackStore().setLocalQuality('mp3')
    await currentWrapper!.vm.$nextTick()
    const wide = rects('.quality-row')[0]!
    const wideSelects = [...document.querySelectorAll('.quality-row')][0]!.children
    const first = (wideSelects[0] as HTMLElement).getBoundingClientRect()
    const second = (wideSelects[1] as HTMLElement).getBoundingClientRect()
    expect(second.left).toBeGreaterThan(first.right - 1)
    expect(Math.round(first.top)).toBe(Math.round(second.top))
    // The format select is the wider of the two.
    expect(first.width).toBeGreaterThan(second.width)
    expect(wide.width).toBeGreaterThan(0)

    await mountSettings(360, 800)
    await showTab('playback')
    usePlaybackStore().setLocalQuality('mp3')
    await currentWrapper!.vm.$nextTick()
    const narrowRow = [...document.querySelectorAll('.quality-row')][0]!.children
    const narrowFirst = (narrowRow[0] as HTMLElement).getBoundingClientRect()
    const narrowSecond = (narrowRow[1] as HTMLElement).getBoundingClientRect()
    expect(narrowSecond.top).toBeGreaterThan(narrowFirst.top)
  })

  /** The separator is what gives the page its rhythm; it must appear
   * between two blocks and never above the topmost one in a panel. "Block",
   * not "setting": a .setting under something else in its panel still gets
   * the line above it. */
  it('draws a divider between blocks but never above the topmost in a panel', async () => {
    await mountSettings(1200)
    // Not the list panels, whose rows draw their own lines, nor one that
    // holds no setting at all (the account strip on its own).
    const panels = [...document.querySelectorAll('.beacon-panel:not(.beacon-panel--flush)')].filter(
      (panel) => panel.querySelector(':scope > .setting'),
    )

    for (const panel of panels) {
      const settings = [...panel.querySelectorAll(':scope > .setting')]
      const isTopmost = panel.firstElementChild === settings[0]
      expect(getComputedStyle(settings[0]!).borderTopWidth).toBe(isTopmost ? '0px' : '1px')
      for (const later of settings.slice(1)) {
        expect(getComputedStyle(later).borderTopWidth).toBe('1px')
      }
    }

    // Guards the guard: a panel holding a single setting could never fail
    // the "between" half above, so at least one must actually have
    // siblings for this to be measuring anything.
    const withSiblings = panels.filter(
      (panel) => panel.querySelectorAll(':scope > .setting').length > 1,
    )
    expect(withSiblings.length).toBeGreaterThan(0)
  })

  /** With room, the tab bar becomes a column beside the settings rather
   * than a strip above them; a phone keeps it on top. */
  it('puts the tabs beside the settings with room, and above them without', async () => {
    await mountSettings(1400)
    const [wideTabs] = rects('.settings-tabs')
    const [widePanel] = rects('.beacon-panel')
    expect(widePanel!.left).toBeGreaterThanOrEqual(wideTabs!.right)
    expect(widePanel!.top).toBeLessThan(wideTabs!.bottom)

    // A narrow page in a desktop window: the shell's sidebar and queue
    // took the rest.
    await mountSettings(1400, 900, { pageWidth: 700 })
    const [narrowTabs] = rects('.settings-tabs')
    const [narrowPanel] = rects('.beacon-panel')
    expect(narrowPanel!.top).toBeGreaterThanOrEqual(narrowTabs!.bottom)
  })

  /** A phone has no tab bar: the tabs are a list, every one of them in
   * full rather than two and a half of them cut off at the edge. */
  it('lists the tabs on a phone, each row whole', async () => {
    await mountSettings(360, 800, { path: '/settings' })

    expect(rects('.settings-tabs')).toHaveLength(0)
    const labels = [...document.querySelectorAll<HTMLElement>('.settings-list__label')]
    expect(labels.length).toBeGreaterThan(5)
    for (const label of labels) {
      expect(label.getBoundingClientRect().width).toBeGreaterThan(0)
      expect(label.scrollWidth).toBeLessThanOrEqual(label.clientWidth)
    }
    for (const row of rects('.settings-list__row')) expect(row.right).toBeLessThanOrEqual(360)
  })
})
