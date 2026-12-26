<template>
  <v-card-text class="tag-song">
    <p v-if="locked && file" class="text-body-medium text-error" role="alert">
      {{ $t(`tagging.locked.${file.locked}`) }}
    </p>
    <tag-hardlinks v-if="file?.locked === 'hardlinked'" v-model="hardlinks" :count="1" />
    <!-- No sending by Enter: it would write into the file at once. -->
    <form class="tag-song__form" @submit.prevent>
      <info-rows v-for="group in groups" :key="group.title" v-bind="group">
        <template #field="{ field, label }">
          <tag-field in-row :label="label" v-bind="fieldProps(field)" />
        </template>
      </info-rows>
    </form>
  </v-card-text>
  <!-- Outside of what scrolls: seen from wherever Save was pressed. -->
  <div v-if="saving || loadError || failure || stale" class="tag-song__state">
    <tag-save-progress v-if="saving" :turn="turn" />
    <p v-if="loadError || failure" class="text-body-medium text-error" role="alert">
      {{ loadError || failure }}
    </p>
    <v-btn v-if="stale" variant="tonal" rounded="pill" class="tag-song__again" @click="load">
      {{ $t('tagging.readAgain') }}
    </v-btn>
  </div>
  <v-card-actions class="tag-song__actions">
    <template v-if="file && !saving">
      <v-btn variant="text" :aria-pressed="more" @click="more = !more">
        {{ $t(more ? 'tagging.lessFields' : 'tagging.moreFields') }}
      </v-btn>
      <v-btn variant="text" @click="$emit('album', file.albumId)">
        {{ $t('tagging.wholeAlbum') }}
      </v-btn>
    </template>
    <v-spacer />
    <v-btn variant="text" @click="back">
      {{ $t(saving ? 'common.close' : 'common.cancel') }}
    </v-btn>
    <v-btn
      v-if="!saving"
      variant="text"
      color="primary"
      :disabled="!canSave"
      :loading="asking"
      @click="save"
    >
      {{ $t('common.save') }}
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
import { newTurn } from '@/stores/turns'
import type { Song } from '@/types/library'
import InfoRows, { type InfoRow } from '@/components/library/InfoRows.vue'
import { infoRow, type SongDetailSection } from '@/services/library/songDetails'
import TagField from './TagField.vue'
import TagHardlinks from './TagHardlinks.vue'
import TagSaveProgress from './TagSaveProgress.vue'
import { saveTagsAsking } from './saveTagsAsking'

/** The rows of the info dialog that are tags, by the name they have there. */
const SEEN: Record<string, string> = {
  'songInfo.title': 'title',
  'songInfo.sortName': 'titlesort',
  'songInfo.artist': 'artist',
  'songInfo.albumArtist': 'albumartist',
  'songInfo.album': 'album',
  'songInfo.track': 'track',
  'songInfo.disc': 'disc',
  // The view has only the year of it.
  'songInfo.year': 'date',
  'songInfo.genre': 'genre',
  'songInfo.comment': 'comment',
  'songInfo.musicBrainzId': 'mb_recording',
  'songInfo.isrc': 'isrc',
}

/** Offered even where the view has no row, for want of a value. */
const USUAL = new Set(['title', 'artist', 'albumartist', 'album', 'track', 'disc', 'date', 'genre'])

/** Each section's rows in the view's order, with the fields only the form
 * has beside the ones they belong to. */
const ORDER: Record<string, string[]> = {
  'songInfo.sectionTrack': [
    'songInfo.title',
    'songInfo.sortName',
    'songInfo.artist',
    'artists',
    'artistsort',
    'songInfo.albumArtist',
    'albumartists',
    'albumartistsort',
    'songInfo.album',
    'albumsort',
    'songInfo.track',
    'tracktotal',
    'songInfo.disc',
    'disctotal',
    'songInfo.year',
    'originaldate',
    'songInfo.genre',
    'songInfo.bpm',
    'songInfo.mood',
    'songInfo.comment',
    'songInfo.explicit',
    'label',
  ],
  'songInfo.sectionAudio': [],
  'songInfo.sectionLibrary': [],
  'songInfo.sectionIds': [
    'songInfo.musicBrainzId',
    'songInfo.isrc',
    'mb_releasetrack',
    'mb_release',
    'mb_releasegroup',
    'mb_artist',
    'mb_albumartist',
  ],
}

/**
 * One song's tags, edited in the very rows the info dialog shows
 * (docs/plans/tagging.md, A5): same sections, same order, same place. What
 * is no tag stays to be read, and so does everything until the file has been
 * read. A changed field says what the file has, so
 * saving needs no page of its own to look at first. `close` asks to go back
 * to the rows, `saved` says the file has new tags, `draft` what the song
 * would be called, `album` asks for the page of the whole album.
 */
