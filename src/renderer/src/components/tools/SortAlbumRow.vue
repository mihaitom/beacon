<template>
  <div class="sort-album">
    <div class="sort-album__head">
      <v-checkbox-btn
        :model-value="moving.length > 0"
        :indeterminate="moving.length > 0 && moving.length < album.songs.length"
        :disabled="locked"
        :aria-label="$t('importing.pick', { name })"
        color="primary"
        density="compact"
        class="sort-album__tick"
        @update:model-value="$emit('skip', ids, moving.length === album.songs.length)"
      />
      <button type="button" class="sort-album__open" :aria-expanded="open" @click="open = !open">
        <span class="sort-album__text">
          <span class="sort-album__name">{{ name }}</span>
          <span class="text-body-small text-medium-emphasis">{{ about }}</span>
        </span>
        <span class="text-body-small text-medium-emphasis sort-album__count">{{ comes }}</span>
        <v-icon :icon="open ? 'mdi-chevron-up' : 'mdi-chevron-down'" size="20" />
      </button>
    </div>
    <ul v-if="open" class="sort-album__songs">
      <li v-for="song in album.songs" :key="song.id">
        <div class="sort-album__song">
          <v-checkbox-btn
            :model-value="song.choice !== 'skip'"
            :disabled="locked"
            :aria-label="$t('importing.pick', { name: song.title })"
            color="primary"
            density="compact"
            class="sort-album__tick"
            @update:model-value="$emit('skip', [song.id], !$event)"
          />
          <button
            type="button"
            class="sort-album__open"
            :aria-expanded="shown === song.id"
            @click="shown = shown === song.id ? '' : song.id"
          >
            <span class="sort-album__text">
              <span class="text-body-medium">{{ song.artist }} - {{ song.title }}</span>
              <span class="text-body-small text-medium-emphasis">
                {{ $t('tools.sort.from', { album: song.album }) }}
              </span>
            </span>
            <span class="text-body-small text-medium-emphasis">{{ length(song.duration) }}</span>
            <v-icon :icon="shown === song.id ? 'mdi-chevron-up' : 'mdi-chevron-down'" size="20" />
          </button>
          <listen-button :song-id="song.id" :name="song.title" :load="() => songToHear(song.id)" />
        </div>
        <sort-places
          v-if="shown === song.id"
          :song="song"
          :alone-name="aloneName"
          class="sort-album__places"
        />
      </li>
    </ul>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import ListenButton from '@/components/tagging/ListenButton.vue'
import { isMoving, type SortAlbum } from '@/services/library/artistSorting'
import { songToHear } from '@/services/library/listening'
import { releaseTypeName } from '@/services/library/releaseTypes'
import { formatDuration } from '@/services/library/songFormat'
import type { SortSong } from '@/services/connect/artistSort'
import SortPlaces from './SortPlaces.vue'

/** An album songs of a sorting go to: what it has then, and on a click the
 * songs with where they come from. Any of them can be left where it is. */
export default {
  name: 'SortAlbumRow',
  components: { ListenButton, SortPlaces },
  props: {
    album: { type: Object as PropType<SortAlbum>, required: true },
    /** What the album of those out on compilations only is called. */
    aloneName: { type: String, default: '' },
    locked: { type: Boolean, default: false },
  },
  emits: {
    skip: (songs: string[], skip: boolean) => songs.length > 0 && typeof skip === 'boolean',
  },
  data() {
    /** `shown`: the song whose places are open. */
    return { open: false, shown: '' }
  },
  computed: {
    ids(): string[] {
      return this.album.songs.map(({ id }) => id)
    },
    moving(): SortSong[] {
      return this.album.songs.filter(isMoving)
    },
    name(): string {
      return `${this.album.artist} - ${this.album.target?.album ?? this.aloneName}`
    },
    about(): string {
      const { target } = this.album
      if (!target) return this.$t('tools.sort.aloneAlbum')
      const kind = target.types.map((type) => releaseTypeName(type, this.$t, this.$te)).join(' + ')
      return [target.date.slice(0, 4), kind].filter(Boolean).join(' · ')
    },
    comes(): string {
      const { length: n } = this.moving
      const comes = this.$t('tools.sort.comes', { n: this.$n(n) }, n)
      const { target } = this.album
      if (!target?.of) return comes
      const then = this.$t('tools.sort.afterwards', {
        n: this.$n(Math.min(target.have + n, target.of)),
        of: this.$n(target.of),
      })
      return `${comes}, ${then}`
    },
  },
  methods: {
    songToHear,
    length(seconds: number): string {
      return formatDuration(seconds) ?? ''
    },
  },
}
</script>

<style scoped>
.sort-album {
  box-shadow: 0 1px var(--beacon-hairline);
}

.sort-album__head,
.sort-album__song {
  display: flex;
  align-items: center;
  gap: 8px;
  padding-inline: 12px 18px;
}

.sort-album__head {
  min-height: 60px;
}

.sort-album__head:hover {
  background: var(--beacon-hover);
}

.sort-album__tick {
  flex: none;
}

.sort-album__open {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 14px;
  min-width: 0;
  padding: 8px 0;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: start;
  cursor: pointer;
}

.sort-album__open:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.sort-album__text {
  display: flex;
  flex: 1 1 50%;
  flex-direction: column;
  min-width: 0;
}

.sort-album__text > * {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sort-album__name {
  font-weight: 600;
}

.sort-album__count {
  text-align: end;
  font-variant-numeric: tabular-nums;
}

.sort-album__songs {
  margin: 0;
  padding: 0 0 8px 28px;
  list-style: none;
}

.sort-album__places {
  padding: 4px 18px 16px 48px;
}

.sort-album__song {
  min-height: 48px;
  font-variant-numeric: tabular-nums;
}
</style>
