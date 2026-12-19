import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { ConnectApiError } from '../http'
import {
  moveInState,
  ownLibraryErrorKey,
  signInName,
  signInToOwnLibrary,
  startMoveInCheck,
} from '../ownLibrary'

const FORM = { url: 'https://music.example', username: 'thomas', password: 'pw', name: 'Beacon' }

/** connect answering the sign-in. */
function connectAnswers(status: number, body: unknown) {
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) => {
    return new Response(JSON.stringify(body), {
      status,
      headers: { 'Content-Type': 'application/json' },
    })
  })
  vi.stubGlobal('fetch', fetch)
  return fetch
}

describe('signInToOwnLibrary', () => {
  beforeEach(() => setActivePinia(createPinia()))
  afterEach(() => vi.unstubAllGlobals())

  it('hands back the generated password, without a session', async () => {
    const fetch = connectAnswers(200, { username: 'thomas', password: 'gen', admin: false })

    await expect(signInToOwnLibrary(FORM)).resolves.toEqual({
      username: 'thomas',
      password: 'gen',
      admin: false,
    })
    const [url, init] = fetch.mock.calls[0]!
    expect(url).toMatch(/\/own-library\/sign-in$/)
    expect(init!.headers).not.toHaveProperty('X-Connect-Session')
  })

  it('is nothing for another server, so its login goes on as before', async () => {
    connectAnswers(404, { detail: 'not_own_library' })
    await expect(signInToOwnLibrary(FORM)).resolves.toBeNull()
  })

  it('passes a refused login on to the login form', async () => {
    connectAnswers(401, { reason: 'rejected' })
    const error = await signInToOwnLibrary(FORM).catch((e: unknown) => e)
    expect(error).toBeInstanceOf(ConnectApiError)
    expect((error as ConnectApiError).body).toEqual({ reason: 'rejected' })
  })
})

describe('signInName', () => {
  it('names the browser and the system, so the right sign-in can be revoked', () => {
    const firefox = 'Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0'
    expect(signInName(firefox, false)).toBe('Beacon, Firefox on Linux')
    const desktop =
      'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/138 Electron/37.1.0 Safari/537.36'
    expect(signInName(desktop, false)).toBe('Beacon desktop app on Windows')
    expect(signInName('', false)).toBe('Beacon')
  })
})

it('reads the key of a refusal, and nothing from anything else', () => {
  expect(ownLibraryErrorKey(new ConnectApiError('x', { detail: 'last_admin' }))).toBe('last_admin')
  expect(ownLibraryErrorKey(new ConnectApiError('x', 'text'))).toBeNull()
  expect(ownLibraryErrorKey(new Error('x'))).toBeNull()
})

describe('moving in', () => {
  beforeEach(() => setActivePinia(createPinia()))
  afterEach(() => vi.unstubAllGlobals())

  // An answer holding an "error" is a refusal to fetchConnect, even an
  // empty one: the job's state came back as a failure once.
  it("takes connect's job as it answers it", async () => {
    const running = { state: 'reading', server: 'old', report: null, failure: '' }
    connectAnswers(200, running)
    await expect(startMoveInCheck('old', 'pw')).resolves.toEqual(running)
    connectAnswers(200, { ...running, state: 'failed', failure: 'move_in_unreadable' })
    await expect(moveInState()).resolves.toMatchObject({ failure: 'move_in_unreadable' })
  })
})
