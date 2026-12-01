import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  creditedLogins,
  fetchUpcoming,
  notInBuild,
  parseChangelog,
  unreleasedSection,
  upcomingFrom,
} from '../changelog'

const CHANGELOG = `# Changelog

Intro text.

## [Unreleased]

### Added

- Something new

## [1.10.0] - 2026-10-20

### Fixed

- A fix

## [1.9.0] - 2026-10-15

- Older

## [1.8.0] - 2026-10-13

- Oldest
`

describe('parseChangelog', () => {
  it('keeps the released sections and leaves out Unreleased', () => {
    const entries = parseChangelog(CHANGELOG)
    expect(entries.map((entry) => entry.version)).toEqual(['1.10.0', '1.9.0', '1.8.0'])
    expect(entries[0]).toMatchObject({ date: '2026-10-20', body: '### Fixed\n\n- A fix' })
  })

  it('does not run the Unreleased section into the release before it', () => {
    const changelog = '## [1.0.0] - 2026-01-01\n\n- Released\n\n## [Unreleased]\n\n- Not yet\n'
    expect(parseChangelog(changelog)[0]?.body).toBe('- Released')
  })
})

describe('unreleasedSection', () => {
  it('is the section up to the next heading', () => {
    expect(unreleasedSection(CHANGELOG)).toBe('### Added\n\n- Something new')
  })

  it('is empty without one', () => {
    expect(unreleasedSection('## [1.0.0] - 2026-01-01\n\n- Released')).toBe('')
  })
})

describe('upcomingFrom', () => {
  it('lists only the releases newer than the running version', () => {
    // 1.10.0 against 1.9.0: compared by number, not as text.
    const upcoming = upcomingFrom(CHANGELOG, '1.9.0')
    expect(upcoming.newer.map((entry) => entry.version)).toEqual(['1.10.0'])
    expect(upcoming.unreleased).toContain('Something new')
  })

  it('lists no release for the newest version', () => {
    expect(upcomingFrom(CHANGELOG, '1.10.0').newer).toEqual([])
  })

  it('has nothing in development while Unreleased holds only its headings', () => {
    const justReleased =
      '## [Unreleased]\n\n### Added\n\n### Fixed\n\n## [1.9.0] - 2026-10-20\n\n- Shipped\n'
    expect(upcomingFrom(justReleased, '1.9.0').unreleased).toBe('')
  })
})

describe('a development build', () => {
  const live = `## [Unreleased]

### Added

- In the build
- Added since

### Fixed

- Fixed in the build

## [1.10.0] - 2026-10-20

- A fix
`
  const bundled = `## [Unreleased]

### Added

- In the build

### Fixed

- Fixed in the build
`

  it('is still to get only what its own changelog does not list', () => {
    const upcoming = upcomingFrom(live, '1.10.1-dev.2', bundled)

    expect(upcoming.unreleased).toContain('Added since')
    expect(upcoming.unreleased).not.toContain('In the build')
  })

  it('drops a heading left with nothing under it', () => {
    expect(notInBuild('### Added\n\n- New\n\n### Fixed\n\n- Old\n', '- Old')).toBe(
      '### Added\n\n- New',
    )
  })

  it('has nothing to come when it already has everything', () => {
    expect(upcomingFrom(bundled, '1.10.1-dev.2', bundled).unreleased).toBe('')
  })

  it('leaves a release build the whole section', () => {
    expect(upcomingFrom(live, '1.10.0', bundled).unreleased).toContain('In the build')
  })

  it('learns of the release that ends its line', () => {
    expect(upcomingFrom(live, '1.10.0-dev.4', bundled).newer.map((e) => e.version)).toEqual([
      '1.10.0',
    ])
  })
})

describe('creditedLogins', () => {
  it('lists each credited login once, in order of first mention', () => {
    const section = [
      '- A fix (reported by [@first-one](https://github.com/first-one), [#5](https://github.com/o/r/issues/5))',
      '- A feature (requested by @second, #6)',
      '- Another fix (reported by [@first-one](https://github.com/first-one), #7)',
    ].join('\n')
    expect(creditedLogins(section)).toEqual(['first-one', 'second'])
  })

  it('takes no e-mail address for a login', () => {
    expect(creditedLogins('- Write to someone@example.com (reported by @reporter)')).toEqual([
      'reporter',
    ])
  })

  it('is empty when nobody is credited', () => {
    expect(creditedLogins('- A fix (#5)')).toEqual([])
  })
})

describe('fetchUpcoming', () => {
  afterEach(() => vi.unstubAllGlobals())

  it("reads the development branch's changelog", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(CHANGELOG))
    vi.stubGlobal('fetch', fetchMock)

    const upcoming = await fetchUpcoming('1.8.0')

    expect(String(fetchMock.mock.calls[0]?.[0])).toContain('/development/CHANGELOG.md')
    expect(upcoming.newer).toHaveLength(2)
  })

  it('throws on a failed request', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('', { status: 404 })))
    await expect(fetchUpcoming('1.8.0')).rejects.toThrow()
  })
})
