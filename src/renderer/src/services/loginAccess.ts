import type { CertificateUpload, LoginAccess } from './connect/types'

/** The ways past a login page in front of the media server that the login
 * form offers (see connect/core/media_gate.py). */
export type AccessKind = 'none' | 'basic' | 'cloudflare' | 'headers'

export interface AccessFields {
  // Null once a field has been cleared with its own button.
  username: string | null
  password: string | null
  clientId: string | null
  clientSecret: string | null
  // One "Name: value" per line.
  headers: string | null
}

export function emptyAccessFields(): AccessFields {
  return { username: '', password: '', clientId: '', clientSecret: '', headers: '' }
}

function parseHeaders(text: string): Record<string, string> {
  const headers: Record<string, string> = {}
  for (const line of text.split('\n')) {
    if (!line.trim()) continue
    const colon = line.indexOf(':')
    // A line without one goes along as a name without a value, which connect
    // refuses: better than leaving it out silently.
    const name = colon < 0 ? line : line.slice(0, colon)
    headers[name.trim()] = colon < 0 ? '' : line.slice(colon + 1).trim()
  }
  return headers
}

function base64Of(file: File): Promise<string> {
  return new Promise((resolve) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result).split(',')[1] ?? '')
    // Gone or unreadable by now: connect then names the files as the problem.
    reader.onerror = () => resolve('')
    reader.readAsDataURL(file)
  })
}

export async function certificateToSend(
  files: File[],
  password: string | null,
): Promise<CertificateUpload | undefined> {
  if (!files.length) return undefined
  return { files: await Promise.all(files.map(base64Of)), password: password ?? '' }
}

/** What to send, or undefined when nothing was entered: connect then uses
 * what the account has stored. */
export function accessToSend(
  kind: AccessKind,
  fields: AccessFields,
  certificate?: CertificateUpload,
): LoginAccess | undefined {
  const login = loginPageAccess(kind, fields)
  if (!certificate) return login
  return { ...(login ?? { kind: 'certificate' }), certificate }
}

function loginPageAccess(kind: AccessKind, fields: AccessFields): LoginAccess | undefined {
  if (kind === 'basic') {
    const username = (fields.username ?? '').trim()
    const password = (fields.password ?? '').trim()
    return username || password ? { kind: 'basic', username, password } : undefined
  }
  if (kind === 'cloudflare') {
    const id = (fields.clientId ?? '').trim()
    const secret = (fields.clientSecret ?? '').trim()
    if (!id && !secret) return undefined
    return {
      kind: 'headers',
      headers: { 'CF-Access-Client-Id': id, 'CF-Access-Client-Secret': secret },
    }
  }
  if (kind === 'headers') {
    const headers = parseHeaders(fields.headers ?? '')
    return Object.keys(headers).length ? { kind: 'headers', headers } : undefined
  }
  return undefined
}

/** Whether this page may send such secrets at all: over HTTPS, on localhost
 * or in the desktop app, whose backend runs on the same machine. */
export function canSendAccess(): boolean {
  return !!window.api || window.isSecureContext
}
