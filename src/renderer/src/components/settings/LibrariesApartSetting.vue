<template>
  <div class="libraries-apart">
    <v-switch
      :model-value="on"
      :loading="busy"
      :disabled="busy || on === null"
      color="primary"
      density="compact"
      hide-details
      :label="$t('settings.ownLibrary.apart.label')"
      @update:model-value="change(!!$event)"
    />
    <p class="setting__hint">{{ $t('settings.ownLibrary.apart.hint') }}</p>
  </div>
</template>

<script lang="ts">
import { changeOwnLibrarySettings, getOwnLibrarySettings } from '@/services/connect/ownLibrary'

/** Whether a song in two libraries is a duplicate. Only worth asking with more
 * than one (LibrariesSection.vue). */
export default {
  name: 'LibrariesApartSetting',
  data() {
    return {
      on: null as boolean | null,
      busy: false,
    }
  },
  async created() {
    try {
      this.on = (await getOwnLibrarySettings()).librariesApart ?? null
    } catch (error) {
      console.error('[settings] Failed to read the library settings:', error)
    }
  },
  methods: {
    async change(on: boolean) {
      const before = this.on
      this.on = on
      this.busy = true
      try {
        this.on = (await changeOwnLibrarySettings({ librariesApart: on })).librariesApart ?? on
        // Groups across libraries come and go with it.
        this.$emitter.emit('duplicatesChanged')
      } catch (error) {
        this.on = before
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.ownLibrary.librariesTitle'),
          message: this.$t('settings.ownLibrary.failed'),
        })
        console.error('[settings] Changing the library settings failed:', error)
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
.libraries-apart {
  padding: 14px 20px;
  border-top: 1px solid var(--beacon-hairline);
}
</style>
