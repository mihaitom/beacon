import { GITHUB_REPO } from './project'
import { isNewer, isPrerelease } from './updateCheck'

export type ChangelogEntry = {
  version: string
  date: string
  /** Raw markdown for this version's whole section (everything below its
   * `## [x] - y` heading down to the next one) — kept as-is rather than
   * flattened into a custom section/item model, so headings, nested lists,
   * bold text, links and blockquotes all render through markdown-it
   * unchanged instead of being lost. */
  body: string
}

/** What is on its way: the development branch's `[Unreleased]` section and
 * every release published since the running version. */
export type UpcomingChanges = {
  unreleased: string
  newer: ChangelogEntry[]
}

/** The development branch, not main: main only ever holds what is released,
 * which the bundled CHANGELOG.md already has up to this version. */
const UPCOMING_URL = `https://raw.githubusercontent.com/${GITHUB_REPO}/development/CHANGELOG.md`

/** The released sections, newest first. `[Unreleased]` has no date in its
 * heading and is left out - see unreleasedSection(). */
export function parseChangelog(markdown: string): ChangelogEntry[] {
  const entries: (ChangelogEntry & { lines: string[] })[] = []
  let current: (ChangelogEntry & { lines: string[] }) | null = null

  for (const line of markdown.split(/\r?\n/)) {
    if (line.startsWith('## ')) {
      const versionMatch = line.match(/^##\s+\[(.+?)\]\s+-\s+(.+)$/)
      current = versionMatch
        ? { version: versionMatch[1] ?? '', date: versionMatch[2] ?? '', body: '', lines: [] }
        : null
      if (current) entries.push(current)
      continue
    }
    current?.lines.push(line)
  }

  return entries.map(({ version, date, lines }) => ({
    version,
    date,
    body: lines.join('\n').trim(),
  }))
}

export function unreleasedSection(markdown: string): string {
  const lines = markdown.split(/\r?\n/)
  const start = lines.findIndex((line) => /^##\s+\[Unreleased\]/i.test(line))
  if (start < 0) return ''
  const end = lines.findIndex((line, i) => i > start && line.startsWith('## '))
  return lines
    .slice(start + 1, end < 0 ? undefined : end)
    .join('\n')
    .trim()
}

/** Whether a section lists anything at all - an `[Unreleased]` holding only
 * its `### Added` headings, right after a release, has nothing to show. */
export function hasEntries(section: string): boolean {
  return /^\s*[-*]\s+\S/m.test(section)
}

/** The GitHub logins a section credits - who reported, asked for or
 * contributed something - each once, in the order they first appear. */
export function creditedLogins(section: string): string[] {
  const logins = [...section.matchAll(/(?<![\w/.])@([A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)/g)]
  return [...new Set(logins.map((match) => match[1]!))]
}

/** What the live section lists that the bundled one does not: for a
 * development build, which already carries part of `[Unreleased]`, the
 * part still to come. Compared line by line - an entry reworded since
 * counts as new, which errs on the side of showing it. Headings left with
 * nothing under them are dropped. */
export function notInBuild(live: string, bundled: string): string {
  const inBuild = new Set(
    bundled
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean),
  )
  const kept = live.split(/\r?\n/).filter((line) => {
    const trimmed = line.trim()
    return trimmed.startsWith('#') || !inBuild.has(trimmed)
  })
  return kept
    .filter((line, i) => {
      if (!line.trim().startsWith('#')) return true
      const next = kept.slice(i + 1).find((later) => later.trim())
      return next !== undefined && !next.trim().startsWith('#')
    })
    .join('\n')
    .trim()
}

/** `bundled` is the changelog this build was made with. A development
 * build has part of `[Unreleased]` in it already, so only the rest is
 * still to come. */
export function upcomingFrom(
  markdown: string,
  currentVersion: string,
  bundled = '',
): UpcomingChanges {
  let unreleased = unreleasedSection(markdown)
  if (isPrerelease(currentVersion)) unreleased = notInBuild(unreleased, unreleasedSection(bundled))
  return {
    unreleased: hasEntries(unreleased) ? unreleased : '',
    newer: parseChangelog(markdown).filter((entry) => isNewer(entry.version, currentVersion)),
  }
}

/** Fetched when the release notes dialog opens, so its version picker can
 * offer "Coming up" and any newer release only where there is something to
 * read. Throws on any failure; the dialog then offers neither. */
export async function fetchUpcoming(
  currentVersion: string,
  bundled = '',
): Promise<UpcomingChanges> {
  const response = await fetch(UPCOMING_URL, { cache: 'no-cache' })
  if (!response.ok) throw new Error(`Changelog request failed: ${response.status}`)
  return upcomingFrom(await response.text(), currentVersion, bundled)
}
