<template>
  <div class="picker">
    <v-text-field
      v-if="mine"
      :model-value="username"
      :label="$t('listenbrainz.username')"
      :hint="$t('listenbrainz.usernameHint')"
      persistent-hint
      variant="solo-filled"
      append-inner-icon="mdi-refresh"
      @update:model-value="$emit('update:username', $event ?? '')"
      @keydown.enter.prevent="load"
      @click:append-inner="load"
    />
    <!-- Searches on Enter, not while typing: ListenBrainz takes some 20
     - seconds for one search. -->
    <v-text-field
      v-else
      v-model="text"
      :label="$t('listenbrainz.playlistSearch')"
      :placeholder="$t('listenbrainz.playlistPlaceholder')"
      :hint="$t('listenbrainz.playlistHint')"
      persistent-hint
      variant="solo-filled"
      append-inner-icon="mdi-magnify"
      @keydown.enter.prevent="load"
      @click:append-inner="load"
    />

    <v-progress-linear v-if="loading" indeterminate color="primary" rounded />
    <v-alert v-else-if="error" type="error" variant="tonal" density="compact">
      {{ error }}
    </v-alert>
    <p v-else-if="loaded && !playlists.length" class="text-body-small text-medium-emphasis">
      {{ $t('listenbrainz.noPlaylists') }}
    </p>
    <v-list v-else-if="playlists.length" class="picker__list" bg-color="transparent">
      <v-list-item
        v-for="playlist in playlists"
        :key="playlist.id"
        v-intersect="(visible: boolean) => onSight(playlist.id, visible)"
        class="playlist"
        :active="modelValue?.id === playlist.id"
        :disabled="isEmpty(playlist)"
        color="primary"
        rounded="lg"
        @click="pick(playlist)"
      >
        <template #prepend>
          <span
            class="playlist__art"
            :class="{ 'playlist__art--four': coversOf(playlist).length === 4 }"
          >
            <img
              v-for="url in coversOf(playlist)"
              :key="url"
              :src="url"
              alt=""
              class="playlist__cover"
              @error="brokenCovers.push(url)"
            />
            <v-icon v-if="!coversOf(playlist).length" icon="mdi-playlist-music" size="24" />
          </span>
        </template>
        <v-list-item-title>{{ playlist.title }}</v-list-item-title>
        <!-- Kept while empty: a row that grew once its songs are known would
         - push the others from under the pointer. -->
        <v-list-item-subtitle class="playlist__artists">
          {{ artistsOf(playlist) }}
        </v-list-item-subtitle>
        <v-list-item-subtitle>{{ subtitle(playlist) }}</v-list-item-subtitle>
      </v-list-item>
    </v-list>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { serviceMessage } from '@/services/library/playlistBuilder'
import {
  getListenbrainzPlaylistSummary,
  getUserListenbrainzPlaylists,
  searchListenbrainzPlaylists,
  type ListenbrainzPlaylist,
  type ListenbrainzPlaylistSummary,
} from '@/services/connect/listenbrainz'

// ListenBrainz refuses a shorter search.
const MIN_SEARCH = 3

// How many playlists are read at once for their covers. connect sends
// ListenBrainz one request a second, so more would only make the search
// started next wait behind them.
const SUMMARIES_AT_ONCE = 2

/** Picks a ListenBrainz playlist for the playlist builder: one found by its
 * name or link, or with `mine` one made for or by a user. */
