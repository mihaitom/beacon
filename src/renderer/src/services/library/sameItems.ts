import { toRaw } from 'vue'

/** Whether a fresh list says nothing a known one did not: the same items in
 * the same order, field for field. A refresh after a start mostly brings
 * back what the cache had, and putting that in all the same has everything
 * that counts over the catalogue count again. */
export function sameItems(known: readonly unknown[], fresh: readonly unknown[]): boolean {
  if (known.length !== fresh.length) return false
  const raw = toRaw(known)
  for (let i = 0; i < raw.length; i++) if (!sameValue(toRaw(raw[i]), fresh[i])) return false
  return true
}

function sameValue(a: unknown, b: unknown): boolean {
  if (a === b) return true
  if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null) return false
  if (Array.isArray(a) !== Array.isArray(b)) return false
  const keys = Object.keys(a)
  if (keys.length !== Object.keys(b).length) return false
  const left = a as Record<string, unknown>
  const right = b as Record<string, unknown>
  return keys.every((key) => key in right && sameValue(left[key], right[key]))
}
