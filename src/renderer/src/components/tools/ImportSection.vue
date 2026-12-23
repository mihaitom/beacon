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
      <section v-if="underway.length" class="beacon-panel import-section__underway">
        <div class="import-section__text" role="status">
          <h2 class="text-title-medium">
            {{ $t('importing.underway', { n: $n(underway.length) }, underway.length) }}
          </h2>
          <p v-if="current" class="text-body-small text-medium-emphasis">
            {{ current.name || current.folder || $t('tagging.unnamed') }} ·
            {{ $t('importing.adding', { done: $n(current.done), total: $n(current.total) }) }}
          </p>
        </div>
        <v-btn
          v-if="underway.some(({ state }) => state === 'queued')"
          variant="tonal"
          rounded="pill"
          prepend-icon="mdi-stop"
          :loading="stopping"
          @click="stop"
        >
          {{ $t('importing.stop') }}
        </v-btn>
      </section>

      <empty-state
        v-if="!group"
        icon="mdi-folder-open-outline"
        :title="$t(underway.length ? 'importing.nothingElse' : 'importing.empty.title')"
        :text="underway.length ? '' : $t('importing.empty.text')"
      />
      <template v-else>
        <div class="import-section__groups" role="group" :aria-label="$t('importing.title')">
          <v-chip
            v-for="tab in tabs"
            :key="tab.key"
            :variant="tab.key === group ? 'flat' : 'tonal'"
            :color="tab.key === group ? 'primary' : tab.key === 'failed' ? 'error' : undefined"
            :aria-pressed="tab.key === group"
            @click="open(tab.key)"
          >
            {{ $t(`importing.groups.${tab.key}`) }}
            <strong class="import-section__count">{{ $n(tab.count) }}</strong>
          </v-chip>
        </div>

        <section class="import-section__group">
          <div class="import-section__head">
            <p class="text-body-medium text-medium-emphasis import-section__text">
              {{ $t(`importing.hints.${group}`) }}
              <template v-if="searching">
                {{ $t('importing.searching', { n: $n(searching) }, searching) }}
              </template>
            </p>
            <import-library-select v-if="group !== 'taken'" class="import-section__library" />
            <template v-if="action">
              <segmented-control
                v-if="group === 'new'"
                v-model="tags"
                :options="tagChoices"
                :label="$t('importing.tags.label')"
                dense
              />
              <v-btn
                color="primary"
                variant="flat"
                rounded="pill"
                :disabled="!acting.length || !library"
                :loading="sending"
                @click="act"
              >
                {{ actionLabel }}
              </v-btn>
            </template>
          </div>
          <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>

          <template v-if="group !== 'taken'">
            <div v-if="action || of.length > SEARCH_FROM" class="import-section__tools">
              <v-checkbox-btn
                v-if="action"
                :model-value="allTicked"
                :indeterminate="picked.length > 0 && !allTicked"
                :label="
                  picked.length
                    ? $t('importing.picked', { n: $n(picked.length) }, picked.length)
                    : $t('importing.pickAll')
                "
                color="primary"
                density="compact"
                class="import-section__all"
                @update:model-value="tickAll"
              />
              <v-text-field
                v-if="of.length > SEARCH_FROM"
                v-model="words"
                :placeholder="$t('importing.search')"
                :aria-label="$t('importing.search')"
                prepend-inner-icon="mdi-magnify"
                variant="solo-filled"
                density="compact"
                flat
                clearable
                hide-details
                class="import-section__search"
              />
            </div>
            <div class="beacon-panel beacon-panel--flush">
              <v-virtual-scroll :key="group" renderless :items="shown" :item-height="ROW_ESTIMATE">
                <template #default="{ item: album, itemRef }">
                  <import-album-row
                    :ref="itemRef"
                    :album="album"
                    :library="library"
                    :refused="refused[album.id]"
                    :tickable="!!action"
                    :ticked="ticked.has(album.id)"
                    @tick="tick(album.id, $event)"
                  />
                </template>
              </v-virtual-scroll>
              <p v-if="!shown.length" class="text-body-medium import-section__none">
                {{ $t('importing.noHits') }}
              </p>
            </div>
          </template>

          <template v-else>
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
            <p v-if="folder.kept" class="text-body-small text-medium-emphasis">
              {{ $t('importing.kept', { n: $n(folder.kept) }, folder.kept) }}
            </p>
          </template>
        </section>
      </template>
    </template>
    <ask-dialog ref="ask" />
  </div>
