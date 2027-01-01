<template>
  <!-- A header of fixed height with the album artist's Fanart.tv background
   - behind it (the blurred album cover wash without one), and the track
   - list scrolling on its own below, so the header stays in view. -->
  <detail-page-backdrop
    :url="backdropUrl"
    :is-photo="backdropIsPhoto"
    :show="Boolean(album)"
    banded
  >
    <v-container v-if="album" fluid class="album-header">
      <detail-hero
        :name="album.name"
        :eyebrow="releaseTypeLabel"
        :cover-art-id="album.coverArtId"
        fallback-icon="mdi-album"
        cover-size="var(--album-cover-size)"
        large
        :starred="authStore.capabilities.favorites ? album.starred : null"
        :rating="linkedServers.capabilitiesOf(album.id).personalRating ? album.rating : null"
        @toggle-star="toggleStar"
        @set-rating="setRating"
      >
        <!-- As on the artist page: only with more than one background to
         - step through. -->
        <template v-if="canCycleBackground" #controls>
          <v-btn
            icon="mdi-wallpaper"
            variant="text"
            :title="$t('nowPlaying.nextBackground')"
            @click="cycleBackground"
          />
        </template>
        <template #subtitle>
          <router-link
            :to="`/artists/${album.artistId}`"
            class="text-body-large detail-hero__subtitle-link"
          >
            {{ album.artist }}
          </router-link>
        </template>
        <template #meta>{{ metaLine }}</template>
        <template v-if="bio" #description>
          <artist-bio
            :text="bio.text"
            :url="bio.url"
            :lang="bio.lang"
            :max-lines="3"
            :collapsed-lines="3"
          />
        </template>
        <template v-if="tags.length" #tags>
          <v-chip v-for="tag in tags" :key="tag" size="small" variant="tonal" label>
            {{ tag }}
          </v-chip>
        </template>
        <template #actions>
          <div class="album-actions">
            <v-btn
              color="primary"
              rounded="pill"
              size="large"
              prepend-icon="mdi-play"
              :disabled="!album.songs.length"
              @click="playAll"
            >
              {{ $t('library.play') }}
            </v-btn>
            <preview-button :songs="previewSongs" size="large" />
            <v-btn
              variant="tonal"
              rounded="pill"
              size="large"
              :prepend-icon="showMissing ? 'mdi-eye-off-outline' : 'mdi-music-note-plus'"
              :loading="missingLoading"
              @click="toggleMissing"
            >
              {{ $t(showMissing ? 'library.hideMissingTracks' : 'library.showMissingTracks') }}
            </v-btn>
            <download-button
              :take-in="!!takeInFrom"
              :save="savable"
              :loading="takeInRunning"
              size="large"
              @take-in="download"
              @save="saveFiles"
            />
            <v-btn
              v-if="taggable"
              variant="tonal"
              rounded="pill"
              size="large"
              prepend-icon="mdi-tag-edit-outline"
              @click="editTags"
            >
              {{ $t('tagging.menu') }}
            </v-btn>
          </div>
        </template>
      </detail-hero>
    </v-container>
    <v-container v-else>
      <page-loader v-if="libraryStore.loading" />
      <v-alert v-else-if="libraryStore.error" type="error" variant="tonal">
        {{ libraryStore.error }}
      </v-alert>
    </v-container>

    <template v-if="album" #below>
      <v-container fluid class="album-tracks">
        <song-table
          :songs="album.songs"
          :default-sort-key="null"
          group-by-disc
          sticky-header
          :exclude-columns="['cover', 'album']"
          :edition="showMissing ? edition : null"
        />
      </v-container>
    </template>
  </detail-page-backdrop>
</template>

<script lang="ts">
import { releaseTypeName } from '@/services/library/releaseTypes'
import { formatTotalDuration } from '@/services/totalDuration'
import { useDeezerStore } from '@/stores/deezer'
import { useLibraryStore } from '@/stores/library'
import type { Album, Song } from '@/types/library'
import { emitter } from '@/emitter'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { useAuthStore } from '@/stores/auth'
import { usePlaybackStore } from '@/stores/playback'
import DetailHero from '@/components/library/DetailHero.vue'
import DetailPageBackdrop from '@/components/library/DetailPageBackdrop.vue'
import SongTable from '@/components/library/SongTable.vue'
import PageLoader from '@/components/PageLoader.vue'
import {
  getArtistArt,
  nextBackground,
  rememberBackground,
  type ArtistArt,
} from '@/services/connect/fanart'
import { getAlbumBio, type ArtistBio as ArtistBioData } from '@/services/connect/recommendations'
import ArtistBio from '@/components/library/ArtistBio.vue'
import PreviewButton from '@/components/library/PreviewButton.vue'
import DownloadButton from '@/components/library/DownloadButton.vue'
import { preloadImage } from '@/services/preloadImage'
import { getDeezerAlbum } from '@/services/connect/deezer'
import {
  compareWithEdition,
  songsWithMissing,
  type EditionComparison,
} from '@/services/library/missingTracks'
import { useFanartStore } from '@/stores/fanart'
import { canSaveToDevice, saveToDevice } from '@/services/library/saveToDevice'
import { canEditTags } from '@/services/library/tagEditing'
import { useTakeInStore } from '@/stores/takeIn'

