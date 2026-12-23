// Slow covers must not take the connections everything else needs.
import { beforeEach, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { fetchEditionCover } from '@/services/connect/tagging'
import { editionCover } from '../editionCovers'

vi.mock('@/services/connect/tagging', () => ({ fetchEditionCover: vi.fn() }))

const answers = new Map<string, { resolve(cover: string): void; reject(error: Error): void }>()
const asked = () => vi.mocked(fetchEditionCover).mock.calls.map(([release]) => release)

beforeEach(() => {
  answers.clear()
  vi.mocked(fetchEditionCover)
    .mockReset()
    .mockImplementation(
      (release) => new Promise((resolve, reject) => answers.set(release, { resolve, reject })),
    )
})

it('asks for a few at a time, goes on after a failure and skips who left', async () => {
  const left = new AbortController()
  const { signal } = new AbortController()
  const covers = ['a', 'b', 'c', 'd', 'e'].map((release) =>
    editionCover(release, release === 'c' ? left.signal : signal).catch(() => 'failed'),
  )
  await flushPromises()
  expect(asked()).toEqual(['a', 'b'])

  left.abort()
  answers.get('a')!.reject(new Error('away'))
  await flushPromises()
  expect(asked()).toEqual(['a', 'b', 'd'])

  answers.get('b')!.resolve('B')
  await flushPromises()
  answers.get('d')!.resolve('D')
  answers.get('e')!.resolve('E')
  expect(await Promise.all(covers)).toEqual(['failed', 'B', 'failed', 'D', 'E'])

  // Every place was given back.
  void editionCover('f', signal)
  void editionCover('g', signal)
  await flushPromises()
  expect(asked().slice(-2)).toEqual(['f', 'g'])
})
