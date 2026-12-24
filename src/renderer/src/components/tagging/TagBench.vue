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
        <preview-button
          v-if="files.length && !closed"
          :load="() => songsToHear(files, !!source.waiting)"
          :song-count="files.length"
        />
        <v-btn
          v-if="step === 'match' && match && !closed"
          variant="text"
          rounded="pill"
          prepend-icon="mdi-swap-horizontal"
          :aria-expanded="editionsShown"
          @click="choosing = !choosing"
        >
          {{ $t('tagging.otherEdition') }}
        </v-btn>
      </header>

      <main class="tag-bench__body" :inert="closed || undefined">
        <div v-if="loading" class="tag-bench__waiting" role="status">
          <v-progress-circular indeterminate color="primary" :aria-label="$t('common.loading')" />
        </div>
        <p v-else-if="loadError" class="text-body-medium text-error" role="alert">
          {{ loadError }}
        </p>
        <template v-else>
          <!-- Kept while it is typed by hand: back means back to the same
             - list. Other words typed make it another search. -->
          <tag-match-search
            v-if="searched || searchWanted"
            v-show="editionsShown"
            :key="searchKey"
            :files="searchFiles"
            :initial-artist="searchFiles[0]?.albumartist || searchFiles[0]?.artist"
            :initial-album="searchFiles[0]?.album"
            :picking="picking"
            :picked="match?.release.id"
            class="tag-bench__editions"
            @pick="pick"
          />
          <div class="tag-bench__main" :class="{ 'tag-bench__main--wide': !editionsShown }">
            <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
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
              v-else-if="step === 'review' || match"
              v-model:unticked="unticked"
              :files="files"
              :changes="changes"
              :groups="groups"
              :match="shownMatch"
              :hardlinks="hardlinks"
              :busy="pairing || !!picking"
              :cover="cover"
              :cover-state="coverState"
              :cover-mode="coverMode"
              :written="written"
              :left-out="leftOut"
              :optional="optional"
              :notable="notable"
              :waiting="source.waiting"
              @menu="openMenu"
              :class="{ 'tag-bench__review--old': !!picking }"
              @update:cover-mode="coverMode = $event as CoverMode"
              @pair="choose"
              @update:left-out="$emit('update:leftOut', $event)"
            >
              <template v-if="$slots.about" #about="{ file }">
                <slot name="about" :file="file" />
              </template>
            </tag-review>
            <div v-else-if="picking" class="tag-bench__waiting" role="status">
              <v-progress-circular
                indeterminate
                color="primary"
                :aria-label="$t('common.loading')"
              />
            </div>
            <empty-state
              v-else
              icon="mdi-music-box-multiple-outline"
              :title="$t('tagging.pickTitle')"
              :text="$t('tagging.pickText')"
            />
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
          v-if="!saved"
          variant="text"
          rounded="pill"
          prepend-icon="mdi-arrow-left"
          :disabled="asking && !saving && step !== 'match'"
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
          :saved="!!saved"
          :saving="saving"
          :dirty="dirty"
          :editing="step === 'edit' && files.length > 0"
        />
        <v-btn
          v-if="!saved && step === 'edit' && files.length"
          color="primary"
          variant="flat"
          rounded="pill"
          :disabled="!canReview"
          @click="go('review')"
        >
          {{ $t('tagging.review') }}
        </v-btn>
        <v-btn
          v-else-if="!saved && (step === 'review' || match)"
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-check"
          :disabled="!canSave || pairing || !!picking || saving"
          :loading="asking"
          @click="save"
        >
          {{ source.saveLabel }}
        </v-btn>
      </footer>
    </div>
    <ask-dialog ref="ask" />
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
import TagAlbumForm from './TagAlbumForm.vue'
import TagHardlinks from './TagHardlinks.vue'
import TagMatchSearch from './TagMatchSearch.vue'
import TagReview, { type CoverMode } from './TagReview.vue'
import {
  fetchReleaseCover,
  loadRelease,
  type HeardRecordings,
  type MatchFile,
  type ReleaseCandidate,
  type ReleaseCover,
  type ReleaseMatch,
  type TagFields,
  type TagFile,
} from '@/services/connect/tagging'
import { songsToHear } from '@/services/library/listening'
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
  type CoverChoice,
  type FileChange,
  type GroupSummary,
  type TagEdits,
} from '@/services/library/tagEditing'
import { useLibraryStore } from '@/stores/library'
import type { BenchSource } from './benchSource'

type Step = 'match' | 'edit' | 'review'

