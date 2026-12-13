<template>
  <div
    class="server-type-grid"
    :class="{ 'server-type-grid--four': withOwnLibrary }"
    role="group"
    :aria-label="$t('settings.linkType')"
  >
    <button
      v-for="option in options"
      :key="option.type"
      type="button"
      class="server-type-tile"
      :class="{ 'server-type-tile--selected': option.type === modelValue }"
      :aria-pressed="option.type === modelValue"
      @click="$emit('update:modelValue', option.type)"
    >
      <span class="server-type-tile__icon">
        <component :is="option.icon" />
      </span>
      <span class="server-type-tile__name">{{ option.name }}</span>
    </button>
  </div>
</template>

<script lang="ts">
import type { Component, PropType } from 'vue'
import type { ServerType } from '@/services/capabilities'
import BeaconLibraryIcon from './BeaconLibraryIcon.vue'
import { serverIcon } from './serverIcon'

/** A kind of server to sign in to: the three Beacon talks to, and Beacon's
 * own library where it runs beside this Beacon. */
export type LoginServerType = ServerType | 'beacon'

/** Which kind of media server to sign in to, by its logo. */
export default {
  name: 'ServerTypeTiles',
  props: {
    modelValue: { type: String as PropType<LoginServerType>, required: true },
    /** Offers Beacon's own library first. */
    withOwnLibrary: { type: Boolean, default: false },
  },
  emits: { 'update:modelValue': (type: LoginServerType) => !!type },
  computed: {
    options(): { type: LoginServerType; name: string; icon: Component }[] {
      const own = this.withOwnLibrary
        ? [{ type: 'beacon' as const, name: 'Beacon', icon: BeaconLibraryIcon }]
        : []
      return [
        ...own,
        {
          type: 'subsonic',
          name: this.$t('auth.serverTypeSubsonic'),
          icon: serverIcon('subsonic'),
        },
        {
          type: 'jellyfin',
          name: this.$t('auth.serverTypeJellyfin'),
          icon: serverIcon('jellyfin'),
        },
        { type: 'plex', name: this.$t('auth.serverTypePlex'), icon: serverIcon('plex') },
      ]
    },
  },
}
</script>

<style scoped>
.server-type-grid {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 10px;
}

.server-type-grid--four {
  grid-template-columns: repeat(4, 1fr);
}

.server-type-tile {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  padding: 16px 8px 12px;
  border-radius: 12px;
  border: 1px solid var(--beacon-hairline);
  /* Opaque on the see-through card, with the tint on top. */
  --tile-tint: rgba(var(--v-theme-on-surface), 0.03);
  background: linear-gradient(var(--tile-tint), var(--tile-tint)) var(--beacon-chrome);
  font: inherit;
  color: inherit;
  cursor: pointer;
  transition: border-color 0.2s ease;
}

.server-type-tile:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.server-type-tile:hover {
  border-color: rgba(var(--v-theme-primary), 0.35);
}

.server-type-tile__icon {
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 28px;
  line-height: 1;
  filter: grayscale(1);
  opacity: 0.4;
  transition:
    filter 0.2s ease,
    opacity 0.2s ease;
}

.server-type-tile__name {
  font-size: 0.75rem;
  color: rgba(var(--v-theme-on-surface), 0.5);
  transition: color 0.2s ease;
}

.server-type-tile--selected {
  border-color: rgba(var(--v-theme-primary), 0.5);
  --tile-tint: rgba(var(--v-theme-primary), 0.08);
  box-shadow: 0 0 20px rgba(var(--v-theme-primary), 0.18);
}

.server-type-tile--selected .server-type-tile__icon {
  filter: none;
  opacity: 1;
}

.server-type-tile--selected .server-type-tile__name {
  color: rgb(var(--v-theme-on-surface));
  font-weight: 600;
}

.server-type-tile--selected::after {
  content: '';
  position: absolute;
  left: 22%;
  right: 22%;
  bottom: -1px;
  height: 2px;
  border-radius: 2px;
  background: rgb(var(--v-theme-primary));
  box-shadow: 0 0 8px 1px rgba(var(--v-theme-primary), 0.6);
}
</style>
