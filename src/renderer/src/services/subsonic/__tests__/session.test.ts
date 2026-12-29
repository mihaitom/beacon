import { afterEach, describe, expect, it, vi } from 'vitest'
import { SubsonicClient, SubsonicHttpError } from '../client'

const answer = (status: number, body: unknown) => new Response(JSON.stringify(body), { status })
const GONE = { detail: 'Session not authenticated' }
const OK = { 'subsonic-response': { status: 'ok', song: { id: 's1', title: 'A' } } }

function client(signInAgain: () => Promise<string>, ...answers: Response[]) {
  const fetched = vi.fn<typeof fetch>()
  for (const response of answers) fetched.mockResolvedValueOnce(response)
  vi.stubGlobal('fetch', fetched)
  return { fetched, music: new SubsonicClient('', 'u=a', 'tok', 'old', '', signInAgain) }
}

const sessionOf = (call: Parameters<typeof fetch>) =>
  (call[1]!.headers as Record<string, string>)['X-Connect-Session']

describe('a session connect no longer has', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('is renewed once, and the call goes through', async () => {
    const { fetched, music } = client(async () => 'new', answer(401, GONE), answer(200, OK))
    await expect(music.getSong('s1')).resolves.toMatchObject({ id: 's1' })
    expect(fetched.mock.calls.map(sessionOf)).toEqual(['old', 'new'])
  })

  it('is not asked for again and again', async () => {
    const again = vi.fn().mockResolvedValue('new')
    const { music } = client(again, answer(401, GONE), answer(401, GONE))
    await expect(music.getSong('s1')).rejects.toBeInstanceOf(SubsonicHttpError)
    expect(again).toHaveBeenCalledOnce()
  })

  it("is not what a media server's own 401 is about", async () => {
    const again = vi.fn()
    const { music } = client(again, new Response('<html>', { status: 401 }))
    await expect(music.getSong('s1')).rejects.toMatchObject({ status: 401 })
    expect(again).not.toHaveBeenCalled()
  })

  it('leaves the refusal standing when signing in again fails', async () => {
    const { music } = client(() => Promise.reject(new Error('down')), answer(401, GONE))
    await expect(music.getSong('s1')).rejects.toMatchObject({ status: 401 })
  })
})
