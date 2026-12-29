// The album's fields once for all songs: a value that differs is only
// written when somebody touches it.
import { beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import type { TagFields, TagFile } from '@/services/connect/tagging'
import TagAlbumForm from '../TagAlbumForm.vue'
import TagField from '../TagField.vue'

const vuetify = createVuetify({ components, directives })

function file(id: string, fields: TagFields): TagFile {
  return { id, path: `${id}.flac`, fields, locked: '', hasCover: true } as TagFile
}

function mountIt(album: TagFields = {}) {
  const files = [
    file('a', { date: ['1999'], album: ['Album'], albumartist: ['Old'] }),
    file('b', { date: ['2000'], album: ['Album'], albumartist: ['Old'] }),
  ]
  const wrapper = mount(TagAlbumForm, {
    props: {
      files,
      album,
      songs: {},
      knownArtists: new Map(),
      'onUpdate:album': (next: TagFields) => void wrapper.setProps({ album: next }),
    },
    global: { plugins: [vuetify, i18n] },
  })
  return wrapper
}

function field(wrapper: ReturnType<typeof mountIt>, name: string) {
  return wrapper.findAllComponents(TagField).find((f) => f.props('field') === name)!
}

beforeEach(() => setActivePinia(createPinia()))

describe('TagAlbumForm', () => {
  it('opens the menu of a song, but leaves a field the one to paste with', async () => {
    const wrapper = mountIt()
    const song = wrapper.find('.tag-song-row')
    await song.find('input').trigger('contextmenu')
    expect(wrapper.emitted('menu')).toBeUndefined()
    await song.trigger('contextmenu')
    expect(wrapper.emitted('menu')![0]![1]).toMatchObject({ id: 'a' })
  })

  it('has the artist of each song where they differ, else once asked for', async () => {
    const wrapper = mountIt()
    const artists = () =>
      wrapper.findAll(`input[aria-label^="${i18n.global.t('tagging.fields.artist')}: "]`)
    expect(artists()).toHaveLength(0)
    await wrapper
      .findAll('button')
      .find((b) => b.text() === i18n.global.t('tagging.artistPerSong'))!
      .trigger('click')
    expect(artists()).toHaveLength(2)
    await artists()[0]!.setValue('Guest')
    expect(wrapper.emitted('update:songs')!.at(-1)![0]).toMatchObject({ a: { artist: ['Guest'] } })

    const own = mountIt()
    await own.setProps({
      files: [
        file('a', { artist: ['One'], albumartist: ['Various Artists'] }),
        file('b', { artist: ['Two'], albumartist: ['Various Artists'] }),
      ],
    })
    expect(
      own.findAll('input[aria-label^="' + i18n.global.t('tagging.fields.artist') + ': "]'),
    ).toHaveLength(2)
  })

  it('sets a differing value for all songs, and takes it back when emptied', async () => {
    const wrapper = mountIt()
    const input = field(wrapper, 'date').find('input')
    await input.setValue('2001')
    expect(wrapper.props('album')).toEqual({ date: ['2001'] })
    await input.setValue('')
    expect(wrapper.props('album')).toEqual({})
  })

  it('removes a differing value everywhere only through its button', async () => {
    const wrapper = mountIt()
    await field(wrapper, 'date').find('button').trigger('click')
    expect(wrapper.props('album')).toEqual({ date: [] })
    await field(wrapper, 'date').find('button').trigger('click')
    expect(wrapper.props('album')).toEqual({})
  })

  it('removes a shared value by emptying it', async () => {
    const wrapper = mountIt()
    await field(wrapper, 'album').find('input').setValue('')
    expect(wrapper.props('album')).toEqual({ album: [] })
  })

  it('shows the artists a new album artist stands for', async () => {
    const wrapper = mountIt()
    await field(wrapper, 'albumartist').find('input').setValue('New feat. Guest')
    expect(field(wrapper, 'albumartists').props('values')).toEqual(['New', 'Guest'])
  })
})