</template>

<script lang="ts">
import AskDialog from '@/components/AskDialog.vue'
import EmptyState from '@/components/EmptyState.vue'
import SegmentedControl from '@/components/SegmentedControl.vue'
import ImportAlbumRow from '@/components/importing/ImportAlbumRow.vue'
import ImportLibrarySelect from '@/components/importing/ImportLibrarySelect.vue'
import {
  describeImportError,
  describeImportRefusal,
  importGroup,
  songsToTake,
  type ImportAlbum,
  type ImportFolder,
  type ImportGroup,
  type ImportTaken,
} from '@/services/connect/importing'
import { useImportingStore } from '@/stores/importing'

/** In this order, and the first one with albums is open. */
const GROUPS = ['new', 'better', 'check', 'failed', 'there', 'arriving', 'taken'] as const
type Tab = (typeof GROUPS)[number]

/** Those something can be done about for many at once. */
const ACTIONS = ['new', 'better', 'check', 'failed'] as const
type Action = (typeof ACTIONS)[number]

const ROW_ESTIMATE = 65
const SEARCH_FROM = 12

/** What waits in the import folder (docs/plans/tagging.md, C): one group at
 * a time, by what there is to do about it, and one button that does it for
 * all of them or for those ticked. Whoever shows this keeps the store
 * watching. */
