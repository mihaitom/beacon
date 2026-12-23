<template>
  <!-- A pill beside Play on a page that has room for words, the bare icon
   - in a phone header that has room for one more button. -->
  <v-btn
    v-if="compact"
    icon="mdi-headphones"
    variant="text"
    :size="size ?? 'large'"
    :disabled="!available"
    :loading="loading"
    :title="$t('library.preview')"
    :aria-label="$t('library.preview')"
    @click.prevent.stop="start"
  />
  <v-btn
    v-else
    variant="tonal"
    :rounded="pill ? 'pill' : undefined"
    :size="size"
    prepend-icon="mdi-headphones"
    :disabled="!available"
    :loading="loading"
    @click.prevent.stop="start"
  >
    {{ $t('library.preview') }}
  </v-btn>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { loadForPreview } from '@/services/playback/previewLoading'
import { usePlaybackStore } from '@/stores/playback'
import { previewHeardByGuests } from '@/services/playback/previewAvailability'
import type { Song } from '@/types/library'

/** Previews an album or playlist - see the playback store's
 * startPreview(). Given its `songs`, or, where they are not loaded yet (a
 * row in a list of playlists), `load` to fetch them on the click and
 * `songCount` to know beforehand whether there is anything; without a
 * count it stays on until a load comes back empty. With `tracks` it plays
 * each song as it is (startTracksPreview()), for clips such as an
 * artist's top tracks. Its click stays its own, so a button inside
 * a link does not follow it. */
export default {
  name: 'PreviewButton',
  props: {
    songs: { type: Array as PropType<Song[] | null>, default: null },
    load: { type: Function as PropType<(() => Promise<Song[]>) | null>, default: null },
    songCount: { type: Number as PropType<number | null>, default: null },
    tracks: { type: Boolean, default: false },
    compact: { type: Boolean, default: false },
    size: { type: String, default: undefined },
    pill: { type: Boolean, default: true },
  },
  data() {
    return { loading: false, empty: false }
  },
  computed: {
    /** Not while guests listening along to a party would hear it. */
    available(): boolean {
      const count = this.songs ? this.songs.length : this.songCount
      const any = count === null ? !this.empty : count > 0
      return any && !previewHeardByGuests()
    },
  },
  methods: {
    async start() {
      if (this.loading) return
      let songs = this.songs
      if (!songs && this.load) {
        this.loading = true
        try {
          songs = await loadForPreview(this.load)
          if (!songs) return
        } catch (error) {
          console.error('[preview] Failed to load the songs:', error)
          return
        } finally {
          this.loading = false
        }
      }
      if (!songs?.length) {
        this.empty = true
        return
      }
      const playback = usePlaybackStore()
      void (this.tracks ? playback.startTracksPreview(songs) : playback.startPreview(songs))
    },
  },
}
</script>
