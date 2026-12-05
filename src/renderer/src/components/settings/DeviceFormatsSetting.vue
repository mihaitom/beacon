<template>
  <div class="setting">
    <p class="setting__label">{{ $t('settings.deviceFormats') }}</p>
    <ul v-if="devices.length > 0" class="device-formats">
      <li v-for="device in devices" :key="device.key" class="device-formats__row">
        <div class="device-formats__name">
          <span>{{ device.name }}</span>
          <span class="text-body-small text-medium-emphasis">{{ device.typeLabel }}</span>
        </div>
        <v-select
          class="device-formats__select"
          :model-value="store.choice(device)"
          :items="optionsFor(device.type)"
          :aria-label="$t('settings.deviceFormatFor', { name: device.name })"
          variant="solo-filled"
          density="compact"
          hide-details
          @update:model-value="store.set(device, $event)"
        />
      </li>
    </ul>
    <p v-else class="setting__hint">{{ $t('settings.deviceFormatsNone') }}</p>
    <p class="setting__hint">{{ $t('settings.deviceFormatsHint') }}</p>
  </div>
</template>

<script lang="ts">
import { useConnectStore } from '@/stores/connect'
import { formatsFor, useDeviceFormatsStore, type DeviceFormatChoice } from '@/stores/deviceFormats'
import { speakerKey } from '@/stores/equalizer'
import { TYPE_LABELS, TYPE_ORDER } from '@/components/connect/castMenuMixin'
import type { DeviceType } from '@/services/connect/types'

interface DeviceRow {
  key: string
  name: string
  type: DeviceType
  typeLabel: string
}

/** The format per speaker - see stores/deviceFormats.ts. Lists what discovery
 * has found, plus any speaker with a choice that is not around right now,
 * so a choice can always be taken back. */
export default {
  name: 'DeviceFormatsSetting',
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
  },
  methods: {
    optionsFor(type: DeviceType): { title: string; value: DeviceFormatChoice }[] {
      return [
        { title: this.$t('settings.deviceFormatAuto'), value: 'auto' },
        ...formatsFor(type).map((value) => ({ title: value.toUpperCase(), value })),
      ]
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

.device-formats__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 6px 0;
}

.device-formats__row + .device-formats__row {
  border-top: 1px solid var(--beacon-hairline);
}

.device-formats__name {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

/* Wide enough for "Automatic" in every language, and no wider: the name
 * is what a row is read by. */
.device-formats__select {
  flex: 0 0 160px;
}
</style>
