// An album in the import folder on the bench: opened as the edition found
// before, without the songs the library has, and then handed over.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createWebHashHistory, RouterView, type Router } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import {
  getImportAlbum,
  ImportRefused,
  type ImportAlbum,
  type ImportFile,
  type ImportThere,
} from '@/services/connect/importing'
import type { OwnLibrary } from '@/services/connect/ownLibrary'
import {
  fetchReleaseCover,
  loadRelease,
  type ReleaseCandidate,
  type ReleaseMatch,
} from '@/services/connect/tagging'
import { useAuthStore } from '@/stores/auth'
import { useImportingStore } from '@/stores/importing'
import TagReview from '@/components/tagging/TagReview.vue'
import ImportAlbumView from '../ImportAlbumView.vue'

vi.mock('@/services/connect/importing', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/importing')>()),
  getImportAlbum: vi.fn(),
}))
vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  loadRelease: vi.fn(),
  fetchReleaseCover: vi.fn(),
  fetchEditionCover: vi.fn().mockResolvedValue(''),
  matchReleases: vi.fn().mockResolvedValue([]),
  fitRelease: vi.fn(),
  getAcoustId: vi.fn().mockResolvedValue({ state: 'unavailable' }),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t
const release = {
  id: 'r1',
  releaseGroup: 'g1',
  title: 'Album',
  artist: 'Band',
  countries: [],
  types: [],
}

function file(id: string, change: Partial<ImportFile> = {}): ImportFile {
  return {
    id,
    albumId: 'im',
    path: `New/${id}.flac`,
    library: '',
    libraryId: 0,
    revision: `rev-${id}`,
    duration: 200,
    fields: { album: ['Album'], title: [id] },
    hasCover: true,
    locked: '',
    format: 'FLAC',
    bitrate: 900,
    there: [],
    ...change,
  }
}

function there(change: Partial<ImportThere> = {}): ImportThere {
  return {
    library: 1,
    id: 'old',
    path: 'Band/a.flac',
    format: 'MP3',
    bitrate: 320,
    duration: 200,
    quality: 'same',
    otherCut: false,
    damaged: false,
    unheard: false,
    checking: false,
    ...change,
  }
}

function answer(
  files: ImportFile[],
  change: Partial<ImportAlbum> = {},
  found: ReleaseCandidate | null = null,
): void {
  const album = { id: 'im', revision: 'rev', name: 'Album', state: 'ready', match: null, ...change }
  vi.mocked(getImportAlbum).mockResolvedValue({
    album: album as ImportAlbum,
    release: found,
    files,
    beside: [],
  })
}

let wrapper: VueWrapper
let router: Router
let take: ReturnType<typeof vi.fn>

async function open(): Promise<void> {
  await router.push('/tools/import')
  await router.push('/tools/import/im')
  await flushPromises()
}

function button(text: string): HTMLButtonElement | undefined {
  return [...document.querySelectorAll<HTMLButtonElement>('button')]
    .filter((b) => b.textContent?.trim() === text)
    .at(-1)
}

async function click(text: string): Promise<void> {
  const found = button(text)
  if (!found) throw new Error(`no button "${text}"`)
  found.click()
  await flushPromises()
}

async function toReview(): Promise<void> {
  await open()
  await click(t('tagging.byHand'))
  await click(t('tagging.review'))
}

const sent = () => take.mock.calls[0]![0][0]
const path = () => router.currentRoute.value.path

beforeEach(() => {
  localStorage.clear()
  setActivePinia(createPinia())
  const auth = useAuthStore()
  auth.isAdmin = true
  auth.health = { session_library_beside: true } as typeof auth.health
  const store = useImportingStore()
  store.watch = vi.fn()
  store.unwatch = vi.fn()
  store.loadLibraries = vi.fn()
  store.libraries = [
    { id: 1, name: 'One' },
    { id: 2, name: 'Two' },
  ] as OwnLibrary[]
  take = vi.fn().mockResolvedValue([])
  store.take = take as unknown as typeof store.take
  vi.mocked(loadRelease).mockReset()
  vi.mocked(fetchReleaseCover)
    .mockReset()
    .mockResolvedValue(null as never)
  router = createRouter({
    history: createWebHashHistory(),
    routes: [
      { path: '/', component: { template: '<p />' } },
      { path: '/tools/:tool?', name: 'tools', component: { template: '<p />' } },
      { path: '/tools/import/:id', name: 'import-album', component: ImportAlbumView },
    ],
  })
  wrapper = mount(RouterView, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n, router] },
  })
})

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

