// The tools page's tag changes: what each did, and taking it back.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import { ConnectApiError } from '@/services/connect/http'
import {
  describeTagRefusal,
  followTagChange,
  getTagChange,
  getTagChangeFiles,
  listTagChanges,
  type TagChangedFile,
  type TagChangeSummary,
} from '@/services/connect/tagging'
import type { BulkRun } from '@/services/connect/tagBulk'
import { useTagBulkStore } from '@/stores/tagBulk'
import { useTaggingStore } from '@/stores/tagging'
import TagHistorySection from '../TagHistorySection.vue'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  listTagChanges: vi.fn(),
  getTagChange: vi.fn(),
  getTagChangeFiles: vi.fn(),
  followTagChange: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t

function change(id: string, more: Partial<TagChangeSummary> = {}): TagChangeSummary {
  return {
    id,
    name: `Album ${id}`,
    kind: 'save',
    createdAt: 1_700_000_000,
    state: 'done',
    done: 1,
    total: 1,
    undoable: true,
    undone: false,
    ...more,
  }
}

const list = (changes: TagChangeSummary[], total = changes.length) => ({
  total,
  keptDays: 30,
  changes,
})

let wrapper: VueWrapper

function opens(files: TagChangedFile[], more: Partial<TagChangeSummary> = {}): void {
  vi.mocked(getTagChange).mockResolvedValue({
    ...change('a', { total: files.length, ...more }),
    skipped: 0,
    listed: files.length,
  })
  vi.mocked(getTagChangeFiles).mockImplementation(async (_id, offset, limit) =>
    files.slice(offset, offset + limit),
  )
}
let undo: ReturnType<typeof vi.fn>

async function mountIt() {
  wrapper = mount(TagHistorySection, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n] },
  })
  await flushPromises()
}

function buttons(text: string): HTMLButtonElement[] {
  return [...document.querySelectorAll<HTMLButtonElement>('button')].filter((b) =>
    b.textContent?.includes(text),
  )
}

async function click(text: string): Promise<void> {
  buttons(text).at(-1)!.click()
  await flushPromises()
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(listTagChanges)
    .mockReset()
    .mockResolvedValue(list([change('a')]))
  vi.mocked(getTagChange).mockReset()
  vi.mocked(followTagChange).mockReset().mockResolvedValue(null)
  undo = vi.fn().mockResolvedValue(null)
  useTaggingStore().undo = undo as never
})

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

