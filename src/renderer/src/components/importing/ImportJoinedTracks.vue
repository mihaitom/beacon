<template>
  <div class="joined-tracks" :aria-busy="!rows && !failure">
    <div v-if="failure" class="joined-tracks__failure">
      <p class="text-body-small text-error" role="alert">{{ failure }}</p>
      <v-btn variant="tonal" rounded="pill" size="small" @click="load">
        {{ $t('common.retry') }}
      </v-btn>
    </div>
    <v-skeleton-loader v-else-if="!rows" type="text@6" color="transparent" />
    <track-rows v-else :rows="rows" />
  </div>
</template>

<script lang="ts">
import TrackRows from '@/components/tagging/TrackRows.vue'
import { describeImportError, getImportAlbum } from '@/services/connect/importing'
import { loadRelease, readTags } from '@/services/connect/tagging'
import { matchFile } from '@/services/library/tagEditing'
import { joinedRows, releaseRows, type TrackRow } from '@/services/library/trackRows'

/** The library's album that one in the import folder becomes a part of: its
 * tracks, with the new songs marked. Asked for only once it is opened, as
 * MusicBrainz answers one question a second. */
export default {
  name: 'ImportJoinedTracks',
  components: { TrackRows },
  props: {
    /** The album in the import folder. */
    album: { type: String, required: true },
    /** The library, and its album that is joined. */
    library: { type: Number, required: true },
    into: { type: String, required: true },
    /** The edition whose tags the songs get, '' where they keep theirs. */
    release: { type: String, default: '' },
  },
  data() {
    return { rows: null as TrackRow[] | null, error: null as unknown }
  },
  computed: {
    // Not put into words as it comes: closed by then, there is no $t.
    failure(): string {
      return this.error ? describeImportError(this.error, this.$t) : ''
    },
  },
  created() {
    void this.load()
  },
  methods: {
    async load(): Promise<void> {
      this.error = null
      const { album, library, into, release } = this
      try {
        const [{ files }, has] = await Promise.all([
          getImportAlbum(album),
          readTags({ albums: [into] }),
        ])
        // Those the library has stay out.
        const joining = files.filter(
          ({ there, locked }) =>
            locked !== 'unreadable' && !there.some((song) => song.library === library),
        )
        if (!release) {
          this.rows = joinedRows(has, joining)
          return
        }
        const match = await loadRelease({
          release,
          files: files.map((file) => matchFile(file, { album: {}, songs: {} })),
        })
        const current = new Set(joining.map(({ id }) => match.pairs[id]?.track))
        // Another library may have the edition as well.
        const ids = new Set(has.map(({ id }) => id))
        this.rows = releaseRows(
          match,
          ({ id }) => current.has(id),
          ({ id }) => ids.has(match.there[id]?.id ?? ''),
        )
      } catch (error) {
        this.error = error
      }
    },
  },
}
</script>

<style scoped>
.joined-tracks {
  /* Under the text of the row, beside its tick and cover. */
  padding: 4px 18px 12px 100px;
  box-shadow: 0 1px var(--beacon-hairline);
}

.joined-tracks__failure {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
}
</style>
