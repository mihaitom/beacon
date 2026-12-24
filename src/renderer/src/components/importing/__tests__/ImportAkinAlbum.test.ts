import { expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import ImportAkinAlbum from '../ImportAkinAlbum.vue'

const song = (disc: string, track: string, title: string) => ({
  id: title,
  path: `Folder/${title}.mp3`,
  fields: { title: [title], track: track ? [track] : [], disc: disc ? [disc] : [] },
})

function mountIt(files: ReturnType<typeof song>[], songs?: ReturnType<typeof song>[]) {
  return mount(ImportAkinAlbum, {
    props: {
      akin: { id: 'other', name: 'Happy 100', folder: 'Same', songs },
      name: 'Happy 100',
      folder: 'Same',
      files,
    },
    global: { plugins: [i18n, createVuetify({ components, directives })] },
  })
}

const FITS = 'the songs complete each other'

it('says that two halves complete each other', () => {
  const wrapper = mountIt([song('1', '13/25', 'A'), song('2', '2', 'B')], [song('1', '5', 'C')])
  expect(wrapper.text()).toContain(FITS)
})

it('does not say so where a number is in both, by disc', () => {
  const wrapper = mountIt(
    [song('1', '1', 'A'), song('2', '1', 'B'), song('2', '2', 'C')],
    [song('', '1', 'D'), song('1', '2', 'F')],
  )
  expect(wrapper.text()).not.toContain(FITS)
})

it('claims nothing where a song has no number, or none are known', () => {
  for (const songs of [[song('1', '', 'C')], undefined]) {
    const wrapper = mountIt([song('1', '1', 'A')], songs)
    expect(wrapper.text()).not.toContain(FITS)
  }
})

it('shows the other songs in order when asked to', async () => {
  const wrapper = mountIt(
    [song('1', '1', 'A')],
    [song('2', '1', 'Last'), song('1', '10', 'Tenth'), song('1', '2', 'Second')],
  )
  expect(wrapper.find('ol').exists()).toBe(false)
  await wrapper.find('[aria-expanded]').trigger('click')
  expect(wrapper.findAll('li').map((li) => li.text())).toEqual([
    '1-2 Second',
    '1-10 Tenth',
    '2-1 Last',
  ])
})
