<template>
  <div class="tag-album-form">
    <section>
      <h3 class="eyebrow-label panel-title">{{ $t('tagging.forAlbum') }}</h3>
      <div class="tag-album-form__grid">
        <tag-field v-for="field in SHOWN" :key="field" v-bind="fieldProps(field)" />
      </div>
      <v-btn
        variant="text"
        :append-icon="more ? 'mdi-chevron-up' : 'mdi-chevron-down'"
        :aria-expanded="more"
        class="tag-album-form__more"
        @click="more = !more"
      >
        {{ $t(more ? 'tagging.lessFields' : 'tagging.moreFields') }}
      </v-btn>
      <div v-if="more" class="tag-album-form__grid">
        <tag-field v-for="field in FOLDED" :key="field" v-bind="fieldProps(field)" />
      </div>
    </section>
    <section>
      <div class="tag-album-form__songs-head">
        <h3 class="eyebrow-label panel-title">{{ $t('tagging.songs') }}</h3>
        <v-btn
          v-if="!artists"
          variant="text"
          size="small"
          rounded="pill"
          prepend-icon="mdi-account-music-outline"
          @click="wantsArtists = true"
        >
          {{ $t('tagging.artistPerSong') }}
        </v-btn>
      </div>
      <!-- Every input says it itself; this is for the eye. -->
      <div
        class="text-body-small text-medium-emphasis tag-album-form__columns"
        :class="{ 'tag-album-form__columns--artist': artists }"
        aria-hidden="true"
      >
        <span>{{ $t('tagging.fields.disc') }}</span>
        <span>#</span>
        <span>{{ $t('tagging.fields.title') }}</span>
        <span v-if="artists">{{ $t('tagging.fields.artist') }}</span>
      </div>
      <ul class="beacon-panel beacon-panel--flush tag-album-form__songs">
        <tag-song-row
          v-for="file in files"
          :key="file.id"
          :file="file"
          :edits="songs[file.id]"
          :disabled="!writable(file)"
          :artist="artists"
          :waiting="waiting"
          @edit="editSong"
          @menu="(event: MouseEvent, of: TagFile) => $emit('menu', event, of)"
        />
      </ul>
    </section>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { TagFields, TagFile } from '@/services/connect/tagging'
import {
  isWritable,
  ownArtist,
  sharedValues,
  withCredits,
  withEdit,
} from '@/services/library/tagEditing'
import TagField from './TagField.vue'
import TagSongRow from './TagSongRow.vue'

const SHOWN = ['album', 'albumartist', 'albumartists', 'date', 'genre']
const FOLDED = [
  'originaldate',
  'albumversion',
  'label',
  'catalognumber',
  'barcode',
  'media',
  'releasecountry',
  'releasetype',
  'albumsort',
  'albumartistsort',
  'disctotal',
  'mb_release',
  'mb_releasegroup',
  'mb_albumartist',
  'compilation',
]

/** An album's tags as a form: what the songs share once, and a line for
 * each song. The edits are the dialog's, this only makes new ones. */
export default {
  name: 'TagAlbumForm',
  components: { TagField, TagSongRow },
  props: {
    files: { type: Array as PropType<TagFile[]>, required: true },
    /** They wait in the import folder. */
    waiting: { type: Boolean, default: false },
    album: { type: Object as PropType<TagFields>, required: true },
    songs: { type: Object as PropType<Record<string, TagFields>>, required: true },
    hardlinks: { type: Boolean, default: false },
    knownArtists: { type: Object as PropType<ReadonlyMap<string, string>>, required: true },
  },
  emits: ['update:album', 'update:songs', 'menu'],
  data() {
    return { SHOWN, FOLDED, more: false, wantsArtists: false }
  },
  computed: {
    shared(): Record<string, { values: string[]; various: boolean }> {
      return Object.fromEntries(
        [...SHOWN, ...FOLDED].map((field) => [field, sharedValues(this.files, field)]),
      )
    },
    /** The edits with what an edited album artist brings along, as shown. */
    values(): TagFields {
      const current = Object.fromEntries(
        Object.entries(this.shared).map(([field, { values }]) => [field, values]),
      )
      return withCredits(current, this.album, this.knownArtists)
    },
    /** The songs' own artists: on most albums they say nothing new, and the
     * titles need the place. */
    artists(): boolean {
      return this.wantsArtists || this.files.some((file) => !!ownArtist(file))
    },
    anyWritable(): boolean {
      return this.files.some(this.writable)
    },
  },
  methods: {
    writable(file: TagFile): boolean {
      return isWritable(file, this.hardlinks)
    },
    fieldProps(field: string) {
      const { values, various } = this.shared[field]!
      return {
        field,
        values: this.values[field] ?? values,
        various,
        edited: field in this.album,
        disabled: !this.anyWritable,
        onEdit: (edited: string[] | null) =>
          this.$emit('update:album', withEdit(this.album, field, edited, various ? null : values)),
      }
    },
    editSong(id: string, field: string, values: string[]): void {
      const file = this.files.find((entry) => entry.id === id)
      const { [id]: before = {}, ...others } = this.songs
      const edits = withEdit(before, field, values, file?.fields[field] ?? [])
      this.$emit('update:songs', Object.keys(edits).length ? { ...others, [id]: edits } : others)
    },
  },
}
</script>

<style scoped>
.tag-album-form {
  display: flex;
  flex-direction: column;
  gap: 22px;
}

.tag-album-form__grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
  /* Outlined labels rise over their field's edge. */
  padding-top: 6px;
}

.tag-album-form__more {
  margin: 10px 0;
}

/* The columns of a TagSongRow. */
.tag-album-form__columns {
  display: grid;
  grid-template-columns: 3.25rem 3.25rem minmax(0, 1fr);
  gap: 8px;
  padding: 6px 14px;
}

.tag-album-form__columns--artist {
  /* Its last column is the button to listen with. */
  grid-template-columns: 3.25rem 3.25rem minmax(0, 3fr) minmax(0, 2fr) 28px;
}

.tag-album-form__songs-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: 4px 12px;
}

.tag-album-form__columns span {
  overflow: hidden;
  text-overflow: ellipsis;
}

.tag-album-form__songs {
  list-style: none;
  margin: 0;
}
</style>