export default {
  name: 'ImportSection',
  components: { AskDialog, EmptyState, ImportAlbumRow, ImportLibrarySelect, SegmentedControl },
  data() {
    return {
      ROW_ESTIMATE,
      SEARCH_FROM,
      chosen: '' as Tab | '',
      /** Where the tags of new albums come from. */
      tags: 'musicbrainz',
      words: '' as string | null,
      ticked: new Set<string>(),
      sending: false,
      stopping: false,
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
    underway(): ImportAlbum[] {
      return (this.folder?.albums ?? []).filter((album) => !importGroup(album, this.library))
    },
    current(): ImportAlbum | undefined {
      return this.underway.find(({ state }) => state === 'taking')
    },
    byGroup(): Map<ImportGroup, ImportAlbum[]> {
      const groups = new Map<ImportGroup, ImportAlbum[]>()
      for (const album of this.folder?.albums ?? []) {
        const key = importGroup(album, this.library)
        if (!key) continue
        const group = groups.get(key)
        if (group) group.push(album)
        else groups.set(key, [album])
      }
      return groups
    },
    tabs(): { key: Tab; count: number }[] {
      return GROUPS.map((key) => ({
        key,
        count:
          key === 'taken' ? (this.folder?.taken.length ?? 0) : (this.byGroup.get(key)?.length ?? 0),
      })).filter(({ count }) => count > 0)
    },
    group(): Tab | '' {
      const open = this.tabs.find(({ key }) => key === this.chosen) ?? this.tabs[0]
      return open?.key ?? ''
    },
    action(): Action | '' {
      return ACTIONS.find((key) => key === this.group) ?? ''
    },
    /** The albums of the group that is open. */
    of(): ImportAlbum[] {
      const { group } = this
      return group && group !== 'taken' ? (this.byGroup.get(group) ?? []) : []
    },
    shown(): ImportAlbum[] {
      const words = (this.words ?? '').trim().toLocaleLowerCase()
      if (!words) return this.of
      return this.of.filter(({ name, artist, folder }) =>
        `${artist} ${name} ${folder}`.toLocaleLowerCase().includes(words),
      )
    },
    picked(): ImportAlbum[] {
      return this.shown.filter(({ id }) => this.ticked.has(id))
    },
    allTicked(): boolean {
      return this.shown.length > 0 && this.picked.length === this.shown.length
    },
    /** What the button is for: those ticked, else all shown. */
    acting(): ImportAlbum[] {
      const albums = this.picked.length ? this.picked : this.shown
      return this.group === 'new' ? albums.filter((album) => !this.isSearched(album)) : albums
    },
    /** New albums that wait for MusicBrainz before they can be added. */
    searching(): number {
      return this.group === 'new' ? this.of.filter(this.isSearched).length : 0
    },
    /** Where the match is clear; the choice shows only beside new albums. */
    fromMusicBrainz(): boolean {
      return this.group !== 'new' || this.tags === 'musicbrainz'
    },
    actionLabel(): string {
      const n = this.acting.length
      return this.action ? this.$t(`importing.actions.${this.action}`, { n: this.$n(n) }, n) : ''
    },
    tagChoices() {
      return ['musicbrainz', 'own'].map((value) => ({
        value,
        title: this.$t(`importing.tags.${value}`),
      }))
    },
  },
  watch: {
    group() {
      this.ticked = new Set()
      this.words = ''
      this.failure = ''
    },
  },
  created() {
    void useImportingStore().loadLibraries()
  },
  methods: {
    open(tab: Tab): void {
      this.chosen = tab
    },
    isSearched({ matching }: ImportAlbum): boolean {
      return this.tags === 'musicbrainz' && (matching === 'waiting' || matching === 'unavailable')
    },
    tick(id: string, on: boolean): void {
      const ticked = new Set(this.ticked)
      if (on) ticked.add(id)
      else ticked.delete(id)
      this.ticked = ticked
    },
    tickAll(): void {
      this.ticked = new Set(this.allTicked ? [] : this.shown.map(({ id }) => id))
    },
    /** Of an album the library has whole, only better songs can come in. */
    replaces(album: ImportAlbum): boolean {
      return !songsToTake(album, this.library)
    },
    async agreed(albums: ImportAlbum[]): Promise<boolean> {
      const sum = (of: (album: ImportAlbum) => number) =>
        albums.reduce((all, album) => all + of(album), 0)
      const added = sum((album) => songsToTake(album, this.library))
      const replaced = sum((album) =>
        this.replaces(album) ? (album.better[this.library] ?? 0) : 0,
      )
      const tagged = this.fromMusicBrainz ? sum(({ match }) => (match?.clear ? 1 : 0)) : 0
      return (this.$refs.ask as InstanceType<typeof AskDialog>).ask({
        title: `${this.actionLabel}?`,
        lines: [
          added ? this.$t('importing.bench.willAdd', { n: this.$n(added) }, added) : '',
          replaced
            ? this.$t('importing.bench.willReplace', { n: this.$n(replaced) }, replaced)
            : '',
          tagged && tagged < albums.length
            ? this.$t('importing.tagged', { n: this.$n(tagged) }, tagged)
            : '',
          this.$t(this.folder?.removes ? 'importing.moves' : 'importing.copies'),
        ].filter(Boolean),
        confirm: this.$t('importing.go'),
        cancel: this.$t('common.cancel'),
      })
    },
    async act(): Promise<void> {
      const albums = this.acting
      if (this.sending || !this.library || !albums.length) return
      if (albums.length > 1 && !(await this.agreed(albums))) return
      this.sending = true
      this.failure = ''
      this.refused = {}
      try {
        const refused = await useImportingStore().take(
          albums.map((album) => ({
            id: album.id,
            revision: album.revision,
            library: this.library,
            matched: this.fromMusicBrainz && !!album.match?.clear,
            files: null,
            replace: {},
            better: this.replaces(album),
            changes: [],
            cover: '',
            coverMode: 'missing',
          })),
        )
        this.ticked = new Set()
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
    async stop(): Promise<void> {
      this.stopping = true
      this.failure = ''
      try {
        await useImportingStore().stop()
      } catch (error) {
        this.failure = describeImportError(error, this.$t)
      } finally {
        this.stopping = false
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
  gap: 20px;
  max-width: 1200px;
}

.import-section__waiting {
  display: grid;
  place-items: center;
  padding: 48px;
}

.import-section__underway,
.import-section__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
}

.import-section__text {
  flex: 1 1 280px;
  min-width: 0;
}

.import-section__groups {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.import-section__count {
  margin-inline-start: 6px;
  font-variant-numeric: tabular-nums;
}

.import-section__group {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.import-section__library {
  flex: 0 1 200px;
}

.import-section__tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 24px;
  /* The rows' ticks stand below this one. */
  padding-inline-start: 13px;
}

.import-section__all {
  flex: none;
}

.import-section__search {
  flex: 0 1 280px;
}

.import-section__none {
  padding: 18px;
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
