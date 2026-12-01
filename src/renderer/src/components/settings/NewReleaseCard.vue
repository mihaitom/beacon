<template>
  <div v-if="updateStore.available" class="beacon-panel new-release">
    <div class="new-release__badge">
      <v-icon icon="mdi-creation" size="20" />
    </div>
    <div class="new-release__body">
      <div class="new-release__title">{{ title }}</div>
      <div class="new-release__versions">
        <span>v{{ appVersion }}</span>
        <v-icon icon="mdi-arrow-right" size="14" />
        <span class="new-release__new">v{{ updateStore.latestVersion }}</span>
      </div>
      <p class="setting__hint">{{ message }}</p>
      <div class="new-release__actions">
        <v-btn color="primary" variant="tonal" rounded="pill" @click="showNotes">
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
        return this.$t('settings.updateDownloading', { version: this.updateStore.latestVersion })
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
  gap: 14px;
  background:
    radial-gradient(120% 160% at 0% 0%, rgba(var(--v-theme-primary), 0.14), transparent 55%),
    rgb(var(--v-theme-surface));
}

/* The same tile as the reload card (UpdateNotice.vue), so both read as one
 * family of "something new". */
.new-release__badge {
  flex: none;
  display: grid;
  place-items: center;
  width: 38px;
  height: 38px;
  border-radius: 12px;
  color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.16);
}

.new-release__body {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.new-release__title {
  font-weight: 600;
  font-size: 1.05rem;
}

.new-release__versions {
  display: flex;
  align-items: center;
  gap: 6px;
  font-variant-numeric: tabular-nums;
  opacity: 0.75;
}

.new-release__new {
  color: rgb(var(--v-theme-primary));
  font-weight: 600;
}

.new-release__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
}
</style>
