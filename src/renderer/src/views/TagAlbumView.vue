<template>
  <div v-if="allowed" class="tag-page">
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
          <cover-art :cover-art-id="albumId" :size="newCover ? 64 : 112" class="cover-shadow" />
          <template v-if="newCover">
            <v-icon icon="mdi-arrow-right" size="18" class="text-medium-emphasis" />
            <img :src="newCover" alt="" class="tag-bench__new-cover cover-shadow" />
          </template>
        </div>
        <div class="tag-bench__names">
          <p class="eyebrow-label">{{ $t('tagging.menu') }}</p>
          <h1 ref="heading" tabindex="-1" class="detail-title tag-bench__title">{{ name }}</h1>
          <p class="text-body-medium text-medium-emphasis">{{ subtitle }}</p>
        </div>
        <ol v-if="files.length" class="tag-bench__steps text-body-medium">
          <li
            v-for="(one, index) in STEPS"
            :key="one"
            :class="{
              'tag-bench__step--done': index < stage || saved,
              'tag-bench__step--now': index === stage && !saved,
            }"
            :aria-current="index === stage ? 'step' : undefined"
          >
            <v-icon v-if="index < stage || saved" icon="mdi-check" size="16" />
            {{ $t(`tagging.steps.${one}`) }}
          </li>
        </ol>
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
            v-if="files.length"
            v-show="step === 'match'"
            :key="searchKey"
            :files="searchFiles"
            :initial-artist="searchFiles[0]?.albumartist || searchFiles[0]?.artist"
            :initial-album="searchFiles[0]?.album"
            :picking="picking"
            :picked="match?.release.id"
            class="tag-bench__editions"
            @pick="pick"
          />
          <div class="tag-bench__main" :class="{ 'tag-bench__main--wide': step !== 'match' }">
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
            <p v-if="unwritable" class="text-body-medium text-error">
              {{ $t('tagging.unwritable', { n: $n(unwritable) }, unwritable) }}
            </p>
            <tag-hardlinks v-if="hardlinked" v-model="hardlinks" :count="hardlinked" />
            <tag-album-form
              v-if="step === 'edit'"
              v-model:album="albumEdits"
              v-model:songs="songEdits"
              :files="files"
              :hardlinks="hardlinks"
              :known-artists="knownArtists"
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
              :written="saved ? sent : []"
              :class="{ 'tag-bench__review--old': !!picking }"
              @update:cover-mode="coverMode = $event as CoverMode"
              @pair="choose"
            />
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
        <!-- By the tags as they are saved: with changes open it would name
           - them after the old ones. -->
        <v-btn
          v-if="saved || (step === 'edit' && files.length && !saving)"
          variant="tonal"
          rounded="pill"
          prepend-icon="mdi-folder-edit-outline"
          :disabled="dirty || saving"
          @click="renameFiles"
        >
          {{ $t('tagging.rename.menu') }}
        </v-btn>
        <v-btn
          v-if="saved"
          :color="fromOverview ? undefined : 'primary'"
          :variant="fromOverview ? 'tonal' : 'flat'"
          rounded="pill"
          append-icon="mdi-arrow-right"
          :disabled="saving"
          @click="openAlbum"
        >
          {{ $t('tagging.openAlbum') }}
        </v-btn>
        <!-- One album of many: on to the next. -->
        <v-btn
          v-if="saved && fromOverview"
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-arrow-left"
          :disabled="saving"
          @click="$router.back()"
        >
          {{ $t('tagging.toOverview') }}
        </v-btn>
        <v-btn
          v-if="!saved && step === 'edit' && files.length"
          color="primary"
          variant="flat"
          rounded="pill"
          :disabled="!canSave"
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
          {{ $t('common.save') }}
        </v-btn>
      </footer>
    </div>
    <ask-dialog ref="ask" />
  </div>
  <v-container v-else fluid>
    <empty-state
      icon="mdi-tools"
      :title="$t('tools.notAllowed')"
      :text="$t('tools.notAllowedText')"
    />
  </v-container>
