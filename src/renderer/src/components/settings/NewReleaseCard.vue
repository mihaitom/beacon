<template>
  <!-- A plain panel with one line of accent, the new version: it sits above
   - every tab for as long as the update is out, so it has to stay calm. -->
  <div v-if="updateStore.available" class="beacon-panel new-release">
    <v-icon icon="mdi-arrow-up-circle-outline" size="22" class="new-release__icon" />
    <div class="new-release__body">
      <div class="new-release__title">{{ title }}</div>
      <p class="setting__hint">
        v{{ appVersion }} → <span class="new-release__new">v{{ updateStore.latestVersion }}</span> ·
        {{ message }}
      </p>
    </div>
    <div class="new-release__actions">
      <v-btn variant="text" rounded="pill" @click="showNotes">
        {{ $t('settings.whatsNew') }}
      </v-btn>
      <v-btn
        v-if="updateStore.releaseUrl"
        :href="updateStore.releaseUrl"
        target="_blank"
        rel="noopener"
        variant="text"
        rounded="pill"
        append-icon="mdi-open-in-new"
      >
        {{ $t('settings.updateAvailableLink') }}
      </v-btn>
    </div>
  </div>
</template>

<script lang="ts">
import { useUpdateStore } from '@/stores/update'
import { isPrerelease } from '@/services/updateCheck'
import packageJson from '../../../../../package.json'

/** A newer Beacon, above every Settings tab for as long as there is one:
 * the dot on the Settings button points here, and wherever Settings opens,
 * this is the first thing on it. Being on screen is what puts the dot out. */
export default {
  name: 'NewReleaseCard',
  data() {
    return { appVersion: packageJson.version }
  },
  computed: {
    updateStore() {
      return useUpdateStore()
    },
    /** A development build hears of the next one too, which is not a
     * release. */
    isDevBuild(): boolean {
      return isPrerelease(this.updateStore.latestVersion ?? '')
    },
    title(): string {
      return this.isDevBuild
        ? this.$t('settings.updateTitleDev')
        : this.$t('settings.updateTitle', { version: this.updateStore.latestVersion })
    },
    // The desktop app downloads the update on its own and installs it on the
    // next quit (src/main/index.ts) - nothing for anyone to do there. The
    // web build is updated where it runs, by whoever runs it.
    message(): string {
      if (window.api) {
        return this.$t('settings.updateDownloading')
      }
      return this.$t(this.isDevBuild ? 'settings.updateWebDev' : 'settings.updateWeb')
    },
  },
  watch: {
    // Watched rather than checked once: the update check may only answer
    // while Settings is already open.
    'updateStore.latestVersion': {
      handler() {
        if (this.updateStore.available) this.updateStore.markSeen()
      },
      immediate: true,
    },
  },
  methods: {
    showNotes() {
      this.$emitter.emit('openReleaseNotes', {
        version: this.updateStore.latestVersion ?? undefined,
      })
    },
  },
}
</script>

<style scoped>
.new-release {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 14px;
}

.new-release__icon {
  flex: none;
  color: rgb(var(--v-theme-primary));
}

.new-release__body {
  flex: 1 1 280px;
  min-width: 0;
}

.new-release__title {
  font-weight: 600;
}

.new-release__body .setting__hint {
  margin: 2px 0 0;
  font-variant-numeric: tabular-nums;
}

.new-release__new {
  color: rgb(var(--v-theme-primary));
}

.new-release__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}
</style>