describe('adding an album', () => {
  it('takes it unchanged, and gives way to the list', async () => {
    answer([file('a'), file('b')])
    await toReview()
    await click(t('importing.add'))
    expect(sent()).toMatchObject({
      id: 'im',
      revision: 'rev',
      library: 1,
      matched: false,
      files: ['a', 'b'],
      changes: [],
      cover: '',
    })
    await vi.waitFor(() => expect(path()).toBe('/tools/import'))
  })

  it('opens the edition found before, and sends its values', async () => {
    answer([file('a')], {}, release as unknown as ReleaseCandidate)
    vi.mocked(loadRelease).mockResolvedValue({
      release,
      tracks: [{ id: 't1', disc: 1, position: 1, number: '1', title: 'One', length: 200 }],
      pairs: { a: { track: 't1', confidence: 'high', notes: [], fit: 'fits' } },
      fields: { a: { title: ['One'] } },
    } as unknown as ReleaseMatch)
    await open()
    expect(loadRelease).toHaveBeenCalledWith(expect.objectContaining({ release: 'r1' }))
    await click(t('importing.add'))
    expect(sent().changes).toMatchObject([
      { id: 'a', revision: 'rev-a', fields: { title: ['One'] } },
    ])
  })

  it('leaves out what the library has, unless it is ticked', async () => {
    answer([file('a', { there: [there()] }), file('b')])
    await toReview()
    expect(document.body.textContent).toContain(t('importing.bench.there'))
    const review = wrapper.findComponent(TagReview)
    expect(review.props('leftOut')).toEqual(['a'])
    const tick = document.querySelector<HTMLInputElement>(
      `input[aria-label="${t('importing.bench.include', { title: 'a' })}"]`,
    )!
    tick.click()
    await flushPromises()
    await click(t('importing.add'))
    expect(sent().files).toEqual(['a', 'b'])
  })

  it('looks anew at what is there when another library is chosen', async () => {
    answer([file('a', { there: [there()] }), file('b')])
    await toReview()
    useImportingStore().chooseLibrary(2)
    await flushPromises()
    await click(t('importing.add'))
    expect(sent()).toMatchObject({ library: 2, files: ['a', 'b'] })
  })

  describe('going to another library', () => {
    const opened = () =>
      vi.mocked(loadRelease).mock.calls.map(([{ release, library }]) => [release, library])
    const editions = async () => {
      vi.mocked(loadRelease).mockImplementation(
        async ({ release: id }) =>
          ({ release: { ...release, id }, tracks: [], pairs: {}, fields: {} }) as never,
      )
      answer([file('a')], {}, release as unknown as ReleaseCandidate)
      await open()
      answer([file('a')], {}, { ...release, id: 'r2' } as unknown as ReleaseCandidate)
    }

    it('opens the edition that one has', async () => {
      await editions()
      useImportingStore().chooseLibrary(2)
      await flushPromises()
      expect(getImportAlbum).toHaveBeenLastCalledWith('im', 2)
      expect(opened()).toEqual([
        ['r1', 1],
        ['r2', 2],
      ])
    })

    it('adds nothing until that is known, and stays with the library before without', async () => {
      await editions()
      const toast = vi.fn()
      emitter.on('toast', toast)
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      let fail!: (error: Error) => void
      vi.mocked(getImportAlbum).mockReturnValue(new Promise((_, reject) => (fail = reject)))
      useImportingStore().chooseLibrary(2)
      await flushPromises()
      const add = () => button(t('importing.add'))!
      expect(add().disabled).toBe(true)
      fail(new Error('away'))
      await flushPromises()
      emitter.off('toast', toast)
      expect(toast).toHaveBeenCalledOnce()
      expect(useImportingStore().libraryId).toBe(1)
      expect(add().disabled).toBe(false)
      add().click()
      await flushPromises()
      expect(sent().library).toBe(1)
      expect(opened()).toEqual([['r1', 1]])
    })

    it('leaves the edition somebody picked', async () => {
      await editions()
      const bench = wrapper.findComponent({ name: 'TagBench' })
      await (bench.vm as unknown as { pick(r: object, s: object): Promise<void> }).pick(
        { id: 'mine' },
        {},
      )
      useImportingStore().chooseLibrary(2)
      await flushPromises()
      // Only which of its songs are there is asked for anew.
      expect(opened().at(-1)).toEqual(['mine', 2])
    })
  })

  it('has nothing to add when every song is there or unreadable', async () => {
    answer([file('a', { there: [there()] }), file('b', { locked: 'unreadable' })])
    await toReview()
    expect(button(t('importing.add'))!.disabled).toBe(true)
  })

  it('stays and says why when it is refused', async () => {
    answer([file('a')])
    take.mockResolvedValue([{ id: 'im', error: 'changed', detail: '' }])
    await toReview()
    await click(t('importing.add'))
    expect(path()).toBe('/tools/import/im')
    expect(document.body.textContent).toContain(t('importing.refused.changed'))
    // Read anew, it can be tried again.
    answer([file('a')], { revision: 'rev2' })
    await click(t('tagging.readAgain'))
    await click(t('importing.add'))
    expect(take.mock.calls[1]![0][0].revision).toBe('rev2')
  })
})

