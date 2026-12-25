<template>
  <div v-if="allowed" class="sound-view">
    <header class="sound-view__head">
      <v-btn
        variant="text"
        rounded="pill"
        prepend-icon="mdi-arrow-left"
        :to="{ name: 'tools', params: { tool: 'tags' } }"
      >
        {{ $t('tools.tabs.tags') }}
      </v-btn>
      <h1 class="page-title">{{ $t('tools.sound.title') }}</h1>
    </header>
    <sound-check-panel detailed />

    <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
    <p v-if="songs.length" class="text-body-medium text-medium-emphasis sound-view__hint">
      {{ $t('tools.sound.hint') }}
    </p>
    <p v-if="cut" class="text-body-medium" role="status">
      {{ $t('tools.sound.cut', { n: $n(songs.length), of: $n(total) }) }}
    </p>
    <!-- Not by itself: the list would move under the mouse. -->
    <v-btn
      v-if="behind"
      variant="tonal"
      rounded="pill"
      prepend-icon="mdi-refresh"
      class="sound-view__refresh"
      :loading="loading"
      @click="load"
    >
      {{ $t('tools.sound.refresh') }}
    </v-btn>
    <section
      v-for="album in albums"
      :key="album.id"
      class="beacon-panel beacon-panel--flush sound-view__album"
    >
      <router-link :to="{ name: 'tag-album', params: { id: album.id } }" class="sound-view__name">
        <span class="text-title-medium">{{ album.name || $t('tagging.unnamed') }}</span>
        <v-icon icon="mdi-chevron-right" size="20" />
      </router-link>
      <ul class="sound-view__songs">
        <li v-for="song in album.songs" :key="song.id" class="sound-view__song">
          <listen-button :song-id="song.id" :name="song.title" :load="() => songToHear(song.id)" />
          <div class="sound-view__text" :title="song.path">
            <p class="text-body-medium">{{ song.artist }} - {{ song.title }}</p>
            <p
              class="text-body-small sound-view__heard"
              :class="accepted.has(song.id) ? 'text-medium-emphasis' : 'text-error'"
            >
              <v-icon
                :icon="accepted.has(song.id) ? 'mdi-check' : 'mdi-alert-circle-outline'"
                size="14"
              />
              <span>{{ heard(song) }}</span>
            </p>
          </div>
          <v-btn
            variant="text"
            rounded="pill"
            size="small"
            :disabled="sending.has(song.id)"
            @click="accept(song.id, !accepted.has(song.id))"
          >
            {{ accepted.has(song.id) ? $t('common.undo') : $t('tools.sound.accept') }}
          </v-btn>
        </li>
      </ul>
    </section>
    <empty-state
      v-if="loaded && !songs.length && !behind && status?.checked"
      icon="mdi-check-circle-outline"
      :title="$t('tools.sound.noneOther')"
    />
  </div>
  <v-container v-else fluid>
    <empty-state
      icon="mdi-tools"
      :title="$t('tools.notAllowed')"
      :text="$t('tools.notAllowedText')"
    />
  </v-container>
</template>

<script lang="ts">
import EmptyState from '@/components/EmptyState.vue'
import ListenButton from '@/components/tagging/ListenButton.vue'
import SoundCheckPanel from '@/components/tools/SoundCheckPanel.vue'
import {
  listOtherSongs,
  type OtherSong,
  type SoundCheckStatus,
} from '@/services/connect/soundCheck'
import { describeTagError } from '@/services/connect/tagging'
import { songToHear } from '@/services/library/listening'
import { useAuthStore } from '@/stores/auth'
import { useSoundCheckStore } from '@/stores/soundCheck'

/** As many as one answer lists (library/internal/api, maxOthers). */
const MOST = 1000

interface Album {
  id: string
  name: string
  songs: OtherSong[]
}

/** The songs that sound like another one than their tags say, by album, each
 * album a click from the page its tags are put right on. Somebody who knows
 * better takes a song off the list. */
export default {
  name: 'SoundCheckView',
  components: { EmptyState, ListenButton, SoundCheckPanel },
  data() {
    return {
      songs: [] as OtherSong[],
      /** Here, since the list was read: they stay to be taken back. */
      accepted: new Set<string>(),
      sending: new Set<string>(),
      /** How many there were when it was read. */
      total: 0,
      loaded: false,
      loading: false,
      failure: '',
    }
  },
  computed: {
    allowed(): boolean {
      return useAuthStore().administersOwnLibrary
    },
    status(): SoundCheckStatus | null {
      return useSoundCheckStore().status
    },
    albums(): Album[] {
      const albums = new Map<string, Album>()
      for (const song of this.songs) {
        const album = albums.get(song.albumId)
        if (album) album.songs.push(song)
        else albums.set(song.albumId, { id: song.albumId, name: song.album, songs: [song] })
      }
      return [...albums.values()]
    },
    /** Whether one answer did not hold them all. */
    cut(): boolean {
      return this.songs.length >= MOST && this.total > this.songs.length
    },
    /** Whether there are others than the list shows. */
    behind(): boolean {
      if (!this.loaded || this.loading || !this.status || this.sending.size) return false
      if (this.cut && this.accepted.size) return true
      return this.status.other !== (this.cut ? this.total : this.songs.length) - this.accepted.size
    },
  },
  watch: {
    allowed: {
      immediate: true,
      handler(allowed: boolean) {
        if (allowed) void this.load()
      },
    },
  },
  methods: {
    songToHear,
    heard({ heardArtist, heardTitle }: OtherSong): string {
      const song = [heardArtist, heardTitle].filter(Boolean).join(' - ')
      return this.$t('tagging.fit.soundsLike', { song })
    },
    async load(): Promise<void> {
      this.loading = true
      this.failure = ''
      try {
        this.songs = await listOtherSongs()
        this.accepted = new Set()
        this.loaded = true
        await useSoundCheckStore().load()
        this.total = this.status?.other ?? 0
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      } finally {
        this.loading = false
      }
    },
    async accept(song: string, on: boolean): Promise<void> {
      this.failure = ''
      this.sending.add(song)
      try {
        await useSoundCheckStore().accept([song], on)
        if (on) this.accepted.add(song)
        else this.accepted.delete(song)
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      } finally {
        this.sending.delete(song)
      }
    },
  },
}
</script>

<style scoped>
.sound-view {
  display: flex;
  flex-direction: column;
  gap: 20px;
  height: calc(100dvh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px));
  padding: 16px 24px 32px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

/* A column with a height would squeeze the list rather than scroll. */
.sound-view > * {
  flex: none;
  width: 100%;
  max-width: 1200px;
}

.sound-view__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
}

.sound-view__hint {
  max-width: 80ch;
}

.sound-view > .sound-view__refresh {
  width: auto;
  align-self: flex-start;
}

.sound-view__name {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 20px;
  color: inherit;
  text-decoration: none;
  overflow-wrap: anywhere;
}

.sound-view__name:hover {
  background: rgba(var(--v-theme-on-surface), 0.04);
}

.sound-view__name:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.sound-view__songs {
  margin: 0;
  padding: 0;
  list-style: none;
}

.sound-view__song {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px 20px 10px 12px;
  border-top: 1px solid var(--beacon-hairline);
}

.sound-view__text {
  flex: 1 1 auto;
  min-width: 0;
  overflow-wrap: anywhere;
}

.sound-view__heard {
  display: flex;
  align-items: center;
  gap: 4px;
}
</style>
