import { afterEach, describe, expect, it } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import StatsImportDialog from '../StatsImportDialog.vue'

const vuetify = createVuetify({ components, directives })
let wrapper: VueWrapper | null = null

function mountDialog(props: Record<string, unknown> = {}): VueWrapper {
  wrapper = mount(StatsImportDialog, {
    props: { modelValue: true, canUpload: true, importStatus: { status: 'none' }, ...props },
    global: { plugins: [vuetify, i18n] },
    attachTo: document.body,
  })
  return wrapper
}

// The dialog renders into Vuetify's overlay, outside the wrapper.
const card = () => document.querySelector('.stats-import') as HTMLElement

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
})

describe('StatsImportDialog', () => {
  it('offers each profile and hands the chosen one on', async () => {
    const options = [
      { source: 'lastfm', username: 'me-fm' },
      { source: 'listenbrainz', username: 'me-lb' },
    ]
    const dialog = mountDialog({ options })
    await dialog.vm.$nextTick()
    const buttons = card().querySelectorAll<HTMLButtonElement>('.stats-import__row .v-btn')
    buttons[1]!.click()

    expect(dialog.emitted('start-import')?.[0]).toEqual([options[1]])
    expect(card().textContent).toContain('me-fm')
  })

  it('hands a picked export on', async () => {
    const dialog = mountDialog()
    await dialog.vm.$nextTick()
    const input = card().querySelector('input[type="file"]') as HTMLInputElement
    const file = new File(['zip'], 'export.zip', { type: 'application/zip' })
    Object.defineProperty(input, 'files', { value: [file] })
    input.dispatchEvent(new Event('change'))

    expect(dialog.emitted('upload-export')?.[0]).toEqual([file])
  })

  it('has no export row where uploading is not possible', async () => {
    const dialog = mountDialog({ canUpload: false })
    await dialog.vm.$nextTick()
    expect(card().querySelector('input[type="file"]')).toBeNull()
  })

  it('says what went wrong', async () => {
    const dialog = mountDialog({
      importStatus: { status: 'failed', source: 'listenbrainz', error: 'not_an_export' },
    })
    await dialog.vm.$nextTick()
    expect(card().textContent).toContain(i18n.global.t('stats.exportWrong'))
  })

  it('says a key without Last.fm Pro is the reason, not an outage', async () => {
    const dialog = mountDialog({
      importStatus: { status: 'failed', source: 'lastfm', error: 'pro_required' },
    })
    await dialog.vm.$nextTick()
    expect(card().textContent).toContain(i18n.global.t('lastfm.proRequired'))
  })

  it('shows the progress instead of the choices while one runs', async () => {
    const dialog = mountDialog({
      importStatus: { status: 'running', source: 'listenbrainz', fetched: 10 },
      options: [{ source: 'lastfm', username: 'me-fm' }],
    })
    await dialog.vm.$nextTick()
    expect(card().querySelector('.stats-import__running')).not.toBeNull()
    expect(card().querySelector('.stats-import__row')).toBeNull()
  })
})
