// A dialog opened from Now Playing in fullscreen has to open inside the
// fullscreen element - anywhere else it is not drawn at all.
import { afterEach, describe, expect, it } from 'vitest'
import { defineComponent, nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { fullscreenOverlayMixin } from '../fullscreenOverlay'

const Host = defineComponent({
  mixins: [fullscreenOverlayMixin],
  data: () => ({ open: false }),
  template: `<div class="now-playing">
    <v-dialog v-model="open" :attach="overlayAttach"><div class="probe" /></v-dialog>
  </div>`,
})

function setFullscreen(element: Element | null): void {
  Object.defineProperty(document, 'fullscreenElement', { value: element, configurable: true })
  document.dispatchEvent(new Event('fullscreenchange'))
}

async function mountHost() {
  const wrapper = mount(Host, {
    attachTo: document.body,
    global: { plugins: [createVuetify({ components, directives })] },
  })
  return { wrapper, root: wrapper.get('.now-playing').element }
}

async function openDialog(wrapper: Awaited<ReturnType<typeof mountHost>>['wrapper']) {
  await wrapper.setData({ open: true })
  await nextTick()
  return document.querySelector('.probe')
}

afterEach(() => setFullscreen(null))

describe('fullscreenOverlayMixin', () => {
  it('opens a dialog inside the fullscreen element', async () => {
    const { wrapper, root } = await mountHost()
    setFullscreen(root)
    expect(root.contains(await openDialog(wrapper))).toBe(true)
    wrapper.unmount()
  })

  it('moves an open dialog along when fullscreen starts', async () => {
    const { wrapper, root } = await mountHost()
    const probe = await openDialog(wrapper)
    expect(probe).not.toBeNull()
    expect(root.contains(probe)).toBe(false)
    setFullscreen(root)
    await nextTick()
    expect(root.contains(document.querySelector('.probe'))).toBe(true)
    wrapper.unmount()
  })
})