describe('replacing what the library has', () => {
  const replaceAll = (n: number) => t('importing.bench.replaceAll', { n }, n)

  function tickReplace(): HTMLInputElement {
    return document.querySelector<HTMLInputElement>('.import-there__replace input')!
  }

  it('suggests better files and damaged ones, not another cut', async () => {
    answer([
      file('a', { there: [there({ id: 'old-a', quality: 'better' })] }),
      file('b', { there: [there({ id: 'old-b', damaged: true, quality: 'worse' })] }),
      file('c', { there: [there({ quality: 'better', otherCut: true })] }),
      file('d', { there: [there()] }),
      file('e'),
    ])
    await toReview()
    await click(replaceAll(2))
    await click(t('importing.add'))
    expect(sent()).toMatchObject({ files: ['a', 'b', 'e'], replace: { a: 'old-a', b: 'old-b' } })
  })

  it('says in the list which songs are there, and what becomes of them', async () => {
    answer([
      file('a', { there: [there({ id: 'old-a', quality: 'better' })] }),
      file('b', { there: [there({ id: 'old-b', damaged: true })] }),
      file('c', { there: [there({ id: 'old-c' })] }),
      file('d'),
    ])
    await toReview()
    const rows = () => wrapper.findAll('[role="listitem"]').map((row) => row.text())
    const [better, damaged, same, fresh] = rows()
    expect(better).toContain(t('importing.bench.quality.better'))
    expect(damaged).toContain(t('importing.bench.damaged'))
    expect(same).toContain(t('importing.bench.there'))
    expect(fresh).not.toContain(t('importing.bench.there'))
    await click(replaceAll(2))
    expect(rows()[0]).toContain(t('importing.bench.replace'))
  })

  it('replaces nothing by itself', async () => {
    answer([file('a', { there: [there({ quality: 'better' })] }), file('b')])
    await toReview()
    await click(t('importing.add'))
    expect(sent()).toMatchObject({ files: ['b'], replace: {} })
  })

  it('a song left out again replaces nothing either', async () => {
    answer([file('a', { there: [there()] }), file('b')])
    await toReview()
    tickReplace().click()
    await flushPromises()
    document
      .querySelector<HTMLInputElement>(
        `input[aria-label="${t('importing.bench.include', { title: 'a' })}"]`,
      )!
      .click()
    await flushPromises()
    await click(t('importing.add'))
    expect(sent()).toMatchObject({ files: ['b'], replace: {} })
  })

  it('waits for what is still listened to, and keeps the ticks', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    try {
      const other = file('b', { there: [there({ path: 'Band/b.mp3' })] })
      answer([file('a', { there: [there({ checking: true })] }), other])
      await toReview()
      expect(document.body.textContent).toContain(t('importing.bench.listening'))
      const rows = wrapper.findAll('[data-list-row]')
      await rows[1]!.trigger('click')
      tickReplace().click()
      await flushPromises()
      await rows[0]!.trigger('click')
      answer([file('a', { there: [there({ damaged: true })] }), other])
      await vi.advanceTimersByTimeAsync(3000)
      expect(document.body.textContent).toContain(t('importing.bench.damaged'))
      const calls = vi.mocked(getImportAlbum).mock.calls.length
      await vi.advanceTimersByTimeAsync(10_000)
      expect(vi.mocked(getImportAlbum).mock.calls).toHaveLength(calls)
    } finally {
      vi.useRealTimers()
    }
    await click(t('importing.add'))
    expect(sent()).toMatchObject({ files: ['b'], replace: { b: 'old' } })
  })

  it('goes on asking after an answer that did not come', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    try {
      answer([file('a', { there: [there({ checking: true })] }), file('b')])
      await toReview()
      vi.mocked(getImportAlbum).mockRejectedValueOnce(new Error('away'))
      await vi.advanceTimersByTimeAsync(3000)
      answer([file('a', { there: [there({ damaged: true })] }), file('b')])
      await vi.advanceTimersByTimeAsync(3000)
      expect(document.body.textContent).toContain(t('importing.bench.damaged'))
      // An album that is gone is not asked about for good.
      answer([file('a', { there: [there({ checking: true })] }), file('b')])
      await open()
      vi.mocked(getImportAlbum).mockRejectedValue(new ImportRefused('not_found'))
      await vi.advanceTimersByTimeAsync(3000)
      const calls = vi.mocked(getImportAlbum).mock.calls.length
      await vi.advanceTimersByTimeAsync(10_000)
      expect(vi.mocked(getImportAlbum).mock.calls).toHaveLength(calls)
    } finally {
      vi.useRealTimers()
    }
  })

  it('keeps what was decided when the files are read again', async () => {
    const had = file('a', { there: [there()] })
    answer([had, file('b')])
    await toReview()
    tickReplace().click()
    await flushPromises()
    const view = wrapper.findComponent(ImportAlbumView).vm as unknown as {
      read(): Promise<unknown>
    }
    await view.read()
    await click(t('importing.add'))
    expect(sent()).toMatchObject({ files: ['a', 'b'], replace: { a: 'old' } })
  })

  it('decides anew about a song that is another one by now', async () => {
    answer([file('a', { there: [there()] }), file('b')])
    await toReview()
    tickReplace().click()
    await flushPromises()
    answer([file('a', { revision: 'other', there: [there()] }), file('b')])
    const view = wrapper.findComponent(ImportAlbumView).vm as unknown as {
      read(): Promise<unknown>
    }
    await view.read()
    await click(t('importing.add'))
    expect(sent()).toMatchObject({ files: ['b'], replace: {} })
  })

  it('forgets a tick when another song is shown there', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    try {
      const other = file('b', { there: [there({ checking: true })] })
      answer([file('a', { there: [there()] }), other])
      await toReview()
      tickReplace().click()
      await flushPromises()
      answer([file('a', { there: [there({ id: 'another' })] }), file('b')])
      await vi.advanceTimersByTimeAsync(3000)
    } finally {
      vi.useRealTimers()
    }
    await click(t('importing.add'))
    expect(sent().replace).toEqual({})
  })

  it('offers no replacing of a song no scan has read yet', async () => {
    answer([file('a', { there: [there({ id: '', quality: 'better' })] }), file('b')])
    await toReview()
    expect(tickReplace()).toBeNull()
    expect(button(replaceAll(1))).toBeUndefined()
  })

  it('takes in a song that turns out to be another one', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    try {
      answer([file('a', { there: [there({ checking: true, otherCut: true })] }), file('b')])
      await toReview()
      answer([file('a'), file('b')])
      await vi.advanceTimersByTimeAsync(3000)
    } finally {
      vi.useRealTimers()
    }
    await click(t('importing.add'))
    expect(sent().files).toEqual(['a', 'b'])
  })
})

