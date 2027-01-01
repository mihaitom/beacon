import { afterEach, describe, expect, it, vi } from 'vitest'
import { SubsonicClient } from '../client'

const client = new SubsonicClient('http://connect:8080', 'u=bob&t=abc&s=xyz', 'connect-token')

function answers(status: number, error?: { code: number; message: string }) {
  const body = { 'subsonic-response': { status: error ? 'failed' : 'ok', error } }
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => new Response(JSON.stringify(body), { status })),
  )
}

describe("the lyrics in a song's file", () => {
  afterEach(() => void vi.unstubAllGlobals())

  it.each([404, 501])('are none where the server does not know the call (%i)', async (status) => {
    answers(status)
    await expect(client.getLyricsBySongId('s1')).resolves.toEqual([])
  })

  it('are none where the server finds none or has no such call', async () => {
    answers(200, { code: 70, message: 'getLyricsBySongId.view is not supported' })
    await expect(client.getLyricsBySongId('s1')).resolves.toEqual([])
  })

  it('are not known where the server failed', async () => {
    answers(502)
    await expect(client.getLyricsBySongId('s1')).rejects.toThrow('502')
    answers(200, { code: 0, message: 'database is locked' })
    await expect(client.getLyricsBySongId('s1')).rejects.toThrow('locked')
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => Promise.reject(new TypeError('Failed to fetch'))),
    )
    await expect(client.getLyricsBySongId('s1')).rejects.toThrow('Failed to fetch')
  })
})