describe('TagHistorySection', () => {
  it('shows what an opened change did to each file, and what it skipped', async () => {
    const fields = [{ name: 'MOOD', before: ['Sad'], after: ['Glad'] }]
    opens(
      [
        { path: 'A/1.flac', title: 'One', fields, cover: false, skipped: ['title'] },
        { path: 'A/2.flac', title: 'Two', fields: [], cover: false, skipped: ['song'] },
      ],
      { kind: 'undo' },
    )
    await mountIt()
    await click('Album a')
    const text = document.body.textContent!
    for (const part of ['A/1.flac', 'MOOD', 'Sad', 'Glad']) expect(text).toContain(part)
    expect(text).toContain(t('tools.tags.skipped', { fields: t('tagging.fields.title') }))
    expect(text).toContain(t('tools.tags.skippedSong'))
    await click('Album a')
    expect(document.body.textContent).not.toContain('A/1.flac')
  })

  it('says why a save left a file out', async () => {
    opens([
      {
        path: 'A/1.flac',
        title: 'One',
        fields: [],
        cover: false,
        skipped: ['denied', 'A/1.flac\n\n'],
      },
    ])
    await mountIt()
    await click('Album a')
    expect(document.body.textContent).toContain(describeTagRefusal('denied', 'A/1.flac\n\n', t))
  })

  it('undoes a change, redoes an undo, and offers neither for one taken back', async () => {
    vi.mocked(listTagChanges).mockResolvedValue(
      list([
        change('u', { kind: 'undo' }),
        change('a', { undone: true }),
        change('f', { state: 'failed', undoable: false }),
      ]),
    )
    await mountIt()
    // Its line says it was an undo, so by the whole label.
    const labels = buttons('').map((b) => b.textContent?.trim())
    expect(labels).not.toContain(t('common.undo'))
    expect(labels.filter((label) => label === t('tools.tags.redo'))).toHaveLength(1)
    await click(t('tools.tags.redo'))
    expect(undo).toHaveBeenCalledWith(expect.objectContaining({ id: 'u' }), { confirmed: false })
  })

  it('takes another undo while one is on its way', async () => {
    vi.mocked(listTagChanges).mockResolvedValue(list([change('a'), change('b')]))
    undo.mockReturnValue(new Promise(() => {}))
    await mountIt()
    const [first, second] = buttons(t('common.undo'))
    first!.click()
    await flushPromises()
    second!.click()
    await flushPromises()
    expect(undo.mock.calls.map(([{ id }]) => id)).toEqual(['a', 'b'])
    // Both stay on their way, and cannot be pressed twice.
    for (const one of [first!, second!]) one.click()
    expect(undo).toHaveBeenCalledTimes(2)
  })

  it('asks before an undo regroups albums', async () => {
    undo.mockRejectedValueOnce(new ConnectApiError('x', { detail: 'confirm' }))
    await mountIt()
    await click(t('common.undo'))
    expect(undo).toHaveBeenCalledTimes(1)
    await click(t('tagging.undoAnyway'))
    expect(undo).toHaveBeenLastCalledWith(expect.anything(), { confirmed: true })
  })

  it('says why an undo was refused and reads the list again', async () => {
    undo.mockRejectedValue(new ConnectApiError('x', { detail: 'nothing_left' }))
    await mountIt()
    await click(t('common.undo'))
    expect(document.body.textContent).toContain(t('tagging.refused.nothing_left'))
    expect(listTagChanges).toHaveBeenCalledTimes(2)
  })

  it('reads the list again after a change made elsewhere', async () => {
    await mountIt()
    vi.mocked(listTagChanges).mockResolvedValue(list([change('b'), change('a')]))
    emitter.emit('tagsChanged', { songs: [], albums: [] })
    await flushPromises()
    expect(document.body.textContent).toContain('Album b')
  })

  it('loads older changes when asked', async () => {
    vi.mocked(listTagChanges)
      .mockResolvedValueOnce(list([change('b')], 2))
      .mockResolvedValueOnce(list([change('b'), change('a')], 2))
    await mountIt()
    await click(t('tools.missing.more'))
    expect(vi.mocked(listTagChanges).mock.calls[1]![0]).toMatchObject({ offset: 1 })
    expect(buttons('Album b')).toHaveLength(1)
    expect(buttons('Album a')).toHaveLength(1)
  })

  it('follows a change found running, until the page is left', async () => {
    vi.mocked(listTagChanges).mockResolvedValue(list([change('a', { state: 'running' })]))
    vi.mocked(followTagChange).mockReturnValue(new Promise(() => {}))
    await mountIt()
    const { signal } = vi.mocked(followTagChange).mock.calls[0]![1]!
    expect(signal!.aborted).toBe(false)
    wrapper.unmount()
    expect(signal!.aborted).toBe(true)
  })

  it('fetches the files of a long change as they are asked for', async () => {
    const file = { fields: [], cover: false, skipped: [] }
    opens(
      Array.from({ length: 30 }, (_, n) => ({ ...file, path: `${n}.mp3`, title: `Song ${n}.` })),
    )
    await mountIt()
    await click('Album a')
    expect(document.body.textContent).toContain('Song 24.')
    expect(document.body.textContent).not.toContain('Song 25.')
    await click(t('tools.missing.more'))
    expect(document.body.textContent).toContain('Song 29.')
  })

  it('lists each file once when a change is closed and opened again quickly', async () => {
    opens([{ path: 'a.mp3', title: 'Once.', fields: [], cover: false, skipped: [] }])
    await mountIt()
    for (let i = 0; i < 3; i++) buttons('Album a')[0]!.click()
    await flushPromises()
    expect(document.body.textContent!.split('Once.')).toHaveLength(2)
  })

  it('says when the files of a change cannot be read', async () => {
    opens([{ path: 'a.mp3', title: 'A', fields: [], cover: false, skipped: [] }])
    vi.mocked(getTagChangeFiles).mockRejectedValue(new Error('no answer'))
    await mountIt()
    await click('Album a')
    expect(document.body.textContent).toContain('no answer')
  })

  it('shows where a renamed file went, and why one stayed', async () => {
    const file = { path: 'in/a.mp3', title: 'A', fields: [], cover: false, skipped: [] as string[] }
    opens(
      [
        { ...file, toPath: 'X/A.mp3' },
        { ...file, path: 'in/b.mp3', toPath: '', skipped: ['song'] },
      ],
      { what: 'paths' },
    )
    await mountIt()
    await click('Album a')
    expect(document.body.textContent).toContain('X/A.mp3')
    expect(document.body.textContent).toContain(t('tools.tags.skippedPath'))
  })

  it('says why a renaming left a file out', async () => {
    const file = { path: 'a.mp3', toPath: 'X/A.mp3', title: 'A', fields: [], cover: false }
    opens(
      [
        { ...file, skipped: ['denied'] },
        { ...file, path: 'cover.jpg', skipped: ['beside'] },
        { ...file, path: 'b.mp3', skipped: ['swap'] },
      ],
      { what: 'paths' },
    )
    await mountIt()
    await click('Album a')
    expect(document.body.textContent).toContain(t('tagging.refused.denied'))
    expect(document.body.textContent).toContain(t('tools.tags.skippedBeside'))
    expect(document.body.textContent).toContain(t('tools.tags.skippedSwap'))
  })

  it('names no number of files for a change that wrote none', async () => {
    vi.mocked(listTagChanges).mockResolvedValue(
      list([change('a', { state: 'failed', total: 0, undoable: false })]),
    )
    await mountIt()
    expect(document.body.textContent).toContain(t('tools.tags.state.failed'))
    expect(document.body.textContent).not.toContain(t('tools.tags.files', { n: 0 }, 0))
  })

  describe('with a run over many albums', () => {
    const batch = { run: 'r1', since: 1_699_990_000, albums: 1200, failed: 3 }
    const many = change('r1-save', { batch, undoable: false })

    beforeEach(() => {
      vi.mocked(listTagChanges).mockImplementation(async (filter = {}) =>
        filter.batch
          ? filter.offset
            ? list([change('c')], 3)
            : list([change('a'), change('b')], 3)
          : list([many, change('single')]),
      )
    })

    it('shows it as one entry, with its albums once opened', async () => {
      await mountIt()
      const title = t('tagging.bulk.title')
      expect(document.body.textContent).toContain(t('tools.tags.failures', { n: 3 }, 3))
      expect(buttons('Album a')).toHaveLength(0)
      await click(title)
      expect(listTagChanges).toHaveBeenLastCalledWith(
        expect.objectContaining({ batch: 'r1', kind: 'save' }),
      )
      await click(t('tools.missing.more'))
      for (const id of ['a', 'b', 'c']) expect(buttons(`Album ${id}`)).toHaveLength(1)
      // Any of them is still taken back alone.
      const row = buttons('Album b')[0]!.parentElement!
      row.querySelectorAll('button')[1]!.click()
      await flushPromises()
      expect(undo).toHaveBeenCalledWith(expect.objectContaining({ id: 'b' }), { confirmed: false })
    })

    it('shows only the failed ones when asked, also after a change', async () => {
      await mountIt()
      await click(t('tagging.bulk.title'))
      vi.mocked(listTagChanges).mockImplementation(async (filter = {}) =>
        filter.batch ? list([change(filter.failed ? 'bad' : 'a')]) : list([{ ...many }]),
      )
      await click(t('tools.tags.show.failed', { n: 3 }))
      expect(buttons('Album bad')).toHaveLength(1)
      expect(buttons('Album a')).toHaveLength(0)
      emitter.emit('tagsChanged', { songs: [], albums: [] })
      await flushPromises()
      expect(buttons('Album bad')).toHaveLength(1)
      await click(t('tools.tags.show.all'))
      expect(buttons('Album a')).toHaveLength(1)
    })

    it('reads the open albums again after a change', async () => {
      await mountIt()
      await click(t('tagging.bulk.title'))
      vi.mocked(listTagChanges).mockImplementation(async (filter = {}) =>
        filter.batch ? list([change('new')]) : list([{ ...many }]),
      )
      emitter.emit('tagsChanged', { songs: [], albums: [] })
      await flushPromises()
      expect(buttons('Album new')).toHaveLength(1)
      expect(buttons('Album a')).toHaveLength(0)
    })

    it('takes all of it back while the library still has the run', async () => {
      await mountIt()
      expect(buttons(t('tagging.bulk.undo.button'))).toHaveLength(0)
      const store = useTagBulkStore()
      const all = (store.undo = vi.fn().mockResolvedValue(undefined) as never) as ReturnType<
        typeof vi.fn
      >
      store.run = { id: 'r1', undoable: 1200, state: 'ready', albums: [] } as unknown as BulkRun
      await flushPromises()
      await click(t('tagging.bulk.undo.button'))
      expect(all).not.toHaveBeenCalled()
      await click(t('common.undo'))
      expect(all).toHaveBeenCalledTimes(1)
    })

    it('leaves following a run to its own store', async () => {
      vi.mocked(listTagChanges).mockResolvedValue(list([{ ...many, state: 'running' }]))
      await mountIt()
      expect(followTagChange).not.toHaveBeenCalled()
    })
  })
})
