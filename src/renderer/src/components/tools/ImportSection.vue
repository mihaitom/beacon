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
      <tool-progress
        v-if="underway.length"
        :title="adding.title"
        :line="currentLine"
        :percent="adding.percent"
        :bar="adding.percent !== null"
        class="import-section__underway"
      >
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
      </tool-progress>
      <tool-progress
        v-if="progress"
        :title="progress.title"
        :line="progress.line"
        :percent="progress.percent"
        class="import-section__progress"
      />

      <empty-state
        v-if="!group && !folder.looking"
        icon="mdi-folder-open-outline"
        :title="$t(underway.length ? 'importing.nothingElse' : 'importing.empty.title')"
        :text="underway.length ? '' : $t('importing.empty.text')"
      />
      <album-worklist
        v-else-if="group"
        ref="list"
        :label="$t('importing.title')"
        :tabs="tabs"
        :group="group"
        :albums="group === 'taken' ? null : of"
        :text-of="textOf"
        :tickable="!!action"
        :hint="hint"
        :failure="failure"
        @open="open"
      >
        <template #controls="{ picked, shown }">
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
              :color="group === 'together' ? undefined : 'primary'"
              :variant="group === 'together' ? 'tonal' : 'flat'"
              rounded="pill"
              :disabled="!acting(picked, shown).length || !library"
              :loading="sending"
              @click="act(acting(picked, shown))"
            >
              {{ actionLabel(acting(picked, shown).length) }}
            </v-btn>
          </template>
        </template>
        <template #row="{ album, ticked, tick }">
          <div v-if="blocks.has(album.id)" class="import-section__block">
            <p class="text-title-small">
              {{ $t('importing.parts.block', { n: $n(blocks.get(album.id)!) }) }}
            </p>
            <v-btn
              variant="tonal"
              rounded="pill"
              size="small"
              prepend-icon="mdi-compare"
              :aria-label="`${$t('importing.parts.compare')}: ${album.name || album.folder}`"
              @click="compare(album.id)"
            >
              {{ $t('importing.parts.compare') }}
            </v-btn>
          </div>
          <import-album-row
            :album="album"
            :library="library"
            :tags="tags"
            :refused="refused[album.id]"
            :tickable="!!action"
            :ticked="ticked"
            :open="opened === album.id"
            @open="opened = $event ? album.id : ''"
            @tick="tick"
            @contextmenu.prevent="openMenu($event, album)"
          />
        </template>
        <template #instead>
          <ul class="beacon-panel beacon-panel--flush import-section__list">
            <li
              v-for="entry in folder.taken"
              :key="`${entry.id}@${entry.at}`"
              class="import-section__taken"
              @contextmenu.prevent="openTaken($event, entry.albumId)"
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
      </album-worklist>
    </template>
    <ask-dialog ref="ask" />
    <import-compare-dialog
      ref="compare"
      :busy="regrouping"
      :failure="regroupFailure"
      @join="regroup('join', $event)"
      @apart="regroup('keepApart', $event)"
    />
    <import-item-menu ref="menu" />
    <library-item-menu ref="libraryMenu" />
  </div>
</template>

<script lang="ts">
import AskDialog, { type Question } from '@/components/AskDialog.vue'
import EmptyState from '@/components/EmptyState.vue'
import SegmentedControl from '@/components/SegmentedControl.vue'
import AlbumWorklist, { type WorkGroup } from './AlbumWorklist.vue'
import ToolProgress from './ToolProgress.vue'
import ImportAlbumRow from '@/components/importing/ImportAlbumRow.vue'
import ImportCompareDialog from '@/components/importing/ImportCompareDialog.vue'
import ImportItemMenu from '@/components/importing/ImportItemMenu.vue'
import LibraryItemMenu from '@/components/library/LibraryItemMenu.vue'
import { waitingAlbumSongs } from '@/services/library/listening'
import ImportLibrarySelect from '@/components/importing/ImportLibrarySelect.vue'
import {
  describeImportError,
  describeImportRefusal,
  importGroup,
  isSearched,
  songsToTake,
  togetherWith,
  type ImportAlbum,
  type ImportFolder,
  type ImportGroup,
  type ImportTags,
  type ImportTaken,
} from '@/services/connect/importing'
import { useImportingStore } from '@/stores/importing'

