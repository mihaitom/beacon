<template>
  <div class="setting">
    <p class="setting__label">{{ $t('settings.deviceFormats') }}</p>
    <ul v-if="devices.length > 0" class="device-formats">
      <li v-for="device in devices" :key="device.key" class="device-formats__row">
        <span class="device-formats__tile" aria-hidden="true">
          <airplay-icon v-if="device.type === 'airplay'" />
          <v-icon v-else :icon="typeIcon(device.type)" size="19" />
        </span>
        <div class="device-formats__name">
          <span class="device-formats__title">{{ device.name }}</span>
          <span class="text-body-small text-medium-emphasis">{{ statusLine(device) }}</span>
        </div>
        <v-select
          class="device-formats__select"
          :model-value="store.ticked(device)"
          :items="optionsFor(device)"
          :placeholder="$t('settings.deviceFormatAuto')"
          :aria-label="$t('settings.deviceFormatFor', { name: device.name })"
          multiple
          chips
          persistent-placeholder
          variant="solo-filled"
          density="compact"
          hide-details
          @update:model-value="store.set(device, $event)"
        >
          <template #chip="{ item, props: chipProps }">
            <!-- MP3 is part of every list (stores/deviceFormats.ts), so it
             - carries a lock instead of a close button while others are
             - ticked. -->
            <v-chip
              v-bind="chipProps"
              size="small"
              variant="tonal"
              color="primary"
              :disabled="false"
              :closable="!isLocked(device, item.value)"
              :prepend-icon="isLocked(device, item.value) ? 'mdi-lock-outline' : undefined"
            >
              {{ item.title }}
            </v-chip>
          </template>
        </v-select>
      </li>
    </ul>
    <p v-else class="setting__hint">{{ $t('settings.deviceFormatsNone') }}</p>
    <p class="setting__hint">{{ $t('settings.deviceFormatsHint') }}</p>
  </div>
</template>

<script lang="ts">
import { useConnectStore } from '@/stores/connect'
import { usePlaybackStore } from '@/stores/playback'
import {
  DEVICE_FORMAT_LABELS,
  formatsFor,
  useDeviceFormatsStore,
  type DeviceFormat,
} from '@/stores/deviceFormats'
import { speakerKey } from '@/stores/equalizer'
import { TYPE_LABELS, TYPE_ORDER } from '@/components/connect/castMenuMixin'
import { TYPE_ICONS } from '@/components/connect/AvailableDeviceRow.vue'
import AirplayIcon from '@/components/connect/AirplayIcon.vue'
import type { DeviceType } from '@/services/connect/types'

interface DeviceRow {
  key: string
  name: string
  type: DeviceType
  typeLabel: string
}

// What connect converts to (core/state.py's _CONVERSION_ORDER), for the
// status line. Vorbis and Opus are only ever passed through.
const CONVERSION_ORDER: { format: DeviceFormat; bitrate: number | null }[] = [
  { format: 'flac', bitrate: null },
  { format: 'aac', bitrate: 256 },
  { format: 'mp3', bitrate: 320 },
]

/** The formats per speaker - see stores/deviceFormats.ts. Lists what
 * discovery has found, plus any speaker with a choice that is not around
 * right now, so a choice can always be taken back. A multiple v-select
 * with chips, as the other multi-choice settings: empty reads as its
 * placeholder, "Automatic", which is exactly what an empty list means. The
 * chips are tags of a selection here, not values in a spec sheet. */
export default {
  name: 'DeviceFormatsSetting',
  components: { AirplayIcon },
  computed: {
    store() {
      return useDeviceFormatsStore()
    },
    devices(): DeviceRow[] {
      const rows = new Map<string, DeviceRow>()
      const add = (type: DeviceType, name: string) => {
        const key = speakerKey({ type, name })
        if (!rows.has(key)) rows.set(key, { key, name, type, typeLabel: TYPE_LABELS[type] })
      }
      const found = useConnectStore().devices
      for (const type of TYPE_ORDER) {
        for (const device of found[type] ?? []) add(type, device.name)
      }
      for (const key of Object.keys(this.store.formats)) {
        const [type, ...name] = key.split(':')
        if (TYPE_ORDER.includes(type as DeviceType)) add(type as DeviceType, name.join(':'))
      }
      return [...rows.values()]
    },
    /** A quality limit decides a conversion's size itself, so the status
     * line only names the conversion where none is set. */
    hasQualityLimit(): boolean {
      return usePlaybackStore().castQuality.format !== 'original'
    },
  },
  methods: {
    typeIcon(type: DeviceType): string {
      return TYPE_ICONS[type] ?? 'mdi-speaker'
    },
    /** MP3 cannot be taken out while anything else is ticked: everything
     * falls back to it. Alone it can, which is back to automatic. */
    isLocked(device: DeviceRow, format: DeviceFormat): boolean {
      return format === 'mp3' && this.store.ticked(device).some((f) => f !== 'mp3')
    },
    optionsFor(
      device: DeviceRow,
    ): { title: string; value: DeviceFormat; props: { subtitle: string; disabled: boolean } }[] {
      return formatsFor(device.type).map((value) => ({
        title: DEVICE_FORMAT_LABELS[value],
        value,
        props: {
          subtitle: this.$t(`settings.deviceFormatNotes.${value}`),
          disabled: this.isLocked(device, value),
        },
      }))
    },
    statusLine(device: DeviceRow): string {
      const ticked = this.store.ticked(device)
      if (ticked.length === 0 || this.hasQualityLimit) return device.typeLabel
      const target = CONVERSION_ORDER.find((c) => ticked.includes(c.format))!
      const format = target.bitrate
        ? `${DEVICE_FORMAT_LABELS[target.format]} ${this.$t('settings.qualityBitrateItem', { value: target.bitrate })}`
        : DEVICE_FORMAT_LABELS[target.format]
      return `${device.typeLabel} · ${this.$t('settings.deviceFormatConvertsTo', { format })}`
    },
  },
}
</script>

<style scoped>
.device-formats {
  list-style: none;
  padding: 0;
  margin: 0 0 10px;
}

/* Tile, name and select in one row while there is room; the select drops
 * under the name on a narrow column, where three chips beside a name would
 * squeeze both. */
.device-formats__row {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) minmax(220px, 300px);
  align-items: center;
  column-gap: 12px;
  row-gap: 8px;
  padding: 10px 0;
}

.device-formats__row + .device-formats__row {
  border-top: 1px solid var(--beacon-hairline);
}

@container (max-width: 520px) {
  .device-formats__row {
    grid-template-columns: auto minmax(0, 1fr);
  }

  .device-formats__select {
    grid-column: 2;
  }
}

.device-formats {
  container-type: inline-size;
}

/* The kind of speaker in a small tile, as the phone's cast sheet marks a
 * row (MobileDevicePicker.vue). */
.device-formats__tile {
  display: grid;
  place-items: center;
  width: 35px;
  height: 35px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.07);
  color: rgba(var(--v-theme-on-surface), 0.75);
  font-size: 19px;
}

.device-formats__name {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.device-formats__title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
