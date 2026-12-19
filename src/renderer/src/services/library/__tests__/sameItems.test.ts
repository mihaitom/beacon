import { describe, expect, it } from 'vitest'
import { reactive } from 'vue'
import { sameItems } from '../sameItems'

const song = (playCount: number) => ({
  id: 's1',
  title: 'One',
  playCount,
  artists: [{ id: 'a1', name: 'Ann' }],
  replayGain: { trackGain: -6 },
})

describe('sameItems', () => {
  it('finds a list fetched again the same, nested fields and all', () => {
    expect(sameItems([song(3)], [song(3)])).toBe(true)
  })

  it('reads a list the store holds, behind its proxies', () => {
    expect(sameItems(reactive([song(3)]), [song(3)])).toBe(true)
  })

  it.each([
    ['a changed field', [song(3)], [song(4)]],
    ['a changed nested field', [song(3)], [{ ...song(3), artists: [{ id: 'a1', name: 'Anne' }] }]],
    ['another length', [song(3)], [song(3), song(3)]],
    ['another order', [song(3), { id: 's2' }], [{ id: 's2' }, song(3)]],
    ['a field gone', [song(3)], [{ ...song(3), replayGain: undefined }]],
    ['a field added', [{ id: 's1' }], [{ id: 's1', starred: true }]],
    ['a field swapped for another', [{ id: 's1', a: 1 }], [{ id: 's1', b: 1 }]],
    ['a list where an item was', [{ id: 's1', genres: {} }], [{ id: 's1', genres: [] }]],
  ])('tells %s apart', (_, known, fresh) => {
    expect(sameItems(known, fresh)).toBe(false)
  })
})
