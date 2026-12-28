// What a file sounds like: another song has to stand out, and so has one
// AcoustID does not know.
import { expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import { i18n } from '@/i18n'
import type { SoundVerdict } from '@/services/connect/tagging'
import SoundSays from '../SoundSays.vue'

const song = { id: 'r', title: 'Sunrise', artists: [{ id: '', name: 'Milk Inc.' }] }

function says(songs: (typeof song)[], verdict?: SoundVerdict) {
  const wrapper = mount(SoundSays, {
    props: { sound: { id: 'x', sure: true, songs }, verdict },
    global: { plugins: [createVuetify(), i18n] },
  })
  const colour = wrapper
    .get('.sound-says__song')
    .classes()
    .find((name) => /^text-(error|success|warning|medium)/.test(name))
  return { text: wrapper.text(), colour }
}

it('tells another song, the right one, one nobody knows and a guess apart', () => {
  const heard = i18n.global.t('tagging.fit.soundsLike', { song: 'Milk Inc. - Sunrise' })
  const unknown = i18n.global.t('tagging.fit.soundUnknown')
  expect(says([song], 'other').text).toBe(heard)
  expect(says([]).text).toBe(unknown)
  const all = [says([song], 'other'), says([song], 'same'), says([]), says([song])]
  expect(new Set(all.map(({ colour }) => colour)).size).toBe(4)
})
