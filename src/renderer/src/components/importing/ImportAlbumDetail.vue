<template>
  <div class="import-detail">
    <header>
      <h3 class="text-title-large">
        <name-and-artist :name="importName(album, $t)" :artist="album.artist" />
      </h3>
      <p class="text-body-medium text-medium-emphasis">{{ importLine(album, $t, $n) }}</p>
    </header>
    <p v-if="refusal" class="text-body-medium text-error">{{ refusal }}</p>
    <ul v-if="said.length" class="text-body-medium import-detail__said">
      <li v-for="line in said" :key="line">{{ line }}</li>
    </ul>
    <template v-if="target?.id">
      <p class="eyebrow-label">{{ $t('importing.albumThen') }}</p>
      <import-joined-tracks
        :key="`${album.id} ${album.revision} ${library} ${target.id} ${release}`"
        :album="album.id"
        :library="library"
        :into="target.id"
        :release="release"
        class="import-detail__tracks"
      />
    </template>
    <v-btn
      v-if="isImportRead(album)"
      variant="tonal"
      rounded="pill"
      class="import-detail__page"
      :to="{ name: 'import-album', params: { id: album.id } }"
    >
      {{ $t('tagging.bulk.openPage') }}
    </v-btn>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import NameAndArtist from '@/components/tools/NameAndArtist.vue'
import type { ImportAlbum, ImportAlbumIn, ImportTags } from '@/services/connect/importing'
import {
  importLine,
  importName,
  importRelease,
  importState,
  importTarget,
  isImportRead,
  type ImportGoal,
} from '@/services/library/importTelling'
import ImportJoinedTracks from './ImportJoinedTracks.vue'

/** All there is to say about an album in the import folder, and the tracks of
 * the library's album it becomes a part of. What can be changed about it is
 * on its page. */
export default {
  name: 'ImportAlbumDetail',
  components: { ImportJoinedTracks, NameAndArtist },
  props: {
    album: { type: Object as PropType<ImportAlbum>, required: true },
    library: { type: Number, required: true },
    tags: { type: String as PropType<ImportTags>, default: 'musicbrainz' },
    refusal: { type: String, default: '' },
  },
  computed: {
    goal(): ImportGoal {
      return { library: this.library, tags: this.tags }
    },
    said(): string[] {
      return importState(this.album, this.goal, this.$t, this.$n)
    },
    target(): ImportAlbumIn | null {
      return importTarget(this.album, this.goal)
    },
    release(): string {
      return importRelease(this.album, this.goal)
    },
  },
  methods: { importLine, importName, isImportRead },
}
</script>

<style scoped>
.import-detail {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.import-detail__said {
  margin: 0;
  padding-inline-start: 18px;
}

.import-detail__tracks {
  margin-top: -8px;
}

.import-detail__page {
  align-self: flex-start;
}
</style>
