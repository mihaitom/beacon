import type { PathMove, RenamePlan } from '@/services/connect/filePaths'
import { wordDiff } from './wordDiff'

/** A piece of a name; marked where the other side has something else. */
export interface NamePart {
  text: string
  marked: boolean
}

/** One line of a folder tree, from the top down. */
export interface TreeRow {
  key: string
  depth: number
  kind: 'folder' | 'file' | 'more'
  /** The whole path below the library, '' for 'more'. */
  path: string
  parts: NamePart[]
  /** Not a song's file but one beside it, a cover for example. */
  beside: boolean
  /** Files left out, of 'more', */
  count: number
  /** and whether they can be shown. */
  here: boolean
}

export interface PathTrees {
  before: TreeRow[]
  after: TreeRow[]
}

/** What the trees need of a plan. */
export type TreePlan = Pick<RenamePlan, 'moves'> &
  Partial<Pick<RenamePlan, 'moreFrom' | 'moreTo' | 'existing'>>

/** Files shown of those that go from one folder to another together. */
const SHOWN = 3

function split(path: string): [folder: string, name: string] {
  const at = path.lastIndexOf('/')
  return [path.slice(0, Math.max(at, 0)), path.slice(at + 1)]
}

/** A file's old and new name, marked by word where they differ, whole where
 * words do not show it. The ending is apart, or the last word would always
 * go with it. */
function nameParts(from: string, to: string): { from: NamePart[]; to: NamePart[] } {
  const whole = (marked: boolean) => ({
    from: [{ text: from, marked }],
    to: [{ text: to, marked }],
  })
  if (from === to) return whole(false)
  const dot = from.lastIndexOf('.')
  const ending = dot > 0 ? from.slice(dot) : ''
  const spaceless = (text: string): string => text.replace(/\s+/g, '')
  if (!ending || !to.endsWith(ending) || spaceless(from) === spaceless(to)) return whole(true)
  // One comparison for both: words that changed places could stay in either.
  const diff = wordDiff(from.slice(0, -ending.length), to.slice(0, -ending.length), true)
  const side = (without: string): NamePart[] => [
    ...diff
      .filter(({ kind }) => kind !== without)
      .map(({ text, kind }) => ({ text, marked: kind !== 'same' })),
    { text: ending, marked: false },
  ]
  return { from: side('new'), to: side('gone') }
}

interface Folder {
  folders: Map<string, Folder>
  files: TreeRow[]
  hidden: number
  /** Files not even sent. */
  elsewhere: number
}

const empty = (): Folder => ({ folders: new Map(), files: [], hidden: 0, elsewhere: 0 })

function folderAt(root: Folder, path: string): Folder {
  let at = root
  for (const name of path ? path.split('/') : []) {
    if (!at.folders.has(name)) at.folders.set(name, empty())
    at = at.folders.get(name)!
  }
  return at
}

/** The folder and all above it. */
function withParents(folder: string): string[] {
  const names = folder ? folder.split('/') : []
  return names.map((_, index) => names.slice(0, index + 1).join('/'))
}

function rowsOf(root: Folder, others: Set<string>): TreeRow[] {
  const rows: TreeRow[] = []
  const walk = (folder: Folder, path: string, depth: number): void => {
    for (const [name, child] of folder.folders) {
      const at = path ? `${path}/${name}` : name
      const parts = [{ text: name, marked: !others.has(at) }]
      const row = { key: `d:${at}`, path: at, parts, depth, beside: false, count: 0, here: true }
      rows.push({ ...row, kind: 'folder' })
      walk(child, at, depth + 1)
    }
    for (const file of folder.files) rows.push({ ...file, depth })
    const count = folder.hidden + folder.elsewhere
    if (count) {
      const row = { key: `m:${path}`, path: '', parts: [], depth, beside: false }
      rows.push({ ...row, kind: 'more', count, here: folder.hidden > 0 })
    }
  }
  walk(root, '', 0)
  return rows
}

/**
 * Where files are and where they go, as two folder trees. Marked are folders
 * these files leave, and on the other side new ones. Of many files going the same way the first few stand
 * for all, the same ones in both trees, unless all are asked for.
 */
export function pathTrees(plan: TreePlan, all = false): PathTrees {
  const { moves } = plan
  const ways = new Map<string, number>()
  const wayOf = ({ from, to }: PathMove): string => `${split(from)[0]}\0${split(to)[0]}`
  for (const move of moves) ways.set(wayOf(move), (ways.get(wayOf(move)) ?? 0) + 1)

  const [before, after] = [empty(), empty()]
  const [befores, afters] = [new Set(plan.existing), new Set<string>()]
  const drawn = new Map<string, number>()
  for (const move of moves) {
    const [fromFolder, fromName] = split(move.from)
    const [toFolder, toName] = split(move.to)
    withParents(fromFolder).forEach((path) => befores.add(path))
    withParents(toFolder).forEach((path) => afters.add(path))
    const [source, target] = [folderAt(before, fromFolder), folderAt(after, toFolder)]

    const way = wayOf(move)
    const place = drawn.get(way) ?? 0
    drawn.set(way, place + 1)
    // "1 more" takes the line the file itself would.
    if (!all && place >= SHOWN && ways.get(way)! > SHOWN + 1) {
      source.hidden += 1
      target.hidden += 1
      continue
    }
    const names = nameParts(fromName, toName)
    const row = { kind: 'file' as const, depth: 0, beside: !move.song, count: 0, here: true }
    source.files.push({
      ...row,
      key: `f:${move.from}`,
      path: move.from,
      parts: names.from,
    })
    target.files.push({
      ...row,
      key: `f:${move.to}`,
      path: move.to,
      parts: names.to,
    })
  }
  for (const [folder, count] of Object.entries(plan.moreFrom ?? {}))
    folderAt(before, folder).elsewhere = count
  for (const [folder, count] of Object.entries(plan.moreTo ?? {}))
    folderAt(after, folder).elsewhere = count
  return { before: rowsOf(before, afters), after: rowsOf(after, befores) }
}
