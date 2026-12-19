// Real-browser test of the log view's scrolling - run via `pnpm test:layout`.
// The virtual list places its window by offsetTop and draws rows of
// measured height; the phone's fullscreen card has to be held to the
// screen. jsdom lays all of that out as nothing.
//
// Same import order as main.ts: the app's stylesheet first, or the layer
// order flips (see PrivacyDialog.layout.browser.test.ts).
import '@/assets/main.css'
import 'vuetify/styles'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { h } from 'vue'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import DiagnosticsLogDialog from '../DiagnosticsLogDialog.vue'

const traceback = ['Traceback (most recent call last):', '  File "x.py", line 1', 'OSError: no']
const entries = Array.from({ length: 400 }, (_, i) => ({
  key: `0:${i}`,
  // A new day every hundred entries, so day marks sit between the rows.
  t: `2026-12-0${1 + Math.floor(i / 100)}T10:00:${String(i % 60).padStart(2, '0')}`,
  level: i % 9 === 0 ? 'ERROR' : 'INFO',
  source: 'delivery',
  message: i === 399 ? 'the last entry' : `entry ${i}`,
  more: i % 9 === 0 ? traceback : [],
  restart: false,
  live: true,
  pos: i,
}))

vi.mock('@/services/connect/diagnostics', () => ({
  getLog: vi.fn(async () => ({
    entries,
    matched: 9000,
    // The note above the list: what shifted the virtual window once.
    truncated: true,
    categories: { delivery: 400 },
    problems: 45,
    first: '2026-12-01T10:00:00',
    last: '2026-12-04T10:00:39',
    size: 1024,
    cursor: null,
    histogram: [
      [3, 1, 0],
      [2, 0, 1],
    ],
    restarts: [],
  })),
  getLogSince: vi.fn(),
  getLogFile: vi.fn(),
  getLogNames: vi.fn(async () => ({ speakers: [], accounts: [], hosts: [] })),
  getLogSources: vi.fn(async () => ['connect']),
}))

const vuetify = createVuetify({ components, directives })
const wrappers: VueWrapper[] = []

async function open(width: number, height: number, compact: boolean) {
  await page.viewport(width, height)
  const wrapper = mount(
    {
      render: () =>
        h(components.VApp, null, {
          default: () => h(DiagnosticsLogDialog, { modelValue: true, compact }),
        }),
    },
    {
      attachTo: document.body,
      // Test-utils' transition stub sits between the dialog and its
      // content and breaks Vuetify's child selectors - fullscreen above all.
      global: {
        plugins: [vuetify, i18n],
        stubs: { transition: false },
        mocks: { $emitter: { emit: vi.fn() } },
      },
    },
  )
  wrappers.push(wrapper)
  // The dialog's enter transition, then the rows settling on the end.
  await new Promise((resolve) => setTimeout(resolve, 900))
  return document.querySelector('.log-body') as HTMLElement
}

describe('DiagnosticsLogDialog layout', () => {
  afterEach(async () => {
    while (wrappers.length) wrappers.pop()?.unmount()
    document.body.innerHTML = ''
    await page.viewport(1280, 900)
  })

  it('opens at the very end, with the last entry drawn', async () => {
    const body = await open(1280, 900, false)

    expect(body.scrollHeight - body.scrollTop - body.clientHeight).toBeLessThan(2)
    // The virtual list redraws its window a frame or more after the scroll,
    // later still while every test file runs at once (the pre-push hook).
    const lastDrawn = () => [...body.querySelectorAll('.log-entry__message')].at(-1)
    await expect.poll(() => lastDrawn()?.textContent).toBe('the last entry')
    const last = lastDrawn()
    const shown = last!.getBoundingClientRect()
    const box = body.getBoundingClientRect()
    expect(shown.bottom).toBeLessThanOrEqual(box.bottom)
    expect(shown.top).toBeGreaterThanOrEqual(box.top)
  })

  it('stays within the dialog height cap of the styleguide', async () => {
    await open(1280, 900, false)

    const card = document.querySelector('.log-card')!.getBoundingClientRect()
    expect(card.height).toBeLessThanOrEqual(900 * 0.7 + 1)
  })

  it('keeps the filters on a phone screen while the lines scroll', async () => {
    const body = await open(390, 844, true)

    expect(body.scrollHeight).toBeGreaterThan(body.clientHeight)
    const filters = document.querySelector('.log-filters')!.getBoundingClientRect()
    expect(filters.top).toBeGreaterThanOrEqual(0)
    expect(filters.bottom).toBeLessThanOrEqual(844)
    expect(body.getBoundingClientRect().bottom).toBeLessThanOrEqual(844)
  })
})
