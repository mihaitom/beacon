import { describe, expect, it } from 'vitest'
import { mapSong } from '../mappers'

const raw = (id: string, artists?: { id?: string; name: string }[]) => ({ id, title: 'T', artists })

describe('mapSong credits', () => {
  it('keeps who the server names, one list for all songs of the same', () => {
    const [a, b] = ['1', '2'].map((id) => mapSong(raw(id, [{ id: 'x', name: 'Low' }])))
    expect(a!.credits).toEqual([{ id: 'x', name: 'Low' }])
    expect(b!.credits).toBe(a!.credits)
  })

  it('leaves the field out where the server sends none', () => {
    expect(mapSong(raw('1'))).not.toHaveProperty('credits')
  })
})
