import type { PathMove } from '@/services/connect/filePaths'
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
  /** Files left out, of 'more'. */
  count: number
}

export interface PathTrees {
  before: TreeRow[]
  after: TreeRow[]
}

/** Files shown of those that go from one folder to another together. */
const SHOWN = 3

function split(path: string): [folder: string, name: string] {
  const at = path.lastIndexOf('/')
  return [path.slice(0, Math.max(at, 0)), path.slice(at + 1)]
}

/** A file's name, marked by word where the other one differs, whole where
 * words do not show it. The ending is apart, or the last word would always go
 * with it. */
function nameParts(name: string, other: string): NamePart[] {
  if (name === other) return [{ text: name, marked: false }]
  const dot = name.lastIndexOf('.')
  const ending = dot > 0 ? name.slice(dot) : ''
  const spaceless = (text: string): string => text.replace(/\s+/g, '')
  if (!ending || !other.endsWith(ending) || spaceless(name) === spaceless(other))
    return [{ text: name, marked: true }]
  // Seen from the other one: what is new is what only this one has. What it
  // lacks is marked on the other side.
  const parts = wordDiff(other.slice(0, -ending.length), name.slice(0, -ending.length))
    .filter(({ kind }) => kind !== 'gone')
    .map(({ text, kind }) => ({ text, marked: kind === 'new' }))
  return [...parts, { text: ending, marked: false }]
}

interface Folder {
  folders: Map<string, Folder>
  files: TreeRow[]
  hidden: number
}

const empty = (): Folder => ({ folders: new Map(), files: [], hidden: 0 })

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
      const row = { key: `d:${at}`, path: at, parts, depth, beside: false, count: 0 }
      rows.push({ ...row, kind: 'folder' })
      walk(child, at, depth + 1)
    }
    for (const file of folder.files) rows.push({ ...file, depth })
    if (folder.hidden) {
      const row = { key: `m:${path}`, path: '', parts: [], depth, beside: false }
      rows.push({ ...row, kind: 'more', count: folder.hidden })
    }
  }
  walk(root, '', 0)
  return rows
}

/**
 * Where files are and where they go, as two folder trees. Marked is what the
 * other tree has not. Of many files going the same way the first few stand
 * for all, the same ones in both trees, unless all are asked for.
 */
export function pathTrees(moves: PathMove[], all = false): PathTrees {
  const ways = new Map<string, number>()
  const wayOf = ({ from, to }: PathMove): string => `${split(from)[0]}\0${split(to)[0]}`
  for (const move of moves) ways.set(wayOf(move), (ways.get(wayOf(move)) ?? 0) + 1)

  const [before, after] = [empty(), empty()]
  const [befores, afters] = [new Set<string>(), new Set<string>()]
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
    const row = { kind: 'file' as const, depth: 0, beside: !move.song, count: 0 }
    source.files.push({
      ...row,
      key: `f:${move.from}`,
      path: move.from,
      parts: nameParts(fromName, toName),
    })
    target.files.push({
      ...row,
      key: `f:${move.to}`,
      path: move.to,
      parts: nameParts(toName, fromName),
    })
  }
  return { before: rowsOf(before, afters), after: rowsOf(after, befores) }
}
