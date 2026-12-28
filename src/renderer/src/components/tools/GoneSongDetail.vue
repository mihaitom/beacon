<template>
  <div class="gone-song">
    <header>
      <h3 class="text-title-large"><name-and-artist :name="song.title" :artist="song.artist" /></h3>
      <p v-if="song.album" class="text-body-medium text-medium-emphasis">{{ song.album }}</p>
    </header>
    <div>
      <p v-for="note in notes" :key="note" class="text-body-medium">{{ note }}</p>
    </div>
    <div class="text-body-small text-medium-emphasis">
      <p class="gone-song__text">{{ song.path }}</p>
      <p>{{ about }}</p>
    </div>
    <div class="gone-song__buttons"><slot /></div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import NameAndArtist from '@/components/tools/NameAndArtist.vue'
import type { DeletedSong, MissingSong } from '@/services/connect/ownLibrary'
import { formatSize } from '@/services/library/songFormat'

/** A song whose file is missing or in the trash: what is known of it, and in
 * the slot what can be done. */
export default {
  name: 'GoneSongDetail',
  components: { NameAndArtist },
  props: {
    song: { type: Object as PropType<MissingSong | DeletedSong>, required: true },
    /** What hangs on it, and since when it is gone. */
    notes: { type: Array as PropType<string[]>, required: true },
    /** There are several libraries, so it matters which one it is in. */
    libraries: { type: Boolean, default: false },
  },
  computed: {
    about(): string {
      const { library, size } = this.song
      return [this.libraries ? library : '', formatSize(size)].filter(Boolean).join(' · ')
    },
  },
}
</script>

<style scoped>
.gone-song {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.gone-song__text {
  overflow-wrap: anywhere;
}

.gone-song__buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
</style>
