import fs from 'node:fs'
import { createRequire } from 'node:module'
import path from 'node:path'
import { expect, it } from 'vitest'

// An override in pnpm-workspace.yaml forces a fixed version on packages that
// ask for an older one. Nothing says when they have caught up, so this fails
// on the update that makes an entry unnecessary, usually Dependabot's.

interface Manifest {
  name: string
  version: string
  dependencies?: Record<string, string>
  devDependencies?: Record<string, string>
  optionalDependencies?: Record<string, string>
}

const ROOT = path.resolve(import.meta.dirname, '../..')
const WORKSPACE = path.join(ROOT, 'pnpm-workspace.yaml')

const readManifest = (dir: string): Manifest =>
  JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8'))

// Both belong to electron-updater, which saves adding them for this test only.
const fromUpdater = createRequire(
  fs.realpathSync(path.join(ROOT, 'node_modules/electron-updater/package.json')),
)
const yaml: { load: (text: string) => unknown } = fromUpdater('js-yaml')
const semver: {
  intersects: (a: string, b: string) => boolean
  validRange: (range: string) => string | null
} = fromUpdater('semver')

/** Every installed package, found by following the links from package.json:
 *  node_modules/.pnpm also keeps versions that are no longer used. */
function installedPackages(): Manifest[] {
  const found = new Map<string, Manifest>()
  const follow = (modules: string, names: string[]) => {
    for (const name of names) {
      const link = path.join(modules, name)
      // Optional packages for another platform are not installed.
      if (!fs.existsSync(link)) continue
      const dir = fs.realpathSync(link)
      if (found.has(dir)) continue
      const manifest = readManifest(dir)
      found.set(dir, manifest)
      const siblings = dir.slice(0, -path.normalize(name).length - 1)
      follow(siblings, Object.keys(wanted(manifest)))
    }
  }
  const root = readManifest(ROOT)
  follow(path.join(ROOT, 'node_modules'), Object.keys({ ...wanted(root), ...root.devDependencies }))
  return [...found.values()]
}

const wanted = (manifest: Manifest) => ({
  ...manifest.dependencies,
  ...manifest.optionalDependencies,
})

/** `tar`, or `minimatch@>=7.0.0 <11.0.25` for only some of its versions. */
function parseSelector(selector: string) {
  const at = selector.indexOf('@', 1)
  return at < 0
    ? { name: selector, versions: '*' }
    : { name: selector.slice(0, at), versions: selector.slice(at + 1) }
}

const { overrides = {} } = yaml.load(fs.readFileSync(WORKSPACE, 'utf8')) as {
  overrides?: Record<string, string>
}
const packages = installedPackages()

it.each(Object.entries(overrides))('still has to force %s to %s', (selector, forced) => {
  const { name, versions } = parseSelector(selector)
  const heldBack = packages.filter((manifest) => {
    const range = wanted(manifest)[name]
    return (
      range !== undefined &&
      semver.validRange(range) !== null &&
      semver.intersects(range, versions) &&
      !semver.intersects(range, forced)
    )
  })
  expect(
    heldBack.map((manifest) => `${manifest.name}@${manifest.version}`),
    `Every package allows ${name} ${forced} by itself now: ` +
      `take "${selector}" out of the overrides in pnpm-workspace.yaml and run pnpm install`,
  ).not.toEqual([])
})
