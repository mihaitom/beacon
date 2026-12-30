<template>
  <div class="tag-page">
    <div class="tag-bench">
      <!-- The album's own light behind its page. Only a hint of it, so that
         - text stays on the theme's colours. -->
      <div
        v-if="cover?.thumbnail"
        class="tag-bench__light"
        :style="{ backgroundImage: `url(${cover.thumbnail})` }"
        aria-hidden="true"
      />
      <header class="tag-bench__head">
        <div class="tag-bench__covers">
          <slot name="cover" :size="newCover ? 64 : 112" />
          <v-icon
            v-if="newCover && $slots.cover"
            icon="mdi-arrow-right"
            size="18"
            class="text-medium-emphasis"
          />
          <img v-if="newCover" :src="newCover" alt="" class="tag-bench__new-cover cover-shadow" />
          <div v-else-if="!$slots.cover" class="tag-bench__no-cover">
            <v-icon icon="mdi-album" size="48" />
          </div>
        </div>
        <div class="tag-bench__names">
          <p class="eyebrow-label">{{ source.title }}</p>
          <h1 ref="heading" tabindex="-1" class="detail-title tag-bench__title">{{ name }}</h1>
          <p class="text-body-medium text-medium-emphasis">{{ subtitle }}</p>
        </div>
        <preview-button v-if="files.length && !closed" :load="hear" :song-count="files.length" />
        <v-btn
          v-if="files.length && !source.waiting"
          icon="mdi-bug-outline"
          variant="text"
          :title="$t('tagging.report.title')"
          :aria-label="$t('tagging.report.title')"
          @click="report"
        />
      </header>

      <main class="tag-bench__body">
        <div v-if="loading" class="tag-bench__waiting" role="status">
          <v-progress-circular indeterminate color="primary" :aria-label="$t('common.loading')" />
        </div>
        <p v-else-if="loadError" class="text-body-medium text-error" role="alert">
          {{ loadError }}
        </p>
        <template v-else>
          <!-- Kept while it is typed by hand: back means back to the same
             - list. Other words typed make it another search.
             - While it is saved nothing can be changed. Not the scrolling
             - elements themselves are inert: those would not take the
             - wheel. -->
          <div v-if="searchFiles.length" v-show="step === 'match'" class="tag-bench__editions">
            <tag-match-search
              ref="search"
              :key="`${source.library ?? 0} ${searchKey}`"
              :files="searchFiles"
              :library="source.library"
              :initial-artist="searchFiles[0]?.albumartist || searchFiles[0]?.artist"
              :initial-album="searchFiles[0]?.album"
              :picking="picking"
              :picked="match?.release.id"
              :inert="closed || undefined"
              @pick="pick"
              @heard="onHeard"
              @searching="looking = $event"
            />
          </div>
          <div class="tag-bench__main" :class="{ 'tag-bench__main--wide': step !== 'match' }">
            <div class="tag-bench__content" :inert="closed || undefined">
              <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
              <p v-if="note" class="text-body-medium text-medium-emphasis" role="status">
                {{ note }}
              </p>
              <v-btn
                v-if="stale"
                variant="tonal"
                rounded="pill"
                class="tag-bench__again"
                @click="read"
              >
                {{ $t('tagging.readAgain') }}
              </v-btn>
              <slot name="notes">
                <p v-if="unwritable" class="text-body-medium text-error">
                  {{ $t('tagging.unwritable', { n: $n(unwritable) }, unwritable) }}
                </p>
              </slot>
              <tag-hardlinks v-if="hardlinked" v-model="hardlinks" :count="hardlinked" />
              <tag-album-form
                v-if="step === 'edit'"
                v-model:album="albumEdits"
                v-model:songs="songEdits"
                :files="files"
                :hardlinks="hardlinks"
                :known-artists="knownArtists"
                :waiting="source.waiting"
                @menu="openMenu"
              />
              <tag-review
                v-else-if="step === 'review'"
                :files="files"
                :changes="changes"
                :groups="groups"
                :hardlinks="hardlinks"
                :written="isSaved ? written : []"
                :left-out="without"
                :optional="optional"
                :waiting="source.waiting"
                @menu="openMenu"
                @update:left-out="leaveOut"
              >
                <template v-if="$slots.about" #about="{ file }">
                  <slot name="about" :file="file" />
                </template>
                <template v-if="$slots.mark" #mark="{ file }">
                  <slot name="mark" :file="file" />
                </template>
              </tag-review>
              <!-- Another edition is on its way: this one's values are not
               - its. -->
              <div
                v-else-if="match"
                class="tag-bench__match"
                :class="{ 'tag-bench__match--old': !!picking }"
              >
                <tag-verdict
                  v-slot="{ verdict }"
                  :files="files"
                  :match="match"
                  :chosen="chosenByHand"
                >
                  <!-- Then the way is to the songs left out (actions). -->
                  <slot v-if="!isSaved" name="verdict" :verdict="verdict" />
                </tag-verdict>
                <p v-if="lacking" class="text-body-medium text-medium-emphasis" role="status">
                  {{ lacking }}
                </p>
                <tag-what-changes
                  v-if="taking.length"
                  :unticked="off"
                  ticks
                  folds
                  :files="taking"
                  :groups="groups"
                  :replaces="replaced"
                  :mode="source.waiting ? '' : onlyMissing ? 'missing' : 'all'"
                  :cover="cover"
                  :cover-state="coverState"
                  :cover-mode="coverMode"
                  @update:cover-mode="coverMode = $event as CoverMode"
                  @update:unticked="setTicks"
                  @update:mode="setMode($event as BulkMode)"
                />
                <tag-compare
                  :files="files"
                  :match="match"
                  :changes="changes"
                  :sounds="sounds"
                  :chosen="chosenByHand"
                  :hardlinks="hardlinks"
                  :busy="pairing || !!picking"
                  :written="isSaved ? written : []"
                  :left-out="without"
                  :waiting="source.waiting"
                  @menu="openMenu"
                  @pair="choose"
                  @clear="clearTags"
                  @trash="trash"
                  @update:left-out="leaveOut"
                >
                  <template v-if="$slots.about" #about="{ file }">
                    <slot name="about" :file="file" />
                  </template>
                  <template v-if="$slots.mark" #mark="{ file }">
                    <slot name="mark" :file="file" />
                  </template>
                </tag-compare>
              </div>
              <div v-else-if="picking || looking" class="tag-bench__waiting" role="status">
                <v-progress-circular indeterminate color="primary" aria-hidden="true" />
                <p class="text-body-medium text-medium-emphasis">
                  {{ $t(picking ? 'common.loading' : 'tagging.match.searching') }}
                </p>
              </div>
              <empty-state
                v-else
                icon="mdi-music-box-multiple-outline"
                :title="$t('tagging.pickTitle')"
                :text="$t('tagging.pickText')"
              >
                <slot name="unmatched" />
              </empty-state>
            </div>
          </div>
        </template>
      </main>

      <footer class="tag-bench__foot">
        <v-progress-linear
          v-if="saving"
          :model-value="progress"
          :indeterminate="!progress"
          color="primary"
          height="3"
          absolute
          location="top"
          :aria-label="$t('tagging.preparing')"
        />
        <v-btn
          variant="text"
          rounded="pill"
          prepend-icon="mdi-arrow-left"
          :disabled="isSaved ? saving : asking && !saving && step !== 'match'"
          @click="back"
        >
          {{ $t('nav.back') }}
        </v-btn>
        <p class="text-body-medium text-medium-emphasis tag-bench__say" role="status">{{ say }}</p>
        <template v-if="files.length && !closed">
          <v-btn
            v-if="step === 'match'"
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-pencil-outline"
            @click="go('edit')"
          >
            {{ $t('tagging.byHand') }}
          </v-btn>
          <v-btn
            v-if="step === 'edit'"
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-database-search-outline"
            @click="go('match')"
          >
            {{ $t('tagging.match.title') }}
          </v-btn>
        </template>
        <slot
          name="actions"
          :album-name="name"
          :saved="isSaved"
          :remaining="remaining"
          :saving="saving"
          :closed="closed"
          :dirty="dirty"
          :editing="step === 'edit' && files.length > 0"
        />
        <v-btn
          v-if="!isSaved && step === 'edit' && files.length"
          color="primary"
          variant="flat"
          rounded="pill"
          :disabled="!canReview"
          @click="go('review')"
        >
          {{ $t('tagging.review') }}
        </v-btn>
        <!-- There is nothing to save, and this is what is left to decide. -->
        <v-btn
          v-else-if="source.leave && nothingToDo"
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-check"
          :loading="leaving"
          @click="leave"
        >
          {{ $t('tools.steps.leave') }}
        </v-btn>
        <v-btn
          v-else-if="!isSaved && (step === 'review' || match)"
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-check"
          :disabled="!canSave || source.busy || pairing || !!picking || saving"
          :loading="asking || source.busy"
          @click="save"
        >
          {{ source.saveLabel }}
        </v-btn>
      </footer>
    </div>
    <ask-dialog ref="ask" />
    <tag-report-dialog ref="report" />
    <library-item-menu ref="libraryMenu" />
    <import-item-menu ref="importMenu" />
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { RouteLocationNormalized } from 'vue-router'
import AskDialog, { type Question } from '@/components/AskDialog.vue'
import EmptyState from '@/components/EmptyState.vue'
import ImportItemMenu from '@/components/importing/ImportItemMenu.vue'
import LibraryItemMenu from '@/components/library/LibraryItemMenu.vue'
import PreviewButton from '@/components/library/PreviewButton.vue'
import { waitingFor } from '@/components/waitingWords'
import { emitter } from '@/emitter'
import TagAlbumForm from './TagAlbumForm.vue'
import TagCompare from './TagCompare.vue'
import TagHardlinks from './TagHardlinks.vue'
import TagMatchSearch from './TagMatchSearch.vue'
import TagReportDialog from './TagReportDialog.vue'
import TagReview from './TagReview.vue'
import TagVerdict from './TagVerdict.vue'
import TagWhatChanges, { type CoverMode } from './TagWhatChanges.vue'
import {
  fetchReleaseCover,
  loadRelease,
  type HeardSounds,
  type MatchFile,
  type ReleaseCandidate,
  type ReleaseCover,
  type ReleaseMatch,
  type TagFields,
  type TagFile,
  type TagSaveRequest,
} from '@/services/connect/tagging'
import type { BulkMode } from '@/services/connect/tagBulk'
import { soundsKept } from '@/services/library/heardSounds'
import { songsToHear, songToHear } from '@/services/library/listening'
import { assignSongs, describeNotAssigned } from '@/services/library/songAssigning'
import type { Song } from '@/types/library'
import { countryName } from '@/services/library/releaseCountries'
import {
  albumChanges,
  choosePair,
  fileName,
  hasProblem,
  inTrackOrder,
  isWritable,
  JOINING_GROUPS,
  matchFile,
  replacingGroups,
  saveRequest,
  summarizeGroups,
  valueText,
  withKnownIds,
  type CoverChoice,
  type FileChange,
  type GroupSummary,
  type TagEdits,
} from '@/services/library/tagEditing'
import { fitOf, leftOutAtFirst } from '@/services/library/tagFit'
import { useLibraryStore } from '@/stores/library'
import { newTurn } from '@/stores/turns'
import type { BenchSource, Saved } from './benchSource'

