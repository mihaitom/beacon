<template>
  <section v-if="failure || libraries.length" class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.paths.title') }}</h2>
      <setting-scopes :items="[{ scope: 'everyone' }]" />
    </div>
    <div class="beacon-panel">
      <div class="setting">
        <p v-if="failure" class="setting__hint">{{ failure }}</p>
        <template v-else>
          <p class="setting__description">{{ $t('settings.paths.hint') }}</p>
          <p class="setting__hint">{{ $t('settings.paths.syntax', SYNTAX) }}</p>
        </template>
      </div>
      <library-path-setting
        v-for="library in libraries"
        :key="library.id"
        :library="library"
        :named="libraries.length > 1"
        @saved="onSaved"
      />
    </div>
  </section>
</template>

<script lang="ts">
import { listLibraries, type OwnLibrary } from '@/services/connect/ownLibrary'
import { describeTagError } from '@/services/connect/tagging'
import LibraryPathSetting from './LibraryPathSetting.vue'
import SettingScopes from './SettingScopes.vue'

/** Handed to the text rather than written in it: vue-i18n reads braces and
 * bars in a message as its own. */
const SYNTAX = { optional: '[ ({year})]', first: '{albumartist|artist}' }

/** How the own library's files are named, library by library. */
export default {
  name: 'FilePathsSection',
  components: { LibraryPathSetting, SettingScopes },
  data() {
    return { SYNTAX, libraries: [] as OwnLibrary[], failure: '' }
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
    async load(): Promise<void> {
      try {
        this.libraries = await listLibraries()
        this.failure = ''
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      }
    },
    onSaved(saved: OwnLibrary): void {
      this.libraries = this.libraries.map((l) => (l.id === saved.id ? saved : l))
    },
  },
}
</script>
