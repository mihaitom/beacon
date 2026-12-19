import { describe, expect, it } from 'vitest'
import { hasMain, interleave, mergeAlbumLists, mergeByName, withServerPart } from '../mergeServers'
import type { Album } from '@/types/library'

const item = (id: string) => ({ id })
const ids = (items: { id: string }[]) => items.map(({ id }) => id)
const album = (id: string, extra: Partial<Album> = {}) => ({ id, name: id, ...extra }) as Album

describe('withServerPart', () => {
  it("replaces one server's part and leaves the others alone", () => {
    const all = [item('1'), item('srv:aaaa:1'), item('srv:bbbb:1')]
    const merged = withServerPart(all, 'aaaa', [item('srv:aaaa:2')], ['', 'aaaa', 'bbbb'])
    expect(ids(merged)).toEqual(['1', 'srv:aaaa:2', 'srv:bbbb:1'])
  })

  it('drops what is on a server that is no longer linked', () => {
    const merged = withServerPart([item('1'), item('srv:gone:1')], '', [item('2')], ['', 'aaaa'])
    expect(ids(merged)).toEqual(['2'])
    expect(ids(withServerPart([item('1')], 'gone', [item('srv:gone:1')], ['', 'aaaa']))).toEqual([
      '1',
    ])
  })
})

describe('hasMain', () => {
  it("is true only once the main server's part is in", () => {
    expect(hasMain([item('1'), item('srv:aaaa:1')])).toBe(true)
    expect(hasMain([item('srv:aaaa:1')])).toBe(false)
    expect(hasMain([])).toBe(false)
  })
})

describe('mergeAlbumLists', () => {
  it('sorts by date across servers', () => {
    const main = [album('1', { created: '2026-03-01' }), album('2', { created: '2026-01-01' })]
    const linked = [album('srv:aaaa:1', { created: '2026-02-01' })]
    expect(ids(mergeAlbumLists('newest', [main, linked], 2))).toEqual(['1', 'srv:aaaa:1'])
  })

  it('takes turns where a server does not say what it sorted by', () => {
    const main = [album('1', { playCount: 9 }), album('2', { playCount: 8 })]
    const linked = [album('srv:aaaa:1'), album('srv:aaaa:2')]
    expect(ids(mergeAlbumLists('frequent', [main, linked], 3))).toEqual(['1', 'srv:aaaa:1', '2'])
  })

  it('keeps the order of the only server that answered', () => {
    expect(ids(mergeAlbumLists('recent', [[], [album('b'), album('a')]], 5))).toEqual(['b', 'a'])
  })
})

it('interleaves lists of different lengths without losing any', () => {
  expect(interleave([[1, 2, 3], [4], []])).toEqual([1, 4, 2, 3])
})

describe('mergeByName', () => {
  const named = (id: string, name: string, sortName?: string) => ({ id, name, sortName })

  it('makes one alphabet of two, each server in its own order', () => {
    const merged = mergeByName([
      named('1', 'The Band', 'band'),
      named('2', 'Zoo'),
      // Where this server files it.
      named('3', 'Äther'),
      named('srv:aaaa:1', 'Alpha'),
      named('srv:aaaa:2', 'Cello'),
    ])
    expect(ids(merged)).toEqual(['srv:aaaa:1', '1', 'srv:aaaa:2', '2', '3'])
  })

  it('leaves the list of a single server as it is', () => {
    const items = [named('1', 'B'), named('2', 'A')]
    expect(mergeByName(items)).toBe(items)
  })
})
