<template>
  <v-dialog :model-value="open" max-width="920" scrollable @update:model-value="close">
    <v-card v-if="request" class="beacon-dialog">
      <v-card-title class="tag-album__title">
        <span ref="heading" tabindex="-1" class="tag-album__heading">{{ heading }}</span>
      </v-card-title>
      <v-card-text class="tag-album">
        <p v-if="loading" class="text-body-medium text-medium-emphasis" role="status">
          {{ $t('common.loading') }}
        </p>
        <p v-else-if="loadError" class="text-body-medium text-error" role="alert">
          {{ loadError }}
        </p>
        <tag-save-progress v-else-if="saving" />
        <template v-else>
          <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
          <v-btn v-if="stale" variant="tonal" rounded="pill" class="tag-album__again" @click="read">
            {{ $t('tagging.readAgain') }}
          </v-btn>
          <p v-if="step !== 'match' && unwritable" class="text-body-medium text-error">
            {{ $t('tagging.unwritable', { n: $n(unwritable) }, unwritable) }}
          </p>
          <tag-hardlinks
            v-if="step !== 'match' && hardlinked"
            v-model="hardlinks"
            :count="hardlinked"
          />

          <template v-if="step === 'edit'">
            <div class="beacon-panel tag-album__offer">
              <p class="text-body-medium">{{ $t('tagging.match.offer') }}</p>
              <v-btn
                color="primary"
                variant="flat"
                rounded="pill"
                prepend-icon="mdi-database-search-outline"
                @click="go('match')"
              >
                {{ $t('tagging.match.title') }}
              </v-btn>
            </div>
            <tag-album-form
              v-model:album="albumEdits"
              v-model:songs="songEdits"
              :files="files"
              :hardlinks="hardlinks"
              :known-artists="knownArtists"
            />
          </template>
          <!-- Kept while a release is reviewed: back means back to the
             - same list. -->
          <tag-match-search
            v-if="searched && step !== 'edit'"
            v-show="step === 'match'"
            :files="matchFiles"
            :initial-artist="matchFiles[0]?.albumartist || matchFiles[0]?.artist"
            :initial-album="matchFiles[0]?.album"
            :picking="picking"
            @pick="pick"
          />
          <tag-review
            v-if="step === 'review'"
            v-model:unticked="unticked"
            :files="files"
            :changes="changes"
            :groups="groups"
            :match="match"
            :hardlinks="hardlinks"
            :busy="pairing"
            :cover="cover"
            :cover-state="coverState"
            :cover-mode="coverMode"
            @update:cover-mode="coverMode = $event as CoverMode"
            @pair="choose"
          />
        </template>
      </v-card-text>
      <v-card-actions>
        <v-btn v-if="step !== 'edit' && !saving" variant="text" :disabled="asking" @click="back">
          {{ $t('nav.back') }}
        </v-btn>
        <!-- By the tags as they are saved: with changes open it would name
           - them after the old ones. -->
        <v-btn
          v-if="step === 'edit' && files.length && !saving"
          variant="text"
          prepend-icon="mdi-folder-edit-outline"
          :disabled="dirty"
          @click="renameFiles"
        >
          {{ $t('tagging.rename.menu') }}
        </v-btn>
        <v-spacer />
        <v-btn variant="text" @click="close">
          {{ $t(saving || loadError ? 'common.close' : 'common.cancel') }}
        </v-btn>
        <v-btn
          v-if="step === 'edit' && files.length"
          variant="text"
          color="primary"
          :disabled="!canSave"
          @click="go('review')"
        >
          {{ $t('tagging.review') }}
        </v-btn>
        <v-btn
          v-if="step === 'review' && !saving"
          variant="text"
          color="primary"
          :disabled="!canSave || pairing"
          :loading="asking"
          @click="save"
        >
          {{ $t('common.save') }}
        </v-btn>
      </v-card-actions>
    </v-card>
    <ask-dialog ref="ask" />
  </v-dialog>
</template>

<script lang="ts">
import AskDialog, { type Question } from '@/components/AskDialog.vue'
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
  type TagFields,
  type TagFile,
} from '@/services/connect/tagging'
import {
  albumChanges,
  choosePair,
  hasProblem,
  isWritable,
  matchFile,
  saveRequest,
  summarizeGroups,
  type CoverChoice,
  type FileChange,
  type GroupSummary,
  type TagEdits,
} from '@/services/library/tagEditing'
import { useLibraryStore } from '@/stores/library'
import type { AppEvents } from '@/types/events'
import TagAlbumForm from './TagAlbumForm.vue'
import TagHardlinks from './TagHardlinks.vue'
import TagMatchSearch from './TagMatchSearch.vue'
import TagReview, { type CoverMode } from './TagReview.vue'
import TagSaveProgress from './TagSaveProgress.vue'
import { saveTagsAsking } from './saveTagsAsking'

type Step = 'edit' | 'match' | 'review'

/** Everything about one opening, so that the next starts from nothing. */
function fresh() {
  return {
    files: [] as TagFile[],
    loading: false,
    loadError: '',
    step: 'edit' as Step,
    albumEdits: {} as TagFields,
    songEdits: {} as Record<string, TagFields>,
    /** The search was opened: from then on it stays. */
    searched: false,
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
    failure: '',
    /** A file is another one by now: they have to be read again. */
    stale: false,
  }
}

