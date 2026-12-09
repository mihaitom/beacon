// The log's time span: what the calendar, the times and the presets turn
// into for connect - not how the calendar looks.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import DiagnosticsLogRange from '../DiagnosticsLogRange.vue'

const vuetify = createVuetify({ components, directives })

function mountRange() {
  return mount(DiagnosticsLogRange, {
    props: { modelValue: { start: '', end: '' } },
    global: { plugins: [vuetify, i18n] },
  })
}

type RangeVm = {
  dates: Date[]
  from: string
  to: string
  label: string
  applyPreset: (preset: string) => void
}

const emitted = (wrapper: ReturnType<typeof mountRange>) =>
  wrapper.emitted('update:modelValue')?.at(-1)?.[0]

describe('DiagnosticsLogRange', () => {
  afterEach(() => vi.useRealTimers())

  it('spans whole days, made finer by the times', async () => {
    const wrapper = mountRange()
    const vm = wrapper.vm as unknown as RangeVm

    vm.dates = [new Date(2026, 11, 10), new Date(2026, 11, 8), new Date(2026, 11, 9)]
    await wrapper.vm.$nextTick()
    expect(emitted(wrapper)).toEqual({ start: '2026-12-08T00:00:00', end: '2026-12-10T23:59:59' })

    vm.from = '07:30'
    vm.to = '08:05'
    await wrapper.vm.$nextTick()
    expect(emitted(wrapper)).toEqual({ start: '2026-12-08T07:30:00', end: '2026-12-10T08:05:59' })
  })

  it('reaches back across midnight for the last hour', async () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 11, 10, 0, 20))
    const wrapper = mountRange()

    ;(wrapper.vm as unknown as RangeVm).applyPreset('hour')
    await wrapper.vm.$nextTick()

    expect(emitted(wrapper)).toEqual({ start: '2026-12-09T23:20:00', end: '2026-12-10T23:59:59' })
  })

  it('names a preset on the chip, and the span once changed by hand', async () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 11, 10, 9, 0))
    const wrapper = mountRange()
    const vm = wrapper.vm as unknown as RangeVm

    vm.applyPreset('today')
    await wrapper.vm.$nextTick()
    await wrapper.setProps({ modelValue: emitted(wrapper) })
    expect(vm.label).toBe(i18n.global.t('settings.logRangeToday'))

    vm.from = '08:00'
    await wrapper.vm.$nextTick()
    await wrapper.setProps({ modelValue: emitted(wrapper) })
    expect(vm.label).not.toBe(i18n.global.t('settings.logRangeToday'))
  })

  it('empties itself when the filters are reset from outside', async () => {
    const wrapper = mountRange()
    const vm = wrapper.vm as unknown as RangeVm
    vm.dates = [new Date(2026, 11, 10)]
    vm.from = '07:30'
    await wrapper.vm.$nextTick()
    await wrapper.setProps({ modelValue: emitted(wrapper) })

    await wrapper.setProps({ modelValue: { start: '', end: '' } })

    expect([vm.dates, vm.from]).toEqual([[], ''])
  })
})
