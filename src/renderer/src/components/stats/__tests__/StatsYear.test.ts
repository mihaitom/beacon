import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import StatsYear from '../StatsYear.vue'

const vuetify = createVuetify({ components, directives })
const TODAY = new Date(2026, 10, 8, 15)

const at = (y: number, m: number, d: number, h = 12): number =>
  new Date(y, m - 1, d, h).getTime() / 1000

interface YearVm {
  shownYear: 'recent' | number
  yearChoices: { value: 'recent' | number }[]
  hours: number[]
}

function mountYear(props: Record<string, unknown> = {}) {
  return mount(StatsYear, {
    props: { timestamps: [], streak: { current: 0, longest: 0 }, today: TODAY, ...props },
    global: { plugins: [vuetify, i18n], stubs: { StatsTips: { template: '<div><slot /></div>' } } },
  })
}

describe('StatsYear year picker', () => {
  it('offers nothing to pick while every play is recent', () => {
    const wrapper = mountYear({ timestamps: [at(2026, 10, 1)] })
    expect(wrapper.find('.stats-year__picker').exists()).toBe(false)
  })

  it('shows an older year from January on when it is picked', async () => {
    const wrapper = mountYear({ timestamps: [at(2019, 3, 4), at(2026, 10, 1)] })
    const vm = wrapper.vm as unknown as YearVm
    expect(vm.yearChoices.map((choice) => choice.value)).toEqual(['recent', 2026, 2019])

    vm.shownYear = 2019
    await wrapper.vm.$nextTick()
    await wrapper.find('.stats-year__day:not(.stats-year__day--future)').trigger('click')

    expect(wrapper.emitted('select-day')?.[0]).toEqual([new Date(2019, 0, 1)])
  })

  it('counts the hours of the year shown only', async () => {
    const wrapper = mountYear({ timestamps: [at(2019, 3, 4, 8), at(2026, 10, 1, 20)] })
    const vm = wrapper.vm as unknown as YearVm
    vm.shownYear = 2019
    await wrapper.vm.$nextTick()

    expect(vm.hours[8]).toBe(1)
    expect(vm.hours[20]).toBe(0)
  })

  it('goes back to the recent weeks when the year shown is gone', async () => {
    const wrapper = mountYear({ timestamps: [at(2019, 3, 4), at(2026, 10, 1)] })
    const vm = wrapper.vm as unknown as YearVm
    vm.shownYear = 2019
    await wrapper.setProps({ timestamps: [at(2026, 10, 1)] })

    expect(vm.shownYear).toBe('recent')
  })
})

describe('StatsYear import button', () => {
  it('opens the import dialog', async () => {
    const wrapper = mountYear({ canUpload: true, importStatus: { status: 'none' } })
    await wrapper.find('.stats-year__controls .v-btn').trigger('click')
    expect(wrapper.findComponent({ name: 'StatsImportDialog' }).props('modelValue')).toBe(true)
  })

  it('shows the progress instead while an import runs', () => {
    const wrapper = mountYear({
      canUpload: true,
      importStatus: { status: 'running', source: 'listenbrainz', fetched: 1200 },
    })
    expect(wrapper.find('.stats-year__controls .v-btn').exists()).toBe(false)
    expect(wrapper.find('.stats-year__progress').text()).toContain('ListenBrainz')
  })

  it('offers nothing where there is nothing to import from', () => {
    const wrapper = mountYear({ canUpload: false, options: [] })
    expect(wrapper.find('.stats-year__controls .v-btn').exists()).toBe(false)
  })

  it('passes what the dialog asks for on', async () => {
    const wrapper = mountYear({ canUpload: true, importStatus: { status: 'none' } })
    const dialog = wrapper.findComponent({ name: 'StatsImportDialog' })
    const file = new File(['zip'], 'export.zip')
    dialog.vm.$emit('upload-export', file)
    dialog.vm.$emit('start-import', { source: 'listenbrainz', username: 'a' })
    expect(wrapper.emitted('upload-export')?.[0]).toEqual([file])
    expect(wrapper.emitted('start-import')?.[0]).toEqual([
      { source: 'listenbrainz', username: 'a' },
    ])
  })
})
