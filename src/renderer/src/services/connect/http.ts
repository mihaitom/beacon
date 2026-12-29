import { emitter } from '@/emitter'
import { useAuthStore } from '@/stores/auth'
import { isConnectError, isLoginFailedError } from './types'
import { noteResponseStatus } from './pollGate'

export class ConnectApiError extends Error {
  constructor(
    message: string,
    public readonly body: unknown,
    /** The HTTP status, 0 where there was no answer or it said 200. */
    public readonly status = 0,
  ) {
    super(message)
    this.name = 'ConnectApiError'
  }
}

export class ConnectUnauthorizedError extends ConnectApiError {}

/** The request never got an answer from the connect backend at all. */
export class ConnectUnreachableError extends ConnectApiError {}

/** FastAPI's HTTPException(detail=...) responses are `{"detail": "..."}` —
 * pulls that out so error messages surfaced to the user (e.g. the login
 * screen's error banner) show the actual backend reason ("Media server
 * rejected the supplied credential") instead of a generic fallback that's
 * the same for every possible cause. Returns null for a non-JSON or
 * differently-shaped body, so callers can fall back to their own default. */
function extractDetail(body: unknown): string | null {
  if (body !== null && typeof body === 'object' && 'detail' in body) {
    const detail = (body as { detail?: unknown }).detail
    return typeof detail === 'string' ? detail : null
  }
  return null
}

/** The body of an error response, parsed when it is JSON. Kept whole
 * rather than reduced to the `detail` string: callers also read structured
 * error bodies (isDeliveryFailedError/isDeviceInUseError in types.ts), and
 * a raw-text body is still the best thing to hand back when parsing
 * fails. */
function parseBody(text: string): unknown {
  try {
    return JSON.parse(text)
  } catch {
    return text
  }
}

/** Whether signing in again was refused, rather than not possible just now.
 * Without a `detail` it is something in front of connect that answered. */
function wasRefused(error: unknown): boolean {
  if (!(error instanceof ConnectApiError)) return false
  if (error.status !== 401 && error.status !== 403) return false
  return isLoginFailedError(error.body) || extractDetail(error.body) !== null
}

interface FetchConnectOptions {
  method?: string
  body?: unknown
  /** Sent as it is instead of as JSON, for an upload. */
  file?: Blob
  /** False for the calls about signing in somewhere: they work without a
   * session, and a 401 is then the login tried, not this one's end. */
  withSession?: boolean
  /** The answer as a file rather than JSON, for a download. */
  blob?: boolean
  signal?: AbortSignal
  /** Outlives the page, for a request sent while it goes away. */
  keepalive?: boolean
  /** Handed the headers of an answer that went well. */
  onHeaders?: (headers: Headers) => void
}

export async function fetchConnect<T>(
  path: string,
  options: FetchConnectOptions = {},
  isRetry = false,
): Promise<T> {
  const auth = useAuthStore()
  const {
    method = 'GET',
    body,
    file,
    withSession = true,
    blob = false,
    keepalive = false,
    signal,
    onHeaders,
  } = options

  const headers: Record<string, string> = {
    'X-Connect-Token': auth.connectToken,
  }
  // Signed in, it goes along with those as well: connect lets an account
  // link a server it would not let a stranger sign in at.
  const mayName = withSession || auth.authenticated || path === '/health' || path === '/sign-out'
  if (auth.sessionId && path !== '/config' && mayName) {
    headers['X-Connect-Session'] = auth.sessionId
  }
  if (file) {
    headers['Content-Type'] = file.type || 'application/octet-stream'
  } else if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
  }

  // Both when it is sent and when it is answered: some calls answer once the
  // work is done, others once it has begun.
  const mayStartWork = method !== 'GET' && path.startsWith('/own-library/')
  if (mayStartWork) emitter.emit('ownLibraryAsked')

  let response: Response
  try {
    response = await fetch(`${auth.apiUrl}${path}`, {
      method,
      headers,
      body: file ?? (body !== undefined ? JSON.stringify(body) : undefined),
      keepalive,
      signal,
    })
  } catch (cause) {
    throw new ConnectUnreachableError(`Connect backend unreachable at ${auth.apiUrl}`, cause)
  }
  if (mayStartWork) emitter.emit('ownLibraryAsked')

  // Without a session to have ended, a 401 is the login being tried: adding
  // a second server with a wrong password must not sign out of Beacon.
  if (response.status === 401 && (withSession || path === '/config')) {
    // The connect session got reaped (30 min idle) but our credentials are
    // still valid — silently re-POST /config once and retry, instead of
    // bouncing the user to /login for something that isn't actually an auth
    // failure. Only bail to a real 401 if signing in again is refused; a
    // media server that is away for a moment is no reason to sign out.
    //
    // Excludes /config itself: _authenticate() calls postConfig(), which
    // calls fetchConnect('/config', ...) — if the token is simply invalid
    // (not just an idle-reaped session), /config 401s too, and without this
    // guard that inner call would start its own retry (another
    // _authenticate() → postConfig() → /config → 401 → ...), recursing
    // forever instead of failing cleanly.
    if (!isRetry && path !== '/config') {
      let signedOut = false
      try {
        await auth.signInAgain()
      } catch (error) {
        signedOut = true
        if (wasRefused(error)) auth.authenticated = false
      }
      if (!signedOut) return await fetchConnect<T>(path, options, true)
    } else {
      auth.authenticated = false
    }
    const text = await response.text()
    const body = parseBody(text)
    throw new ConnectUnauthorizedError(
      extractDetail(body) ?? 'Connect session not authenticated',
      body,
    )
  }
  if (!response.ok) {
    const text = await response.text()
    const body = parseBody(text)
    const detail = extractDetail(body)
    // A 403 with no `detail` is something in front of this backend refusing
    // us, not the backend itself — see pollGate.ts, which stands the app's
    // background polling down until the refusal stops rather than letting
    // it keep the refusal alive.
    noteResponseStatus(response.status, response.headers, detail)
    // Always includes the actual URL hit — a bare "404" with an empty body
    // and no `detail` (FastAPI's own 404s always carry a JSON `detail`)
    // means the request never reached the connect backend's app at all —
    // e.g. auth.apiUrl resolved to something else entirely (this app's own
    // dev server, a stray reverse proxy, ...) rather than the backend
    // rejecting a real, matched route. Seeing the URL turns "why a 404?"
    // from a guessing game into an immediately obvious wrong-target bug.
    throw new ConnectApiError(
      detail
        ? `Connect request failed: ${detail}`
        : `Connect request failed: ${response.status} ${text || '(empty response)'} — ${auth.apiUrl}${path}`,
      body,
      response.status,
    )
  }

  noteResponseStatus(response.status, response.headers, null)
  onHeaders?.(response.headers)

  if (blob) return (await response.blob()) as T
  const data = (await response.json()) as T
  // A "device_in_use"/generic error can arrive with HTTP 200 — see
  // connect/routes/playback.py, which returns the error dict directly
  // instead of raising an HTTPException.
  if (isConnectError(data)) {
    throw new ConnectApiError((data as { error: string }).error, data)
  }
  return data
}