/** In this order, and the first one with albums is open. */
const GROUPS = [
  'new',
  'better',
  'together',
  'check',
  'failed',
  'there',
  'preparing',
  'taken',
] as const
type Tab = (typeof GROUPS)[number]

/** Those something can be done about for many at once. */
const ACTIONS = ['new', 'better', 'together', 'check', 'failed'] as const
type Action = (typeof ACTIONS)[number]

/** What waits in the import folder (docs/plans/tagging.md, C): one group at
 * a time, by what there is to do about it, and one button that does it for
 * all of them or for those ticked. Whoever shows this keeps the store
 * watching. */
export default {
  name: 'ImportSection',
  components: {
    AlbumWorklist,
    AskDialog,
    EmptyState,
    ImportAlbumRow,
    ImportCompareDialog,
    ImportItemMenu,
    ImportLibrarySelect,
    LibraryItemMenu,
    SegmentedControl,
    ToolProgress,
  },
  data() {
    return {
      chosen: '' as Tab | '',
      /** Where the tags of new albums come from. */
      tags: 'musicbrainz' as ImportTags,
      /** The album whose tracks are shown. */
      opened: '',
      sending: false,
      stopping: false,
      /** Albums are being joined, or kept apart. */
      regrouping: false,
      regroupFailure: '',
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
    currentLine(): string {
      const { current } = this
      if (!current) return ''
      const name = current.name || current.folder || this.$t('tagging.unnamed')
      const { done, total } = current
      return `${name} · ${this.$t('importing.adding', { done: this.$n(done), total: this.$n(total) })}`
    },
    /** Of all that were asked for together, not only of those left. */
    adding(): { title: string; percent: number | null } {
      const { through = 0, inLine = 0 } = this.folder ?? {}
      const { done, total } = this.current ?? { done: 0, total: 0 }
      const n = this.underway.length
      return {
        title:
          inLine > 1
            ? this.$t('importing.addingAlbums', { done: this.$n(through), n: this.$n(inLine) })
            : this.$t('importing.underway', { n: this.$n(n) }, n),
        // The songs of the one at hand count, or a few long albums would
        // seem to stand still.
        percent: inLine ? (100 * (through + (total ? done / total : 0))) / inLine : null,
      }
    },
    /** What Beacon does with the folder by itself: always one of the same two
     * steps, and always counted in albums. */
    progress(): { title: string; line: string; percent: number | null } | null {
      const { looking, albums = [] } = this.folder ?? {}
      const count = (is: (album: ImportAlbum) => boolean) => albums.filter(is).length
      const ready = count(({ state }) => state === 'ready')
      const reading = count(({ state }) => state === 'reading')
      if (looking) return this.step(1, this.$t('importing.progress.looking'), null)
      if (reading) return this.step(1, ...this.counted(ready, ready + reading))
      // One download that broke off must not look like work without an end:
      // beside others it only stands in its group.
      if (!ready) {
        const arriving = count(({ state }) => state === 'arriving')
        return arriving ? this.step(1, this.$t('importing.progress.arriving'), null) : null
      }
      const left = count(({ state, matching }) => state === 'ready' && matching === 'waiting')
      return left ? this.step(2, ...this.counted(ready - left, ready)) : null
    },
    byGroup(): Map<ImportGroup, ImportAlbum[]> {
      const groups = new Map<ImportGroup, ImportAlbum[]>()
      const albums = this.folder?.albums ?? []
      // All that may be one are shown together, also those that would need
      // no look by themselves.
      const asked = new Set(
        albums
          .filter((album) => importGroup(album, this.library) === 'together')
          .flatMap(togetherWith),
      )
      for (const album of albums) {
        const own = importGroup(album, this.library, this.tags)
        if (!own) continue
        const key = asked.has(album.id) ? 'together' : own
        const group = groups.get(key)
        if (group) group.push(album)
        else groups.set(key, [album])
      }
      const together = groups.get('together')
      if (together) {
        const blocks = new Map<string, ImportAlbum[]>()
        for (const album of together) {
          const key = togetherWith(album).join()
          blocks.set(key, [...(blocks.get(key) ?? []), album])
        }
        groups.set('together', [...blocks.values()].flat())
      }
      return groups
    },
    /** How many may be one album, by the first of them in the list. */
    blocks(): Map<string, number> {
      const blocks = new Map<string, number>()
      if (this.group !== 'together') return blocks
      let last = ''
      for (const album of this.of) {
        const ids = togetherWith(album)
        if (ids.join() !== last) blocks.set(album.id, ids.length)
        last = ids.join()
      }
      return blocks
    },
    names(): Map<string, string> {
      return new Map(this.of.map((album) => [album.id, this.wordsOf(album)]))
    },
    tabs(): (WorkGroup & { key: Tab })[] {
      return GROUPS.map((key) => ({
        key,
        title: this.$t(`importing.groups.${key}`),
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
    /** New albums that wait for MusicBrainz before they can be added. */
    searching(): number {
      return this.group === 'new' ? this.of.filter(this.isAwaited).length : 0
    },
    hint(): string {
      const { group, searching } = this
      return [
        group && this.$t(`importing.hints.${group}`),
        searching && this.$t('importing.searching', { n: this.$n(searching) }, searching),
      ]
        .filter(Boolean)
        .join(' ')
    },
    /** Where the match is sure; the choice shows only beside new albums.
     * Those to check are added as they are, which is what the button says. */
    fromMusicBrainz(): boolean {
      return this.group === 'new' ? this.tags === 'musicbrainz' : !this.asTheyAre
    },
    asTheyAre(): boolean {
      return this.group === 'check' || this.group === 'together'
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
      this.failure = ''
    },
  },
  created() {
    void useImportingStore().loadLibraries()
  },
  methods: {
    openMenu(event: MouseEvent, album: ImportAlbum): void {
      const { id, state, songs, unreadable } = album
      const read = state === 'ready' || state === 'failed'
      ;(this.$refs.menu as InstanceType<typeof ImportItemMenu>).open(event, {
        name: album.name || album.folder || this.$t('tagging.unnamed'),
        path: [...new Set(album.folders ?? [album.folder])].join('\n'),
        load: read && songs > unreadable ? () => waitingAlbumSongs(id) : undefined,
        to: read ? { name: 'import-album', params: { id } } : undefined,
      })
    },
    /** Without an id until a scan has read it. */
    openTaken(event: MouseEvent, album: string): void {
      if (!album) return
      void (this.$refs.libraryMenu as InstanceType<typeof LibraryItemMenu>).openAlbum(event, album)
    },
    step(n: 1 | 2, line: string, percent: number | null) {
      return { title: this.$t(`importing.progress.step${n}`), line, percent }
    },
    counted(done: number, of: number): [string, number | null] {
      const line = this.$t('importing.progress.albums', { done: this.$n(done), n: this.$n(of) }, of)
      // Nothing done yet shows that something moves, not an empty bar.
      return [line, done ? (done / of) * 100 : null]
    },
    open(tab: string): void {
      this.chosen = tab as Tab
    },
    isAwaited(album: ImportAlbum): boolean {
      return this.tags === 'musicbrainz' && isSearched(album)
    },
    wordsOf({ artist, name, folder, folders = [folder] }: ImportAlbum): string {
      return [artist, name, ...folders].join(' ')
    },
    /** A search finds all that may be one, or the question loses its sense. */
    textOf(album: ImportAlbum): string {
      if (this.group !== 'together') return this.wordsOf(album)
      return togetherWith(album)
        .map((id) => this.names.get(id) ?? '')
        .join(' ')
    },
    compare(id: string): void {
      this.regroupFailure = ''
      void (this.$refs.compare as InstanceType<typeof ImportCompareDialog>).open(id)
    },
    async regroup(how: 'join' | 'keepApart', albums: string[]): Promise<void> {
      if (this.regrouping) return
      this.regrouping = true
      this.regroupFailure = ''
      try {
        await useImportingStore()[how](albums)
        ;(this.$refs.compare as InstanceType<typeof ImportCompareDialog> | undefined)?.close()
      } catch (error) {
        this.regroupFailure = describeImportError(error, this.$t)
      } finally {
        this.regrouping = false
      }
    },
    /** What the button is for: those ticked, else all shown. */
    acting(picked: ImportAlbum[], shown: ImportAlbum[]): ImportAlbum[] {
      const albums = picked.length ? picked : shown
      if (this.group === 'new') return albums.filter((album) => !this.isAwaited(album))
      // Some are only there for the others, and the library has them.
      if (this.group === 'together') {
        return albums.filter((album) => songsToTake(album, this.library) > 0)
      }
      return albums
    },
    actionLabel(n: number): string {
      if (!this.action) return ''
      const action = this.asTheyAre ? 'check' : this.action
      return this.$t(`importing.actions.${action}`, { n: this.$n(n) }, n)
    },
    /** Of an album the library has whole, only better songs can come in. */
    replaces(album: ImportAlbum): boolean {
      return !songsToTake(album, this.library)
    },
    /** Whether to go on, and with the tags for incomplete albums or without. */
    async agreed(albums: ImportAlbum[]): Promise<{ incomplete: boolean } | null> {
      const sum = (of: (album: ImportAlbum) => number) =>
        albums.reduce((all, album) => all + of(album), 0)
      const added = sum((album) => songsToTake(album, this.library))
      const replaced = sum((album) =>
        this.replaces(album) ? (album.better[this.library] ?? 0) : 0,
      )
      const complete = this.fromMusicBrainz ? sum(({ match }) => (match?.clear ? 1 : 0)) : 0
      const incomplete = this.fromMusicBrainz ? sum(({ match }) => (match?.incomplete ? 1 : 0)) : 0
      const question = (tagged: number): Question => ({
        title: `${this.actionLabel(albums.length)}?`,
        lines: [
          added ? this.$t('importing.bench.willAdd', { n: this.$n(added) }, added) : '',
          replaced
            ? this.$t('importing.bench.willReplace', { n: this.$n(replaced) }, replaced)
            : '',
          // With the switch below, it also says so when there are none left.
          (tagged || incomplete) && tagged < albums.length
            ? this.$t('importing.tagged', { n: this.$n(tagged) }, tagged)
            : '',
          this.$t(this.folder?.removes ? 'importing.moves' : 'importing.copies'),
        ].filter(Boolean),
        confirm: this.$t('importing.go'),
        cancel: this.$t('common.cancel'),
      })
      const dialog = this.$refs.ask as InstanceType<typeof AskDialog>
      if (!incomplete) return (await dialog.ask(question(complete))) ? { incomplete: true } : null
      const on = await dialog.choose({
        label: this.$t('importing.tagIncomplete', { n: this.$n(incomplete) }, incomplete),
        ask: (on) => question(complete + (on ? incomplete : 0)),
      })
      return on === null ? null : { incomplete: on }
    },
    async act(albums: ImportAlbum[]): Promise<void> {
      if (this.sending || !this.library || !albums.length) return
      const how = albums.length > 1 ? await this.agreed(albums) : { incomplete: true }
      if (!how) return
      const isTagged = ({ match }: ImportAlbum) =>
        this.fromMusicBrainz && !!(match?.clear || (how.incomplete && match?.incomplete))
      this.sending = true
      this.failure = ''
      this.refused = {}
      try {
        const refused = await useImportingStore().take(
          albums.map((album) => ({
            id: album.id,
            revision: album.revision,
            library: this.library,
            matched: isTagged(album),
            files: null,
            replace: {},
            better: this.replaces(album),
            changes: [],
            cover: '',
            coverMode: 'missing',
          })),
        )
        ;(this.$refs.list as InstanceType<typeof AlbumWorklist> | undefined)?.clear()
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
}

.import-section__waiting {
  display: grid;
  place-items: center;
  padding: 48px;
}

.import-section__text {
  flex: 1 1 280px;
  min-width: 0;
}

.import-section__library {
  flex: 0 1 200px;
}

.import-section__block {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 16px;
  padding: 14px 18px 10px;
  background: rgba(var(--v-theme-on-surface), 0.05);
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
