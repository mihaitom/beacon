import { defineStore } from 'pinia'
import { accountScopedKey } from '@/services/accountKey'
import type { ConnectDeviceRef, DeviceType } from '@/services/connect/types'
import { speakerKey } from '@/stores/equalizer'

/** The format the listener picked for a speaker (Settings > Casting).
 *
 * A device's own word on what it plays is not always true - a DLNA receiver
 * can list AAC and play it as silence - and nothing it reports says whether
 * sound comes out. So the listener can name the best format a speaker
 * plays reliably, and connect sends it nothing better
 * (connect/core/state.py's DEVICE_FORMATS). Follows the account like the
 * speakers' equalizers, since it is about the speaker. */

export type DeviceFormat = 'flac' | 'aac' | 'mp3'
export type DeviceFormatChoice = DeviceFormat | 'auto'

export const DEVICE_FORMATS: DeviceFormat[] = ['flac', 'aac', 'mp3']

/** AirPlay decodes no AAC at all (connect's AirPlayDelivery), so it is not
 * offered there. */
export function formatsFor(type: DeviceType): DeviceFormat[] {
  return type === 'airplay' ? DEVICE_FORMATS.filter((f) => f !== 'aac') : DEVICE_FORMATS
}

const KEY = 'beacon.deviceFormats'

export function sanitizeDeviceFormats(value: unknown): Record<string, DeviceFormat> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {}
  return Object.fromEntries(
    Object.entries(value as Record<string, unknown>).filter(
      (entry): entry is [string, DeviceFormat] => DEVICE_FORMATS.includes(entry[1] as DeviceFormat),
    ),
  )
}

function load(): Record<string, DeviceFormat> {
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
    choice:
      (state) =>
      (device: ConnectDeviceRef): DeviceFormatChoice =>
        state.formats[speakerKey(device)] ?? 'auto',
    /** As connect takes it with every /play and /play-url. */
    castPayload: (state): Record<string, DeviceFormat> => ({ ...state.formats }),
  },
  actions: {
    set(device: ConnectDeviceRef, choice: DeviceFormatChoice): void {
      const formats = { ...this.formats }
      if (choice === 'auto') delete formats[speakerKey(device)]
      else formats[speakerKey(device)] = choice
      this.setAll(formats)
    },

    /** Also what a pull from another device lands in. Pushes to the account
     * and, while casting, to the session - taken over from the next song on,
     * as with the equalizer. */
    setAll(formats: Record<string, DeviceFormat>): void {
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
