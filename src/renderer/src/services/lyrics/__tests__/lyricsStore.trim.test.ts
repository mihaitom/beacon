import { expect, it, vi } from 'vitest'

const trimToBudget = vi.hoisted(() => vi.fn(async () => {}))
vi.mock('../../idbStore', () => ({
  IdbStore: class {
    open = async () => ({})
    run = async () => undefined
    trimToBudget = trimToBudget
  },
}))

it('trims with the first write of a session, then not with every one', async () => {
  const { writeLyrics } = await import('../lyricsStore')
  writeLyrics('a', { lines: [] })
  await vi.waitFor(() => expect(trimToBudget).toHaveBeenCalledTimes(1))
  for (let i = 0; i < 100; i++) writeLyrics(`b${i}`, { lines: [] })
  await vi.waitFor(() => expect(trimToBudget).toHaveBeenCalledTimes(2))
})
