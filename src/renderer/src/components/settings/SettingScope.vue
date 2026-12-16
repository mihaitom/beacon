<template>
  <span
    v-if="kind"
    class="setting-scope text-body-small text-medium-emphasis"
    :class="{ 'setting-scope--inline': inline }"
  >
    <v-icon :icon="ICONS[kind]" size="14" />
    {{ $t(`settings.scope.${kind}`) }}
  </span>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { useServerLinkStore, type SharedSetting } from '@/stores/serverLink'

type Kind = 'device' | 'everyone' | 'shared'

const ICONS: Record<Kind, string> = {
  device: 'mdi-monitor-cellphone',
  everyone: 'mdi-account-group-outline',
  shared: 'mdi-sync',
}

/**
 * Where a setting holds, at the end of its block: on this device only, for
 * every account (what an administrator sets), or kept in step with the
 * paired Beacon server. A setting of the account says nothing - that is
 * most of them, and the rule.
 */
export default {
  name: 'SettingScope',
  props: {
    /** `everyone` is the installation's: on the desktop app, whose backend
     * serves nobody else, that is this device. */
    scope: { type: String as PropType<'device' | 'everyone'>, default: undefined },
    /** An account setting, marked only while a pairing shares it - or a
     * section's settings, marked while it shares every one. */
    shared: {
      type: [String, Array] as PropType<SharedSetting | SharedSetting[]>,
      default: undefined,
    },
    /** Beside a section title, for a section whose settings all hold
     * alike, rather than under one setting. */
    inline: { type: Boolean, default: false },
  },
  data() {
    return { ICONS }
  },
  computed: {
    kind(): Kind | null {
      if (this.scope === 'everyone') return window.api ? 'device' : 'everyone'
      if (this.scope === 'device') return 'device'
      if (!this.shared) return null
      const link = useServerLinkStore()
      const settings = Array.isArray(this.shared) ? this.shared : [this.shared]
      return settings.every((setting) => link.shares(setting)) ? 'shared' : null
    },
  },
}
</script>

<style scoped>
.setting-scope {
  display: flex;
  align-items: center;
  gap: 5px;
  margin-top: 8px;
}

.setting-scope--inline {
  display: inline-flex;
  margin: 0 0 0 10px;
  font-weight: 400;
  letter-spacing: normal;
  vertical-align: middle;
}
</style>
