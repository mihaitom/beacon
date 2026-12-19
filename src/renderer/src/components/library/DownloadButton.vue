<template>
  <!-- Both ways out of a linked server: one button and a menu, not two
     - buttons side by side. -->
  <v-menu v-if="takeIn && save" location="bottom start">
    <template #activator="{ props: menu }">
      <v-btn
        v-bind="menu"
        variant="tonal"
        rounded="pill"
        :size="size"
        prepend-icon="mdi-download"
        append-icon="mdi-menu-down"
        :loading="loading"
      >
        {{ $t('library.download') }}
      </v-btn>
    </template>
    <v-list density="compact">
      <v-list-item prepend-icon="mdi-download" @click="$emit('save')">
        <v-list-item-title>{{ $t('library.saveToDevice.menu') }}</v-list-item-title>
      </v-list-item>
      <v-list-item prepend-icon="mdi-import" @click="$emit('take-in')">
        <v-list-item-title>{{ $t('library.takeIn.hint') }}</v-list-item-title>
      </v-list-item>
    </v-list>
  </v-menu>
  <v-btn
    v-else-if="takeIn"
    variant="tonal"
    rounded="pill"
    :size="size"
    prepend-icon="mdi-import"
    :loading="loading"
    :title="$t('library.takeIn.hint')"
    @click="$emit('take-in')"
  >
    {{ $t('library.takeIn.button') }}
  </v-btn>
  <v-btn
    v-else-if="save"
    icon="mdi-download"
    variant="tonal"
    :size="size === 'large' ? 'default' : 'small'"
    :title="$t('library.saveToDevice.menu')"
    :aria-label="$t('library.saveToDevice.menu')"
    @click="$emit('save')"
  />
</template>

<script lang="ts">
import type { PropType } from 'vue'

/** A detail page's download: the files onto this device, into Beacon's own
 * library (stores/takeIn.ts), or a menu of both. */
export default {
  name: 'DownloadButton',
  props: {
    /** Into the own library: a linked server that hands out its files. */
    takeIn: { type: Boolean, default: false },
    /** The original files onto this device. */
    save: { type: Boolean, default: false },
    /** Adding to the library is under way. */
    loading: { type: Boolean, default: false },
    size: { type: String as PropType<'default' | 'large'>, default: 'default' },
  },
  emits: ['take-in', 'save'],
}
</script>