it.each([
  ['arriving', 'arriving'],
  ['taking', 'busy'],
] as const)('does not open an album that is %s', async (state, key) => {
  answer([file('a')], { state })
  await open()
  expect(document.body.textContent).toContain(t(`importing.refused.${key}`))
  expect(button(t('tagging.byHand'))).toBeUndefined()
})

describe('parts of one album', () => {
  const akin = [{ id: 'other', name: 'Other', folder: 'New/CD2' }]
  const store = () => useImportingStore()
  const compareAnd = async (what: 'join' | 'apart') => {
    await click(t('importing.parts.compare'))
    await click(t(`importing.parts.${what}`))
  }

  it('are joined, and the page goes on as that of the new album', async () => {
    answer([file('a')], { akin })
    await open()
    store().join = vi.fn().mockImplementation(async () => {
      answer([file('a'), file('b')], {
        id: 'both',
        revision: 'rev2',
        folders: ['New/CD1', 'New/CD2'],
      })
      return 'both'
    })
    await compareAnd('join')
    expect(store().join).toHaveBeenCalledWith(['im', 'other'])
    expect(path()).toBe('/tools/import/both')
    expect(getImportAlbum).toHaveBeenLastCalledWith('both', 1)
    expect(document.body.textContent).toContain('New/CD2')
    expect(button(t('importing.parts.join'))).toBeUndefined()
    // It can be taken apart again from there.
    store().split = vi.fn().mockResolvedValue(undefined)
    await click(t('importing.parts.split'))
    await click(t('importing.parts.split'))
    expect(store().split).toHaveBeenCalledWith('both')
    await vi.waitFor(() => expect(path()).toBe('/tools/import'))
  })

  it('stay apart, with the reason, when that is refused', async () => {
    answer([file('a')], { akin })
    await open()
    store().join = vi.fn().mockRejectedValue(new ImportRefused('overlap'))
    await compareAnd('join')
    expect(path()).toBe('/tools/import/im')
    expect(document.body.textContent).toContain(t('importing.refused.overlap'))
    expect(button(t('importing.parts.join'))!.disabled).toBe(false)
  })

  it('are not joined over what was typed, unless that may go', async () => {
    answer([file('a')], { akin })
    await open()
    store().join = vi.fn().mockResolvedValue('both')
    await click(t('tagging.byHand'))
    const input = document.querySelector<HTMLInputElement>(
      `input[aria-label^="${t('tagging.fields.title')}"]`,
    )!
    input.value = 'Typed'
    input.dispatchEvent(new Event('input'))
    await flushPromises()
    await compareAnd('join')
    await click(t('tagging.discard.cancel'))
    expect(store().join).not.toHaveBeenCalled()
    await click(t('importing.parts.join'))
    await click(t('tagging.discard.confirm'))
    expect(path()).toBe('/tools/import/both')
  })

  it('are kept apart once that is confirmed, and the page stays', async () => {
    answer([file('a')], { akin })
    await open()
    store().keepApart = vi.fn().mockResolvedValue(undefined)
    await compareAnd('apart')
    expect(store().keepApart).not.toHaveBeenCalled()
    const confirm = [...document.querySelectorAll('button')].filter(
      (b) => b.textContent?.trim() === t('importing.parts.apart'),
    )
    confirm.at(-1)!.click()
    await flushPromises()
    expect(store().keepApart).toHaveBeenCalledWith(['im', 'other'])
    expect(path()).toBe('/tools/import/im')
    expect(button(t('importing.parts.compare'))).toBeUndefined()
  })

  it('leads nowhere once the page was left', async () => {
    answer([file('a')], { akin })
    await open()
    let done!: (id: string) => void
    store().join = vi.fn().mockReturnValue(new Promise((resolve) => (done = resolve)))
    await compareAnd('join')
    await router.push('/tools/import')
    done('both')
    await flushPromises()
    expect(path()).toBe('/tools/import')
  })
})