export default {
  name: 'TagSongEditor',
  components: { AskDialog, InfoRows, TagField, TagHardlinks, TagSaveProgress },
  props: {
    song: { type: Object as PropType<Song>, required: true },
    /** What the dialog showed until now. */
    sections: { type: Array as PropType<SongDetailSection[]>, required: true },
  },
  emits: ['close', 'saved', 'draft', 'album'],
  data() {
    return {
      file: null as TagFile | null,
      edits: {} as TagFields,
      loadError: '',
      more: false,
      hardlinks: false,
      asking: false,
      saving: false,
      turn: 0,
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
    /** The fields the save would write, typed or brought along. */
    changed(): ReadonlySet<string> {
      return new Set(this.changes[0]?.fields.map(({ name }) => name))
    },
    groups(): { title: string; rows: InfoRow[] }[] {
      const seen = new Map(this.sections.map(({ titleKey, rows }) => [titleKey, rows]))
      return Object.entries(ORDER)
        .map(([title, order]) => {
          const rows = new Map(seen.get(title)?.map((row) => [row.labelKey, row]))
          const keys = this.file && order.length ? order : [...rows.keys()]
          return {
            title: this.$t(title),
            rows: keys.flatMap((key): InfoRow[] => {
              const row = rows.get(key)
              const field = this.file ? (SEEN[key] ?? (key.startsWith('songInfo.') ? '' : key)) : ''
              if (field && (row || this.isOffered(field))) {
                const labelKey = key in SEEN && field !== 'date' ? key : `tagging.fields.${field}`
                return [{ key: field, label: this.$t(labelKey), field }]
              }
              return row ? [infoRow(row, this.$t)] : []
            }),
          }
        })
        .filter(({ rows }) => rows.length)
    },
    canSave(): boolean {
      return this.changes.length > 0 && !hasProblem(this.edits) && !this.stale
    },
    /** Read by the dialog around it, which asks before it closes. */
    dirty(): boolean {
      return !this.saving && Object.keys(this.edits).length > 0
    },
  },
  watch: {
    values(values: TagFields) {
      const text = (field: string) => (values[field] ?? []).join(' · ')
      this.$emit('draft', { title: text('title'), artist: text('artist'), album: text('album') })
    },
  },
  created() {
    void this.load()
  },
  methods: {
    /** One that changes is always shown: nothing is written unseen. */
    isOffered(field: string): boolean {
      return this.more || USUAL.has(field) || field in this.edits || this.changed.has(field)
    },
    fieldProps(field: string) {
      return {
        field,
        values: this.values[field] ?? [],
        edited: field in this.edits,
        disabled: this.locked || this.saving,
        before: this.changed.has(field) ? (this.file?.fields[field] ?? []).join(' · ') : null,
        onEdit: (values: string[] | null) => this.edit(field, values),
      }
    },
    edit(field: string, values: string[] | null): void {
      const original = this.file?.fields[field] ?? []
      this.edits = withEdit(this.edits, field, values, original)
    },
    async load(): Promise<void> {
      this.loadError = ''
      try {
        const [file] = await readTags({ songs: [this.song.id] })
        this.file = file ?? null
        if (!file) this.loadError = this.$t('tagging.refused.not_found')
        this.stale = false
        this.failure = ''
      } catch (error) {
        this.loadError = describeTagError(error, this.$t)
      }
      await this.$nextTick()
      this.focus('.tag-song__form input:not([disabled])')
    },
    focus(selector: string): void {
      const card = (this.$el as Node | null)?.parentElement
      card?.querySelector<HTMLElement>(selector)?.focus()
    },
    async back(): Promise<void> {
      if (await this.mayClose()) this.$emit('close')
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
      this.turn = newTurn()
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
            turn: this.turn,
            t: this.$t,
          },
        )
        if (change === false) return
        if (!change || change.state === 'failed') {
          this.failure = this.$t(change ? 'tagging.nothingWritten' : 'tagging.lostTrack')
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
/* The view's own spacing (SongInfoDialog.vue). */
.tag-song {
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 20px;
}

.tag-song__form {
  display: flex;
  flex-direction: column;
  gap: 22px;
}

.tag-song__state {
  display: flex;
  flex: none;
  flex-direction: column;
  gap: 10px;
  padding: 12px 20px 0;
}

.tag-song__again {
  align-self: flex-start;
}

.tag-song__actions {
  flex-wrap: wrap;
}

@media (max-width: 480px) {
  .tag-song {
    padding: 16px;
  }
}
</style>
