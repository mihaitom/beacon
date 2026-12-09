// The log's time span: what the presets, the calendar and its times turn
// into for connect, and which row says what is chosen - not how they look.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import DiagnosticsLogRange, { type LogRange } from '../DiagnosticsLogRange.vue'

const vuetify = createVuetify({ components, directives })

function mountRange(modelValue: LogRange = { start: '', end: '' }) {
  return mount(DiagnosticsLogRange, {
    props: { modelValue, first: '2026-12-01T08:00:00', last: '2026-12-10T09:00:00' },
    global: { plugins: [vuetify, i18n] },
  })
}

type RangeVm = {
  dates: Date[]
  from: string
  to: string
  chosen: string
  options: { id: string; title: string }[]
  choose: (choice: string) => void
}

const vmOf = (wrapper: ReturnType<typeof mountRange>) => wrapper.vm as unknown as RangeVm
const emitted = (wrapper: ReturnType<typeof mountRange>) =>
  wrapper.emitted('update:modelValue')?.at(-1)?.[0] as LogRange | undefined

/** What a parent does with the emitted value: hand it back. */
async function settle(wrapper: ReturnType<typeof mountRange>) {
  await wrapper.setProps({ modelValue: emitted(wrapper) })
}

describe('DiagnosticsLogRange', () => {
  afterEach(() => vi.useRealTimers())

  it('reaches back across midnight for the last hour, open at the end', async () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 11, 10, 0, 20))
    const wrapper = mountRange()

    vmOf(wrapper).choose('hour')

    expect(emitted(wrapper)).toEqual({ start: '2026-12-09T23:20:00', end: '' })
  })

  it('marks the preset picked as chosen, until the span is changed elsewhere', async () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 11, 10, 9, 0))
    const wrapper = mountRange()
    const vm = vmOf(wrapper)

    vm.choose('today')
    await settle(wrapper)
    expect(vm.chosen).toBe('today')
    expect(emitted(wrapper)).toEqual({ start: '2026-12-10T00:00:00', end: '2026-12-10T23:59:59' })

    // Dragged on the timeline: a row of its own, named by its times.
    await wrapper.setProps({
      modelValue: { start: '2026-12-10T08:10:00', end: '2026-12-10T08:35:00' },
    })
    expect(vm.chosen).toBe('span')
    expect(vm.options.at(-1)?.title).toContain('08:10')

    // From there back to a preset: the calendar empties and must not take
    // the preset with it.
    vm.choose('hour')
    await settle(wrapper)
    await wrapper.vm.$nextTick()
    expect(vm.chosen).toBe('hour')
    expect(emitted(wrapper)).toEqual({ start: '2026-12-10T08:00:00', end: '' })

    vm.choose('all')
    expect(emitted(wrapper)).toEqual({ start: '', end: '' })
  })

  it('spans whole days from the calendar, made finer by the times', async () => {
    const wrapper = mountRange()
    const vm = vmOf(wrapper)

    vm.dates = [new Date(2026, 11, 10), new Date(2026, 11, 8), new Date(2026, 11, 9)]
    await wrapper.vm.$nextTick()
    expect(emitted(wrapper)).toEqual({ start: '2026-12-08T00:00:00', end: '2026-12-10T23:59:59' })

    vm.from = '07:30'
    vm.to = '08:05'
    await wrapper.vm.$nextTick()
    expect(emitted(wrapper)).toEqual({ start: '2026-12-08T07:30:00', end: '2026-12-10T08:05:59' })
  })

  it('shows a span picked elsewhere in the calendar, to change it from there', async () => {
    const wrapper = mountRange({ start: '2026-12-09T21:10:00', end: '2026-12-10T00:35:59' })
    const vm = vmOf(wrapper)

    expect(vm.dates.map((d) => d.getDate())).toEqual([9, 10])
    expect([vm.from, vm.to]).toEqual(['21:10', '00:35'])
    // Showing it is not picking it again.
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('empties the calendar when the filters are cleared, without clearing anything itself', async () => {
    const wrapper = mountRange({ start: '2026-12-10T07:30:00', end: '2026-12-10T23:59:59' })
    const vm = vmOf(wrapper)

    await wrapper.setProps({ modelValue: { start: '', end: '' } })

    expect([vm.dates, vm.from, vm.to]).toEqual([[], '', ''])
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })
})
