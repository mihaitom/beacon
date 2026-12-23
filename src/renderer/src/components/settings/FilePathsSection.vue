<template>
  <section v-if="failure || libraries.length" class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.paths.title') }}</h2>
      <setting-scopes :items="[{ scope: 'everyone' }]" />
    </div>
    <div class="beacon-panel">
      <div class="setting">
        <p v-if="failure" class="setting__hint">{{ failure }}</p>
        <p v-else class="setting__description">{{ $t('settings.paths.hint') }}</p>
      </div>
      <div v-if="libraries.length > 1" class="setting">
        <v-switch
          :model-value="apart"
          color="primary"
          density="compact"
          hide-details
          :label="$t('settings.paths.apart')"
          @update:model-value="setApart(!!$event)"
        />
        <p class="setting__hint">{{ $t('settings.paths.apartHint') }}</p>
      </div>
      <library-path-setting
        v-for="group in groups"
        :key="group.map(({ id }) => id).join()"
        :libraries="group"
        :named="apart && libraries.length > 1"
        @saved="onSaved"
        @cancel="setApart(apart || differ)"
      />
    </div>
  </section>
</template>

<script lang="ts">
import { listLibraries, type OwnLibrary } from '@/services/connect/ownLibrary'
import { describeTagError } from '@/services/connect/tagging'
import LibraryPathSetting from './LibraryPathSetting.vue'
import SettingScopes from './SettingScopes.vue'

/** How the own library's files are named: alike in all its libraries, or
 * each its own way. There is no setting for which of the two: they are
 * apart when their paths differ. */
export default {
  name: 'FilePathsSection',
  components: { LibraryPathSetting, SettingScopes },
  data() {
    return { libraries: [] as OwnLibrary[], apart: false, joining: false, failure: '' }
  },
  computed: {
    differ(): boolean {
      return new Set(this.libraries.map(({ pattern }) => pattern)).size > 1
    },
    groups(): OwnLibrary[][] {
      if (!this.libraries.length) return []
      return this.apart ? this.libraries.map((library) => [library]) : [this.libraries]
    },
  },
  created() {
    void this.load()
    // Added, renamed or removed on the Library tab.
    this.$emitter.on('ownLibraryAccessChanged', this.load)
  },
  beforeUnmount() {
    this.$emitter.off('ownLibraryAccessChanged', this.load)
  },
  methods: {
    /** Turned off while they differ, it stays so until one path is saved. */
    setApart(apart: boolean): void {
      this.apart = apart
      this.joining = !apart && this.differ
    },
    async load(): Promise<void> {
      try {
        this.libraries = await listLibraries()
        this.apart = this.apart || (this.differ && !this.joining)
        this.failure = ''
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      }
    },
    onSaved(saved: OwnLibrary): void {
      this.libraries = this.libraries.map((l) => (l.id === saved.id ? saved : l))
      this.joining = this.joining && this.differ
    },
  },
}
</script>
