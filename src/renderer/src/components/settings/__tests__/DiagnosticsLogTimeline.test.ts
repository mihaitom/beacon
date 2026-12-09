// The timeline: which span a drag or a tap picks, and where the picked span
// is drawn - not the bars' looks.
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import { i18n } from '@/i18n'
import DiagnosticsLogTimeline from '../DiagnosticsLogTimeline.vue'

const vuetify = createVuetify()

function mountTimeline(modelValue = { start: '', end: '' }) {
  const wrapper = mount(DiagnosticsLogTimeline, {
    props: {
      // Four bars over 08:00 to 12:00: an hour each.
      histogram: [
        [3, 0, 0],
        [1, 2, 1],
        [0, 0, 0],
        [5, 0, 0],
      ],
      first: '2026-12-10T08:00:00',
      last: '2026-12-10T12:00:00',
      restarts: ['2026-12-10T10:00:00'],
      modelValue,
    },
    global: { plugins: [vuetify, i18n] },
  })
  const track = wrapper.find('.timeline__track')
  ;(track.element as HTMLElement).getBoundingClientRect = () =>
    ({ left: 100, width: 400 }) as DOMRect
  return { wrapper, track }
}

const pointer = (clientX: number) => ({ clientX, pointerId: 1 })

describe('DiagnosticsLogTimeline', () => {
  it('picks the span dragged across, either way', async () => {
    const { wrapper, track } = mountTimeline()

    await track.trigger('pointerdown', pointer(350))
    await track.trigger('pointermove', pointer(200))
    await track.trigger('pointerup', pointer(200))

    expect(wrapper.emitted('update:modelValue')?.[0]?.[0]).toEqual({
      start: '2026-12-10T09:00:00',
      end: '2026-12-10T10:30:00',
    })
  })

  it('picks the bar tapped', async () => {
    const { wrapper, track } = mountTimeline()

    await track.trigger('pointerdown', pointer(420))
    await track.trigger('pointerup', pointer(421))

    expect(wrapper.emitted('update:modelValue')?.[0]?.[0]).toEqual({
      start: '2026-12-10T11:00:00',
      end: '2026-12-10T12:00:00',
    })
  })

  it('draws a span picked elsewhere, clipped to the log', () => {
    const { wrapper } = mountTimeline({ start: '2026-12-10T07:00:00', end: '2026-12-10T09:00:00' })
    expect((wrapper.vm as unknown as { brush: number[] }).brush).toEqual([0, 0.25])
  })

  it('marks a restart where it happened', () => {
    const { wrapper } = mountTimeline()
    expect(wrapper.find('.timeline__restart').attributes('style')).toContain('left: 50%')
  })
})
