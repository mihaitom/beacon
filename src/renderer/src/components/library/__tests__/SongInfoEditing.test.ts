// The song sheet's pencil: a form in place of the rows, a look at what
// changes, and nothing typed lost by closing.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import TagField from '@/components/tagging/TagField.vue'
import TagSongEditor from '@/components/tagging/TagSongEditor.vue'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import { previewTags, readTags, type TagFile } from '@/services/connect/tagging'
import type { SubsonicClient } from '@/services/subsonic/client'
import { makeSong } from '@/stores/__tests__/fixtures'
import { useAuthStore } from '@/stores/auth'
import { useLibraryStore } from '@/stores/library'
import { useTaggingStore } from '@/stores/tagging'
import SongInfoDialog from '../SongInfoDialog.vue'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  readTags: vi.fn(),
  previewTags: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t
const ID = '0b7a9f2e-1c4d-4e5f-8a6b-7c8d9e0f1a2b'

const FILE = {
  id: 's1',
  albumId: 'al',
  path: 'A/one.flac',
  revision: 'rev',
  fields: { title: ['One'], artist: ['Old'], artists: ['Old'], mb_artist: [ID] },
  hasCover: true,
  locked: '',
} as unknown as TagFile

const push = vi.fn()
let wrapper: VueWrapper
let save: ReturnType<typeof vi.fn>
let getSongDetails: ReturnType<typeof vi.fn>

async function open(): Promise<void> {
  emitter.emit('showSongInfo', makeSong('s1'))
  await flushPromises()
}

const pencil = () => document.querySelector<HTMLElement>(`button[title="${t('tagging.menu')}"]`)

async function edit(): Promise<void> {
  await open()
  pencil()!.click()
  await flushPromises()
}

async function click(text: string): Promise<void> {
  const found = [...document.querySelectorAll<HTMLButtonElement>('button')]
    .filter((b) => b.textContent?.trim() === text)
    .at(-1)
  if (!found) throw new Error(`no button "${text}"`)
  found.click()
  await flushPromises()
}

async function type(field: string, value: string): Promise<void> {
  await wrapper
    .findAllComponents(TagField)
    .find((f) => f.props('field') === field)!
    .find('input')
    .setValue(value)
}

const isOpen = () => wrapper.findComponent({ name: 'VDialog' }).props('modelValue')
const editor = () => wrapper.findComponent(TagSongEditor)

beforeEach(() => {
  setActivePinia(createPinia())
  push.mockReset()
  useAuthStore().$patch({ isAdmin: true, health: { session_library_beside: true } as never })
  getSongDetails = vi.fn().mockResolvedValue({ id: 's1', title: 'One', suffix: 'flac' })
  vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
    getSongDetails,
    coverArtUrl: () => '',
  } as unknown as SubsonicClient)
  vi.mocked(readTags).mockReset().mockResolvedValue([FILE])
  vi.mocked(previewTags).mockReset().mockResolvedValue({ files: 1, warnings: [], fitted: [] })
  save = vi.fn().mockResolvedValue({ id: 'c', state: 'done' })
  useTaggingStore().save = save as never
  wrapper = mount(SongInfoDialog, {
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n],
      stubs: { CoverArt: true, RouterLink: true },
      mocks: { $router: { push } },
    },
  })
})

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
  emitter.all.clear()
  vi.restoreAllMocks()
})

