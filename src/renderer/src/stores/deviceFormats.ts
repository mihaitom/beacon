import { defineStore } from 'pinia'
import { accountScopedKey } from '@/services/accountKey'
import type { ConnectDeviceRef, DeviceType } from '@/services/connect/types'
import { speakerKey } from '@/stores/equalizer'

/** The formats the listener ticked for a speaker (Settings > Casting).
 *
 * A device's own word on what it plays is not always true - a DLNA receiver
 * can list AAC and play it as silence - and nothing it reports says whether
 * sound comes out. So the listener can tick what a speaker plays reliably:
 * only those pass untouched, connect converts the rest to the best of them,
 * and FLAC also stands for gapless and crossfade going out lossless
 * (connect/core/state.py's DEVICE_FORMATS). MP3 is always in, since every
 * fallback lands on it. Nothing ticked is automatic. Follows the account
 * like the speakers' equalizers, since it is about the speaker. */

export type DeviceFormat = 'flac' | 'aac' | 'mp3' | 'vorbis' | 'opus'

export const DEVICE_FORMATS: DeviceFormat[] = ['flac', 'aac', 'mp3', 'vorbis', 'opus']

export const DEVICE_FORMAT_LABELS: Record<DeviceFormat, string> = {
  flac: 'FLAC',
  aac: 'AAC',
  mp3: 'MP3',
  vorbis: 'Ogg Vorbis',
  opus: 'Opus',
}

// What each kind of speaker can decode at all - connect's PLAYABLE_CODECS
// per delivery class. A format outside it is not offered.
const PLAYABLE: Record<DeviceType, DeviceFormat[]> = {
  sonos: ['flac', 'aac', 'mp3', 'vorbis'],
  dlna: ['flac', 'aac', 'mp3', 'vorbis'],
  chromecast: ['flac', 'aac', 'mp3', 'vorbis', 'opus'],
  airplay: ['flac', 'mp3', 'vorbis'],
}

export function formatsFor(type: DeviceType): DeviceFormat[] {
  return PLAYABLE[type]
}

/** A ticked list as connect takes it: known formats only, in a fixed
 * order, MP3 among them. Empty stays empty - that is automatic. */
export function normalizeFormats(value: unknown): DeviceFormat[] {
  if (!Array.isArray(value)) return []
  const ticked = DEVICE_FORMATS.filter((f) => value.includes(f))
  return ticked.length === 0 ? [] : DEVICE_FORMATS.filter((f) => f === 'mp3' || ticked.includes(f))
}

export function sanitizeDeviceFormats(value: unknown): Record<string, DeviceFormat[]> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {}
  return Object.fromEntries(
    Object.entries(value as Record<string, unknown>)
      .map(([key, ticked]) => [key, normalizeFormats(ticked)] as const)
      .filter(([, ticked]) => ticked.length > 0),
  )
}

const KEY = 'beacon.deviceFormats'

function load(): Record<string, DeviceFormat[]> {
  try {
    const stored = localStorage.getItem(accountScopedKey(KEY))
    return sanitizeDeviceFormats(stored ? JSON.parse(stored) : null)
  } catch {
    return {}
  }
}

export const useDeviceFormatsStore = defineStore('deviceFormats', {
  state: () => ({ formats: load() }),
  getters: {
    /** What is ticked for this speaker; empty for automatic. */
    ticked:
      (state) =>
      (device: ConnectDeviceRef): DeviceFormat[] =>
        state.formats[speakerKey(device)] ?? [],
    /** As connect takes it with every /play and /play-url. */
    castPayload: (state): Record<string, DeviceFormat[]> => ({ ...state.formats }),
  },
  actions: {
    set(device: ConnectDeviceRef, ticked: DeviceFormat[]): void {
      this.setAll({ ...this.formats, [speakerKey(device)]: ticked })
    },

    /** Also what a pull from another device lands in. Pushes to the account
     * and, while casting, to the session - taken over from the next song on,
     * as with the equalizer. */
    setAll(formats: Record<string, unknown>): void {
      this.formats = sanitizeDeviceFormats(formats)
      try {
        localStorage.setItem(accountScopedKey(KEY), JSON.stringify(this.formats))
      } catch {
        // Non-critical - the choice just doesn't survive to the next launch.
      }
      // Dynamic imports and a late read, as in stores/equalizer.ts.
      void import('@/services/connect/accountSettings').then(({ pushAccountSettings }) =>
        pushAccountSettings({ speakerFormats: this.formats }).catch(() => {}),
      )
      void import('@/stores/connect').then(({ useConnectStore }) => {
        if (!useConnectStore().isActive) return
        void import('@/services/connect/playback').then(({ updateDeviceFormats }) =>
          updateDeviceFormats(this.castPayload).catch(() => {}),
        )
      })
    },

    /** See services/accountScopedStores.ts. */
    reloadForAccount(): void {
      this.formats = load()
    },
  },
})
