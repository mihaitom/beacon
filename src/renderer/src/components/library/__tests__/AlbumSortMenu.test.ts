import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import type { AlbumSort, AlbumSortKey } from '@/services/albumSort'
import AlbumSortMenu from '../AlbumSortMenu.vue'

const vuetify = createVuetify({ components, directives })

interface MenuVm {
  readonly icon: string
  pick(key: AlbumSortKey): void
}

function mountMenu(modelValue: AlbumSort) {
  const wrapper = mount(AlbumSortMenu, {
    props: { modelValue, keys: ['year', 'name', 'added', 'duration'] },
    global: { plugins: [vuetify, i18n] },
  })
  return { wrapper, vm: wrapper.vm as unknown as MenuVm }
}

describe('AlbumSortMenu', () => {
  it('switches to another order in its usual direction', () => {
    const { wrapper, vm } = mountMenu({ key: 'year', direction: 'desc' })

    vm.pick('name')

    expect(wrapper.emitted('update:modelValue')).toEqual([[{ key: 'name', direction: 'asc' }]])
  })

  it('turns the current order round when it is picked again', () => {
    const { wrapper, vm } = mountMenu({ key: 'year', direction: 'desc' })

    vm.pick('year')

    expect(wrapper.emitted('update:modelValue')).toEqual([[{ key: 'year', direction: 'asc' }]])
  })

  it('shows the order that is on in its icon', () => {
    expect(mountMenu({ key: 'name', direction: 'asc' }).vm.icon).toBe(
      'mdi-sort-alphabetical-ascending',
    )
    expect(mountMenu({ key: 'added', direction: 'desc' }).vm.icon).toBe('mdi-sort-clock-descending')
  })
})
