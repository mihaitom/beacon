import { randomId } from '@/services/randomId'

const KEY = 'beacon.loginDevice'

// Where nothing can be stored, the same at least until the page is reloaded.
let unstored = ''

/** Which browser or app is signing in. Jellyfin keeps one login per user and
 * device: two browsers under one name would end each other's. Kept over a
 * logout, so that signing in again does not add a device over there. */
export function loginDevice(): string {
  try {
    const stored = localStorage.getItem(KEY)
    if (stored) return stored
    const made = unstored || randomId()
    unstored = made
    localStorage.setItem(KEY, made)
    return made
  } catch {
    return (unstored ||= randomId())
  }
}
