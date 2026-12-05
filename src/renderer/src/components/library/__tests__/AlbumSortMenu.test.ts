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
  pick(key: AlbumSortKey): void
}

function mountMenu(modelValue: AlbumSort) {
  const wrapper = mount(AlbumSortMenu, {
    props: { modelValue, keys: ['year', 'name', 'added', 'duration'] },
    global: { plugins: [vuetify, i18n] },
  })
  return { wrapper, vm: wrapper.vm as unknown as MenuVm }
}

function directionButton(wrapper: ReturnType<typeof mountMenu>['wrapper'], direction: string) {
  return wrapper.get(`button[aria-label="${i18n.global.t(`library.songSort.${direction}`)}"]`)
}

describe('AlbumSortMenu', () => {
  it('switches to another order in its usual direction', () => {
    const { wrapper, vm } = mountMenu({ key: 'year', direction: 'desc' })

    vm.pick('name')

    expect(wrapper.emitted('update:modelValue')).toEqual([[{ key: 'name', direction: 'asc' }]])
  })

  it('leaves the order alone when the current one is picked again', () => {
    const { wrapper, vm } = mountMenu({ key: 'year', direction: 'desc' })

    vm.pick('year')

    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('turns the order round with the arrow beside the menu', async () => {
    const { wrapper } = mountMenu({ key: 'year', direction: 'desc' })

    await directionButton(wrapper, 'desc').trigger('click')

    expect(wrapper.emitted('update:modelValue')).toEqual([[{ key: 'year', direction: 'asc' }]])
  })
})
