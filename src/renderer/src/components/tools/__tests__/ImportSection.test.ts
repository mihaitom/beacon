// What waits in the import folder, by what there is to do about it, and
// adding it from there.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import type { ImportAlbum, ImportFolder, ImportTaken } from '@/services/connect/importing'
import type { OwnLibrary } from '@/services/connect/ownLibrary'
import { useImportingStore } from '@/stores/importing'
import ImportSection from '../ImportSection.vue'

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t

function album(id: string, change: Partial<ImportAlbum> = {}): ImportAlbum {
  return {
    id,
    revision: `rev-${id}`,
    folder: id,
    name: `Album ${id}`,
    artist: 'Band',
    year: 2001,
    songs: 10,
    size: 1000,
    duration: 100,
    formats: ['FLAC'],
    state: 'ready',
    done: 0,
    total: 0,
    error: '',
    detail: '',
    there: {},
    better: {},
    unreadable: 0,
    matching: 'found',
    match: {
      release: { id: `r-${id}` },
      clear: true,
      doubts: [],
    } as unknown as ImportAlbum['match'],
    ...change,
  }
}

let wrapper: VueWrapper
let take: ReturnType<typeof vi.fn>

async function show(change: Partial<ImportFolder> | null, libraries = [1]): Promise<void> {
  const store = useImportingStore()
  store.folder = change && {
    state: 'ok',
    removes: true,
    kept: 0,
    albums: [],
    taken: [],
    ...change,
  }
  store.libraries = libraries.map((id) => ({ id, name: `Library ${id}` })) as OwnLibrary[]
  store.loadLibraries = vi.fn()
  take = vi.fn().mockResolvedValue([])
  store.take = take as unknown as typeof store.take
  wrapper = mount(ImportSection, {
    global: { plugins: [vuetify, i18n], stubs: { RouterLink: RouterLinkStub } },
  })
  await flushPromises()
}

const button = (text: string) => wrapper.findAll('button').find((b) => b.text() === text)

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => wrapper.unmount())

describe('adding', () => {
  it('sends a clear match with what the library found', async () => {
    await show({ albums: [album('a')] })
    await button(t('importing.add'))!.trigger('click')
    expect(take).toHaveBeenCalledWith([
      expect.objectContaining({
        id: 'a',
        revision: 'rev-a',
        library: 1,
        matched: true,
        files: null,
        changes: [],
      }),
    ])
  })

  it('sends an album as it is without the match', async () => {
    await show({ albums: [album('a', { matching: 'none', match: null })] })
    // Unmatched, there is nothing to add it as but itself.
    expect(button(t('importing.add'))).toBeUndefined()
    await button(t('importing.asItIs'))!.trigger('click')
    expect(take.mock.calls[0]![0]).toMatchObject([{ id: 'a', matched: false }])
  })

  it('adds all clear ones at once, but none the library has whole', async () => {
    await show({
      albums: [
        album('a'),
        album('b'),
        album('c', { there: { 1: 10 } }),
        album('d', {
          match: {
            ...album('d').match!,
            clear: false,
            doubts: [{ kind: 'missing', have: 7, of: 12 }],
          },
        }),
      ],
    })
    await button(t('importing.addAll', { n: '2' }, 2))!.trigger('click')
    expect(take.mock.calls[0]![0].map(({ id }: { id: string }) => id)).toEqual(['a', 'b'])
  })

  it('counts what is there for the library chosen', async () => {
    await show({ albums: [album('a', { there: { 1: 10 } })] }, [1, 2])
    expect(wrapper.text()).toContain(t('importing.allThere'))
    expect(button(t('importing.add'))).toBeUndefined()
    useImportingStore().chooseLibrary(2)
    await flushPromises()
    expect(wrapper.text()).not.toContain(t('importing.allThere'))
    expect(button(t('importing.add'))).toBeDefined()
  })

  it('says at the album why it was refused', async () => {
    await show({ albums: [album('a')] })
    take.mockResolvedValue([{ id: 'a', error: 'no_space', detail: '' }])
    await button(t('importing.add'))!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(t('importing.refused.no_space'))
  })

  it('says that nothing could be sent, and lets it be tried again', async () => {
    await show({ albums: [album('a')] })
    take.mockRejectedValue(new Error('gone'))
    await button(t('importing.add'))!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('gone')
    expect(button(t('importing.add'))!.attributes('disabled')).toBeUndefined()
  })
})

describe('what is shown', () => {
  it('names the doubts about a match', async () => {
    const match = { ...album('a').match!, clear: false }
    await show({
      albums: [album('a', { match: { ...match, doubts: [{ kind: 'missing', have: 7, of: 12 }] } })],
    })
    expect(wrapper.text()).toContain(t('importing.doubt.missing', { have: '7', of: '12' }))
  })

  it('offers nothing for albums that still arrive or are being added', async () => {
    await show({
      albums: [
        album('a', { state: 'arriving' }),
        album('b', { state: 'taking', done: 1, total: 9 }),
      ],
    })
    expect(wrapper.findAll('ul button')).toHaveLength(0)
    expect(wrapper.findAllComponents(RouterLinkStub)).toHaveLength(0)
  })

  it('says why an album failed, which can be added again', async () => {
    await show({ albums: [album('a', { state: 'failed', error: 'no_space' })] })
    expect(wrapper.text()).toContain(t('importing.refused.no_space'))
    expect(button(t('importing.add'))).toBeDefined()
  })

  it('leads to an album added once the library has read it', async () => {
    const entry = { name: 'New', artist: '', library: 'Music', songs: 1, left: 0, at: 1 }
    await show({
      taken: [
        { ...entry, id: 'a', albumId: 'al' },
        { ...entry, id: 'b', albumId: '' },
      ] as ImportTaken[],
    })
    const links = wrapper.findAllComponents(RouterLinkStub)
    expect(links.map((link) => link.props('to'))).toEqual([
      { name: 'album-detail', params: { id: 'al' } },
    ])
  })

  it.each(['overlap', 'unreachable'] as const)('says what to do about %s', async (state) => {
    await show({ state })
    expect(wrapper.text()).toContain(t(`importing.${state}.text`))
    expect(wrapper.text()).not.toContain(t('importing.empty.title'))
  })

  it('says that an empty folder is empty', async () => {
    await show({})
    expect(wrapper.text()).toContain(t('importing.empty.title'))
  })
})
