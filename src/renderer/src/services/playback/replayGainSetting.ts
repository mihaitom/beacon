/** The ReplayGain choice, kept on its own and synced with the account like
 * the other playback settings. It used to ride along in the resume
 * snapshot (persistence.ts), which signing out and a library set up anew
 * throw away, and which stays on the device it was made on. */
import { accountScopedKey } from '@/services/accountKey'
import {
  PREAMP_MAX,
  PREAMP_MIN,
  type ReplayGainMode,
  type ReplayGainSettings,
} from '@/services/replayGain'
import { loadPersisted } from './persistence'

const KEY = 'beacon.replaygain'
const MODES: readonly ReplayGainMode[] = ['off', 'song', 'album']

export function sanitizeReplayGain(value: unknown): ReplayGainSettings {
  const raw = (value ?? {}) as { mode?: unknown; preamp?: unknown }
  // 'track' is what 'song' was called before Tracks became Songs.
  const named = raw.mode === 'track' ? 'song' : raw.mode
  const mode = MODES.includes(named as ReplayGainMode) ? (named as ReplayGainMode) : 'off'
  const preamp = Number(raw.preamp)
  return {
    mode,
    preamp: Number.isFinite(preamp) ? Math.min(PREAMP_MAX, Math.max(PREAMP_MIN, preamp)) : 0,
  }
}

export function loadReplayGain(): ReplayGainSettings {
  try {
    const stored = localStorage.getItem(accountScopedKey(KEY))
    if (stored) return sanitizeReplayGain(JSON.parse(stored))
  } catch {
    return sanitizeReplayGain(null)
  }
  // Not set since it moved here: the resume snapshot still has it, until
  // its next save, which leaves it out.
  const snapshot = loadPersisted()
  const migrated = sanitizeReplayGain(
    snapshot && { mode: snapshot.replayGainMode, preamp: snapshot.replayGainPreamp },
  )
  if (snapshot) writeLocally(migrated)
  return migrated
}

function writeLocally(settings: ReplayGainSettings): void {
  try {
    localStorage.setItem(accountScopedKey(KEY), JSON.stringify(settings))
  } catch {
    // Non-critical - the setting just doesn't survive to the next launch.
  }
}

export function saveReplayGain(settings: ReplayGainSettings): void {
  writeLocally(settings)
  // Dynamic import for the circular import stores/radioSettings.ts
  // documents.
  void import('@/services/connect/accountSettings').then(({ pushAccountSettings }) =>
    pushAccountSettings({ replayGain: settings }).catch(() => {}),
  )
}