type Step = 'match' | 'edit' | 'review'

/**
 * The page an album's tags are put right on: the editions MusicBrainz knows
 * on the left, the files beside the songs of the open one on the right, or
 * everything typed by hand (docs/plans/tagging.md, A1). Nothing is written before it was
 * shown old against new. Where the files are, and what saving means, is the
 * source's: an album of the library, or one waiting in the import folder.
 *
 * What was typed and what was matched stay apart from the files read, and
 * are laid over them by services/library/tagEditing.ts. The page of another
 * album is another one of these (a key), so nothing is carried over.
 */
export default {
  name: 'TagBench',
  components: {
    AskDialog,
    EmptyState,
    ImportItemMenu,
    LibraryItemMenu,
    PreviewButton,
    TagAlbumForm,
    TagCompare,
    TagHardlinks,
    TagMatchSearch,
    TagReportDialog,
    TagReview,
    TagVerdict,
    TagWhatChanges,
  },
  props: {
    source: { type: Object as PropType<BenchSource>, required: true },
    /** For songs without an album tag. */
    fallbackName: { type: String, default: '' },
    /** How far a save is, in percent. */
    progress: { type: Number, default: 0 },
    /** Songs that are shown but nothing is done to, by id: the page around
     * this one says which, where they are `optional`. */
    leftOut: { type: Array as PropType<string[]>, default: () => [] },
    optional: { type: Boolean, default: false },
  },
  emits: ['update:leftOut'],
  data() {
    return {
      files: [] as TagFile[],
      loading: false,
      loadError: '',
      step: 'match' as Step,
      albumEdits: {} as TagFields,
      songEdits: {} as Record<string, TagFields>,
      /** What was searched with: typing alone must not search anew. */
      searchFiles: [] as MatchFile[],
      /** The search for editions is under way, as it is from the start. */
      looking: true,
      match: null as ReleaseMatch | null,
      sounds: {} as HeardSounds,
      /** Those the open edition was paired with. */
      pairedWith: {} as HeardSounds,
      /** The songs the open edition is not written into. */
      skipped: [] as string[],
      /** They were chosen by hand. */
      ticked: false,
      /** The candidate being opened. */
      picking: '',
      /** Which opening is the last: with other sounds it is another one. */
      asked: 0,
      /** The administrator's own pairs, which every pairing keeps to. */
      chosen: {} as Record<string, string | null>,
      pairing: false,
      choosing: null as Promise<void> | null,
      unticked: [] as string[],
      /** Values there are stay, until their tick is set. */
      onlyMissing: !!this.source.onlyMissing,
      /** Groups ticked by hand though they replace values then. */
      replacing: [] as string[],
      cover: null as ReleaseCover | null,
      coverState: '' as '' | 'loading' | 'failed',
      // An album tagged as the wrong one has the wrong cover as well.
      coverMode: (this.source.onlyMissing ? 'missing' : 'replace') as CoverMode,
      hardlinks: false,
      /** A folder's image has a second name, which only a save finds out. */
      imageHardlinked: false,
      asking: false,
      leaving: false,
      saving: false,
      /** The save under way, see newTurn(). */
      turn: 0,
      /** What the page says once it is saved. */
      saved: '',
      /** The songs whose files have their new values by now. */
      written: [] as string[],
      /** What was still to be done then: the format of a file may not hold
       * every value. Anything else is a new change. */
      rest: '',
      /** The cover each song got with a save, by its id. */
      covered: {} as Record<string, string>,
      failure: '',
      note: '',
      onDeleted: null as ((gone: { songs: string[] }) => void) | null,
      /** A file is another one by now: they have to be read again. */
      stale: false,
      /** The page was left: what is still on its way was for it. */
      left: false,
    }
  },
  computed: {
    name(): string {
      const [file] = this.files
      if (!file) return ''
      return valueText(file.fields.album) || this.fallbackName || this.$t('tagging.unnamed')
    },
    /** What fits no edition can still be typed by hand. */
    without(): string[] {
      if (this.optional) return this.leftOut
      return this.step === 'match' ? this.skipped : []
    },
    /** The songs a save leaves without an album: those left out, and those
     * the edition has no track for, which have no tick to take away. A second
     * file of a track is no other song. */
    remaining(): string[] {
      const { shownMatch: match, without, written } = this
      return this.files
        .map(({ id }) => id)
        .filter(
          (id) =>
            without.includes(id) ||
            (!!match && !written.includes(id) && fitOf(match, id) === 'none'),
        )
    },
    /** The songs something is done to. */
    taking(): TagFile[] {
      return this.files.filter(({ id }) => !this.without.includes(id))
    },
    /** From the press on Save on, what is shown is what gets written. What
     * was imported is then no longer where it waited. */
    closed(): boolean {
      return this.asking || this.saving || (!!this.saved && !this.source.again)
    },
    /** Saved, and nothing else chosen or typed since. */
    isSaved(): boolean {
      return !!this.saved && (this.closed || this.toDo === this.rest)
    },
    /** Everything a save would do, to compare. */
    toDo(): string {
      const covers = this.taking.filter(this.getsCover).map(({ id }) => id)
      return JSON.stringify([
        this.changes.map(({ file, fields }) => [file.id, fields]),
        covers,
        covers.length ? this.coverChoice?.id : '',
      ])
    },
    subtitle(): string {
      if (this.step === 'match' && this.match) return this.releaseLine
      const [file] = this.files
      if (!file) return ''
      const artist = valueText(file.fields.albumartist) || valueText(file.fields.artist)
      const n = this.files.length
      return [artist, this.$t('tagging.match.songCount', { n: this.$n(n) }, n)]
        .filter(Boolean)
        .join(' · ')
    },
    releaseLine(): string {
      if (!this.match) return ''
      const { artist, date, country, formats, label, catalogNumber } = this.match.release
      const from = country && countryName(country, this.$i18n.locale, this.$t)
      return [artist, date, from, formats, label, catalogNumber].filter(Boolean).join(' · ')
    },
    searchKey(): string {
      return JSON.stringify(this.searchFiles)
    },
    knownArtists(): ReadonlyMap<string, string> {
      return useLibraryStore().artistIdsByServer.get('') ?? new Map()
    },
    /** The match counts only where it is shown: typed by hand means by hand,
     * and going back finds it as it was left. */
    shownMatch(): ReleaseMatch | null {
      return this.step === 'match' ? this.match : null
    },
    matched(): Record<string, TagFields> {
      return withKnownIds(this.taking, this.shownMatch?.fields ?? {})
    },
    edits(): TagEdits {
      return {
        album: this.albumEdits,
        songs: this.songEdits,
        matched: this.matched,
        unticked: new Set(this.off),
        onlyMissing: this.onlyMissing,
        joins: this.source.joins,
      }
    },
    changes(): FileChange[] {
      return albumChanges(this.taking, this.edits, this.hardlinks, this.knownArtists)
    },
    /** An unticked field keeps its line. */
    groups(): GroupSummary[] {
      const now = new Map(summarizeGroups(this.changes).map((group) => [group.key, group]))
      return summarizeGroups(this.allChanges).flatMap((group) => {
        const shown = this.off.includes(group.key) ? group : now.get(group.key)
        return shown ? [shown] : []
      })
    },
    /** With every tick set. */
    allChanges(): FileChange[] {
      const all = {
        album: this.albumEdits,
        songs: this.songEdits,
        matched: this.matched,
        unticked: new Set<string>(),
        onlyMissing: this.onlyMissing,
        joins: this.source.joins,
      }
      return albumChanges(this.taking, all, this.hardlinks, this.knownArtists)
    },
    /** Where only what is missing is filled in: groups that would replace a
     * value, whichever songs, pairs or files have come to it by now. */
    kept(): string[] {
      if (!this.onlyMissing) return []
      return this.replaced.filter(
        (group) =>
          !this.replacing.includes(group) && !(this.source.joins && JOINING_GROUPS.includes(group)),
      )
    },
    off(): string[] {
      return [...new Set([...this.kept, ...this.unticked])]
    },
    replaced(): string[] {
      return replacingGroups(this.allChanges)
    },
    chosenByHand(): string[] {
      return Object.keys(this.chosen)
    },
    coverChoice(): CoverChoice | null {
      if (!this.shownMatch || !this.cover || this.coverMode === 'leave') return null
      return { id: this.cover.id, mode: this.coverMode }
    },
    /** Whether the cover alone would be something to save. */
    coverWanted(): boolean {
      return this.taking.some(this.getsCover)
    },
    newCover(): string {
      const { cover } = this
      if (!cover || !this.shownMatch) return ''
      const written = this.taking.some(({ id }) => this.covered[id] === cover.id)
      return this.coverWanted || written ? cover.thumbnail : ''
    },
    sound(): boolean {
      const typed = [this.albumEdits, ...Object.values(this.songEdits)]
      return !this.stale && !typed.some(hasProblem)
    },
    /** Which songs to take is chosen in the review, so it opens without any. */
    canReview(): boolean {
      return this.optional ? this.sound : this.canSave
    },
    canSave(): boolean {
      if (!this.sound) return false
      return this.source.unchangedToo
        ? this.taking.length > 0
        : this.changes.length > 0 || this.coverWanted
    },
    /** The open edition was looked at in full, and has nothing the files do
     * not have already. */
    nothingToDo(): boolean {
      const { match, picking, pairing, coverState, cover, without, allChanges } = this
      if (this.step !== 'match' || !match || picking || pairing || coverState || this.saved)
        return false
      return !without.length && !allChanges.length && !this.coverWanted && this.sound && !cover?.id
    },
    /** What the album lacks and will still lack with this edition. */
    lacking(): string {
      const { source, cover, coverState } = this
      if (this.saved) return ''
      const lacks = (source.lacks ?? []).filter(
        (kind) => this.nothingToDo || (kind === 'cover' && !cover && !coverState && !this.picking),
      )
      const what = lacks.map((kind) => this.$t(`tools.overview.lacks.${kind}`)).join(' · ')
      return what && this.$t('tagging.stillLacks', { what })
    },
    typed(): boolean {
      return Object.keys(this.albumEdits).length > 0 || Object.keys(this.songEdits).length > 0
    },
    dirty(): boolean {
      return !this.saving && !this.isSaved && (this.typed || Object.keys(this.chosen).length > 0)
    },
    hardlinked(): number {
      const songs = this.files.filter((file) => file.locked === 'hardlinked').length
      return songs + (this.imageHardlinked ? 1 : 0)
    },
    /** Files nothing here can write, a second name apart. */
    unwritable(): number {
      return this.files.filter((file) => !isWritable(file, true)).length
    },
    matchFiles(): MatchFile[] {
      return this.files.map((file) =>
        matchFile(file, { album: this.albumEdits, songs: this.songEdits }),
      )
    },
    /** The line beside the buttons. */
    say(): string {
      if (this.isSaved) return this.saved
      if (this.saving) return waitingFor(this.turn, this) || this.$t('tagging.leaveHint')
      if (this.step === 'edit' || (this.step === 'match' && !this.match)) return ''
      const n = this.source.unchangedToo ? this.taking.length : this.sending
      return n ? this.source.willDo(n) : ''
    },
    /** How many songs a save would write, for their tags or the cover. */
    sending(): number {
      const changed = new Set(this.changes.map(({ file }) => file.id))
      return this.taking.filter((file) => changed.has(file.id) || this.getsCover(file)).length
    },
  },
  created() {
    if (!this.source.waiting) {
      this.onDeleted = ({ songs }) => this.takeOut(songs)
      emitter.on('songsDeleted', this.onDeleted)
    }
    void this.read()
  },
  beforeUnmount() {
    // A save is not stopped by it, and has its own notice at the end.
    this.left = true
    if (this.onDeleted) emitter.off('songsDeleted', this.onDeleted)
  },
  methods: {
    openMenu(event: MouseEvent, file: TagFile): void {
      if (!this.source.waiting) {
        void (this.$refs.libraryMenu as InstanceType<typeof LibraryItemMenu>).openSong(
          event,
          file.id,
        )
        return
      }
      ;(this.$refs.importMenu as InstanceType<typeof ImportItemMenu>).open(event, {
        name: this.titleOf(file),
        path: file.path,
        load: file.locked === 'unreadable' ? undefined : () => songsToHear([file], true),
      })
    },
    async read(): Promise<void> {
      this.loading = !this.files.length
      this.loadError = ''
      try {
        const files = await this.source.read()
        if (this.left) return
        const first = !this.files.length
        this.files = inTrackOrder(files)
        if (!this.searchFiles.length) this.searchFiles = this.matchFiles
        const found = first && this.source.found?.()
        if (found) void this.pick(found, soundsKept(this.searchFiles))
        this.stale = false
        this.failure = ''
        this.covered = {} // they may have been changed elsewhere
      } catch (error) {
        if (!this.left) this.loadError = this.source.describe(error)
      } finally {
        if (!this.left) this.loading = false
      }
    },
    /** Once saved each by itself: they may be of another album by now. */
    async hear(): Promise<Song[]> {
      if (!this.saved) return songsToHear(this.files, !!this.source.waiting)
      const songs = this.files.filter(({ locked }) => locked !== 'unreadable')
      return (await Promise.all(songs.map(({ id }) => songToHear(id)))).flat()
    },
    async go(step: Step): Promise<void> {
      if (this.closed) return
      this.step = step
      this.failure = ''
      if (step === 'match' && JSON.stringify(this.matchFiles) !== this.searchKey) {
        this.dropMatch()
        this.sounds = {}
        this.pairedWith = {}
        this.picking = ''
        this.looking = true
        this.searchFiles = this.matchFiles
      }
      // What had the focus is gone with the last step.
      await this.$nextTick()
      ;(this.$refs.heading as HTMLElement | undefined)?.focus()
    },
    back(): void {
      // There is nothing to go back over, so it leaves the page.
      const leaves = this.saving || this.isSaved
      if (this.step === 'review' && !leaves) void this.go('edit')
      else if (this.step === 'edit' && !leaves) void this.go('match')
      // Opened from a link or a reload there is nothing to go back to.
      else if (window.history.state?.back) {
        if (this.source.back) this.source.back()
        else this.$router.back()
      } else this.source.home()
    },
    dropMatch(): void {
      this.match = null
      this.chosen = {}
      this.skipped = []
      this.ticked = false
      this.unticked = []
      this.replacing = []
      this.cover = null
      this.coverState = ''
    },
    leaveOut(ids: string[]): void {
      if (this.optional) {
        this.$emit('update:leftOut', ids)
        return
      }
      this.skipped = ids
      this.ticked = true
    },
    setTicks(off: string[]): void {
      const on = this.off.filter((group) => !off.includes(group))
      this.replacing = [...this.replacing, ...on.filter((group) => this.replaced.includes(group))]
      this.unticked = off.filter((group) => !this.kept.includes(group))
    },
    /** Starts the ticks anew. */
    setMode(mode: BulkMode): void {
      this.onlyMissing = mode === 'missing'
      this.unticked = []
      this.replacing = []
      if (this.coverMode !== 'leave') this.coverMode = this.onlyMissing ? 'missing' : 'replace'
    },
    /** Ticks set by hand stay; only what is now heard to be another song
     * is taken out of them. */
    leaveOutMisfits(match: ReleaseMatch, before: ReleaseMatch | null): void {
      if (this.optional) return
      const other = (of: ReleaseMatch | null, id: string) => !!of && fitOf(of, id) === 'other'
      const now = this.files
        .map(({ id }) => id)
        .filter((id) => other(match, id) && !other(before, id))
      this.skipped = this.ticked
        ? [...new Set([...this.skipped, ...now])]
        : leftOutAtFirst(match, this.files)
    },
    /** What the songs sound like can pair them better, and says which are
     * none of the album. */
    onHeard(sounds: HeardSounds): void {
      const id = this.picking || this.match?.release.id
      if (id) void this.pick({ id }, sounds)
    },
    async pick({ id }: Pick<ReleaseCandidate, 'id'>, sounds: HeardSounds): Promise<void> {
      // A pair being put right by hand is part of what is loaded here.
      if (this.choosing && this.match?.release.id === id) await this.choosing
      if (this.closed || this.left) return
      const same = this.match?.release.id === id
      const heardAlready = JSON.stringify(sounds) === JSON.stringify(this.sounds)
      // Nothing new to load, and a click must not undo anything.
      if (same && heardAlready) {
        this.picking = ''
        return
      }
      if (this.picking === id && heardAlready) return
      this.sounds = sounds
      this.picking = id
      this.failure = ''
      const mine = ++this.asked
      const still = () => !this.left && this.picking === id && mine === this.asked
      try {
        const match = await this.loadMatch(id, sounds, same ? this.chosen : {})
        // Another one was picked, or another album opened meanwhile.
        if (!still()) return
        this.pairedWith = sounds
        if (same) {
          this.leaveOutMisfits(match, this.match)
          this.match = match
          return
        }
        this.dropMatch()
        this.leaveOutMisfits(match, null)
        this.match = match
        void this.loadCover(match)
      } catch (error) {
        if (!still()) return
        this.sounds = this.pairedWith // so that another click tries again
        this.failure = this.source.describe(error)
      } finally {
        if (still()) this.picking = ''
      }
    },
    /** The songs go to another library, where the edition found for them is
     * another one. One picked by hand stays. */
    async moved(from: ReleaseCandidate | null, to: ReleaseCandidate | null): Promise<void> {
      if (this.closed || this.left) return
      const id = this.picking || this.match?.release.id
      if (from && to && from.id !== to.id && id === from.id) await this.pick(to, this.sounds)
      else if (this.match && !this.picking) await this.pairAnew(this.match, this.chosen)
    },
    loadMatch(
      release: string,
      sounds: HeardSounds,
      chosen: Record<string, string | null> = {},
    ): Promise<ReleaseMatch> {
      return loadRelease({
        release,
        files: this.matchFiles,
        ...(this.source.library ? { library: this.source.library } : {}),
        ...(Object.keys(chosen).length ? { chosen } : {}),
        ...(Object.keys(sounds).length ? { sounds } : {}),
      })
    },
    /** Also when the archive has none: a shop may. */
    async loadCover({ release }: ReleaseMatch): Promise<void> {
      const still = (): boolean => !this.left && this.match?.release.id === release.id
      this.coverState = 'loading'
      try {
        const cover = await fetchReleaseCover(release)
        if (!still()) return
        this.cover = cover
        this.coverState = ''
      } catch (error) {
        console.error('[tagging] cover not loaded:', error)
        if (still()) this.coverState = 'failed'
      }
    },
    /** One file is another track: the rest is paired anew around it. */
    choose(file: string, track: string | null): void {
      if (!this.match || this.pairing) return
      const chosen = choosePair(this.chosen, file, track)
      // Whoever says which track it is wants it written.
      const wanted = track ? file : ''
      this.choosing = this.pairAnew(this.match, chosen, wanted).finally(
        () => (this.choosing = null),
      )
    },
    async pairAnew(
      match: ReleaseMatch,
      chosen: Record<string, string | null>,
      wanted = '',
    ): Promise<void> {
      // Whatever is being opened knows nothing of this pair. It is made with
      // the same sounds, so nothing of that is lost.
      const meanwhile = !!this.picking
      this.asked += 1
      this.picking = ''
      this.pairing = true
      this.failure = ''
      try {
        const paired = await this.loadMatch(match.release.id, this.sounds, chosen)
        if (this.left || this.match !== match) return
        if (meanwhile) this.leaveOutMisfits(paired, match)
        this.match = paired
        this.pairedWith = this.sounds
        this.chosen = chosen
        if (wanted && !this.optional) this.leaveOut(this.skipped.filter((id) => id !== wanted))
      } catch (error) {
        if (this.left) return
        this.sounds = this.pairedWith
        this.failure = this.source.describe(error)
      } finally {
        if (!this.left) this.pairing = false
      }
    },
    /** Songs that are no longer of the album. A track one of them had may be
     * another file's now. */
    takeOut(gone: readonly string[]): void {
      const stays = (id: string) => !gone.includes(id)
      const files = this.files.filter(({ id }) => stays(id))
      if (files.length === this.files.length) return
      const kept = <T,>(of: Record<string, T>): Record<string, T> =>
        Object.fromEntries(Object.entries(of).filter(([id]) => stays(id)))
      this.files = files
      this.songEdits = kept(this.songEdits)
      this.skipped = this.skipped.filter(stays)
      this.chosen = kept(this.chosen)
      if (!files.length) {
        this.dropMatch()
        this.loadError = this.$t('tagging.single.empty')
      } else if (this.match && !this.picking && !this.closed) {
        void this.pairAnew(this.match, this.chosen)
      }
    },
    /** It asks first, and says when it is done (songsDeleted). */
    /** What the page knows, also of what is shown on another step. */
    report(): void {
      const search = this.$refs.search as InstanceType<typeof TagMatchSearch> | undefined
      void (this.$refs.report as InstanceType<typeof TagReportDialog>).show({
        about: 'album',
        history: { album: this.files[0]?.albumId },
        files: this.files,
        sounds: this.sounds,
        search: search?.report(),
        openEdition: this.match,
        pairedByHand: this.chosen,
        typed: { album: this.albumEdits, songs: this.songEdits },
        wouldWrite: this.changes.map(({ file, fields }) => ({ id: file.id, fields })),
        options: {
          step: this.step,
          onlyMissing: this.onlyMissing,
          unticked: this.off,
          leftOut: this.without,
          cover: this.cover?.source,
          coverMode: this.coverMode,
        },
        lacks: this.source.lacks,
        failure: this.failure,
        written: this.written,
      })
    },
    trash(file: TagFile): void {
      emitter.emit('deleteSongs', { songs: [file.id], name: this.titleOf(file) })
    },
    titleOf(file: TagFile): string {
      return valueText(file.fields.title) || fileName(file.path)
    },
    /** At once, as the trash does: it has nothing to do with the edition
     * that is open. */
    async clearTags(file: TagFile): Promise<void> {
      if (this.closed) return
      const sure = await this.ask({
        title: this.$t('tagging.single.clearTitle', { name: this.titleOf(file) }),
        lines: [this.$t('tagging.single.clearText')],
        confirm: this.$t('tagging.single.toClear'),
        cancel: this.$t('common.cancel'),
        destructive: true,
      })
      if (!sure || this.left || this.closed) return
      this.asking = true
      this.failure = ''
      this.note = ''
      const { id } = file
      const { failed } = await assignSongs({
        files: [file],
        choices: { [id]: { kind: 'clear' } },
        sounds: {},
        name: this.name,
        hardlinks: this.hardlinks,
      })
      if (this.left) return
      this.asking = false
      if (id in failed) {
        this.failure = describeNotAssigned(failed[id], this.$t)
        // It may have got part of the way.
        this.stale = true
        return
      }
      this.note = this.$t('tagging.single.saved', { n: 1 }, 1)
      this.takeOut([id])
    },
    ask(question: Question): Promise<boolean> {
      return (this.$refs.ask as InstanceType<typeof AskDialog>).ask(question)
    },
    /** A song that is none of the edition keeps its own cover too. What is
     * imported goes into the album's folder all the same. */
    isOfEdition(file: TagFile): boolean {
      const { shownMatch: match, optional } = this
      if (!match || optional || match.pairs[file.id]?.track) return true
      // Typed values are written, and a save has one cover for all of it.
      return this.changes.some((change) => change.file.id === file.id)
    },
    getsCover(file: TagFile): boolean {
      return (
        !!this.coverChoice &&
        this.covered[file.id] !== this.coverChoice.id &&
        this.isOfEdition(file) &&
        isWritable(file, this.hardlinks) &&
        (this.coverChoice.mode === 'replace' || !file.hasCover)
      )
    },
    /** Asks before typed values are thrown away. A lost login is no choice
     * of the user's, and must not wait for one. */
    async mayLeave(to: RouteLocationNormalized): Promise<boolean> {
      if (!this.dirty || to.name === 'login') return true
      return this.ask({
        title: this.$t('tagging.discard.title'),
        lines: [this.$t('tagging.discard.text')],
        confirm: this.$t('tagging.discard.confirm'),
        cancel: this.$t('tagging.discard.cancel'),
        destructive: true,
      })
    },
    /** The files as they are now, so that whoever thinks again can go on
     * from there. */
    async goOn({ partly, say }: Saved, request: TagSaveRequest): Promise<void> {
      if (!this.source.again) return
      const ids = this.files.map(({ id }) => id)
      const got = this.taking.filter(this.getsCover).map(({ id }) => id)
      const cover = this.coverChoice?.id
      try {
        const now = new Map((await this.source.again(ids)).map((file) => [file.id, file]))
        if (this.left) return
        this.files = this.files.map((file) => now.get(file.id) ?? file)
      } catch (error) {
        if (this.left) return
        console.warn('[tagging] not read again after the save:', error)
        this.stale = true
        this.rest = this.toDo
        return
      }
      if (partly) {
        // What is not written yet stays to be saved.
        this.saved = ''
        this.note = say
        return
      }
      if (cover && request.cover) {
        this.covered = { ...this.covered, ...Object.fromEntries(got.map((id) => [id, cover])) }
      }
      const written = new Set(this.taking.map(({ id }) => id))
      this.albumEdits = {}
      this.songEdits = Object.fromEntries(
        Object.entries(this.songEdits).filter(([id]) => !written.has(id)),
      )
      if (this.step === 'review') this.step = 'edit'
      this.rest = this.toDo
    },
    async leave(): Promise<void> {
      if (this.leaving) return
      this.leaving = true
      this.failure = ''
      try {
        await this.source.leave?.()
        if (!this.left) this.back()
      } catch (error) {
        if (!this.left) this.failure = this.source.describe(error)
      } finally {
        this.leaving = false
      }
    },
    async save(): Promise<void> {
      if (!this.canSave || this.source.busy || this.asking) return
      this.asking = true
      this.failure = ''
      this.note = ''
      this.saved = ''
      this.written = []
      this.turn = newTurn()
      const request = saveRequest(this.name, this.taking.filter(this.isOfEdition), this.changes, {
        hardlinks: this.hardlinks,
        cover: this.coverWanted ? this.coverChoice : null,
      })
      const still = (): boolean => !this.left
      const sent = new Set(request.changes.map(({ id }) => id))
      try {
        const outcome = await this.source.save(request, {
          staying: this.files.filter(({ id }) => !sent.has(id)).map(this.titleOf),
          songs: this.taking.map(({ id }) => id),
          ask: this.ask,
          wanted: still,
          started: () => (this.saving = true),
          turn: this.turn,
        })
        if (!still() || outcome.state === 'called-off') return
        if (outcome.state !== 'saved') {
          if (outcome.state === 'failed') this.failure = this.$t('tagging.nothingWritten')
          this.stale = true
          return
        }
        this.written = outcome.written
        this.saved = outcome.say
        // Seen as saved meanwhile, so a new address loses nothing.
        await Promise.all([this.source.saved?.(), this.goOn(outcome, request)])
      } catch (error) {
        if (!still()) return
        this.failure = this.source.describe(error)
        const key = this.source.refusal(error)
        this.stale = key === 'changed'
        // No song with a second name is sent unless that is allowed.
        if (key === 'hardlinked') this.imageHardlinked = true
      } finally {
        if (still()) {
          this.saving = false
          this.asking = false
        }
      }
    },
  },
}
</script>