// Beyond this many the meta line stops being one line; the first ones are
// the ones the server ranks first.
const MAX_GENRES = 3

export default {
  name: 'AlbumDetailView',
  components: {
    DetailHero,
    DetailPageBackdrop,
    SongTable,
    PageLoader,
    ArtistBio,
    PreviewButton,
    DownloadButton,
  },
  data() {
    return {
      album: null as Awaited<ReturnType<ReturnType<typeof useLibraryStore>['fetchAlbum']>> | null,
      // The album artist's Fanart.tv images (background only used here),
      // when the installation has Fanart.tv on and the artist has them.
      // Null falls back to the blurred album cover backdrop.
      artistArt: null as ArtistArt | null,
      // The album's Wikipedia paragraph, when MusicBrainz links an article.
      bio: null as ArtistBioData | null,
      // Whether the Fanart.tv lookup has finished (either way). The backdrop
      // is held back until it has, so it appears once - the answer or the
      // cover - instead of showing the cover and then swapping.
      artResolved: false,
      // The album's tracks the library does not hold, against its largest
      // Deezer edition - looked up on the first click, not with the page.
      edition: null as EditionComparison | null,
      missingLoading: false,
      showMissing: false,
    }
  },
  computed: {
    libraryStore() {
      return useLibraryStore()
    },
    /** The linked server this album can be downloaded from, '' for none. */
    takeInFrom(): string {
      return this.album ? useTakeInStore().serverFor([this.album.id]) : ''
    },
    taggable(): boolean {
      return !!this.album && canEditTags([this.album.id])
    },
    savable(): boolean {
      return !!this.album && canSaveToDevice([this.album.id])
    },
    takeInRunning(): boolean {
      return !!this.album && useTakeInStore().downloadingAny([this.album.id])
    },
    linkedServers() {
      return useLinkedServersStore()
    },
    authStore() {
      return useAuthStore()
    },
    /** The page backdrop: the album artist's Fanart.tv background when
     * there is one, else the blurred album cover wash. Held back until the
     * Fanart lookup has answered, so it appears once rather than swapping. */
    backdropUrl(): string | null {
      if (!this.artResolved) return null
      if (this.artistArt?.background) return this.artistArt.background
      if (!this.album?.coverArtId) return null
      return useLibraryStore().client().coverArtUrl(this.album.coverArtId, 300)
    },
    /** Summed from the tracks rather than the album's own duration, which
     * a bridge may send as 0. */
    durationLabel(): string {
      const seconds = this.album?.songs.reduce((total, song) => total + song.duration, 0) ?? 0
      return formatTotalDuration(seconds, this.$t)
    },
    metaLine(): string {
      if (!this.album) return ''
      const count = this.$t('library.songCount', { count: this.$n(this.album.songCount) })
      const genres = this.album.genres?.length ? this.album.genres : [this.album.genre]
      // Plain text, not a chip: one fact, there to tell the CD apart from
      // the vinyl rip when several libraries are shown.
      const library = this.libraryStore.albumLibraryName(this.album.id)
      return [
        this.album.originalYear ?? this.album.year,
        count,
        this.durationLabel,
        genres.filter(Boolean).slice(0, MAX_GENRES).join(', '),
        library ? this.$t('library.inLibrary', { name: library }) : null,
      ]
        .filter(Boolean)
        .join(' · ')
    },
    /** What kind of release this is ("Single", "Album · Compilation"), in
     * place of a plain "Album" over the name. A type the app has no word
     * for is shown as the server spells it. */
    releaseTypeLabel(): string {
      const types = this.album?.releaseTypes ?? []
      if (!types.length) return this.$t('library.album')
      return types.map((type) => releaseTypeName(type, this.$t, this.$te)).join(' · ')
    },
    /** With the missing tracks shown, a preview takes them in too. */
    previewSongs(): Song[] {
      const songs = this.album?.songs ?? []
      return this.showMissing && this.edition ? songsWithMissing(songs, this.edition) : songs
    },
    /** Label, edition and reissue year - the facts that are not part of
     * the meta sentence. */
    tags(): string[] {
      if (!this.album) return []
      const { labels = [], version, reissueYear } = this.album
      return [
        ...labels,
        version ?? '',
        reissueYear ? this.$t('library.reissued', { year: reissueYear }) : '',
      ].filter(Boolean)
    },
    backdropIsPhoto(): boolean {
      return Boolean(this.artistArt?.background)
    },
    canCycleBackground(): boolean {
      return (this.artistArt?.backgrounds.length ?? 0) > 1
    },
    fanartEnabled(): boolean {
      return useFanartStore().enabled
    },
  },
  created() {
    this.loadAlbum()
    emitter.on('tagsChanged', this.refreshAlbum)
  },
  beforeUnmount() {
    emitter.off('tagsChanged', this.refreshAlbum)
  },
  watch: {
    '$route.params.id': 'loadAlbum',
    // A different Wikipedia, not just different labels around the same text.
    '$i18n.locale'() {
      if (this.album) void this.loadBio(this.album, this.album.id)
    },
    // Turning Fanart.tv off clears the background immediately; turning it
    // back on fetches it again - no reload needed.
    fanartEnabled() {
      if (!this.album) return
      void this.loadArt(this.album.artist, this.album.id)
    },
  },
  methods: {
    editTags(): void {
      if (!this.album) return
      void this.$router.push({ name: 'tag-album', params: { id: this.album.id } })
    },
    /** Tags changed: the same page with the new values, without the empty
     * moment of loadAlbum(). Two albums that became one have a new id, and
     * the songs know which. */
    async refreshAlbum(): Promise<void> {
      const shown = this.album
      if (!shown) return
      try {
        const album = await this.libraryStore.fetchAlbum(shown.id)
        if (this.album !== shown) return
        this.album = album
        this.edition = null
        this.showMissing = false
        if (album.artist !== shown.artist) void this.loadArt(album.artist, album.id)
        if (album.artist !== shown.artist || album.name !== shown.name) {
          void this.loadBio(album, album.id)
        }
      } catch {
        const song = shown.songs[0]
        if (!song) return
        const albumId = await this.libraryStore
          .client()
          .getSongDetails(song.id)
          .then((detail) => detail.albumId)
          .catch(() => undefined)
        if (this.album !== shown || !albumId || albumId === shown.id) return
        void this.$router.replace(`/albums/${albumId}`)
      }
    },
    saveFiles(): void {
      if (!this.album) return
      void saveToDevice({
        albums: [this.album.id],
        name: `${this.album.artist} - ${this.album.name}`,
      })
    },
    download(): void {
      if (!this.album) return
      void useTakeInStore().download({
        server: this.takeInFrom,
        albums: [this.album.id],
        name: this.album.name,
      })
    },
    async loadAlbum() {
      const id = this.$route.params.id as string
      this.artistArt = null
      this.artResolved = false
      this.bio = null
      this.edition = null
      this.missingLoading = false
      this.showMissing = false
      try {
        const album = await this.libraryStore.fetchAlbum(id)
        // A newer navigation may have already resolved and moved the route
        // on while this fetch was in flight — don't let a slower, stale
        // response overwrite what's actually being viewed now.
        if (this.$route.params.id !== id) return
        this.album = album
        void this.loadArt(album.artist, id)
        void this.loadBio(album, id)
      } catch (error) {
        if (this.$route.params.id !== id) return
        console.error('[album-detail] Failed to load album:', error)
      }
    },
    // Fired and forgotten, like loadArt(): a failure just leaves the
    // paragraph out.
    async loadBio(album: Album, id: string) {
      const lang = this.$i18n.locale
      let bio: ArtistBioData | null = null
      try {
        bio = await getAlbumBio({ ...album, lang })
      } catch (error) {
        console.error('[album-detail] Album bio lookup failed:', error)
      }
      if (this.$route.params.id !== id || this.$i18n.locale !== lang) return
      this.bio = bio
    },
    // Fired and forgotten: a failure (or no Fanart.tv key, or no images)
    // simply leaves the page on its blurred cover backdrop.
    async loadArt(name: string, id: string) {
      // Held back (see artResolved): the backdrop stays empty until the
      // lookup answers, then fades in once - the answer or the cover -
      // rather than showing the cover and swapping it out.
      this.artResolved = false
      if (!useFanartStore().enabled) {
        this.artistArt = null
        this.artResolved = true
        return
      }
      let art: ArtistArt | null = null
      try {
        art = await getArtistArt(name, this.libraryStore.namesakeMbid(this.album?.artistId))
      } catch (error) {
        console.error('[album-detail] Fanart.tv lookup failed:', error)
      }
      if (this.$route.params.id !== id) return
      // Preload before setting it: the backdrop fades in, and that only
      // reads as a fade if the image is already paintable when it is shown.
      if (art?.background) await preloadImage(art.background)
      if (this.$route.params.id !== id) return
      this.artistArt = art
      this.artResolved = true
    },
    /** Steps to the album artist's next Fanart.tv background, remembered
     * for the artist like the artist page's own button. */
    async cycleBackground() {
      const art = this.artistArt
      const album = this.album
      if (!art || !album) return
      const next = nextBackground(art.backgrounds, art.background)
      if (!next) return
      await preloadImage(next)
      // The page may have moved on to another album while it loaded.
      if (this.artistArt !== art) return
      this.artistArt = { ...art, background: next }
      rememberBackground(album.artist, next, this.libraryStore.namesakeMbid(album.artistId))
    },
    async toggleMissing() {
      if (this.showMissing) {
        this.showMissing = false
        return
      }
      const album = this.album
      if (!album || this.missingLoading) return
      if (!this.edition) {
        this.missingLoading = true
        try {
          void useDeezerStore().ensure()
          const fullest = await getDeezerAlbum(album)
          if (this.album !== album) return
          if (!fullest) {
            this.missingToast('library.missingTracksNotFound')
            return
          }
          this.edition = compareWithEdition(album.songs, fullest.tracks)
        } catch (error) {
          console.error('[album-detail] Missing tracks lookup failed:', error)
          this.$emitter.emit('toast', {
            level: 'error',
            title: this.$t('library.showMissingTracks'),
            message: this.$t('library.missingTracksError'),
          })
          return
        } finally {
          this.missingLoading = false
        }
      }
      if (!this.edition.missing.length) {
        this.missingToast('library.missingTracksNone')
        return
      }
      this.showMissing = true
    },
    missingToast(key: string) {
      this.$emitter.emit('toast', {
        level: 'information',
        title: this.$t('library.showMissingTracks'),
        message: this.$t(key),
      })
    },
    // pinFirst false: the whole album rather than a pick of one track, so
    // shuffle may reorder the first one too. peek: it replaces the queue
    // with more than one song - see peekQueueDrawer()'s own comment.
    async playAll() {
      if (!this.album?.songs.length) return
      const songs = this.album.songs
      await usePlaybackStore().playSongList(songs, 0, false, songs.length > 1)
    },
    async toggleStar() {
      if (!this.album) return
      await this.libraryStore.toggleFavorite('album', this.album)
    },
    async setRating(rating: number) {
      if (this.album) await this.libraryStore.rate(this.album, rating)
    },
  },
}
</script>

