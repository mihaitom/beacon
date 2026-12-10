// Which Milkdrop preset is on screen and when it changes - for the app's
// Now Playing (views/NowPlayingView.vue) and the party guest page.
import { drawableHere, tooHeavyHere } from '@/services/milkdrop/deviceLimits'
import { isRetiredPreset, pickPresetKey } from '@/services/milkdrop/presets'
import type { MilkdropSettings } from '@/stores/milkdrop'

/** Whether a stored or picked key can be shown here: still shipped, and
 * not one this device has already failed to draw. */
export function presetUsable(key: string | null): key is string {
  return key !== null && !isRetiredPreset(key) && !tooHeavyHere().has(key)
}

/** Another preset from `pool` at random, of those this device can draw,
 * never the current one while there is any other. */
export function pickDrawablePreset(
  pool: readonly string[],
  current: string | null,
  seed: number = Math.random(),
): string | null {
  return pickPresetKey(drawableHere(pool), seed, current)
}

/** The preset Milkdrop starts on: the account's fixed choice, else the one
 * shown last, else - or when that one cannot be drawn here - a new pick. */
export function presetOnStart(
  stored: string | null,
  current: string | null,
  pool: readonly string[],
  seed: number = Math.random(),
): string | null {
  const candidate = stored ?? current
  return presetUsable(candidate) ? candidate : pickDrawablePreset(pool, current, seed)
}

/** Whether the preset on screen has to make way after the pool changed:
 * a new preferred list that leaves it out moves on to one of its own. */
export function presetLeftPool(current: string | null, pool: readonly string[]): boolean {
  return !current || !drawableHere(pool).includes(current)
}

/** Seconds between automatic changes, 0 for none: only in 'time' mode, and
 * only while Milkdrop is showing and the music plays. */
export function switchTimerSeconds(
  settings: Pick<MilkdropSettings, 'switchMode' | 'intervalSeconds'>,
  showing: boolean,
  playing: boolean,
): number {
  return showing && playing && settings.switchMode === 'time' ? settings.intervalSeconds : 0
}
