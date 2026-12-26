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
      <ol class="album-tracks__list">
        <li
          v-for="track in match.tracks"
          :key="track.id"
          class="text-body-small album-tracks__track"
          :class="{ 'album-tracks__track--this': track.id === option.track }"
          :aria-current="track.id === option.track || undefined"
        >
          <span class="text-medium-emphasis album-tracks__number">{{ numberOf(track) }}</span>
          <span class="album-tracks__title">{{ track.title }}</span>
          <span class="text-medium-emphasis album-tracks__artist">
            {{ track.artist || match.release.artist }}
          </span>
          <span class="album-tracks__there">
            <v-icon
              v-if="match.there[track.id]"
              icon="mdi-check"
              size="16"
              color="success"
              :title="$t('tagging.fit.say.there')"
              :aria-label="$t('tagging.fit.say.there')"
            />
          </span>
          <span class="text-medium-emphasis album-tracks__time">
            {{ formatDuration(track.length || null) }}
          </span>
        </li>
      </ol>
    </template>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import {
  describeTagError,
  loadRelease,
  type ReleaseMatch,
  type ReleaseTrack,
  type SongOption,
  type TagFile,
} from '@/services/connect/tagging'
import { countryName } from '@/services/library/releaseCountries'
import { formatDuration } from '@/services/library/songFormat'
import { matchFile } from '@/services/library/tagEditing'

/** What else is on an album a song could be from: its tracks, with the song
 * marked and those ticked the library has. Asked for only once it is opened,
 * as MusicBrainz answers one question a second. */
export default {
  name: 'SongAlbumTracks',
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    option: { type: Object as PropType<SongOption>, required: true },
    beside: { type: Array as PropType<string[]>, default: () => [] },
  },
  data() {
    return { match: null as ReleaseMatch | null, failure: '' }
  },
  computed: {
    about(): string {
      const { date, country, formats, label, catalogNumber } = this.match!.release
      const from = country && countryName(country, this.$i18n.locale, this.$t)
      return [date, from, formats, [label, catalogNumber].filter(Boolean).join(' ')]
        .filter(Boolean)
        .join(' · ')
    },
    discs(): number {
      return new Set(this.match?.tracks.map(({ disc }) => disc)).size
    },
  },
  created() {
    void this.load()
  },
  methods: {
    formatDuration,
    numberOf({ disc, number }: ReleaseTrack): string {
      return this.discs > 1 ? `${disc}-${number}` : number
    },
    async load(): Promise<void> {
      this.failure = ''
      const { file, option, beside } = this
      try {
        this.match = await loadRelease({
          release: option.release,
          files: [matchFile(file, { album: {}, songs: {} })],
          chosen: { [file.id]: option.track },
          beside,
        })
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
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

.album-tracks__list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.album-tracks__track {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 4px 8px;
  border-radius: 4px;
}

.album-tracks__track--this {
  background: rgba(var(--v-theme-primary), 0.14);
  font-weight: 600;
}

.album-tracks__number {
  flex: none;
  min-width: 2.2em;
  text-align: right;
}

.album-tracks__title {
  flex: 3 1 0;
  min-width: 0;
  overflow-wrap: anywhere;
}

/* A column of its own: at a glance it tells a sampler from a best-of. */
.album-tracks__artist {
  flex: 2 1 0;
  min-width: 0;
  overflow-wrap: anywhere;
}

/* Kept free, or the columns beside it would not line up. */
.album-tracks__there {
  flex: none;
  width: 16px;
}

.album-tracks__time {
  flex: none;
  min-width: 3em;
  text-align: right;
}

.album-tracks__number,
.album-tracks__time {
  font-variant-numeric: tabular-nums;
}
</style>
