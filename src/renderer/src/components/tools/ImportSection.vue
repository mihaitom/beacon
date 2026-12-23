<template>
  <div class="import-section">
    <div v-if="!folder && !failed" class="import-section__waiting" role="status">
      <v-progress-circular indeterminate color="primary" :aria-label="$t('common.loading')" />
    </div>
    <p v-if="failed" class="text-body-medium text-error" role="alert">
      {{ $t('importing.unread') }}
    </p>
    <empty-state
      v-if="folder && problem"
      icon="mdi-folder-alert-outline"
      :title="$t(`importing.${problem}.title`)"
      :text="$t(`importing.${problem}.text`)"
    />
    <template v-else-if="folder">
      <section class="beacon-panel import-section__sum">
        <div class="import-section__text">
          <h2 class="text-title-medium" role="status">
            {{ $t('importing.waiting', { n: $n(folder.albums.length) }, folder.albums.length) }}
          </h2>
          <p class="text-body-small text-medium-emphasis">
            {{ $t(folder.removes ? 'importing.moves' : 'importing.copies') }}
          </p>
          <p v-if="folder.kept" class="text-body-small text-medium-emphasis">
            {{ $t('importing.kept', { n: $n(folder.kept) }, folder.kept) }}
          </p>
        </div>
        <import-library-select class="import-section__library" />
        <v-btn
          icon="mdi-help-circle-outline"
          variant="text"
          density="comfortable"
          :title="$t('help.title')"
          @click="$emitter.emit('openHelp', 'faq/importing')"
        />
      </section>
      <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>

      <empty-state
        v-if="!folder.albums.length"
        icon="mdi-folder-open-outline"
        :title="$t('importing.empty.title')"
        :text="$t('importing.empty.text')"
      />
      <section v-for="group in groups" :key="group.key">
        <div class="import-section__head">
          <h2 class="section-title">{{ $t(`importing.groups.${group.key}`) }}</h2>
          <v-btn
            v-if="group.key === 'clear' && addable.length > 1"
            color="primary"
            variant="flat"
            rounded="pill"
            :disabled="sending || !library"
            :loading="sending"
            @click="take(addable, true)"
          >
            {{ $t('importing.addAll', { n: $n(addable.length) }, addable.length) }}
          </v-btn>
        </div>
        <ul class="beacon-panel beacon-panel--flush import-section__list">
          <import-album-row
            v-for="album in group.albums"
            :key="album.id"
            :album="album"
            :library="library"
            :refused="refused[album.id]"
            :busy="sending"
            @take="take([album], $event)"
          />
        </ul>
      </section>

      <section v-if="folder.taken.length">
        <div class="import-section__head">
          <h2 class="section-title">{{ $t('importing.groups.taken') }}</h2>
        </div>
        <ul class="beacon-panel beacon-panel--flush import-section__list">
          <li
            v-for="entry in folder.taken"
            :key="`${entry.id}@${entry.at}`"
            class="import-section__taken"
          >
            <div class="import-section__text">
              <component
                :is="entry.albumId ? 'router-link' : 'span'"
                v-bind="
                  entry.albumId
                    ? { to: { name: 'album-detail', params: { id: entry.albumId } } }
                    : {}
                "
                class="import-section__name"
              >
                {{ entry.name || $t('tagging.unnamed') }}
              </component>
              <p class="text-body-small text-medium-emphasis">{{ takenLine(entry) }}</p>
            </div>
            <span class="text-body-small text-medium-emphasis">{{ when(entry.at) }}</span>
          </li>
        </ul>
      </section>
    </template>
  </div>
</template>

<script lang="ts">
import EmptyState from '@/components/EmptyState.vue'
import ImportAlbumRow from '@/components/importing/ImportAlbumRow.vue'
import ImportLibrarySelect from '@/components/importing/ImportLibrarySelect.vue'
import {
  describeImportError,
  describeImportRefusal,
  songsToTake,
  type ImportAlbum,
  type ImportFolder,
  type ImportTaken,
} from '@/services/connect/importing'
import { useImportingStore } from '@/stores/importing'

