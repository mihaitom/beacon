import { ConnectApiError } from './http'

/** The library's or connect's key for a refusal (`wrong_password`,
 * `user_exists`, `last_admin`, ...), or null for anything else. */
export function ownLibraryErrorKey(error: unknown): string | null {
  if (!(error instanceof ConnectApiError)) return null
  const body = error.body
  if (body !== null && typeof body === 'object' && 'detail' in body) {
    const detail = (body as { detail?: unknown }).detail
    return typeof detail === 'string' ? detail : null
  }
  return null
}
