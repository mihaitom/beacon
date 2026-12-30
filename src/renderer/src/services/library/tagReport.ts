import { getOwnLibrarySettings, listLibraries } from '@/services/connect/ownLibrary'
import { storeCountry } from '@/services/connect/previews'
import {
  getAcoustId,
  getTagChangeFiles,
  listTagChanges,
  type TagChangedFile,
  type TagChangeSummary,
  type TagFile,
} from '@/services/connect/tagging'
import { reportHeader } from '@/services/diagnosticsReport'

/** What to attach to a bug report about tags: the files, what was found for
 * them and what was chosen. The answers of MusicBrainz and AcoustID are in
 * it as they came, since they are others by the time somebody looks. */

export interface TagReportParts {
  /** The page it was made on. */
  about: 'album' | 'song'
  /** What it is about, as the history knows it. Absent for songs that are
   * in no library yet. */
  history?: { album?: string; song?: string }
  files: readonly TagFile[]
  /** Whatever else the page knows. */
  [part: string]: unknown
}

/** As many of the last changes as say how it came to this. */
const CHANGES = 10

/** Left out wherever they are: names of libraries and accounts (`losing`),
 * pictures, and what only the server that gave it understands. */
const LEFT_OUT = new Set(['library', 'libraryId', 'losing', 'revision', 'thumbnail', 'coverArt'])

interface Change extends TagChangeSummary {
  files: TagChangedFile[]
}

/** The last changes, of each only what it did to these files: one save can be
 * about a thousand others. From the newest back, as renaming moved them. */
async function lastChanges(
  of: { album?: string; song?: string },
  files: readonly TagFile[],
): Promise<Change[]> {
  const { changes } = await listTagChanges({ ...of, limit: CHANGES })
  const paths = new Set(files.map(({ path }) => path))
  const read: Change[] = []
  for (const change of changes) {
    const changed = await getTagChangeFiles(change.id, 0, change.total)
    const theirs = changed.filter(({ path, toPath }) => paths.has(path) || paths.has(toPath ?? ''))
    for (const { path } of theirs) paths.add(path)
    read.push({ ...change, files: theirs })
  }
  return read
}

/** How files are named in the libraries these are in. */
async function pathPatterns(files: readonly TagFile[]): Promise<string[]> {
  const theirs = new Set(files.map(({ libraryId }) => libraryId))
  const libraries = (await listLibraries()).filter(({ id }) => theirs.has(id))
  return [...new Set(libraries.map(({ pattern }) => pattern ?? ''))]
}

/** The report as the text of its file. What cannot be read is named in it
 * instead: without the history it still says most. */
export async function tagReport({ history, ...parts }: TagReportParts): Promise<string> {
  const notRead: string[] = []
  const orNothing = <T>(what: string, asked: Promise<T>): Promise<T | undefined> =>
    asked.catch((error) => {
      console.warn(`[tagging] the report is without the ${what}:`, error)
      notRead.push(what)
      return undefined
    })
  const [settings, patterns, acoustid, changes] = await Promise.all([
    orNothing('settings', getOwnLibrarySettings()),
    orNothing('path patterns', pathPatterns(parts.files)),
    orNothing('state of AcoustID', getAcoustId()),
    history ? orNothing('history', lastChanges(history, parts.files)) : undefined,
  ])
  const report = {
    beacon: reportHeader(),
    made: new Date().toISOString(),
    ...parts,
    settings: {
      tagPreferences: settings?.tagPreferences,
      librariesApart: settings?.librariesApart,
      pathPatterns: patterns,
      // Never more of it: a link to approve a key may be in there.
      acoustid: acoustid?.state,
      storeCountry: storeCountry(),
    },
    history: changes,
    ...(notRead.length ? { notRead } : {}),
  }
  return JSON.stringify(report, (key, value) => (LEFT_OUT.has(key) ? undefined : value), 2)
}
