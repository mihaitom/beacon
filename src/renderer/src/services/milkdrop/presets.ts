import type { MilkdropPreset } from 'butterchurn'
import BUILTIN_INDEX from '@/assets/milkdrop/index.json'
import type { OrbitTarget } from '@/services/milkdrop/orbits'
import type { LyricsAs } from '@/services/milkdrop/lyricPicture'
import type { MilkdropCaption } from '@/services/milkdrop/captions'

/** A preset file as it sits in assets/milkdrop/presets/: Butterchurn's
 * converted preset plus the name its author gave it, which the file name
 * cannot carry (it is a slug, so it survives every file system). */
export interface MilkdropPresetFile {
  name: string
  preset: MilkdropPreset
  /** Points a preset of Beacon's own zooms into deeper than floats reach,
   * one row each of its `sampler_orbit` - see orbits.ts. */
  orbits?: OrbitTarget[]
  /** What a preset of Beacon's own can say about what is on screen - see
   * captions.ts. */
  captions?: MilkdropCaption[]
  /** Whether it reports how far it has zoomed in - see captions.ts. */
  reportsZoom?: boolean
  /** What it does with the lyrics, if not only read their picture. */
  lyricsAs?: LyricsAs
}

/** One preset to pick from: one Beacon ships (`builtin:<slug>`) or one the
 * listener uploaded (`custom:<id>`, kept by connect). */
export interface MilkdropPresetEntry {
  key: string
  name: string
  custom: boolean
  /** Whether it is hard on the graphics card - see index.json. */
  demanding: boolean
  /** Whether it is made for the lyrics, and best seen with them. */
  lyrics?: boolean
}

const BUILTIN_PREFIX = 'builtin:'
const CUSTOM_PREFIX = 'custom:'

// Lazy, one chunk per preset: only the one on screen is ever downloaded.
// The names come from index.json, so the list needs none of these loaded.
// Compiled (see vite.milkdrop-presets.ts): their equations arrive as real
// functions, which the party guest page's Content-Security-Policy needs.
const PRESET_FILES = import.meta.glob<MilkdropPresetFile>('@/assets/milkdrop/presets/*.json', {
  query: '?compiled',
  import: 'default',
})

function builtinFile(slug: string): (() => Promise<MilkdropPresetFile>) | undefined {
  return Object.entries(PRESET_FILES).find(([path]) => path.endsWith(`/${slug}.json`))?.[1]
}

// In index.json's order: Beacon's own first, the rest by name. `demanding`
// there marks the ones that took over 4 ms a frame at 2560x1440 on a
// current graphics card (Nov 2026), where the rest took 0.8 to 3.7 -
// measured at their most expensive, a Milky Way nebula or a Fractal Zoom
// at full depth. On a weaker card that is the difference between smooth
// and a lowered resolution.
export const BUILTIN_PRESETS: readonly MilkdropPresetEntry[] = (
  BUILTIN_INDEX as { slug: string; name: string; demanding?: boolean; lyrics?: boolean }[]
).map(({ slug, name, demanding, lyrics }) => ({
  key: BUILTIN_PREFIX + slug,
  name,
  custom: false,
  demanding: demanding === true,
  lyrics: lyrics === true,
}))

/** Whether `key` is a built-in preset marked demanding; an uploaded one is
 * not known without measuring it. */
export function isDemandingPreset(key: string): boolean {
  return BUILTIN_PRESETS.some((entry) => entry.key === key && entry.demanding)
}

export function isMadeForLyrics(key: string): boolean {
  return BUILTIN_PRESETS.some((entry) => entry.key === key && entry.lyrics)
}

export function customPresetKey(id: string): string {
  return CUSTOM_PREFIX + id
}

/** The connect id behind a custom preset's key, or null for a built-in one. */
export function customPresetId(key: string): string | null {
  return key.startsWith(CUSTOM_PREFIX) ? key.slice(CUSTOM_PREFIX.length) : null
}

/** Whether a stored key names a built-in preset Beacon no longer ships, so
 * a choice saved before an update is let go rather than leaving the
 * picture empty. */
export function isRetiredPreset(key: string): boolean {
  return key.startsWith(BUILTIN_PREFIX) && !BUILTIN_PRESETS.some((entry) => entry.key === key)
}

/** The preset a seed in [0, 1) stands for, never the one already showing
 * when there is any other: a new song that rolled the current preset again
 * would look like no change at all. */
export function pickPresetKey(
  keys: readonly string[],
  seed: number,
  current: string | null,
): string | null {
  if (keys.length === 0) return null
  const index = Math.min(keys.length - 1, Math.floor(seed * keys.length))
  const key = keys[index]!
  if (key !== current || keys.length === 1) return key
  return keys[(index + 1) % keys.length]!
}

/** What an automatic change picks from: the preferred presets that still
 * exist, or every preset while none is preferred. */
export function presetPool(
  all: readonly MilkdropPresetEntry[],
  preferred: readonly string[],
): string[] {
  const keys = all.map((entry) => entry.key)
  const wanted = new Set(preferred)
  const pool = keys.filter((key) => wanted.has(key))
  return pool.length > 0 ? pool : keys
}

// Uploaded presets don't change under their id once stored (a change is a
// new upload), so one fetch per session is enough.
const customCache = new Map<string, Promise<MilkdropPresetFile>>()

export async function loadPresetFile(key: string): Promise<MilkdropPresetFile> {
  const id = customPresetId(key)
  if (id !== null) {
    let pending = customCache.get(id)
    if (!pending) {
      // Loaded on demand: the party guest page shows only shipped presets
      // and must not pull in the app's connect client.
      pending = import('@/services/connect/milkdropPresets')
        .then(({ getMilkdropPreset }) => getMilkdropPreset(id))
        .then(({ name, preset }) => ({ name, preset }))
      customCache.set(id, pending)
      pending.catch(() => customCache.delete(id))
    }
    return pending
  }
  const load = key.startsWith(BUILTIN_PREFIX)
    ? builtinFile(key.slice(BUILTIN_PREFIX.length))
    : undefined
  if (!load) throw new Error(`Unknown Milkdrop preset: ${key}`)
  return load()
}
