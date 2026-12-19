/** The internal addresses connect reported for the servers signed in to on
 * this device, so the login page can show what is set. connect keeps the
 * actual choice, per account (connect/core/login_addresses.py). */

const STORAGE_KEY = 'beacon.internal-addresses'

function load(): Record<string, string> {
  try {
    return JSON.parse(localStorage.getItem(STORAGE_KEY) ?? '{}') ?? {}
  } catch {
    return {}
  }
}

function keyFor(serverUrl: string): string {
  return serverUrl.trim().replace(/\/+$/, '')
}

export function internalAddressOf(serverUrl: string): string {
  return load()[keyFor(serverUrl)] ?? ''
}

/** An empty address forgets the server's. */
export function rememberInternalAddress(serverUrl: string, internalUrl: string): void {
  const addresses = load()
  if (internalUrl) addresses[keyFor(serverUrl)] = internalUrl
  else delete addresses[keyFor(serverUrl)]
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(addresses))
  } catch {
    // Storage full or unavailable: the field starts empty next time.
  }
}