/**
 * An album's tags: typed, or taken from MusicBrainz, and shown old against
 * new before anything is written (docs/plans/tagging.md, A1). Mounted once
 * in App.vue, opened by the `editTags` event.
 *
 * What was typed and what was matched stay apart from the files read, and
 * are laid over them by services/library/tagEditing.ts.
 */
export default {
  name: 'TagAlbumDialog',
  components: {
    AskDialog,
    TagAlbumForm,
    TagHardlinks,
    TagMatchSearch,
    TagReview,
    TagSaveProgress,
  },
  data() {
    return {
      open: false,
      request: null as AppEvents['editTags'] | null,
      // Which opening an answer is for.
      opening: 0,
      listener: null as ((request: AppEvents['editTags']) => void) | null,
      ...fresh(),
    }
  },
  computed: {
    heading(): string {
      const name = this.request?.name ?? ''
      return this.step === 'match'
        ? this.$t('tagging.match.title')
        : this.$t('tagging.title', { name })
    },
    knownArtists(): ReadonlyMap<string, string> {
      return useLibraryStore().artistIdsByServer.get('') ?? new Map()
    },
    edits(): TagEdits {
      return {
        album: this.albumEdits,
        songs: this.songEdits,
        matched: this.match?.fields ?? {},
        unticked: new Set(this.unticked),
      }
    },
    changes(): FileChange[] {
      return albumChanges(this.files, this.edits, this.hardlinks, this.knownArtists)
    },
    /** With every tick set: an unticked field keeps its line. */
    groups(): GroupSummary[] {
      if (this.step !== 'review') return []
      const all = { ...this.edits, unticked: new Set<string>() }
      return summarizeGroups(albumChanges(this.files, all, this.hardlinks, this.knownArtists))
    },
    coverChoice(): CoverChoice | null {
      if (!this.match || !this.cover || this.coverMode === 'leave') return null
      return { id: this.cover.id, mode: this.coverMode }
    },
    /** Whether the cover alone would be something to save. */
    coverWanted(): boolean {
      return (
        !!this.coverChoice &&
        this.files.some(
          (file) =>
            isWritable(file, this.hardlinks) &&
            (this.coverChoice!.mode === 'replace' || !file.hasCover),
        )
      )
    },
    canSave(): boolean {
      const wrong = [this.albumEdits, ...Object.values(this.songEdits)].some(hasProblem)
      return !wrong && !this.stale && (this.changes.length > 0 || this.coverWanted)
    },
    typed(): boolean {
      return Object.keys(this.albumEdits).length > 0 || Object.keys(this.songEdits).length > 0
    },
    dirty(): boolean {
      return !this.saving && (this.typed || Object.keys(this.chosen).length > 0)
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
  },
  mounted() {
    this.listener = (request) => {
      this.opening += 1
      Object.assign(this, fresh())
      this.request = request
      this.open = true
      void this.read()
    }
    emitter.on('editTags', this.listener)
  },
  beforeUnmount() {
    if (this.listener) emitter.off('editTags', this.listener)
  },
  methods: {
    async read(): Promise<void> {
      if (!this.request) return
      const { opening } = this
      this.loading = true
      this.loadError = ''
      try {
        const files = await readTags({ albums: this.request.albums })
        if (opening !== this.opening) return
        this.files = files
        this.stale = false
        this.failure = ''
      } catch (error) {
        if (opening === this.opening) this.loadError = describeTagError(error, this.$t)
      } finally {
        if (opening === this.opening) this.loading = false
      }
    },
    async go(step: Step): Promise<void> {
      this.step = step
      this.failure = ''
      if (step === 'match') this.searched = true
      // What had the focus is gone with the last step.
      await this.$nextTick()
      ;(this.$refs.heading as HTMLElement | undefined)?.focus()
    },
    back(): void {
      if (this.step === 'review' && this.match) {
        this.dropMatch()
        void this.go('match')
        return
      }
      // A new search next time: what was typed in between counts for it.
      this.searched = false
      this.picking = ''
      void this.go('edit')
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
      const { opening } = this
      this.dropMatch()
      this.recordings = recordings
      this.picking = candidate.id
      this.failure = ''
      try {
        const match = await this.loadMatch(candidate.id)
        // Left by "Back" or closed meanwhile.
        if (opening !== this.opening || this.picking !== candidate.id) return
        this.match = match
        void this.loadCover(match)
        await this.go('review')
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
    async close(): Promise<void> {
      if (this.dirty) {
        const discard = await this.ask({
          title: this.$t('tagging.discard.title'),
          lines: [this.$t('tagging.discard.text')],
          confirm: this.$t('tagging.discard.confirm'),
          cancel: this.$t('tagging.discard.cancel'),
          destructive: true,
        })
        if (!discard) return
      }
      // Whatever is still on its way was for this opening. A save is not
      // stopped by it, and has its own notice at the end.
      this.opening += 1
      this.open = false
    },
    renameFiles(): void {
      const { albums, name } = this.request!
      void this.close()
      emitter.emit('renameFiles', { albums, name })
    },
    async save(): Promise<void> {
      if (!this.request || !this.canSave || this.asking) return
      const { opening, files } = this
      this.asking = true
      this.failure = ''
      const request = saveRequest(this.request.name, files, this.changes, {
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
        this.open = false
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
.tag-album__title {
  white-space: normal;
}

/* Focused by the steps, not by hand. */
.tag-album__heading:focus {
  outline: none;
}

.tag-album {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.tag-album__again {
  align-self: flex-start;
}

.tag-album__offer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 18px;
}
</style>