const GROUPS = ['underway', 'failed', 'clear', 'check', 'arriving'] as const
type Group = (typeof GROUPS)[number]

function groupOf({ state, match }: ImportAlbum): Group {
  if (state === 'queued' || state === 'taking') return 'underway'
  if (state === 'ready') return match?.clear ? 'clear' : 'check'
  return state
}

/** What waits in the import folder (docs/plans/tagging.md, C), by what there
 * is to do about it. Whoever shows this keeps the store watching. */
export default {
  name: 'ImportSection',
  components: { EmptyState, ImportAlbumRow, ImportLibrarySelect },
  data() {
    return {
      sending: false,
      failure: '',
      /** Why albums were refused the last time, by their id. */
      refused: {} as Record<string, string>,
    }
  },
  computed: {
    folder(): ImportFolder | null {
      return useImportingStore().folder
    },
    failed(): boolean {
      return useImportingStore().failed
    },
    library(): number {
      return useImportingStore().libraryId
    },
    problem(): 'overlap' | 'unreachable' | '' {
      const state = this.folder?.state
      return state === 'overlap' || state === 'unreachable' ? state : ''
    },
    groups(): { key: Group; albums: ImportAlbum[] }[] {
      const albums = this.folder?.albums ?? []
      return GROUPS.map((key) => ({
        key,
        albums: albums.filter((album) => groupOf(album) === key),
      })).filter((group) => group.albums.length > 0)
    },
    /** The clear ones the library does not have whole already. */
    addable(): ImportAlbum[] {
      const clear = this.groups.find(({ key }) => key === 'clear')?.albums ?? []
      return clear.filter((album) => songsToTake(album, this.library) > 0)
    },
  },
  created() {
    void useImportingStore().loadLibraries()
  },
  methods: {
    async take(albums: ImportAlbum[], matched: boolean): Promise<void> {
      if (this.sending || !this.library) return
      this.sending = true
      this.failure = ''
      this.refused = {}
      try {
        const refused = await useImportingStore().take(
          albums.map(({ id, revision }) => ({
            id,
            revision,
            library: this.library,
            matched,
            files: null,
            replace: [],
            changes: [],
            cover: '',
            coverMode: 'missing',
          })),
        )
        this.refused = Object.fromEntries(
          refused.map(({ id, error, detail }) => [
            id,
            describeImportRefusal(error, detail, this.$t),
          ]),
        )
      } catch (error) {
        this.failure = describeImportError(error, this.$t)
      } finally {
        this.sending = false
      }
    },
    takenLine({ artist, songs, left, replaced, library }: ImportTaken): string {
      return [
        artist,
        this.$t('importing.songsAdded', { n: this.$n(songs) }, songs),
        replaced ? this.$t('importing.replaced', { n: this.$n(replaced) }, replaced) : '',
        left ? this.$t('importing.left', { n: this.$n(left) }, left) : '',
        library,
      ]
        .filter(Boolean)
        .join(' · ')
    },
    when(at: number): string {
      return new Date(at * 1000).toLocaleTimeString(this.$i18n.locale, {
        day: 'numeric',
        month: 'short',
        hour: '2-digit',
        minute: '2-digit',
      })
    },
  },
}
</script>

<style scoped>
.import-section {
  display: flex;
  flex-direction: column;
  gap: 28px;
}

.import-section__waiting {
  display: grid;
  place-items: center;
  padding: 48px;
}

.import-section__sum {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 16px 28px;
}

.import-section__text {
  flex: 1 1 320px;
  min-width: 0;
}

.import-section__library {
  flex: 0 1 260px;
}

.import-section__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 24px;
  margin-bottom: 12px;
}

.import-section__list {
  list-style: none;
  margin: 0;
}

.import-section__taken {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 10px 18px;
}

.import-section__taken + .import-section__taken {
  border-top: 1px solid var(--beacon-hairline);
}

.import-section__name {
  color: inherit;
  font-weight: 600;
  text-decoration: none;
  overflow-wrap: anywhere;
}

a.import-section__name:hover {
  text-decoration: underline;
}

a.import-section__name:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}
</style>
