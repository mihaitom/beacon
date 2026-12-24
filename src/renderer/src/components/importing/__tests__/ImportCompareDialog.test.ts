// Albums that may be one, compared song by song.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { getImportAlbum } from '@/services/connect/importing'
import ImportCompareDialog from '../ImportCompareDialog.vue'

vi.mock('@/services/connect/importing', async (original) => ({
  ...(await original<typeof import('@/services/connect/importing')>()),
  getImportAlbum: vi.fn(),
}))

const t = i18n.global.t
const song = (disc: string, track: string, title: string) => ({
  id: title,
  path: `Folder/${title}.mp3`,
  fields: { title: [title], track: track ? [track] : [], disc: disc ? [disc] : [] },
})
type Song = ReturnType<typeof song>

let wrapper: VueWrapper

async function open(files: Song[], ...others: Song[][]): Promise<void> {
  const akin = others.map((songs, i) => ({ id: `o${i}`, name: `Other ${i}`, folder: '', songs }))
  vi.mocked(getImportAlbum).mockResolvedValue({
    album: { id: 'im', name: 'Mine', folder: 'F', akin },
    files,
  } as unknown as Awaited<ReturnType<typeof getImportAlbum>>)
  wrapper = mount(ImportCompareDialog, {
    attachTo: document.body,
    global: { plugins: [i18n, createVuetify({ components, directives })] },
  })
  await (wrapper.vm as InstanceType<typeof ImportCompareDialog>).open('im')
  await flushPromises()
}

const table = () =>
  [...document.querySelectorAll('tbody tr')]
    .map((row) => [...row.children].map((cell) => cell.textContent!.trim()))
    .filter((cells) => cells.length > 1)
const button = (text: string) =>
  [...document.querySelectorAll('button')].find((b) => b.textContent?.trim() === text)!

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

it('puts the songs side by side by their numbers, and leaves the gaps', async () => {
  await open(
    [song('2', '1', 'C'), song('1', '10', 'B'), song('1', '1/10', 'A')],
    [song('', '2', 'X')],
  )
  expect(table()).toEqual([
    ['1', 'A', ''],
    ['2', '', 'X'],
    ['10', 'B', ''],
    ['1', 'C', ''],
  ])
})

it('has every song without a number, after the others', async () => {
  await open([song('', '', 'A'), song('', '', 'B')], [song('1', '1', 'X')])
  expect(table()).toEqual([
    ['1', '', 'X'],
    ['', 'AB', ''],
  ])
})

it('joins only those that are said to belong to it', async () => {
  await open([song('1', '1', 'A')], [song('1', '2', 'B')], [song('1', '3', 'C')])
  const ticks = document.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')
  expect(ticks).toHaveLength(3)
  ticks[1]!.click()
  await flushPromises()
  button(t('importing.parts.join')).click()
  expect(wrapper.emitted('join')).toEqual([[['im', 'o1']]])
  ticks[2]!.click()
  await flushPromises()
  expect(button(t('importing.parts.join')).disabled).toBe(true)
})