/**
 * The page an album's tags are put right on: the editions MusicBrainz knows
 * on the left, what the open one changes on the right, or everything typed
 * by hand (docs/plans/tagging.md, A1). Nothing is written before it was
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
    TagHardlinks,
    TagMatchSearch,
    TagReview,
  },
  props: {
    source: { type: Object as PropType<BenchSource>, required: true },
    /** For songs without an album tag. */
    fallbackName: { type: String, default: '' },
    /** How far a save is, in percent. */
    progress: { type: Number, default: 0 },
    /** Songs that are shown but nothing is done to, by id. */
    leftOut: { type: Array as PropType<string[]>, default: () => [] },
    /** Songs shown at once although nothing speaks against their match. */
    notable: { type: Array as PropType<string[]>, default: () => [] },
    /** Songs can be left out by a tick at each. */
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
      match: null as ReleaseMatch | null,
      recordings: {} as HeardRecordings,
      /** The other editions are wanted beside the one that is open. */
      choosing: false,
      /** They were looked for: that asks MusicBrainz, which is slow. */
      searched: false,
      /** The candidate being opened. */
      picking: '',
      /** The administrator's own pairs, which every pairing keeps to. */
      chosen: {} as Record<string, string | null>,
      pairing: false,
      unticked: [] as string[],
      cover: null as ReleaseCover | null,
      coverState: '' as '' | 'loading' | 'failed',
      coverMode: 'missing' as CoverMode,
      hardlinks: false,
      /** A folder's image has a second name, which only a save finds out. */
      imageHardlinked: false,
      asking: false,
      saving: false,
      /** What the page says once it is saved. */
      saved: '',
      /** The songs whose files have their new values by now. */
      written: [] as string[],
      failure: '',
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
    /** The songs something is done to. */
    taking(): TagFile[] {
      return this.files.filter(({ id }) => !this.leftOut.includes(id))
    },
    /** From the press on Save on, what is shown is what gets written. */
    closed(): boolean {
      return this.asking || this.saving || !!this.saved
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
    /** Until one is open, then only when asked for. */
    editionsShown(): boolean {
      return this.step === 'match' && (this.choosing || (!this.match && !this.picking))
    },
    searchWanted(): boolean {
      return this.files.length > 0 && this.editionsShown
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
    edits(): TagEdits {
      return {
        album: this.albumEdits,
        songs: this.songEdits,
        matched: this.shownMatch?.fields ?? {},
        unticked: new Set(this.unticked),
      }
    },
    changes(): FileChange[] {
      return albumChanges(this.taking, this.edits, this.hardlinks, this.knownArtists)
    },
    /** With every tick set: an unticked field keeps its line. */
    groups(): GroupSummary[] {
      const all = { ...this.edits, unticked: new Set<string>() }
      return summarizeGroups(albumChanges(this.taking, all, this.hardlinks, this.knownArtists))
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
      return this.coverWanted ? (this.cover?.thumbnail ?? '') : ''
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
    typed(): boolean {
      return Object.keys(this.albumEdits).length > 0 || Object.keys(this.songEdits).length > 0
    },
    dirty(): boolean {
      return !this.saving && !this.saved && (this.typed || Object.keys(this.chosen).length > 0)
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
      if (this.saved) return this.saved
      if (this.saving) return this.$t('tagging.leaveHint')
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
  watch: {
    searchWanted(wanted: boolean) {
      this.searched ||= wanted
    },
  },
  created() {
    void this.read()
  },
  beforeUnmount() {
    // A save is not stopped by it, and has its own notice at the end.
    this.left = true
  },
  methods: {
    songsToHear,
    openMenu(event: MouseEvent, file: TagFile): void {
      if (!this.source.waiting) {
        void (this.$refs.libraryMenu as InstanceType<typeof LibraryItemMenu>).openSong(
          event,
          file.id,
        )
        return
      }
      ;(this.$refs.importMenu as InstanceType<typeof ImportItemMenu>).open(event, {
        name: valueText(file.fields.title) || fileName(file.path),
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
        if (found) void this.pick(found, {})
        this.stale = false
        this.failure = ''
      } catch (error) {
        if (!this.left) this.loadError = this.source.describe(error)
      } finally {
        if (!this.left) this.loading = false
      }
    },
    async go(step: Step): Promise<void> {
      if (this.closed) return
      this.step = step
      this.failure = ''
      if (step === 'match' && JSON.stringify(this.matchFiles) !== this.searchKey) {
        this.dropMatch()
        this.recordings = {}
        this.picking = ''
        this.searchFiles = this.matchFiles
      }
      // What had the focus is gone with the last step.
      await this.$nextTick()
      ;(this.$refs.heading as HTMLElement | undefined)?.focus()
    },
    back(): void {
      if (this.step === 'review' && !this.saving) void this.go('edit')
      else if (this.step === 'edit' && !this.saving) void this.go('match')
      // Opened from a link or a reload there is nothing to go back to.
      else if (window.history.state?.back) this.$router.back()
      else this.source.home()
    },
    dropMatch(): void {
      this.match = null
      this.choosing = false
      this.chosen = {}
      this.unticked = []
      this.cover = null
      this.coverState = ''
      this.coverMode = 'missing'
    },
    async pick(candidate: ReleaseCandidate, recordings: HeardRecordings): Promise<void> {
      if (this.closed) return
      const same = this.match?.release.id === candidate.id
      // What the songs sound like can pair them better; without that there
      // is nothing new to load, and a click must not undo anything.
      if (same && JSON.stringify(recordings) === JSON.stringify(this.recordings)) {
        this.picking = ''
        this.choosing = false
        return
      }
      const before = this.recordings
      this.recordings = recordings
      this.picking = candidate.id
      this.failure = ''
      try {
        const match = await this.loadMatch(candidate.id, same ? this.chosen : {})
        // Another one was picked, or another album opened meanwhile.
        if (this.left || this.picking !== candidate.id) return
        if (same) {
          this.match = match
          return
        }
        this.dropMatch()
        this.match = match
        if (this.source.onlyMissing) {
          this.unticked = replacingGroups(this.changes).filter(
            (group) => !this.source.joins || !JOINING_GROUPS.includes(group),
          )
        }
        void this.loadCover(match)
      } catch (error) {
        if (!this.left && this.picking === candidate.id) {
          this.recordings = before // so that another click tries again
          this.failure = this.source.describe(error)
        }
      } finally {
        if (!this.left && this.picking === candidate.id) this.picking = ''
      }
    },
    loadMatch(release: string, chosen: Record<string, string | null> = {}): Promise<ReleaseMatch> {
      return loadRelease({
        release,
        files: this.matchFiles,
        ...(Object.keys(chosen).length ? { chosen } : {}),
        ...(Object.keys(this.recordings).length ? { recordings: this.recordings } : {}),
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
    async choose(file: string, track: string | null): Promise<void> {
      if (!this.match || this.pairing) return
      const { match } = this
      const chosen = choosePair(this.chosen, file, track)
      this.pairing = true
      this.failure = ''
      try {
        const paired = await this.loadMatch(match.release.id, chosen)
        if (this.left || this.match !== match) return
        this.match = paired
        this.chosen = chosen
      } catch (error) {
        if (!this.left) this.failure = this.source.describe(error)
      } finally {
        if (!this.left) this.pairing = false
      }
    },
    ask(question: Question): Promise<boolean> {
      return (this.$refs.ask as InstanceType<typeof AskDialog>).ask(question)
    },
    getsCover(file: TagFile): boolean {
      return (
        !!this.coverChoice &&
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
    async save(): Promise<void> {
      if (!this.canSave || this.asking) return
      this.asking = true
      this.failure = ''
      const request = saveRequest(this.name, this.taking, this.changes, {
        hardlinks: this.hardlinks,
        cover: this.coverWanted ? this.coverChoice : null,
      })
      const still = (): boolean => !this.left
      try {
        const outcome = await this.source.save(request, {
          songs: this.taking.map(({ id }) => id),
          ask: this.ask,
          wanted: still,
          started: () => (this.saving = true),
        })
        if (!still() || outcome.state === 'called-off') return
        if (outcome.state !== 'saved') {
          if (outcome.state === 'failed') this.failure = this.$t('tagging.nothingWritten')
          this.stale = true
          return
        }
        this.written = outcome.written
        this.saved = outcome.say
        await this.source.saved?.()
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
  grid-template-columns: clamp(320px, 27cqi, 420px) minmax(0, 1fr);
  gap: 24px;
  min-height: 0;
  padding: 0 24px;
}

.tag-bench__waiting {
  display: grid;
  grid-column: 1 / -1;
  place-items: center;
}

.tag-bench__editions,
.tag-bench__main {
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  /* Room for focus rings, which the scroll edge would cut. */
  padding: 4px 4px 28px;
}

.tag-bench__main {
  container-type: inline-size;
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

/* Another edition is on its way: this one's values are not its. */
.tag-bench__review--old {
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

  .tag-bench__foot {
    position: sticky;
    /* The phone shell scrolls a pane that ends above the bars. */
    bottom: var(--beacon-sticky-bottom, var(--v-layout-bottom, 0px));
    padding-inline: 16px;
    background: rgb(var(--v-theme-background));
  }
}
</style>
