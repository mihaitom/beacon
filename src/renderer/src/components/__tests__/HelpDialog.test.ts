import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { applyLocale, i18n } from '@/i18n'
import { emitter } from '@/emitter'
import { HELP_PAGES, HELP_TEXT, pageFor } from '@/services/help/docs'
import HelpDialog from '../HelpDialog.vue'

const vuetify = createVuetify({ components, directives })
const wrappers: VueWrapper[] = []

async function openOn(id: string) {
  const wrapper = mount(HelpDialog, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n] },
  })
  wrappers.push(wrapper)
  emitter.emit('openHelp', id)
  await flushPromises()
  return wrapper
}

function content(): HTMLElement {
  return document.querySelector('.beacon-markdown') as HTMLElement
}

afterEach(() => {
  for (const wrapper of wrappers.splice(0)) wrapper.unmount()
  document.body.innerHTML = ''
})

describe('HelpDialog', () => {
  it('copies a code block exactly as written', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    await openOn('reference/external-source-api')
    const button = content().querySelector<HTMLButtonElement>(
      '.help-code:has(.language-python) [data-help-copy]',
    )!
    button.click()
    await flushPromises()
    const copied = writeText.mock.calls[0]![0] as string
    expect(copied.startsWith('#!/usr/bin/env python3\n')).toBe(true)
    expect(copied).toContain('<!doctype html>')
    expect(button.querySelector('.mdi-check')).not.toBeNull()
    vi.unstubAllGlobals()
  })

  it('puts the pictures a page marks into it, and takes them out again', async () => {
    const wrapper = await openOn('guides/own-library')
    const slot = content().querySelector('[data-help-figure="own-library"]')!
    expect(slot.querySelector('.setup-figure')).not.toBeNull()

    emitter.emit('openHelp', 'guides/party-mode')
    await flushPromises()
    expect(content().querySelector('.setup-figure')).toBeNull()
    // Unmounted, not only gone from the page.
    expect(slot.innerHTML).toBe('')
    expect((wrapper.vm as unknown as { figureSlots: HTMLElement[] }).figureSlots).toEqual([])
  })

  // The pages are English, so the dialog around them is too.
  it('is in English whatever language the app is in', async () => {
    applyLocale('de')
    try {
      await openOn('guides/own-library')
      const dialog = document.querySelector('.help-dialog')!.textContent!
      expect(dialog).toContain(HELP_TEXT.groups.connecting)
      expect(dialog).toContain('Who reaches it')
      expect(dialog).not.toContain('Wer zugreift')
    } finally {
      applyLocale('en')
    }
  })

  it('opens on the doc it was asked for', async () => {
    await openOn('guides/party-over-the-internet')
    expect(content().querySelector('#example-setups')).not.toBeNull()
  })

  it('follows a link to another page inside the dialog', async () => {
    // A link as renderHelpPage() writes one, so this does not depend on
    // which docs happen to link to each other today.
    const target = HELP_PAGES.find((page) => !page.id.startsWith('faq/'))!
    const anchor = [...target.anchors].at(-1)!
    const wrapper = await openOn('faq')
    const link = document.createElement('a')
    link.href = `#${anchor}`
    link.dataset.helpPage = target.id
    link.dataset.helpAnchor = anchor
    content().append(link)
    link.click()
    await flushPromises()
    expect((wrapper.vm as unknown as { pageId: string }).pageId).toBe(target.id)
    expect(content().querySelector(`[id="${anchor}"]`)).not.toBeNull()
  })

  it('opens on one page at a heading, as a link from elsewhere asks', async () => {
    const page = HELP_PAGES.find((p) => p.id.startsWith('faq/') && p !== pageFor('faq'))!
    const anchor = [...page.anchors].at(-1)!
    const wrapper = await openOn('faq')
    emitter.emit('openHelp', { page: page.id, anchor })
    await flushPromises()
    expect((wrapper.vm as unknown as { pageId: string }).pageId).toBe(page.id)
    expect(content().querySelector(`[id="${anchor}"]`)).not.toBeNull()
  })

  it('switches between the setups of a tab group', async () => {
    await openOn('guides/party-over-the-internet')
    const tab = content().querySelector<HTMLElement>('#authelia')!
    const panel = content().querySelector<HTMLElement>('#authelia-panel')!
    expect(panel.hidden).toBe(true)
    tab.click()
    expect(panel.hidden).toBe(false)
    expect(tab.getAttribute('aria-selected')).toBe('true')
    const first = content().querySelector<HTMLElement>('.help-tabs__panel')!
    expect(first.hidden).toBe(true)
  })

  it('opens the tab a link points into', async () => {
    const wrapper = await openOn('guides/party-over-the-internet')
    ;(wrapper.vm as unknown as { scrollTo(anchor: string): Promise<void> }).scrollTo('authelia')
    await flushPromises()
    expect(content().querySelector<HTMLElement>('#authelia-panel')!.hidden).toBe(false)
  })

  it('finds a question by searching and opens it there', async () => {
    const wrapper = await openOn('guides/party-mode')
    const input = document.querySelector<HTMLInputElement>('.help-dialog__search input')!
    input.value = 'devices found'
    input.dispatchEvent(new Event('input'))
    await flushPromises()
    const result = document.querySelector<HTMLButtonElement>('.help-dialog__result')!
    expect(result.textContent).toContain('No devices found')
    expect(result.querySelector('mark')).not.toBeNull()
    result.click()
    await flushPromises()
    const vm = wrapper.vm as unknown as { pageId: string }
    expect(vm.pageId).toBe('faq/casting')
    expect(content().querySelector('#no-devices-found')!.classList).toContain('help-flash')
  })

  it('says so when a search finds nothing', async () => {
    await openOn('faq')
    const input = document.querySelector<HTMLInputElement>('.help-dialog__search input')!
    input.value = 'xyzzyplugh'
    input.dispatchEvent(new Event('input'))
    await flushPromises()
    expect(document.querySelector('.help-dialog__result')).toBeNull()
    expect(document.querySelector('.help-dialog__empty')).not.toBeNull()
  })

  it("lists the open page's questions and goes back to where a link was followed", async () => {
    const wrapper = await openOn('faq')
    const vm = wrapper.vm as unknown as { pageId: string }
    const first = vm.pageId
    expect(document.querySelectorAll('.help-dialog__toc-entry').length).toBeGreaterThan(0)
    expect(document.querySelector('[aria-label="Back"]')).toBeNull()
    const guide = [
      ...document.querySelectorAll<HTMLElement>('.help-dialog__toc .v-list-item'),
    ].find((item) => item.textContent?.trim() === 'Party mode')!
    guide.click()
    await flushPromises()
    expect(vm.pageId).toBe('guides/party-mode')
    document.querySelector<HTMLElement>('[aria-label="Back"]')!.click()
    await flushPromises()
    expect(vm.pageId).toBe(first)
    expect(document.querySelector('[aria-label="Back"]')).toBeNull()
  })

  /** The only way into the README's feature list in the app. */
  it("opens what Beacon can do from the contents, with the README's list", async () => {
    const wrapper = await openOn('faq')
    const entry = [
      ...document.querySelectorAll<HTMLElement>('.help-dialog__toc .v-list-item'),
    ].find((item) => item.textContent?.trim() === HELP_TEXT.features)!
    entry.click()
    await flushPromises()
    expect((wrapper.vm as unknown as { pageId: string }).pageId).toBe('features')
    expect(content().querySelectorAll('li').length).toBeGreaterThan(0)
  })

  it('starts afresh each time it is opened', async () => {
    const wrapper = await openOn('faq')
    const vm = wrapper.vm as unknown as {
      go(page: string): void
      history: unknown[]
      query: string
    }
    vm.go('guides/party-mode')
    vm.query = 'sonos'
    emitter.emit('openHelp', 'reference/transcoding-decisions')
    await flushPromises()
    expect(vm.history).toEqual([])
    expect(vm.query).toBe('')
  })
})
