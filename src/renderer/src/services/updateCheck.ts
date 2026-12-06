import packageJson from '../../../../package.json'
import { GITHUB_REPO } from './project'

export interface UpdateCheckResult {
  available: boolean
  latestVersion: string | null
  releaseUrl: string | null
  /** The release's tag (`v1.15.0-dev.3`), which the desktop app downloads. */
  tag: string | null
}

const NONE: UpdateCheckResult = {
  available: false,
  latestVersion: null,
  releaseUrl: null,
  tag: null,
}

/** Which builds a copy of Beacon hears of: releases only, or the
 * development builds as well. */
export type UpdateChannel = 'release' | 'dev'

interface ParsedVersion {
  core: number[]
  /** `-dev.3` as ['dev', 3]; empty for a release. */
  pre: (string | number)[]
}

function parseVersion(version: string): ParsedVersion {
  const [core = '', pre] = version.replace(/^v/, '').split('+')[0]!.split(/-(.*)/s)
  return {
    core: core.split('.').map(Number),
    pre: pre ? pre.split('.').map((part) => (/^\d+$/.test(part) ? Number(part) : part)) : [],
  }
}

/** SemVer precedence: <0 when `a` comes first. A pre-release comes before
 * the release it leads up to (1.15.0-dev.5 < 1.15.0), and its numbered
 * parts compare as numbers (dev.12 > dev.5). */
export function compareVersions(a: string, b: string): number {
  const va = parseVersion(a)
  const vb = parseVersion(b)
  for (let i = 0; i < Math.max(va.core.length, vb.core.length); i++) {
    const diff = (va.core[i] ?? 0) - (vb.core[i] ?? 0)
    if (diff !== 0) return diff
  }
  if (!va.pre.length || !vb.pre.length) return vb.pre.length - va.pre.length
  for (let i = 0; i < Math.max(va.pre.length, vb.pre.length); i++) {
    const pa = va.pre[i]
    const pb = vb.pre[i]
    if (pa === undefined) return -1
    if (pb === undefined) return 1
    if (pa === pb) continue
    if (typeof pa === 'number' && typeof pb === 'number') return pa - pb
    // Numbers before words, words alphabetically.
    if (typeof pa === 'number') return -1
    if (typeof pb === 'number') return 1
    return pa < pb ? -1 : 1
  }
  return 0
}

/** True if `latest` is newer than `current`. */
export function isNewer(latest: string, current: string): boolean {
  return compareVersions(latest, current) > 0
}

/** A development build (`1.15.0-dev.3`), not a release. */
export function isPrerelease(version: string): boolean {
  return parseVersion(version).pre.length > 0
}

/** The channel a copy is on until somebody picks one: whatever kind of
 * build it is. */
export function defaultChannel(version: string): UpdateChannel {
  return isPrerelease(version) ? 'dev' : 'release'
}

interface GithubRelease {
  tag_name?: unknown
  html_url?: unknown
  draft?: unknown
}

/** The release channel hears only of releases - GitHub's "latest" never is
 * a pre-release. The dev channel hears of the highest version of all,
 * which is the next development build or the release that ends its run. */
async function fetchNewestRelease(channel: UpdateChannel): Promise<GithubRelease | null> {
  const base = `https://api.github.com/repos/${GITHUB_REPO}/releases`
  if (channel === 'release') {
    const response = await fetch(`${base}/latest`)
    return response.ok ? ((await response.json()) as GithubRelease) : null
  }
  const response = await fetch(`${base}?per_page=30`)
  if (!response.ok) return null
  const releases = ((await response.json()) as GithubRelease[]).filter(
    (release) => typeof release.tag_name === 'string' && !release.draft,
  )
  if (!releases.length) return null
  return releases.reduce((newest, release) =>
    isNewer(release.tag_name as string, newest.tag_name as string) ? release : newest,
  )
}

/** Checks this repo's GitHub Releases for a version newer than the one
 * running, on `channel`. The one place that decides what the newest version
 * is: the Settings card shows it, and the desktop app downloads exactly that
 * release (stores/update.ts, src/main/index.ts), so the two cannot disagree.
 *
 * Fails silently (network error, no releases published yet, rate-limited) —
 * this is a nice-to-have, not core functionality worth surfacing an error
 * for; the caller just gets `available: false`, same as "no update". */
export async function checkForUpdate(
  currentVersion: string = packageJson.version,
  channel: UpdateChannel = defaultChannel(currentVersion),
): Promise<UpdateCheckResult> {
  try {
    const release = await fetchNewestRelease(channel)
    const tag = typeof release?.tag_name === 'string' ? release.tag_name : null
    if (!tag) return NONE
    const latestVersion = tag.replace(/^v/, '')
    if (!isNewer(latestVersion, currentVersion)) return NONE
    return {
      available: true,
      latestVersion,
      releaseUrl: typeof release?.html_url === 'string' ? release.html_url : null,
      tag,
    }
  } catch {
    return NONE
  }
}
