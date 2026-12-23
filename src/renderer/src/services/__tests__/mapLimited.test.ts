import { expect, it, vi } from 'vitest'
import { mapLimited } from '../mapLimited'

it('keeps the order and never has more under way than allowed', async () => {
  let running = 0
  let most = 0
  const results = await mapLimited([5, 1, 4, 2, 3], 2, async (n) => {
    most = Math.max(most, ++running)
    await new Promise((resolve) => setTimeout(resolve, n))
    running--
    return n * 10
  })
  expect(results).toEqual([50, 10, 40, 20, 30])
  expect(most).toBe(2)
})

it('starts nothing more once one failed', async () => {
  const run = vi.fn().mockRejectedValue(new Error('no'))
  await expect(mapLimited([1, 2, 3, 4, 5], 2, run)).rejects.toThrow('no')
  expect(run).toHaveBeenCalledTimes(2)
})
