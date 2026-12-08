import { describe, expect, it } from 'vitest'
import { mostlyKnown, overlapOf } from '../duplicates'
import type { Album } from '@/types/library'

const album = (id: string, artist: string, name: string) => ({ id, artist, name }) as Album

describe('overlapOf', () => {
  it('finds albums by artist and title on any other server', () => {
    const albums = [
      album('1', 'Low', 'Hey What'),
      album('srv:bbbb:1', 'Can', 'Tago Mago'),
      album('srv:aaaa:1', 'low', 'Hey what'),
      album('srv:aaaa:2', 'Can', 'Tago Mago'),
      album('srv:aaaa:3', 'Can', 'Hey What'),
    ]
    expect(overlapOf('aaaa', albums)).toEqual({ known: 2, total: 3 })
  })
})

it.each([
  [0, 0, false],
  [5, 10, false],
  [6, 10, true],
])('%i of %i albums: mostly known is %s', (known, total, expected) => {
  expect(mostlyKnown({ known, total })).toBe(expected)
})