<style scoped>
/* Measured on the page, not the window: the sidebar and the queue take
 * their share first (see Settings tabs in docs/styleguide.md). */
.tag-page {
  container-type: inline-size;
}

.tag-bench {
  position: relative;
  isolation: isolate;
  display: grid;
  grid-template-rows: auto minmax(0, 1fr) auto;
  height: calc(100dvh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px));
  overflow: hidden;
}

.tag-bench__light {
  position: absolute;
  z-index: -1;
  inset: -80px -80px auto;
  height: 460px;
  background-position: center;
  background-size: cover;
  filter: blur(70px);
  opacity: 0.22;
  mask-image: linear-gradient(#000, transparent);
  pointer-events: none;
}

.tag-bench__head {
  display: flex;
  align-items: center;
  gap: 24px;
  padding: 20px 28px 18px;
}

.tag-bench__covers {
  display: flex;
  flex: none;
  align-items: center;
  gap: 10px;
}

.tag-bench__new-cover {
  width: 112px;
  height: 112px;
  border-radius: 6px;
  object-fit: cover;
  outline: 2px solid rgba(var(--v-theme-primary), 0.55);
  outline-offset: 2px;
}

.tag-bench__no-cover {
  display: grid;
  place-items: center;
  width: 112px;
  height: 112px;
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.35);
}

