<template>
  <div class="album-tracks" :aria-busy="!match && !failure">
    <div v-if="failure" class="album-tracks__failure">
      <p class="text-body-small text-error" role="alert">{{ failure }}</p>
      <v-btn variant="tonal" rounded="pill" size="small" @click="load">
        {{ $t('common.retry') }}
      </v-btn>
    </div>
    <v-skeleton-loader v-else-if="!match" type="text@6" color="transparent" />
    <template v-else>
      <p v-if="about" class="text-body-small text-medium-emphasis">{{ about }}</p>
      <track-rows :rows="rows" />
    </template>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import {
  describeTagError,
  loadRelease,
  type ReleaseMatch,
  type SongOption,
  type TagFile,
} from '@/services/connect/tagging'
import { countryName } from '@/services/library/releaseCountries'
import { matchFile } from '@/services/library/tagEditing'
import { releaseRows, type TrackRow } from '@/services/library/trackRows'
import TrackRows from './TrackRows.vue'

/** What else is on an album a song could be from: its tracks, with the song
 * marked and those ticked the library has. Asked for only once it is opened,
 * as MusicBrainz answers one question a second. */
export default {
  name: 'SongAlbumTracks',
  components: { TrackRows },
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    option: { type: Object as PropType<SongOption>, required: true },
    beside: { type: Array as PropType<string[]>, default: () => [] },
  },
  data() {
    return { match: null as ReleaseMatch | null, error: null as unknown }
  },
  computed: {
    // Not put into words as it comes: closed by then, there is no $t.
    failure(): string {
      return this.error ? describeTagError(this.error, this.$t) : ''
    },
    about(): string {
      const { date, country, formats, label, catalogNumber } = this.match!.release
      const from = country && countryName(country, this.$i18n.locale, this.$t)
      return [date, from, formats, [label, catalogNumber].filter(Boolean).join(' ')]
        .filter(Boolean)
        .join(' · ')
    },
    rows(): TrackRow[] {
      return releaseRows(
        this.match!,
        ({ id }) => id === this.option.track,
        ({ id }) => !!this.match!.there[id],
      )
    },
  },
  created() {
    void this.load()
  },
  methods: {
    async load(): Promise<void> {
      this.error = null
      const { file, option, beside } = this
      try {
        this.match = await loadRelease({
          release: option.release,
          files: [matchFile(file, { album: {}, songs: {} })],
          chosen: { [file.id]: option.track },
          beside,
        })
      } catch (error) {
        this.error = error
      }
    },
  },
}
</script>

<style scoped>
.album-tracks {
  display: flex;
  flex-direction: column;
  gap: 8px;
  /* Under the text of the album, beside its cover. */
  margin: 4px 0 10px;
  padding: 0 12px 0 66px;
}

.album-tracks__failure {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
}
</style>
