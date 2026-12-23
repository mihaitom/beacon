<template>
  <v-card-text class="tag-song">
    <p v-if="loading" class="text-body-medium text-medium-emphasis">{{ $t('common.loading') }}</p>
    <p v-else-if="loadError" class="text-body-medium text-error">{{ loadError }}</p>
    <tag-save-progress v-else-if="saving" />
    <template v-else-if="file">
      <p v-if="locked" class="text-body-medium text-error" role="alert">
        {{ $t(`tagging.locked.${file.locked}`) }}
      </p>
      <tag-hardlinks v-if="file.locked === 'hardlinked'" v-model="hardlinks" :count="1" />

      <section v-if="checking" class="tag-song__section">
        <h3 ref="checkHeading" tabindex="-1" class="eyebrow-label panel-title">
          {{ $t('tagging.whatChanges') }}
        </h3>
        <div class="beacon-panel">
          <tag-change-rows :changes="changes[0]?.fields ?? []" />
        </div>
      </section>
      <form v-else class="tag-song__form" @submit.prevent="check">
        <div class="tag-song__grid">
          <tag-field v-for="field in SHOWN" :key="field" v-bind="fieldProps(field)" />
        </div>
        <v-btn
          variant="text"
          :append-icon="more ? 'mdi-chevron-up' : 'mdi-chevron-down'"
          :aria-expanded="more"
          class="tag-song__more"
          @click="more = !more"
        >
          {{ $t(more ? 'tagging.lessFields' : 'tagging.moreFields') }}
        </v-btn>
        <div v-if="more" class="tag-song__grid">
          <tag-field v-for="field in FOLDED" :key="field" v-bind="fieldProps(field)" />
        </div>
        <!-- Enter in a field confirms, as in every form. -->
        <button type="submit" hidden />
      </form>
    </template>
    <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
    <v-btn v-if="stale" variant="tonal" rounded="pill" class="tag-song__more" @click="load">
      {{ $t('tagging.readAgain') }}
    </v-btn>
  </v-card-text>
  <v-card-actions>
    <v-spacer />
    <v-btn variant="text" @click="back">
      {{ $t(saving ? 'common.close' : checking ? 'nav.back' : 'common.cancel') }}
    </v-btn>
    <v-btn
      v-if="!saving"
      variant="text"
      color="primary"
      :disabled="!canSave"
      :loading="asking"
      @click="checking ? save() : check()"
    >
      {{ $t(checking ? 'common.save' : 'tagging.review') }}
    </v-btn>
  </v-card-actions>
  <ask-dialog ref="ask" />
</template>

<script lang="ts">
import type { PropType } from 'vue'
import AskDialog, { type Question } from '@/components/AskDialog.vue'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  describeTagError,
  readTags,
  type TagFields,
  type TagFile,
} from '@/services/connect/tagging'
import {
  albumChanges,
  hasProblem,
  isWritable,
  saveRequest,
  withCredits,
  withEdit,
  type FileChange,
} from '@/services/library/tagEditing'
import { useLibraryStore } from '@/stores/library'
import type { Song } from '@/types/library'
import TagChangeRows from './TagChangeRows.vue'
import TagField from './TagField.vue'
import TagHardlinks from './TagHardlinks.vue'
import TagSaveProgress from './TagSaveProgress.vue'
import { saveTagsAsking } from './saveTagsAsking'

const SHOWN = [
  'title',
  'artist',
  'artists',
  'album',
  'albumartist',
  'track',
  'disc',
  'date',
  'genre',
]
const FOLDED = [
  'albumartists',
  'tracktotal',
  'disctotal',
  'originaldate',
  'titlesort',
  'artistsort',
  'albumsort',
  'albumartistsort',
  'label',
  'isrc',
  'mb_recording',
  'mb_releasetrack',
  'mb_release',
  'mb_releasegroup',
  'mb_artist',
  'mb_albumartist',
  'comment',
]

/**
 * One song's tags as a form, in place of the info dialog's rows
 * (docs/plans/tagging.md, A5): the usual fields, the rest folded away, and
 * what changes shown before it is written. `close` asks to go back to the
 * rows, `saved` says the file has new tags.
 */