</template>

<script lang="ts">
import type { RouteLocationNormalized } from 'vue-router'
import AskDialog, { type Question } from '@/components/AskDialog.vue'
import EmptyState from '@/components/EmptyState.vue'
import CoverArt from '@/components/library/CoverArt.vue'
import TagAlbumForm from '@/components/tagging/TagAlbumForm.vue'
import TagHardlinks from '@/components/tagging/TagHardlinks.vue'
import TagMatchSearch from '@/components/tagging/TagMatchSearch.vue'
import TagReview, { type CoverMode } from '@/components/tagging/TagReview.vue'
import { saveTagsAsking } from '@/components/tagging/saveTagsAsking'
import { emitter } from '@/emitter'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  describeTagError,
  fetchReleaseCover,
  loadRelease,
  readTags,
  type HeardRecordings,
  type MatchFile,
  type ReleaseCandidate,
  type ReleaseCover,
  type ReleaseMatch,
  type TagChange,
  type TagFields,
  type TagFile,
} from '@/services/connect/tagging'
import { countryName } from '@/services/library/releaseCountries'
import {
  albumChanges,
  choosePair,
  hasProblem,
  isWritable,
  matchFile,
  saveRequest,
  summarizeGroups,
  valueText,
  type CoverChoice,
  type FileChange,
  type GroupSummary,
  type TagEdits,
} from '@/services/library/tagEditing'
import { useAuthStore } from '@/stores/auth'
import { useLibraryStore } from '@/stores/library'
import { useTaggingStore } from '@/stores/tagging'

type Step = 'match' | 'edit' | 'review'

const STEPS = ['find', 'check', 'saved'] as const

/** Everything about one album, so that the next starts from nothing. */
function fresh() {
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
    /** How the save ended, and the songs it was sent for. */
    saved: null as TagChange | null,
    sent: [] as string[],
    /** The album's id when it was opened, and after the save. */
    openedAs: '',
    albumNow: '',
    failure: '',
    /** A file is another one by now: they have to be read again. */
    stale: false,
  }
}

/**
 * The page an album's tags are edited on: the editions MusicBrainz knows on
 * the left, what the open one changes on the right, or everything typed by
 * hand (docs/plans/tagging.md, A1). Nothing is written before it was shown
 * old against new.
 *
 * What was typed and what was matched stay apart from the files read, and
 * are laid over them by services/library/tagEditing.ts.
 */