.tag-bench__names {
  flex: 1;
  min-width: 0;
}

.tag-bench__title {
  overflow-wrap: anywhere;
}

/* Focused by the steps, not by hand. */
.tag-bench__title:focus {
  outline: none;
}

.tag-bench__body {
  display: grid;
  grid-template-columns: clamp(340px, 30cqi, 440px) minmax(0, 1fr);
  gap: 24px;
  min-height: 0;
  padding: 0 24px;
}

.tag-bench__waiting {
  display: grid;
  grid-column: 1 / -1;
  place-items: center;
  gap: 14px;
}

.tag-bench__content > .tag-bench__waiting {
  padding-block: 72px;
}

.tag-bench__editions,
.tag-bench__main {
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  /* Room for focus rings, which the scroll edge would cut. */
  padding: 4px 4px 28px;
}

/* Its height is the bench's, so what stays beside a long list in it can go
 * by that instead of by the window. Positioned, as a virtual list measures
 * from there to where it begins (offsetTop), and drew too few rows. */
.tag-bench__main {
  position: relative;
  container-type: size;
  --list-detail-top: 0px;
  --list-detail-height: calc(100cqh - 32px);
}

.tag-bench__content {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.tag-bench__main--wide {
  grid-column: 1 / -1;
  width: 100%;
  max-width: 1100px;
  margin-inline: auto;
}

.tag-bench__match {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.tag-bench__match--old {
  opacity: 0.45;
}

.tag-bench__again {
  align-self: flex-start;
}

.tag-bench__foot {
  position: relative;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  padding: 12px 28px;
  border-top: 1px solid var(--beacon-hairline);
}

.tag-bench__say {
  flex: 1 1 200px;
}

/* Too narrow for two columns: the page scrolls as one, and the buttons
 * stay in reach at its foot. */
@container (max-width: 879px) {
  .tag-bench {
    grid-template-rows: auto auto auto;
    height: auto;
    overflow: visible;
  }

  .tag-bench__light {
    inset-inline: 0;
  }

  .tag-bench__head {
    flex-wrap: wrap;
    padding-inline: 16px;
  }

  .tag-bench__body {
    grid-template-columns: minmax(0, 1fr);
    padding-inline: 16px;
  }

  .tag-bench__editions,
  .tag-bench__main {
    overflow: visible;
  }

  .tag-bench__main {
    position: static;
    container-type: inline-size;
    --list-detail-top: initial;
    --list-detail-height: initial;
  }

  .tag-bench__foot {
    position: sticky;
    /* The phone shell scrolls a pane that ends above the bars. */
    bottom: var(--beacon-sticky-bottom, var(--v-layout-bottom, 0px));
    padding-inline: 16px;
    background: rgb(var(--v-theme-background));
  }
}
</style>