export default {
  name: 'ListenbrainzPlaylistPicker',
  props: {
    modelValue: {
      type: Object as PropType<ListenbrainzPlaylist | null>,
      default: null,
    },
    mine: {
      type: Boolean,
      default: false,
    },
    /** Only with `mine`: whose playlists. */
    username: {
      type: String,
      default: '',
    },
  },
  emits: ['update:modelValue', 'update:username'],
  data() {
    return {
      text: '',
      playlists: [] as ListenbrainzPlaylist[],
      loading: false,
      loaded: false,
      error: '',
      summaries: {} as Record<string, ListenbrainzPlaylistSummary>,
      brokenCovers: [] as string[],
      /** The rows on screen whose summary is still to be fetched. */
      waiting: [] as string[],
      /** Asked for already, whatever came of it. */
      asked: [] as string[],
      fetching: 0,
      /** Counts the lookups, so that a slow one does not replace a later. */
      seq: 0,
    }
  },
  mounted() {
    if (this.mine) void this.load()
  },
  beforeUnmount() {
    this.waiting = []
  },
  methods: {
    /** Only what is on screen is read: a list may hold a hundred. */
    onSight(id: string, visible: boolean): void {
      this.waiting = this.waiting.filter((other) => other !== id)
      if (!visible || this.asked.includes(id)) return
      this.waiting.push(id)
      void this.fetchSummaries()
    },

    async fetchSummaries(): Promise<void> {
      if (this.fetching >= SUMMARIES_AT_ONCE) return
      const id = this.waiting.shift()
      if (!id) return
      this.asked.push(id)
      this.fetching++
      try {
        this.summaries[id] = await getListenbrainzPlaylistSummary(id)
      } catch (error) {
        // The row stays as the list named it.
        console.warn('[builder] ListenBrainz playlist summary failed:', error)
      } finally {
        this.fetching--
        void this.fetchSummaries()
      }
    },

    isEmpty(playlist: ListenbrainzPlaylist): boolean {
      return this.summaries[playlist.id]?.trackCount === 0
    },

    /** `disabled` only keeps the mouse away. */
    pick(playlist: ListenbrainzPlaylist): void {
      if (!this.isEmpty(playlist)) this.$emit('update:modelValue', playlist)
    },

    /** Four make a tile, fewer leave the first on its own. */
    coversOf(playlist: ListenbrainzPlaylist): string[] {
      const covers = (this.summaries[playlist.id]?.coverArtUrls ?? []).filter(
        (url) => !this.brokenCovers.includes(url),
      )
      return covers.length === 4 ? covers : covers.slice(0, 1)
    },

    artistsOf(playlist: ListenbrainzPlaylist): string {
      if (this.isEmpty(playlist)) return this.$t('playlists.noSongsYet')
      return this.summaries[playlist.id]?.artists.join(', ') ?? ''
    },

    /** A pasted link names exactly one playlist, so it is picked straight
     * away. */
    async load(): Promise<void> {
      const wanted = (this.mine ? this.username : this.text).trim()
      if (wanted.length < (this.mine ? 1 : MIN_SEARCH)) return
      const seq = ++this.seq
      this.$emit('update:modelValue', null)
      this.loading = true
      this.error = ''
      this.playlists = []
      this.waiting = []
      try {
        const found = this.mine
          ? await getUserListenbrainzPlaylists(wanted)
          : await searchListenbrainzPlaylists(wanted)
        if (seq !== this.seq) return
        this.playlists = found
        this.loaded = true
        if (!this.mine && /^https?:\/\//i.test(wanted) && found.length === 1) {
          this.$emit('update:modelValue', found[0]!)
        }
      } catch (error) {
        if (seq !== this.seq) return
        this.error = serviceMessage(error, this.$t('builder.failed', { provider: 'ListenBrainz' }))
      } finally {
        if (seq === this.seq) this.loading = false
      }
    },

    subtitle(playlist: ListenbrainzPlaylist): string {
      const parts = [playlist.owner]
      const count = this.summaries[playlist.id]?.trackCount
      if (count) parts.unshift(this.$t('playlists.songCount', { count: this.$n(count) }))
      const changed = new Date(playlist.changed)
      if (!isNaN(changed.getTime())) parts.push(changed.toLocaleDateString(this.$i18n.locale))
      return parts.join(' · ')
    },
  },
}
</script>

<style scoped>
.picker {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

/* Its own scroll area, so the search button below stays in reach. */
.picker__list {
  max-height: 380px;
  overflow-y: auto;
  padding: 6px;
  border: 1px solid var(--beacon-hairline);
  border-radius: 12px;
}

.playlist {
  padding: 8px 10px;
}

.playlist__art {
  display: grid;
  place-items: center;
  overflow: hidden;
  width: 60px;
  height: 60px;
  margin-right: 14px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.4);
}

.playlist__art--four {
  grid-template-columns: 1fr 1fr;
}

.playlist__cover {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.playlist__artists {
  min-height: 1.25rem;
}
</style>
