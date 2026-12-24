// What a file without a track says: none fits, or another file has it.
import { expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import type { ReleaseMatch, TagFile } from '@/services/connect/tagging'
import TagReview from '../TagReview.vue'

const t = i18n.global.t
const fileOf = (id: string) => ({ id, path: `Album/${id}`, fields: {} }) as TagFile

it('names the file that has the track, or says that none fits', () => {
  const none = { track: null, confidence: 'none', notes: [] }
  const match = {
    tracks: [{ id: 't1', disc: 1, position: 1, number: '1', title: 'Song', artist: '', length: 0 }],
    pairs: {
      'a.wav': { track: 't1', confidence: 'high', notes: [] },
      'a.mp3': { ...none, given: 't1' },
      'b.mp3': none,
    },
  } as unknown as ReleaseMatch
  const wrapper = mount(TagReview, {
    props: {
      files: ['a.wav', 'a.mp3', 'b.mp3'].map(fileOf),
      match,
      changes: [],
      groups: [],
      unticked: [],
      coverMode: 'leave',
    },
    global: {
      plugins: [createVuetify({ components, directives }), i18n, createPinia()],
      stubs: {
        ListenButton: true,
        VVirtualScroll: {
          props: ['items'],
          template: '<div><slot v-for="item in items" :item="item" /></div>',
        },
      },
    },
  })
  const said = wrapper.findAll('.tag-review-row__track--none').map((row) => row.text())
  expect(said).toEqual([t('tagging.pair.given', { file: 'a.wav' }), t('tagging.pair.none')])
})
