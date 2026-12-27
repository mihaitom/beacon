import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import { i18n } from '@/i18n'
import { getImportAlbum } from '@/services/connect/importing'
import { loadRelease, readTags } from '@/services/connect/tagging'
import ImportJoinedTracks from '../ImportJoinedTracks.vue'

vi.mock('@/services/connect/importing', async (original) => ({
  ...(await original<object>()),
  getImportAlbum: vi.fn(),
}))
vi.mock('@/services/connect/tagging', async (original) => ({
  ...(await original<object>()),
  loadRelease: vi.fn(),
  readTags: vi.fn(),
}))

const file = (id: string, track: number, there: number[] = []) => ({
  id,
  path: `${id}.flac`,
  duration: 60,
  locked: '',
  fields: { title: [id], artist: ['A'], track: [`${track}`] },
  there: there.map((library) => ({ library })),
})

async function show(release = '') {
  const wrapper = mount(ImportJoinedTracks, {
    props: { album: 'x', library: 1, into: 'y', release },
    global: { plugins: [createVuetify({ components }), i18n] },
  })
  // It waits a moment for whoever only passes by.
  await vi.waitFor(() => expect(wrapper.attributes('aria-busy')).toBe('false'))
  return wrapper
}

const rows = (wrapper: Awaited<ReturnType<typeof show>>) =>
  wrapper.findAll('li').map((row) => ({
    text: row.text(),
    current: row.attributes('aria-current') === 'true',
    there: row.find('.mdi-check').exists(),
  }))

afterEach(() => vi.clearAllMocks())

it('puts the new songs in their place among those the album has', async () => {
  vi.mocked(readTags).mockResolvedValue([file('one', 1), file('ten', 10)] as never)
  // The library has "one" already; another library having "two" is no matter.
  vi.mocked(getImportAlbum).mockResolvedValue({
    files: [file('again', 1, [1]), file('two', 2, [2])],
  } as never)
  const shown = rows(await show())
  expect(shown).toMatchObject([
    { text: expect.stringContaining('one'), current: false, there: true },
    { text: expect.stringContaining('two'), current: true, there: false },
    { text: expect.stringContaining('ten'), current: false, there: true },
  ])
  expect(loadRelease).not.toHaveBeenCalled()
})

it('shows the edition with its gaps, ticked only where this library has it', async () => {
  vi.mocked(readTags).mockResolvedValue([file('one', 1)] as never)
  vi.mocked(getImportAlbum).mockResolvedValue({ files: [file('two', 2)] } as never)
  const track = (id: string) => ({
    id,
    disc: 1,
    number: id,
    title: `T${id}`,
    artist: '',
    length: 1,
  })
  vi.mocked(loadRelease).mockResolvedValue({
    release: { artist: 'A' },
    tracks: ['1', '2', '3'].map(track),
    pairs: { two: { track: '2' } },
    there: { '1': { id: 'one' }, '3': { id: 'elsewhere' } },
  } as never)
  expect(rows(await show('r1'))).toMatchObject([
    { current: false, there: true },
    { current: true, there: false },
    { current: false, there: false },
  ])
})

it('can be tried again after an error', async () => {
  vi.mocked(readTags).mockRejectedValueOnce(new Error('gone')).mockResolvedValue([])
  vi.mocked(getImportAlbum).mockResolvedValue({ files: [file('two', 2)] } as never)
  const wrapper = await show()
  expect(wrapper.text()).toContain('gone')
  await wrapper.find('button').trigger('click')
  await flushPromises()
  expect(rows(wrapper)).toHaveLength(1)
})