<style scoped>
/* 40% of the window below the app bar and above the player bar; the cover
 * takes its full height less the padding, up to a share of the width so a
 * narrow window keeps room for the name beside it. */
.album-header {
  --album-cover-size: min(
    calc((100vh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px)) * 0.4 - 48px),
    36vw
  );
  /* A minimum rather than a height: an expanded Wikipedia paragraph
   * grows the header instead of spilling out of it. */
  min-height: calc((100vh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px)) * 0.4);
  display: flex;
  flex-direction: column;
  padding: 24px;
}

.album-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
}

/* The column labels stick to the top of the list's own scroll area rather
 * than below the app bar (see SongTable.vue's sticky header), a little way
 * below the header so the artist photo has faded out before their opaque
 * background starts. */
.album-tracks {
  --beacon-sticky-top: 0px;
  padding-top: 12px;
}

/* Link styling lives here, on the actual link, not on DetailHero.vue's
 * generic .detail-hero__subtitle wrapper — that wrapper is shared with the
 * artist page's own subtitle slot. */
.detail-hero__subtitle-link {
  color: rgba(var(--v-theme-on-surface), 0.75);
  text-decoration: none;
}

.detail-hero__subtitle-link:hover {
  color: rgb(var(--v-theme-primary));
  text-decoration: underline;
}
</style>
