/**
 * Replaces what in a log points to a household before it is shared:
 * addresses by their shape, and the speakers, accounts and server hosts
 * connect knows by name (connect/core/log_names.py). Songs stay, since a
 * playback problem is often about one particular file.
 *
 * Each one gets a stand-in that stays the same throughout - the same
 * speaker is "room A" in every line - so the log still reads as what
 * happened. The stand-ins are clearly not real: speakers are rooms by
 * letter, accounts users by number, hosts sit under `.example`, and
 * addresses come from the ranges kept for documentation (RFC 5737, 3849).
 * Only a private address stays private-looking (10.0.0.x): whether a
 * device was at home is often what a casting problem turns on.
 */

export interface LogNames {
  speakers: string[]
  accounts: string[]
  hosts: string[]
}

type Kind = 'speaker' | 'account' | 'host' | 'private' | 'public' | 'ipv6'

const IPV4_PART = '(?:25[0-5]|2[0-4]\\d|1\\d\\d|[1-9]?\\d)'
const IPV4 = `${IPV4_PART}(?:\\.${IPV4_PART}){3}`
// At least one letter or a "::" in it: plain digits with colons are times.
// A MAC address has the same look and stays: it names a device, not a home.
const IPV6 =
  '(?![0-9a-f]{2}(?::[0-9a-f]{2}){5}(?![\\w:]))(?=[0-9a-f:]*(?:[a-f]|::))' +
  '[0-9a-f]{0,4}(?::[0-9a-f]{0,4}){2,7}'
// The host of anything written as scheme://host.
const URL_HOST = '([a-z][\\w+.-]*://)(\\[[0-9a-f:.]+\\]|[^\\s/:\'"<>()\\[\\],]+)'
// Not inside a word: names are found whole, in any letters.
const BEFORE = '(?<![\\p{L}\\p{N}_])'
const AFTER = '(?![\\p{L}\\p{N}_])'

const escape = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

function isPrivate(ip: string): boolean {
  const [a = 0, b = 0] = ip.split('.').map(Number)
  return (
    a === 10 ||
    (a === 172 && b >= 16 && b <= 31) ||
    (a === 192 && b === 168) ||
    (a === 100 && b >= 64 && b <= 127) ||
    (a === 169 && b === 254)
  )
}

/** What is left as it is: this machine, and "every address". */
const KEEP = /^(127\.|0\.0\.0\.0$|255\.255\.255\.255$|::1?$|localhost$)/i

/** The nth address of a /24, moving on to the next one when it is full. */
function inRange(prefix: string, n: number): string {
  const [a, b, c] = prefix.split('.').map(Number) as [number, number, number]
  return `${a}.${b}.${c + Math.floor(n / 254)}.${(n % 254) + 1}`
}

/** A, B, ... Z, AA, AB - for more speakers than letters. */
function letters(n: number): string {
  let name = ''
  for (let i = n; i >= 0; i = Math.floor(i / 26) - 1) {
    name = String.fromCharCode(65 + (i % 26)) + name
  }
  return name
}

export class LogAnonymizer {
  private pattern = /$^/
  private readonly stand = new Map<string, string>()
  private readonly counts: Record<Kind, number> = {
    speaker: 0,
    account: 0,
    host: 0,
    private: 0,
    public: 0,
    ipv6: 0,
  }
  private readonly kindOf = new Map<string, Kind>()

  constructor(names: LogNames = { speakers: [], accounts: [], hosts: [] }) {
    this.learn(names)
  }

  /**
   * Takes on names learned since - a speaker found after the log view was
   * opened. Those already known keep their stand-ins; the new ones get the
   * next. Says whether there was anything new.
   */
  learn(names: LogNames): boolean {
    const before = this.kindOf.size
    // In a fixed order: the same speaker is the same room whichever line
    // it turns up in first.
    for (const [kind, list] of [
      ['speaker', names.speakers],
      ['account', names.accounts],
      ['host', names.hosts],
    ] as const) {
      for (const name of [...list].sort()) {
        const key = name.toLowerCase()
        if (this.kindOf.has(key)) continue
        this.kindOf.set(key, kind)
        this.standIn(key, kind)
      }
    }
    // The longest name first, so "Living Room 2" is not read as "Living Room".
    const known = [...this.kindOf.keys()].sort((a, b) => b.length - a.length).map(escape)
    const parts = [
      URL_HOST,
      `(?<![\\w.])(${IPV4})(?!\\.?\\d)`,
      `(?<![\\w:])(${IPV6})(?![\\w:])`,
      ...(known.length ? [`${BEFORE}(${known.join('|')})${AFTER}`] : []),
    ]
    // One pattern for all, so a stand-in is never read again as something
    // to replace.
    this.pattern = new RegExp(parts.join('|'), 'giu')
    return this.kindOf.size > before
  }

  apply(text: string): string {
    return text.replace(
      this.pattern,
      (match, scheme?: string, host?: string, ipv4?: string, ipv6?: string, name?: string) => {
        if (scheme && host) return scheme + this.host(host)
        if (ipv4) return this.address(ipv4)
        if (ipv6) return this.address(ipv6)
        if (name) return this.stand.get(name.toLowerCase()) ?? match
        return match
      },
    )
  }

  private host(host: string): string {
    const bare = host.replace(/^\[|\]$/g, '')
    if (new RegExp(`^${IPV4}$`).test(bare) || bare.includes(':')) {
      const address = this.address(bare)
      return host.startsWith('[') ? `[${address}]` : address
    }
    if (KEEP.test(bare)) return host
    return this.standIn(bare.toLowerCase(), 'host')
  }

  private address(ip: string): string {
    if (KEEP.test(ip)) return ip
    const kind: Kind = ip.includes(':') ? 'ipv6' : isPrivate(ip) ? 'private' : 'public'
    return this.standIn(ip.toLowerCase(), kind)
  }

  private standIn(key: string, kind: Kind): string {
    const known = this.stand.get(key)
    if (known) return known
    const n = this.counts[kind]++
    const made = {
      speaker: `room ${letters(n)}`,
      account: `user ${n + 1}`,
      host: `host-${n + 1}.example`,
      private: inRange('10.0.0', n),
      // Past 254, no longer in the documentation range, but still public.
      public: inRange('203.0.113', n),
      ipv6: `2001:db8::${(n + 1).toString(16)}`,
    }[kind]
    this.stand.set(key, made)
    return made
  }
}
