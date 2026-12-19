// What the log's anonymizer replaces and what it leaves, on lines shaped
// like connect's own.
import { describe, expect, it } from 'vitest'
import { LogAnonymizer } from '../logAnonymizer'

const names = {
  speakers: ['Living Room', 'Living Room 2', 'Küche'],
  accounts: ['alice'],
  hosts: ['music.home.example'],
}

describe('LogAnonymizer', () => {
  it('replaces speakers, accounts and hosts, the same one the same way', () => {
    const anonymize = new LogAnonymizer(names)

    expect(anonymize.apply('[play] Song → sonos:Küche, then Living Room 2')).toBe(
      '[play] Song → sonos:room A, then room C',
    )
    expect(
      anonymize.apply('Saved for subsonic:alice; Alice again, not alicewonder or malice'),
    ).toBe('Saved for subsonic:user 1; user 1 again, not alicewonder or malice')
    expect(
      anonymize.apply('verified: https://music.home.example:4533/rest (music.home.example)'),
    ).toBe('verified: https://host-1.example:4533/rest (host-1.example)')
  })

  it('finds addresses by their shape, keeping home apart from outside', () => {
    const anonymize = new LogAnonymizer()

    expect(
      anonymize.apply('from 192.168.1.20 and 85.12.3.4, again 192.168.1.20:1400, to 10.0.0.1'),
    ).toBe('from 10.0.0.1 and 203.0.113.1, again 10.0.0.1:1400, to 10.0.0.2')
    expect(anonymize.apply('http://[fe80::1c2b:3d]:8080/ and 2a02:8071:abcd::17')).toBe(
      'http://[2001:db8::1]:8080/ and 2001:db8::2',
    )
    expect(anonymize.apply('https://jellyfin.other.net/Items')).toBe('https://host-1.example/Items')
  })

  it('leaves what only looks like an address, and this machine', () => {
    const anonymize = new LogAnonymizer()
    const line =
      '14:02:13 v1.15.0.2 at 00:00:01, 127.0.0.1:9181, http://localhost:9181/, ::1, ' +
      'mac 6c:5a:b0:12:34:56, Crossfade ready (8.0 s)'

    expect(anonymize.apply(line)).toBe(line)
  })

  it('learns names found later without moving the ones it has', () => {
    const anonymize = new LogAnonymizer({ speakers: ['Study'], accounts: [], hosts: [] })
    expect(anonymize.apply('Study and Attic at 192.168.1.4')).toBe('room A and Attic at 10.0.0.1')

    expect(anonymize.learn({ speakers: ['Attic', 'Study'], accounts: [], hosts: [] })).toBe(true)
    expect(anonymize.apply('Study and Attic at 192.168.1.4')).toBe('room A and room B at 10.0.0.1')
    expect(anonymize.learn({ speakers: ['Attic'], accounts: [], hosts: [] })).toBe(false)
  })

  it('never reads its own stand-ins again', () => {
    const anonymize = new LogAnonymizer({ speakers: [], accounts: ['10'], hosts: [] })
    // The address becomes 10.0.0.1: its "10" is not the account's.
    expect(anonymize.apply('10.20.30.40 by 10')).toBe('10.0.0.1 by user 1')
  })

  it('names rooms past Z on', () => {
    const speakers = Array.from({ length: 28 }, (_, i) => `Speaker ${String(i).padStart(2, '0')}`)
    const anonymize = new LogAnonymizer({ speakers, accounts: [], hosts: [] })
    expect(anonymize.apply('Speaker 25, Speaker 26, Speaker 27')).toBe('room Z, room AA, room AB')
  })
})
