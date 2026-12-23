<template>
  <section v-if="failure || libraries.length" class="rename-files">
    <h2 class="section-title">{{ $t('tools.rename.title') }}</h2>
    <p class="text-body-medium text-medium-emphasis rename-files__intro">
      {{ $t('tools.rename.intro') }}
    </p>
    <div class="beacon-panel rename-files__panel">
      <p v-if="failure" class="text-body-small text-error">{{ failure }}</p>
      <div v-for="library in libraries" :key="library.id" class="rename-files__library">
        <div class="rename-files__text">
          <h3 class="text-body-large">{{ library.name }}</h3>
          <path-trail
            v-if="examples[library.id]"
            :path="examples[library.id]!"
            class="text-body-small"
          />
        </div>
        <v-btn
          variant="tonal"
          rounded="pill"
          prepend-icon="mdi-folder-edit-outline"
          :disabled="running"
          :aria-label="`${$t('tools.rename.start')} ${library.name}`"
          @click="$emitter.emit('renameFiles', { library: library.id, name: library.name })"
        >
          {{ $t('tools.rename.start') }}
        </v-btn>
      </div>
      <v-btn
        variant="text"
        size="small"
        append-icon="mdi-arrow-right"
        class="rename-files__settings"
        :to="{ name: 'settings', params: { tab: 'tags' } }"
      >
        {{ $t('tools.rename.change') }}
      </v-btn>
    </div>
  </section>
</template>

<script lang="ts">
import PathTrail from '@/components/settings/PathTrail.vue'
import { pathExamples } from '@/services/connect/filePaths'
import { listLibraries, type OwnLibrary } from '@/services/connect/ownLibrary'
import { describeTagError } from '@/services/connect/tagging'
import { useTaggingStore } from '@/stores/tagging'

/** Renames a whole library's files to its path from the settings, after
 * showing what that changes (RenameDialog.vue). */
export default {
  name: 'RenameFilesSection',
  components: { PathTrail },
  data() {
    return {
      libraries: [] as OwnLibrary[],
      /** What a library's path makes of one of its songs, by its id. */
      examples: {} as Record<number, string>,
      failure: '',
    }
  },
  computed: {
    running(): boolean {
      return !!useTaggingStore().running
    },
  },
  created() {
    void this.load()
  },
  methods: {
    async load(): Promise<void> {
      try {
        this.libraries = await listLibraries()
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
        return
      }
      await Promise.all(
        this.libraries.map(async ({ id, pattern }) => {
          try {
            const [example] = await pathExamples(id, pattern ?? '')
            if (example) this.examples[id] = example
          } catch {
            // Only there to recognise the path by.
          }
        }),
      )
    },
  },
}
</script>

<style scoped>
.rename-files {
  margin-bottom: 32px;
}

.rename-files__intro {
  margin-bottom: 16px;
}

.rename-files__panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.rename-files__library {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 16px;
}

.rename-files__library + .rename-files__library {
  padding-top: 12px;
  border-top: 1px solid var(--beacon-hairline);
}

.rename-files__text {
  display: flex;
  flex: 1 1 220px;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

/* Its text, not its padding, in line with what is above. */
.rename-files__settings {
  margin-inline-start: -10px;
  align-self: flex-start;
}
</style>