describe('editing in the song sheet', () => {
  it('is offered only to who may', async () => {
    await open()
    expect(pencil()).not.toBeNull()
    useAuthStore().isAdmin = false
    await open()
    expect(pencil()).toBeNull()
  })

  // The library reads the list and the ids before the printed name.
  it('shows what a new artist takes along before it writes it', async () => {
    await edit()
    await type('artist', 'New feat. Guest')
    // The ids are folded away, and shown because they go.
    const was = (field: string) =>
      wrapper
        .findAllComponents(TagField)
        .find((f) => f.props('field') === field)
        ?.props('before')
    expect([was('artist'), was('artists'), was('mb_artist')]).toEqual(['Old', 'Old', ID])
    expect(was('title')).toBeNull()
    expect(was('mb_release')).toBeUndefined()
    await click(t('common.save'))
    expect(save.mock.calls[0]![0].changes).toEqual([
      {
        id: 's1',
        revision: 'rev',
        fields: { artist: ['New feat. Guest'], artists: ['New', 'Guest'], mb_artist: [] },
        loose: ['artists', 'mb_artist'],
      },
    ])
    expect(editor().exists()).toBe(false)
    expect(isOpen()).toBe(true)
  })

  it('asks before closing over something typed', async () => {
    await edit()
    await type('title', 'Two')
    const close = document.querySelector<HTMLElement>(`button[title="${t('common.close')}"]`)!
    close.click()
    await flushPromises()
    await click(t('tagging.discard.cancel'))
    expect(isOpen()).toBe(true)
    close.click()
    await flushPromises()
    await click(t('tagging.discard.confirm'))
    expect(isOpen()).toBe(false)
  })

  it('keeps what was typed when the file has to be read again', async () => {
    save.mockRejectedValueOnce(new ConnectApiError('x', { detail: 'changed' }))
    await edit()
    await type('title', 'Two')
    await click(t('common.save'))
    vi.mocked(readTags).mockResolvedValue([{ ...FILE, revision: 'rev-2' }])
    await click(t('tagging.readAgain'))
    await click(t('common.save'))
    expect(save.mock.calls[1]![0].changes).toEqual([
      { id: 's1', revision: 'rev-2', fields: { title: ['Two'] }, loose: [] },
    ])
  })

  // Reading and editing are one list: nothing of it goes when it is edited.
  it('keeps what was typed when nobody knows what became of the save', async () => {
    save.mockResolvedValue(null)
    await edit()
    await type('title', 'Two')
    await click(t('common.save'))
    expect(document.body.textContent).toContain(t('tagging.lostTrack'))
    expect(editor().exists()).toBe(true)
    await click(t('tagging.readAgain'))
    expect(document.querySelector<HTMLInputElement>('.tag-song__form input')!.value).toBe('Two')
  })

  it('keeps every row in its order, those that are no tag to be read', async () => {
    getSongDetails.mockResolvedValue({
      id: 's1',
      title: 'One',
      artist: 'Old',
      album: 'Record',
      track: 3,
      bpm: 90,
      comment: 'Hello',
      suffix: 'flac',
      playCount: 4,
      musicBrainzId: ID,
    })
    const rows = () => [...document.querySelectorAll('.info-rows dt')].map((e) => e.textContent)
    await open()
    const before = rows()
    pencil()!.click()
    await flushPromises()
    expect(rows().filter((label) => before.includes(label))).toEqual(before)
    const shown = wrapper.findAllComponents(TagField).map((f) => f.props('field'))
    expect(shown).toEqual(expect.arrayContaining(['comment', 'mb_recording']))
    expect(shown).not.toContain('mb_release')
    expect(editor().text()).toContain('FLAC')
    await click(t('tagging.moreFields'))
    expect(wrapper.findAllComponents(TagField).map((f) => f.props('field'))).toContain('mb_release')
  })

  it('does not write on Enter', async () => {
    await edit()
    await type('title', 'Two')
    await editor().find('form').trigger('submit')
    await flushPromises()
    expect(save).not.toHaveBeenCalled()
  })

  it('names the song as typed, and as it is once that is dropped', async () => {
    const title = () => document.querySelector('.song-info__title')!.textContent
    await edit()
    await type('title', 'Two')
    expect(title()).toBe('Two')
    await click(t('common.cancel'))
    await click(t('tagging.discard.confirm'))
    expect(title()).toBe('One')
  })

  it('leads to the whole album, asking first about what was typed', async () => {
    await edit()
    await type('title', 'Two')
    await click(t('tagging.wholeAlbum'))
    await click(t('tagging.discard.cancel'))
    expect(push).not.toHaveBeenCalled()
    await click(t('tagging.wholeAlbum'))
    await click(t('tagging.discard.confirm'))
    expect(push).toHaveBeenCalledWith({ name: 'tag-album', params: { id: 'al' } })
    expect(isOpen()).toBe(false)
  })

  it('says why a file cannot be written', async () => {
    vi.mocked(readTags).mockResolvedValue([{ ...FILE, locked: 'read_only' }])
    await edit()
    expect(editor().text()).toContain(t('tagging.locked.read_only'))
    expect(editor().find('input').element.disabled).toBe(true)
  })

  it('shows the new values once tags changed', async () => {
    await open()
    getSongDetails.mockResolvedValue({ id: 's1', title: 'Renamed', suffix: 'flac' })
    emitter.emit('tagsChanged', { songs: ['s1'], albums: [] })
    await flushPromises()
    expect(document.body.textContent).toContain('Renamed')
  })
})
