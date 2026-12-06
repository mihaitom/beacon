/** 32 random hex characters. Not crypto.randomUUID(): browsers only offer it
 * in a secure context, and a Docker install opened over plain http on a LAN
 * address is not one - getRandomValues() is available everywhere. */
export function randomId(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('')
}