export default {
  name: 'TagSongEditor',
  components: { AskDialog, TagChangeRows, TagField, TagHardlinks, TagSaveProgress },
  props: {
    song: { type: Object as PropType<Song>, required: true },
  },
  emits: ['close', 'saved'],
  data() {
    return {
      SHOWN,
      FOLDED,
      file: null as TagFile | null,
      edits: {} as TagFields,
      loading: false,
      loadError: '',
      more: false,
      hardlinks: false,
      checking: false,
      asking: false,
      saving: false,
      failure: '',
      /** The file is another one by now: it has to be read again. */
      stale: false,
      /** Left for good: a save still being asked about must not start. */
      left: false,
    }
  },
  computed: {
    knownArtists(): ReadonlyMap<string, string> {
      return useLibraryStore().artistIdsByServer.get('') ?? new Map()
    },
    /** What the form shows: the file's values with the edits and what an
     * edited artist brings along. */
    values(): TagFields {
      const current = this.file?.fields ?? {}
      return { ...current, ...withCredits(current, this.edits, this.knownArtists) }
    },
    locked(): boolean {
      return !!this.file && !isWritable(this.file, this.hardlinks)
    },
    changes(): FileChange[] {
      if (!this.file) return []
      const edits = { album: {}, songs: { [this.file.id]: this.edits }, matched: {} }
      return albumChanges(
        [this.file],
        { ...edits, unticked: new Set() },
        this.hardlinks,
        this.knownArtists,
      )
    },
    canSave(): boolean {
      return this.changes.length > 0 && !hasProblem(this.edits) && !this.stale
    },
    /** Read by the dialog around it, which asks before it closes. */
    dirty(): boolean {
      return !this.saving && Object.keys(this.edits).length > 0
    },
  },
  created() {
    void this.load()
  },
  methods: {
    fieldProps(field: string) {
      return {
        field,
        values: this.values[field] ?? [],
        edited: field in this.edits,
        disabled: this.locked,
        onEdit: (values: string[] | null) => this.edit(field, values),
      }
    },
    edit(field: string, values: string[] | null): void {
      const original = this.file?.fields[field] ?? []
      this.edits = withEdit(this.edits, field, values, original)
    },
    async load(): Promise<void> {
      this.loading = !this.file
      this.loadError = ''
      try {
        const [file] = await readTags({ songs: [this.song.id] })
        this.file = file ?? null
        if (!file) this.loadError = this.$t('tagging.refused.not_found')
        this.stale = false
        this.failure = ''
      } catch (error) {
        this.loadError = describeTagError(error, this.$t)
      } finally {
        this.loading = false
      }
      await this.$nextTick()
      if (!this.checking) this.focus('.tag-song__form input:not([disabled])')
    },
    focus(selector: string): void {
      const card = (this.$el as Node | null)?.parentElement
      card?.querySelector<HTMLElement>(selector)?.focus()
    },
    async check(): Promise<void> {
      if (!this.canSave) return
      this.checking = true
      await this.$nextTick()
      ;(this.$refs.checkHeading as HTMLElement | undefined)?.focus()
    },
    async back(): Promise<void> {
      this.failure = ''
      if (this.saving || !this.checking) {
        if (await this.mayClose()) this.$emit('close')
        return
      }
      this.checking = false
      await this.$nextTick()
      this.focus('.tag-song__form input:not([disabled])')
    },
    ask(question: Question): Promise<boolean> {
      return (this.$refs.ask as InstanceType<typeof AskDialog>).ask(question)
    },
    /** Asks when something typed would be lost. */
    async mayClose(): Promise<boolean> {
      this.left =
        !this.dirty ||
        (await this.ask({
          title: this.$t('tagging.discard.title'),
          lines: [this.$t('tagging.discard.text')],
          confirm: this.$t('tagging.discard.confirm'),
          cancel: this.$t('tagging.discard.cancel'),
          destructive: true,
        }))
      return this.left
    },
    async save(): Promise<void> {
      if (!this.file || !this.canSave || this.asking) return
      const { file } = this
      this.asking = true
      this.failure = ''
      const request = saveRequest(this.song.title, [file], this.changes, {
        hardlinks: this.hardlinks,
      })
      try {
        const change = await saveTagsAsking(
          request,
          { songs: [file.id], albums: [file.albumId] },
          {
            ask: this.ask,
            wanted: () => !this.left,
            started: () => (this.saving = true),
            t: this.$t,
          },
        )
        if (change === false) return
        if (change?.state === 'failed') {
          this.failure = this.$t('tagging.nothingWritten')
          // Its error says why in the notice; a second try needs the file
          // as it is now.
          this.stale = true
          return
        }
        this.edits = {}
        this.$emit('saved')
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
        this.stale = ownLibraryErrorKey(error) === 'changed'
      } finally {
        this.saving = false
        this.asking = false
      }
    },
  },
}
</script>

<style scoped>
.tag-song {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.tag-song__form {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.tag-song__grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
  /* Outlined labels rise over their field's edge. */
  padding-top: 6px;
}

.tag-song__more {
  align-self: flex-start;
}

@media (max-width: 480px) {
  .tag-song__grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
