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
    <sound-check-summary v-if="status?.checked" :status="status" />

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
    <div v-if="albums.length" class="sound-view__albums">
      <section
        v-for="album in albums"
        :key="album.id"
        class="beacon-panel beacon-panel--flush sound-view__album"
      >
        <router-link :to="{ name: 'tag-album', params: { id: album.id } }" class="sound-view__name">
          <cover-art :cover-art-id="album.coverArt" :size="56" />
          <span class="sound-view__text">
            <span class="text-body-large sound-view__strong">
              {{ album.name || $t('tagging.unnamed') }}
            </span>
            <span class="text-body-small text-medium-emphasis">{{ album.artist }}</span>
          </span>
          <v-icon icon="mdi-chevron-right" size="20" />
        </router-link>
        <ul class="sound-view__songs">
          <li
            v-for="song in album.songs"
            :key="song.id"
            class="sound-view__song"
            :class="{ 'sound-view__song--accepted': accepted.has(song.id) }"
          >
            <div class="sound-view__sides" :title="song.path">
              <div class="sound-view__text">
                <span class="text-body-small text-medium-emphasis">{{
                  $t('tools.sound.says')
                }}</span>
                <span class="text-body-medium sound-view__tagged">{{ song.title }}</span>
                <span class="text-body-small text-medium-emphasis">{{ song.artist }}</span>
              </div>
              <v-icon
                :icon="accepted.has(song.id) ? 'mdi-check' : 'mdi-arrow-right'"
                size="18"
                class="sound-view__arrow"
              />
              <div class="sound-view__text">
                <span class="text-body-small sound-view__sounds">{{
                  $t('tools.sound.sounds')
                }}</span>
                <span class="text-body-medium sound-view__strong">
                  {{ song.heardTitle || song.heardArtist }}
                </span>
                <span v-if="song.heardTitle" class="text-body-small text-medium-emphasis">
                  {{ song.heardArtist }}
                </span>
              </div>
            </div>
            <div class="sound-view__acts">
              <listen-button
                :song-id="song.id"
                :name="song.title"
                :load="() => songToHear(song.id)"
              />
              <v-btn
                variant="text"
                rounded="pill"
                size="small"
                :disabled="sending.has(song.id)"
                @click="accept(song.id, !accepted.has(song.id))"
              >
                {{ accepted.has(song.id) ? $t('common.undo') : $t('tools.sound.accept') }}
              </v-btn>
            </div>
          </li>
        </ul>
      </section>
    </div>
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
import CoverArt from '@/components/library/CoverArt.vue'
import ListenButton from '@/components/tagging/ListenButton.vue'
import SoundCheckPanel from '@/components/tools/SoundCheckPanel.vue'
import SoundCheckSummary from '@/components/tools/SoundCheckSummary.vue'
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
  /** Of its songs, where they agree. */
  artist: string
  coverArt: string
  songs: OtherSong[]
}

/** The songs that sound like another one than their tags say, by album, each
 * album a click from the page its tags are put right on. Somebody who knows
 * better takes a song off the list. */
export default {
  name: 'SoundCheckView',
  components: { CoverArt, EmptyState, ListenButton, SoundCheckPanel, SoundCheckSummary },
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
        else {
          const { albumId: id, album: name, coverArt = '' } = song
          albums.set(id, { id, name, artist: '', coverArt, songs: [song] })
        }
      }
      for (const album of albums.values()) {
        const artists = new Set(album.songs.map(({ artist }) => artist))
        if (artists.size === 1) album.artist = album.songs[0]!.artist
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
  max-width: 1400px;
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

/* Most albums have one such song: beside each other they take half the way. */
.sound-view__albums {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 440px), 1fr));
  align-items: start;
  gap: 16px;
}

/* There can be hundreds. */
.sound-view__album {
  content-visibility: auto;
  contain-intrinsic-block-size: auto 210px;
}

.sound-view__name {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 12px 16px 12px 12px;
  color: inherit;
  text-decoration: none;
  transition: background 0.15s ease;
}

.sound-view__name:hover {
  background: var(--beacon-hover);
}

.sound-view__name:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.sound-view__text {
  display: flex;
  flex: 1 1 0;
  flex-direction: column;
  min-width: 0;
  overflow-wrap: anywhere;
}

.sound-view__strong {
  font-weight: 600;
}

.sound-view__songs {
  margin: 0;
  padding: 0;
  list-style: none;
}

.sound-view__song {
  padding: 12px 16px 8px;
  border-top: 1px solid var(--beacon-hairline);
}

.sound-view__song--accepted .sound-view__sides {
  opacity: 0.55;
}

.sound-view__sides {
  display: flex;
  align-items: center;
  gap: 12px;
}

.sound-view__tagged {
  text-decoration: line-through;
  text-decoration-color: rgba(var(--v-theme-error), 0.7);
}

.sound-view__song--accepted .sound-view__tagged {
  text-decoration: none;
}

.sound-view__arrow,
.sound-view__sounds {
  color: rgb(var(--v-theme-primary));
}

.sound-view__acts {
  display: flex;
  align-items: center;
  gap: 4px;
  margin: 4px 0 0 -8px;
}
</style>
