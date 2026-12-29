import { getHealth, postSignOut } from '../config'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'
import { ConnectApiError, ConnectUnauthorizedError, fetchConnect } from '../http'

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('fetchConnect', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const auth = useAuthStore()
    auth.apiUrl = 'http://connect.local'
    auth.connectToken = 'test-token'
    auth.sessionId = 'test-session'
    vi.stubGlobal('fetch', vi.fn())
  })

  it('attaches the connect token and session headers and returns parsed JSON', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { ok: true }))

    const result = await fetchConnect<{ ok: boolean }>('/devices')

    expect(result).toEqual({ ok: true })
    const [url, init] = vi.mocked(fetch).mock.calls[0]!
    expect(url).toBe('http://connect.local/devices')
    expect((init!.headers as Record<string, string>)['X-Connect-Token']).toBe('test-token')
    expect((init!.headers as Record<string, string>)['X-Connect-Session']).toBe('test-session')
  })

  it('names the session at a sign-in somewhere only while signed in here', async () => {
    const auth = useAuthStore()
    const sent = async (path: string) => {
      vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { ok: true }))
      await fetchConnect(path, { withSession: false })
      const [, init] = vi.mocked(fetch).mock.lastCall!
      return (init!.headers as Record<string, string>)['X-Connect-Session']
    }
    expect(await sent('/own-library/sign-in')).toBeUndefined()
    auth.authenticated = true
    expect(await sent('/own-library/sign-in')).toBe('test-session')
    expect(await sent('/config')).toBeUndefined()
  })

  it('sends a file as it is, with its own content type', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { ok: true }))
    const file = new Blob(['zip bytes'], { type: 'application/zip' })

    await fetchConnect('/upload', { method: 'POST', file })

    const [, init] = vi.mocked(fetch).mock.calls[0]!
    expect(init!.body).toBe(file)
    expect((init!.headers as Record<string, string>)['Content-Type']).toBe('application/zip')
  })

  it('hands a download back as a file, with the same headers', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(
      new Response('12:00 INFO line\n', { status: 200, headers: { 'Content-Type': 'text/plain' } }),
    )

    const file = await fetchConnect<Blob>('/diagnostics/log/download', { blob: true })

    expect(await file.text()).toBe('12:00 INFO line\n')
    const [, init] = vi.mocked(fetch).mock.calls[0]!
    expect((init!.headers as Record<string, string>)['X-Connect-Token']).toBe('test-token')
  })

  it('wraps a network failure in ConnectApiError instead of letting it propagate raw', async () => {
    vi.mocked(fetch).mockRejectedValueOnce(new TypeError('Failed to fetch'))

    await expect(fetchConnect('/devices')).rejects.toBeInstanceOf(ConnectApiError)
  })

  it('treats an HTTP-200 response shaped like a connect error as a failure', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, { error: 'device_in_use' }))

    await expect(fetchConnect('/play')).rejects.toMatchObject({
      message: 'device_in_use',
    })
  })

  it('surfaces the FastAPI `detail` message for a non-ok response', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(404, { detail: 'Device not found' }))

    await expect(fetchConnect('/devices/abc')).rejects.toMatchObject({
      message: 'Connect request failed: Device not found',
    })
  })

  it('keeps the parsed error body so callers can read `detail` themselves', async () => {
    // The body used to be the raw response text, which left callers that
    // read a structured reason (PlaylistBuilderDialog's messageFor) with
    // nothing and made them show a generic "unreachable" instead.
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(404, { detail: 'User not found' }))

    const error: unknown = await fetchConnect('/listenbrainz/songs').catch((e: unknown) => e)

    expect(error).toBeInstanceOf(ConnectApiError)
    expect((error as ConnectApiError).body).toEqual({ detail: 'User not found' })
  })

  it('falls back to status/URL when a non-ok response has no `detail`', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(new Response('', { status: 404 }))

    const error: unknown = await fetchConnect('/devices/abc').catch((e: unknown) => e)

    expect(error).toBeInstanceOf(ConnectApiError)
    expect((error as ConnectApiError).message).toContain('404')
    expect((error as ConnectApiError).message).toContain('http://connect.local/devices/abc')
  })

  it('does not sign in again over /health, which signing in itself waits for', async () => {
    const auth = useAuthStore()
    const again = vi.spyOn(auth, 'signInAgain')
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(401, {}))
    await expect(getHealth()).rejects.toBeInstanceOf(ConnectApiError)
    expect(again).not.toHaveBeenCalled()
    const [, init] = vi.mocked(fetch).mock.calls[0]!
    expect((init!.headers as Record<string, string>)['X-Connect-Session']).toBe('test-session')
  })

  it('names the key it ends, also after a refused sign-in', async () => {
    useAuthStore().authenticated = false
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(200, {}))
    await postSignOut()
    const [, init] = vi.mocked(fetch).mock.calls[0]!
    expect(init!.keepalive).toBe(true)
    expect((init!.headers as Record<string, string>)['X-Connect-Session']).toBe('test-session')
  })

  it('on a 401, re-authenticates once and retries the request', async () => {
    const auth = useAuthStore()
    const authenticate = vi.spyOn(auth, '_authenticate').mockImplementation(async () => {
      auth.sessionId = 'fresh-session'
    })
    vi.mocked(fetch)
      .mockResolvedValueOnce(jsonResponse(401, { detail: 'Session expired' }))
      .mockResolvedValueOnce(jsonResponse(200, { ok: true }))

    const result = await fetchConnect<{ ok: boolean }>('/devices')

    expect(result).toEqual({ ok: true })
    expect(authenticate).toHaveBeenCalledTimes(1)
    expect(fetch).toHaveBeenCalledTimes(2)
    const [, secondInit] = vi.mocked(fetch).mock.calls[1]!
    expect((secondInit!.headers as Record<string, string>)['X-Connect-Session']).toBe(
      'fresh-session',
    )
  })

  it('does not retry a 401 on /config itself, to avoid recursing through _authenticate -> postConfig -> /config', async () => {
    const auth = useAuthStore()
    const authenticate = vi.spyOn(auth, '_authenticate')
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(401, { detail: 'Invalid token' }))

    await expect(fetchConnect('/config')).rejects.toBeInstanceOf(ConnectUnauthorizedError)
    expect(authenticate).not.toHaveBeenCalled()
    expect(auth.authenticated).toBe(false)
  })

  it('stays signed in when a 401 is about a login to another server', async () => {
    const auth = useAuthStore()
    auth.authenticated = true
    const authenticate = vi.spyOn(auth, '_authenticate')
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(401, { error: 'login_failed' }))

    await expect(
      fetchConnect('/jellyfin/quickconnect/status', { method: 'POST', withSession: false }),
    ).rejects.toBeInstanceOf(ConnectApiError)
    expect(auth.authenticated).toBe(true)
    expect(authenticate).not.toHaveBeenCalled()
  })

  it('stays signed in while the media server cannot be asked', async () => {
    const auth = useAuthStore()
    auth.authenticated = true
    const down = { error: 'login_failed', reason: 'unreachable', detail: 'no route' }
    vi.spyOn(auth, '_authenticate').mockRejectedValueOnce(new ConnectApiError('', down, 502))
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(401, { detail: 'Session expired' }))

    await expect(fetchConnect('/devices')).rejects.toBeInstanceOf(ConnectUnauthorizedError)
    expect(auth.authenticated).toBe(true)
  })

  it('reports what the request itself failed with after signing in again', async () => {
    const auth = useAuthStore()
    auth.authenticated = true
    vi.spyOn(auth, '_authenticate').mockResolvedValueOnce()
    vi.mocked(fetch)
      .mockResolvedValueOnce(jsonResponse(401, { detail: 'Session expired' }))
      .mockResolvedValueOnce(jsonResponse(409, { detail: 'busy' }))

    await expect(fetchConnect('/devices')).rejects.toMatchObject({ status: 409 })
    expect(auth.authenticated).toBe(true)
  })

  it('throws a real ConnectUnauthorizedError and clears `authenticated` when signing in again is refused', async () => {
    const auth = useAuthStore()
    auth.authenticated = true
    vi.spyOn(auth, '_authenticate').mockRejectedValueOnce(
      new ConnectApiError('', { error: 'login_failed', reason: 'server_not_allowed' }, 403),
    )
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(401, { detail: 'Session expired' }))

    await expect(fetchConnect('/devices')).rejects.toBeInstanceOf(ConnectUnauthorizedError)
    expect(auth.authenticated).toBe(false)
    // Only the original request was attempted — the failed re-auth doesn't
    // get its own retry loop.
    expect(fetch).toHaveBeenCalledTimes(1)
  })
})
