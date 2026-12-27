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
    <v-list v-else-if="playlists.length" class="picker__list" density="compact">
      <v-list-item
        v-for="playlist in playlists"
        :key="playlist.id"
        :title="playlist.title"
        :subtitle="subtitle(playlist)"
        :active="modelValue?.id === playlist.id"
        color="primary"
        rounded="lg"
        @click="$emit('update:modelValue', playlist)"
      />
    </v-list>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { ConnectApiError } from '@/services/connect/http'
import {
  getUserListenbrainzPlaylists,
  searchListenbrainzPlaylists,
  type ListenbrainzPlaylist,
} from '@/services/connect/listenbrainz'

// ListenBrainz refuses a shorter search.
const MIN_SEARCH = 3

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
      /** Counts the lookups, so that a slow one does not replace a later. */
      seq: 0,
    }
  },
  mounted() {
    if (this.mine) void this.load()
  },
  methods: {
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
        const detail =
          error instanceof ConnectApiError && (error.body as { detail?: unknown } | null)?.detail
        this.error =
          typeof detail === 'string' && detail
            ? detail
            : this.$t('builder.failed', { provider: 'ListenBrainz' })
      } finally {
        if (seq === this.seq) this.loading = false
      }
    },

    subtitle(playlist: ListenbrainzPlaylist): string {
      const changed = new Date(playlist.changed)
      if (isNaN(changed.getTime())) return playlist.owner
      return `${playlist.owner} · ${changed.toLocaleDateString(this.$i18n.locale)}`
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
  max-height: 260px;
  overflow-y: auto;
  background: transparent;
}
</style>