export default {
  name: 'TagAlbumView',
  components: {
    AskDialog,
    CoverArt,
    EmptyState,
    TagAlbumForm,
    TagHardlinks,
    TagMatchSearch,
    TagReview,
  },
  beforeRouteLeave(to) {
    return (
      this as unknown as { mayLeave(to: RouteLocationNormalized): Promise<boolean> }
    ).mayLeave(to)
  },
  beforeRouteUpdate(to) {
    return (
      this as unknown as { mayLeave(to: RouteLocationNormalized): Promise<boolean> }
    ).mayLeave(to)
  },
  data() {
    return {
      STEPS,
      // Which album an answer is for.
      opening: 0,
      /** Opened from the tools page, which has more albums to go. */
      fromOverview: /^\/tools(\/tags)?(\?|$)/.test(window.history.state?.back ?? ''),
      ...fresh(),
    }
  },
  computed: {
    allowed(): boolean {
      return useAuthStore().administersOwnLibrary
    },
    albumId(): string {
      return String(this.$route.params.id ?? '')
    },
    name(): string {
      const [file] = this.files
      return file ? valueText(file.fields.album) || this.$t('tagging.unnamed') : ''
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
    /** 0 looking for it, 1 checking, 2 being written. */
    stage(): number {
      if (this.saving || this.saved) return 2
      return this.step === 'review' || (this.step === 'match' && this.match) ? 1 : 0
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
      return albumChanges(this.files, this.edits, this.hardlinks, this.knownArtists)
    },
    /** With every tick set: an unticked field keeps its line. */
    groups(): GroupSummary[] {
      const all = { ...this.edits, unticked: new Set<string>() }
      return summarizeGroups(albumChanges(this.files, all, this.hardlinks, this.knownArtists))
    },
    coverChoice(): CoverChoice | null {
      if (!this.shownMatch || !this.cover || this.coverMode === 'leave') return null
      return { id: this.cover.id, mode: this.coverMode }
    },
    /** Whether the cover alone would be something to save. */
    coverWanted(): boolean {
      return this.files.some(this.getsCover)
    },
    newCover(): string {
      return this.coverWanted ? (this.cover?.thumbnail ?? '') : ''
    },
    canSave(): boolean {
      const wrong = [this.albumEdits, ...Object.values(this.songEdits)].some(hasProblem)
      return !wrong && !this.stale && (this.changes.length > 0 || this.coverWanted)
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
    progress(): number {
      const running = useTaggingStore().running
      return running?.total ? (running.done / running.total) * 100 : 0
    },
    /** The line beside the buttons. */
    say(): string {
      if (this.saved?.state === 'partial') {
        return this.$t('tagging.filesWritten', { n: this.$n(this.saved.done) }, this.saved.done)
      }
      if (this.saved) return this.$t('tagging.savedHint')
      if (this.saving) return this.$t('tagging.leaveHint')
      if (this.step === 'edit' || (this.step === 'match' && !this.match)) return ''
      const n = this.sending.length
      return n ? this.$t('tagging.willWrite', { n: this.$n(n) }, n) : ''
    },
    /** The songs a save would write, for their tags or the cover. */
    sending(): string[] {
      const changed = new Set(this.changes.map(({ file }) => file.id))
      return this.files
        .filter((file) => changed.has(file.id) || this.getsCover(file))
        .map(({ id }) => id)
    },
  },
  watch: {
    albumId(id: string) {
      // The same album under the id its save gave it (findAlbum).
      if (id !== this.albumNow) this.start()
    },
  },
  created() {
    this.start()
  },
  beforeUnmount() {
    // Whatever is still on its way was for this page. A save is not stopped
    // by it, and has its own notice at the end.
    this.opening += 1
  },
  methods: {
    start(): void {
      this.opening += 1
      // The id also changes on the way out to another page.
      if (this.$route.name !== 'tag-album' || !this.allowed) return
      Object.assign(this, fresh(), { openedAs: this.albumId })
      void this.read()
    },
    async read(): Promise<void> {
      const { opening } = this
      this.loading = !this.files.length
      this.loadError = ''
      try {
        const files = await readTags({ albums: [this.albumId] })
        if (opening !== this.opening) return
        this.files = files
        if (!this.searchFiles.length) this.searchFiles = this.matchFiles
        this.stale = false
        this.failure = ''
      } catch (error) {
        if (opening === this.opening) this.loadError = describeTagError(error, this.$t)
      } finally {
        if (opening === this.opening) this.loading = false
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
      else void this.openAlbum()
    },
    /** Back to the album's page, if it was opened from there. A save may
     * have given the album another id: then that page is one of an album
     * that is gone, and the new one takes its place. */
    openAlbum(): void {
      const { $router } = this
      const album = (id: string) => ({ name: 'album-detail', params: { id } })
      const now = album(this.albumId)
      const before = $router.resolve(album(this.openedAs)).fullPath
      if (window.history.state?.back !== before) {
        void $router.push(now)
        return
      }
      if (this.openedAs !== this.albumId) {
        const stop = $router.beforeEach((to) => {
          stop()
          return to.fullPath === before ? { ...now, replace: true } : true
        })
      }
      $router.back()
    },
    dropMatch(): void {
      this.match = null
      this.chosen = {}
      this.unticked = []
      this.cover = null
      this.coverState = ''
      this.coverMode = 'missing'
    },
    async pick(candidate: ReleaseCandidate, recordings: HeardRecordings): Promise<void> {
      if (this.closed) return
      const { opening } = this
      const same = this.match?.release.id === candidate.id
      // What the songs sound like can pair them better; without that there
      // is nothing new to load, and a click must not undo anything.
      if (same && JSON.stringify(recordings) === JSON.stringify(this.recordings)) {
        this.picking = ''
        return
      }
      this.recordings = recordings
      this.picking = candidate.id
      this.failure = ''
      try {
        const match = await this.loadMatch(candidate.id, same ? this.chosen : {})
        // Another one was picked, or another album opened meanwhile.
        if (opening !== this.opening || this.picking !== candidate.id) return
        if (same) {
          this.match = match
          return
        }
        this.dropMatch()
        this.match = match
        void this.loadCover(match)
      } catch (error) {
        if (opening === this.opening && this.picking === candidate.id) {
          this.failure = describeTagError(error, this.$t)
        }
      } finally {
        if (opening === this.opening && this.picking === candidate.id) this.picking = ''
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
      const { opening } = this
      const still = (): boolean => opening === this.opening && this.match?.release.id === release.id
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
      const { opening, match } = this
      const chosen = choosePair(this.chosen, file, track)
      this.pairing = true
      this.failure = ''
      try {
        const paired = await this.loadMatch(match.release.id, chosen)
        if (opening !== this.opening || this.match !== match) return
        this.match = paired
        this.chosen = chosen
      } catch (error) {
        if (opening === this.opening) this.failure = describeTagError(error, this.$t)
      } finally {
        if (opening === this.opening) this.pairing = false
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
    renameFiles(): void {
      emitter.emit('renameFiles', { albums: [this.albumId], name: this.name })
    },
    /** Two albums that became one have a new id, and the songs know which. */
    async findAlbum(song?: string): Promise<void> {
      const { opening } = this
      try {
        const [file] = song ? await readTags({ songs: [song] }) : []
        if (!file || opening !== this.opening || file.albumId === this.albumId) return
        this.albumNow = file.albumId
        // The old address would show nothing when it is come back to.
        await this.$router.replace({ name: 'tag-album', params: { id: file.albumId } })
      } catch (error) {
        console.warn('[tagging] album not found again:', error)
      }
    },
    async save(): Promise<void> {
      if (!this.canSave || this.asking) return
      const { opening, files } = this
      this.asking = true
      this.failure = ''
      const request = saveRequest(this.name, files, this.changes, {
        hardlinks: this.hardlinks,
        cover: this.coverWanted ? this.coverChoice : null,
      })
      const target = {
        songs: request.changes.map(({ id }) => id),
        albums: [...new Set(files.map((file) => file.albumId))],
      }
      const still = (): boolean => opening === this.opening
      try {
        const change = await saveTagsAsking(request, target, {
          ask: this.ask,
          wanted: still,
          started: () => (this.saving = true),
          t: this.$t,
        })
        if (!still() || change === false) return
        if (change?.state === 'failed') {
          this.failure = this.$t('tagging.nothingWritten')
          this.stale = true
          return
        }
        if (!change) {
          // Lost sight of: the files may be written or not.
          this.stale = true
          return
        }
        // Of a save that got only part of the way it is not known here
        // which files it reached; the notice says how many.
        this.sent = change.state === 'done' ? target.songs : []
        this.saved = change
        await this.findAlbum(target.songs[0])
      } catch (error) {
        if (!still()) return
        this.failure = describeTagError(error, this.$t)
        this.stale = ownLibraryErrorKey(error) === 'changed'
        // No song with a second name is sent unless that is allowed.
        if (ownLibraryErrorKey(error) === 'hardlinked') this.imageHardlinked = true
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

.tag-bench__steps {
  display: flex;
  flex: none;
  gap: 4px;
  list-style: none;
  margin: 0;
  padding: 0;
}

.tag-bench__steps li {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 5px 13px;
  border-radius: 999px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.tag-bench__steps .tag-bench__step--now {
  background: rgba(var(--v-theme-primary), 0.14);
  color: rgb(var(--v-theme-primary));
}

.tag-bench__steps .tag-bench__step--done {
  color: rgb(var(--v-theme-success));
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
