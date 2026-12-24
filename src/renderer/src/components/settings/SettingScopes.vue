<template>
  <div v-if="marks.length" class="setting-scopes">
    <v-tooltip
      v-for="mark in marks"
      :key="mark.kind"
      :text="mark.text"
      location="top"
      open-on-click
      max-width="320"
    >
      <template #activator="{ props: tooltipProps }">
        <v-btn
          v-bind="tooltipProps"
          :icon="ICONS[mark.kind]"
          :aria-label="mark.text"
          variant="text"
          size="small"
          density="compact"
          class="setting-scopes__mark"
        />
      </template>
    </v-tooltip>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { useServerLinkStore, type SharedSetting } from '@/stores/serverLink'

type Kind = 'device' | 'everyone' | 'shared' | 'lent'

/** One setting of a section. Without any of these it is the account's,
 * which is not marked: that is most of them, and the rule. */
export interface ScopeItem {
  /** What its own heading names it by, in a section whose settings differ
   * (`part`). */
  id?: string
  /** `everyone` is the installation's: on the desktop app, whose backend
   * serves nobody else, that is this device. `server` is the media
   * server's, whose other accounts it reaches from the desktop app too. */
  scope?: 'device' | 'everyone' | 'server'
  /** An account setting, marked while a pairing shares it. */
  shared?: SharedSetting
  /** Kept in step with the paired Beacon server, by its own record. */
  synced?: boolean
  /** Lent by the paired Beacon server, and changed there. */
  lent?: boolean
}

const ICONS: Record<Kind, string> = {
  device: 'mdi-monitor-cellphone',
  everyone: 'mdi-shield-account-outline',
  shared: 'mdi-sync',
  lent: 'mdi-cloud-arrow-down-outline',
}

// The order the marks stand in, whatever order the settings are in.
const ORDER: Kind[] = ['lent', 'shared', 'device', 'everyone']

/**
 * Where settings hold, as icons at the end of a heading: on this device
 * only, for every account, synced with the paired Beacon server, or lent
 * by it. Given a section's settings, at the section's heading while they
 * all hold alike; with `part`, at the heading of that one setting, and
 * only while the section's settings differ.
 */
export default {
  name: 'SettingScopes',
  props: {
    items: { type: Array as PropType<ScopeItem[]>, required: true },
    /** The `id` of the setting whose own heading this is. */
    part: { type: String, default: undefined },
  },
  data() {
    return { ICONS }
  },
  computed: {
    kinds(): (Kind | null)[] {
      const link = useServerLinkStore()
      return this.items.map((item) => {
        if (item.lent) return 'lent'
        if (item.synced) return 'shared'
        if (item.scope === 'server') return 'everyone'
        if (item.scope === 'everyone') return window.api ? 'device' : 'everyone'
        if (item.scope === 'device') return 'device'
        if (item.shared && link.shares(item.shared)) return 'shared'
        return null
      })
    },
    uniform(): boolean {
      return new Set(this.kinds).size === 1
    },
    shown(): (Kind | null)[] {
      if (this.part === undefined) return this.uniform ? this.kinds.slice(0, 1) : []
      if (this.uniform) return []
      return this.kinds.filter((_kind, index) => this.items[index]?.id === this.part)
    },
    marks(): { kind: Kind; text: string }[] {
      return ORDER.filter((kind) => this.shown.includes(kind)).map((kind) => ({
        kind,
        text: this.$t(`settings.scope.${kind}`),
      }))
    },
  },
}
</script>

<style scoped>
.setting-scopes {
  display: flex;
  align-items: center;
  gap: 2px;
  margin-left: auto;
  /* The buttons are taller than the heading's line: without this a
   * heading with marks would stand further from its panel than one
   * without. */
  margin-block: -6px;
}

.setting-scopes__mark {
  color: rgba(var(--v-theme-on-surface), 0.6);
}
</style>
