<template>
  <div class="other-versions">
    <v-btn
      variant="text"
      rounded="pill"
      :aria-expanded="!!songs"
      :append-icon="songs ? 'mdi-chevron-up' : 'mdi-chevron-down'"
      class="other-versions__toggle"
      @click="toggle"
    >
      {{ $t('tools.steps.sound.versions', { n: $n(count) }, count) }}
    </v-btn>
    <p v-if="failure" class="text-body-small text-error other-versions__wide" role="alert">
      {{ failure }}
    </p>
    <template v-if="songs?.length">
      <p class="text-body-small text-medium-emphasis other-versions__wide">
        {{ $t('tools.steps.sound.versionsAbout') }}
      </p>
      <div class="beacon-panel beacon-panel--flush other-versions__wide other-versions__list">
        <tidy-find
          v-for="song in songs"
          :key="song.id"
          :name="song.name || $t('tagging.unnamed')"
          :artist="song.artist"
          :cover-art="song.coverArt"
          :hears="song.id"
          :load="() => songToHear(song.id)"
        >
          <v-btn
            v-if="song.albumId"
            variant="tonal"
            rounded="pill"
            size="small"
            :aria-label="`${$t('tools.steps.tags.byHand')}: ${song.name}`"
            :to="{ name: 'tag-album', params: { id: song.albumId } }"
          >
            {{ $t('tools.steps.tags.byHand') }}
          </v-btn>
          <v-btn
            variant="text"
            rounded="pill"
            size="small"
            :aria-label="`${$t('tools.steps.sound.right')}: ${song.name}`"
            :disabled="!!busy"
            :loading="busy === song.id"
            @click="accept(song.id)"
          >
            {{ $t('tools.steps.sound.right') }}
          </v-btn>
        </tidy-find>
      </div>
    </template>
  </div>
</template>

<script lang="ts">
import { describeTagError } from '@/services/connect/tagging'
import { listTidyVersions, type TidyLeft } from '@/services/connect/tidySteps'
import { songToHear } from '@/services/library/listening'
import { useSoundCheckStore } from '@/stores/soundCheck'
import TidyFind from './TidyFind.vue'

/** The songs with another file's tags that nobody is asked about, as nothing
 * better is known for them. Saying that the tags of one are right frees it for
 * sorting, and leaves the other file to be decided. */
export default {
  name: 'OtherVersions',
  components: { TidyFind },
  props: { count: { type: Number, required: true } },
  emits: ['accepted'],
  data() {
    return { songs: null as TidyLeft[] | null, busy: '', failure: '' }
  },
  watch: {
    count() {
      if (this.songs) void this.read()
    },
  },
  methods: {
    songToHear,
    async toggle(): Promise<void> {
      if (this.songs) this.songs = null
      else await this.read()
    },
    async read(): Promise<void> {
      this.failure = ''
      try {
        this.songs = await listTidyVersions()
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      }
    },
    async accept(id: string): Promise<void> {
      this.busy = id
      this.failure = ''
      try {
        await useSoundCheckStore().accept([id], true)
        this.songs = this.songs?.filter((song) => song.id !== id) ?? null
        this.$emit('accepted', id)
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      } finally {
        this.busy = ''
      }
    },
  },
}
</script>

<style scoped>
/* The button stands among those it is put with, and its list below them. */
.other-versions {
  display: contents;
}

.other-versions__toggle {
  align-self: flex-start;
}

.other-versions__wide {
  width: 100%;
}

.other-versions__list {
  max-height: 340px;
  overflow-y: auto;
}
</style>
