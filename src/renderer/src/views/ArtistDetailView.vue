<template>
  <!-- The artist's own Fanart.tv background, full-bleed across the top of
   - the page and masked out towards the bottom so the albums and songs
   - below sit on the plain surface. Without one it falls back to the
   - blurred cover wash, so the page never looks bare. -->
  <detail-page-backdrop :url="backdropUrl" :is-photo="backdropIsPhoto" :show="Boolean(artist)">
    <v-container v-if="artist" fluid>
      <detail-hero
        :name="artist.name"
        :eyebrow="$t('library.artist')"
        :cover-art-id="artist.coverArtId"
        :image-url="artist.imageUrl"
        :logo-url="artistLogo"
        :starred="authStore.capabilities.favorites ? artist.starred : null"
        :rating="linkedServers.takesRating(artist) ? artist.rating : null"
        @toggle-star="toggleStar"
        @set-rating="setRating"
      >
        <!-- Only with more than one background to step through - with a
         - single image the button would do nothing. -->
        <template v-if="canCycleBackground" #controls>
          <v-btn
            icon="mdi-wallpaper"
            variant="text"
            :title="$t('nowPlaying.nextBackground')"
            @click="cycleBackground"
          />
        </template>
        <template #meta>
          <template v-if="artist.disambiguation">{{ artist.disambiguation }} · </template>
          {{ $n(artist.albumCount) }}
          {{ artist.albumCount === 1 ? $t('library.album1') : $t('library.albumsN') }} ·
          {{ $n(totalSongCount) }}
          {{ totalSongCount === 1 ? $t('library.song1') : $t('library.songsN') }}
        </template>
        <!-- Always provided, so DetailHero.vue's bio wrapper (and its
         - reserved height) is always there - the paragraph then arrives
         - into a space that was already waiting for it, rather than
         - shifting everything below it down. -->
        <template #description>
          <artist-bio v-if="bio" :text="bio.text" :url="bio.url" :lang="bio.lang" />
        </template>
        <!-- The preview needs no setup. -->
        <template #actions>
          <div class="detail-hero__actions-row">
            <v-btn
              v-if="authStore.capabilities.songRadio"
              color="primary"
              rounded="pill"
              prepend-icon="mdi-radio-tower"
              @click="startArtistRadio"
            >
              {{ $t('library.artistRadio') }}
            </v-btn>
            <!-- Keyed by artist: the page stays mounted from one artist to
             - the next, and one without previews must not leave it off. -->
            <preview-button v-if="previewsOffered" :key="artist.id" :load="loadPreview" tracks />
            <external-links-menu v-if="externalLinks.length" :links="externalLinks" />
            <download-button
              :take-in="!!takeInId"
              :save="!!savableId"
              :loading="takeInRunning"
              @take-in="download"
              @save="saveFiles"
            />
            <v-btn
              v-if="sortableId"
              variant="tonal"
              rounded="pill"
              prepend-icon="mdi-folder-music-outline"
              :to="{ name: 'sort-artist', query: { artist: sortableId, name: artist.name } }"
            >
              {{ $t('tools.sort.button') }}
            </v-btn>
          </div>
        </template>
      </detail-hero>

      <!-- A grid toggle like the favorites page's and the search results',
     - remembered per visit: an artist with three albums and one with sixty
     - want different layouts, and the answer belongs to the page rather
     - than to the artist currently on it. -->
      <album-shelf
        :title="$t('library.albums')"
        :albums="sortedAlbums"
        :show-play-all="false"
        :wrap="albumGridView"
        wrap-toggle
        @update:wrap="setAlbumGridView"
      >
        <template #action>
          <album-sort-menu
            :model-value="albumSort"
            :keys="albumSortKeys"
            location="end"
            @update:model-value="setAlbumSort"
          />
        </template>
      </album-shelf>

      <template v-if="topSongs.length || loadingTopSongs">
        <div class="section-header">
          <h2 class="section-title">
            {{ allSongsShown ? $t('library.allSongs') : $t('library.mostPlayed') }}
          </h2>
          <!-- Only once the artist actually has more songs than
         - TOP_SONGS_LIMIT (totalSongCount is every song across every
         - album) — otherwise there'd be nothing for the toggle to do.
         - Stays visible in both states, swapping label/target so it can
         - toggle back and forth instead of only ever expanding once. -->
          <v-btn
            v-if="canToggleAllSongs"
            variant="text"
            size="small"
            :loading="loadingAllSongs"
            :disabled="loadingAllSongs"
            @click="toggleAllTopSongs"
          >
            {{ allSongsShown ? $t('library.showLess') : $t('library.showAllSongs') }}
          </v-btn>
        </div>
        <song-table
          :songs="displayedTopSongs"
          :loading="loadingTopSongs"
          default-sort-key="playCount"
          default-sort-direction="desc"
        />
      </template>

      <sonic-similar-artists class="artist-similar" :artist-id="artist.id" />
    </v-container>
    <v-container v-else>
      <page-loader v-if="libraryStore.loading" />
      <v-alert v-else-if="libraryStore.error" type="error" variant="tonal">
        {{ libraryStore.error }}
      </v-alert>
    </v-container>
  </detail-page-backdrop>
</template>

<script lang="ts">
import { useDeezerStore } from '@/stores/deezer'
import { useLibraryStore, TOP_SONGS_LIMIT } from '@/stores/library'
import { usePlaybackStore } from '@/stores/playback'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { useAuthStore } from '@/stores/auth'
import DetailHero from '@/components/library/DetailHero.vue'
import DetailPageBackdrop from '@/components/library/DetailPageBackdrop.vue'
import AlbumShelf from '@/components/library/AlbumShelf.vue'
import AlbumSortMenu from '@/components/library/AlbumSortMenu.vue'
import {
  ARTIST_ALBUM_SORT_KEYS,
  loadArtistAlbumSort,
  saveArtistAlbumSort,
  sortArtistAlbums,
  type AlbumSort,
  type AlbumSortKey,
} from '@/services/albumSort'
import { getDeezerArtistLink } from '@/services/connect/deezer'
import { isVariousArtists } from '@/services/artistCredits'
import { readCardGridView, writeCardGridView } from '@/services/cardGridView'
import SongTable from '@/components/library/SongTable.vue'
import SonicSimilarArtists from '@/components/library/SonicSimilarArtists.vue'
import PageLoader from '@/components/PageLoader.vue'
import {
  getArtistBio,
  getArtistImages,
  getArtistLinks,
  getArtistLinksByMbid,
  type ArtistBio as ArtistBioData,
} from '@/services/connect/recommendations'
import ArtistBio from '@/components/library/ArtistBio.vue'
import PreviewButton from '@/components/library/PreviewButton.vue'
import DownloadButton from '@/components/library/DownloadButton.vue'
import ExternalLinksMenu from '@/components/library/ExternalLinksMenu.vue'
import { artistPreviewSongs } from '@/services/playback/preview'
import {
  getArtistArt,
  nextBackground,
  rememberBackground,
  type ArtistArt,
} from '@/services/connect/fanart'
import { preloadImage } from '@/services/preloadImage'
import { useFanartStore } from '@/stores/fanart'
import { canSaveToDevice, saveToDevice } from '@/services/library/saveToDevice'
import { useTakeInStore } from '@/stores/takeIn'
import { canEditTags } from '@/services/library/tagEditing'
import { artistIds } from '@/services/library/mergeArtists'
import { serverOf } from '@/services/serverIds'
import { toExternalLinkList, type ExternalLinkKey } from '@/components/library/externalArtistLinks'
import type { Album, Song } from '@/types/library'

// Artist detail (with its own .albums, unlike the plain library-store
// Artist type) — named here so data()'s own field below doesn't have to
// repeat this whole ReturnType chain inline.
type ArtistDetail = Awaited<ReturnType<ReturnType<typeof useLibraryStore>['fetchArtist']>>

// The albums on an artist's page, shelf or grid. One key for the page as a
// whole rather than one per artist — see services/cardGridView.ts.
const ALBUM_GRID_VIEW_KEY = 'beacon.artistGridView.albums'

export default {
  name: 'ArtistDetailView',
  components: {
    DownloadButton,
    DetailHero,
    DetailPageBackdrop,
    AlbumShelf,
    AlbumSortMenu,
    SongTable,
    PageLoader,
    ArtistBio,
    SonicSimilarArtists,
    PreviewButton,
    ExternalLinksMenu,
  },
  data() {
    return {
      artist: null as ArtistDetail | null,
      albumGridView: readCardGridView(ALBUM_GRID_VIEW_KEY),
      albumSort: loadArtistAlbumSort(),
      // The default capped fetch (top TOP_SONGS_LIMIT by playCount) —
      // always loaded, and what's shown while allSongsShown is false. See
      // displayedTopSongs for which of this/allTopSongs actually renders.
      topSongs: [] as Song[],
      loadingTopSongs: false,
      // Every song by the artist, lazily fetched the first time
      // toggleAllTopSongs() is clicked — null until then. Cached (not
      // re-fetched) once loaded, so toggling back to the capped view and
      // forward again is instant and free the second time onward.
      allTopSongs: null as Song[] | null,
      loadingAllSongs: false,
      // Which of topSongs/allTopSongs is currently on screen — see
      // toggleAllTopSongs().
      allSongsShown: false,
      // Keyed by externalArtistLinks.ts's own keys — Deezer's url comes
      // from a different endpoint (getArtistImages(), shared with
      // HomeView.vue's own lookup) than the other six (getArtistLinks(),
      // MusicBrainz's own url-rels), merged into one map here since the
      // template only cares "is there a url for this key", not which
      // endpoint it came from.
      externalLinkUrls: {} as Partial<Record<ExternalLinkKey, string>>,
      bio: null as ArtistBioData | null,
      // The artist's Fanart.tv images (background, clear logo), when the
      // installation has a key and the artist has them. Null falls back to
      // the blurred cover backdrop and the plain-text name.
      artistArt: null as ArtistArt | null,
      // Whether the Fanart.tv lookup has finished (either way). The backdrop
      // is held back until it has, so it appears once - the answer or the
      // cover - instead of showing the cover and then swapping.
      artResolved: false,
    }
  },
  computed: {
    /** Whether anyone has previews of the top tracks. */
    previewsOffered(): boolean {
      return useDeezerStore().previews
    },
    libraryStore() {
      return useLibraryStore()
    },
    /** The artist's id on a server it can be downloaded from: an artist
     * merged across servers has one on each. */
    takeInId(): string {
      if (!this.artist) return ''
      const takeIn = useTakeInStore()
      return artistIds(this.artist).find((id) => takeIn.serverFor([id])) ?? ''
    },
    /** The same for saving to this device, from any server. */
    savableId(): string {
      if (!this.artist) return ''
      return artistIds(this.artist).find((id) => canSaveToDevice([id])) ?? ''
    },
    /** The artist's id in the own library, for whoever may write its tags. */
    sortableId(): string {
      if (!this.artist) return ''
      return artistIds(this.artist).find((id) => canEditTags([id])) ?? ''
    },
    takeInRunning(): boolean {
      return !!this.takeInId && useTakeInStore().downloadingAny([this.takeInId])
    },
    linkedServers() {
      return useLinkedServersStore()
    },
    authStore() {
      return useAuthStore()
    },
    /** How many songs this artist has, for the header and for deciding
     * whether the "show all" toggle has anything to offer.
     *
     * The server's own figure wherever it reports one: summing their albums
     * misses exactly the tracks the table below now shows, the ones on
     * somebody else's record (see fetchAllSongsForArtist()). Where it does
     * not, the album sum is still the best guess available, floored by what
     * has actually been loaded so an artist with no albums at all does not
     * claim to have nothing. */
    totalSongCount(): number {
      const counted = this.artist
        ? this.libraryStore.artistStatsOf(this.artist)?.songCount
        : undefined
      if (counted !== undefined) return counted
      const fromAlbums = this.artist?.albums.reduce((sum, album) => sum + album.songCount, 0) ?? 0
      return Math.max(fromAlbums, this.allTopSongs?.length ?? this.topSongs.length)
    },
    // Whether there's actually a reason to offer the toggle at all — an
    // artist with TOP_SONGS_LIMIT songs or fewer has nothing more for
    // "Show all" to reveal. Independent of what's been fetched so far
    // (unlike allTopSongs), so the button doesn't flicker in/out across a
    // toggle the way comparing against topSongs.length would.
    canToggleAllSongs() {
      return this.totalSongCount > TOP_SONGS_LIMIT
    },
    displayedTopSongs() {
      return this.allSongsShown && this.allTopSongs ? this.allTopSongs : this.topSongs
    },
    externalLinks() {
      return toExternalLinkList(this.externalLinkUrls)
    },
    /** The artist's Fanart.tv clear logo, or null for the plain-text name. */
    /** The artist's MusicBrainz id where the name alone finds somebody else.
     * From the page's own artist: one without an album is in no list. */
    sharedNameMbid(): string | undefined {
      const artist = this.artist
      return artist && this.libraryStore.sharesName(artist) ? artist.musicBrainzId : undefined
    },
    artistLogo(): string | null {
      return this.artistArt?.logo ?? null
    },
    /** The page backdrop: the Fanart.tv background when there is one, else
     * the blurred cover wash (see the template). Held back until the Fanart
     * lookup has answered, so it appears once rather than swapping. */
    backdropUrl(): string | null {
      if (!this.artResolved) return null
      if (this.artistArt?.background) return this.artistArt.background
      if (!this.artist) return null
      if (this.artist.coverArtId) {
        return useLibraryStore().client().coverArtUrl(this.artist.coverArtId, 300)
      }
      return this.artist.imageUrl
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
    /** Rating only where the server has a 1-5 scale, as in the album list. */
    albumSortKeys(): AlbumSortKey[] {
      return ARTIST_ALBUM_SORT_KEYS.filter(
        (key) => key !== 'rating' || (!!this.artist && this.linkedServers.takesRating(this.artist)),
      )
    },
    sortedAlbums(): Album[] {
      if (!this.artist) return []
      return sortArtistAlbums(this.libraryStore.albumsInScope(this.artist.albums), this.albumSort)
    },
  },
  created() {
    void useDeezerStore().ensure()
    this.loadArtist()
  },
  watch: {
    '$route.params.id': 'loadArtist',
    // A different Wikipedia, not just different labels around the same text.
    '$i18n.locale'() {
      if (this.artist) void this.loadBio(this.artist.name, this.artist.id)
    },
    // Turning Fanart.tv off clears the images immediately; turning it back
    // on fetches them again - no reload needed. Both go through loadArt() so
    // the backdrop is held back the same way on either change.
    fanartEnabled() {
      if (!this.artist) return
      void this.loadArt(this.artist.name, this.artist.id)
    },
  },
  methods: {
    saveFiles(): void {
      if (!this.artist || !this.savableId) return
      void saveToDevice({ artists: [this.savableId], name: this.artist.name })
    },
    download(): void {
      if (!this.artist || !this.takeInId) return
      void useTakeInStore().download({
        server: serverOf(this.takeInId),
        artists: [this.takeInId],
        name: this.artist.name,
      })
    },
    setAlbumGridView(value: boolean) {
      this.albumGridView = value
      writeCardGridView(ALBUM_GRID_VIEW_KEY, value)
    },
    setAlbumSort(sort: AlbumSort) {
      this.albumSort = sort
      saveArtistAlbumSort(sort)
    },
    async loadArtist() {
      const id = this.$route.params.id as string
      this.topSongs = []
      this.allTopSongs = null
      this.allSongsShown = false
      this.externalLinkUrls = {}
      this.bio = null
      this.artistArt = null
      this.artResolved = false
      // A newer navigation may resolve before this one, or move the route
      // on while a fetch is still in flight — the `$route.params.id === id`
      // checks below make sure a slower, now-stale response can't overwrite
      // whatever's actually being viewed by the time it arrives.
      let artist
      try {
        artist = await this.libraryStore.fetchArtist(id)
      } catch (error) {
        if (this.$route.params.id !== id) return
        console.error('[artist-detail] Failed to load artist:', error)
        return
      }
      if (this.$route.params.id !== id) return
      this.artist = artist
      // Their songs are counted by album.
      if (isVariousArtists(artist.name)) void this.libraryStore.fetchAlbums().catch(() => {})
      void this.loadExternalLinks(artist.name, id)
      void this.loadBio(artist.name, id)
      void this.loadArt(artist.name, id)

      this.loadingTopSongs = true
      try {
        const topSongs = await this.libraryStore.fetchTopSongsForArtist(artist)
        if (this.$route.params.id === id) this.topSongs = topSongs
      } catch (error) {
        if (this.$route.params.id === id)
          console.error('[artist-detail] Failed to load top songs:', error)
      } finally {
        if (this.$route.params.id === id) this.loadingTopSongs = false
      }
    },
    // Toggles between the capped topSongs and the full allTopSongs — the
    // latter only actually fetched the first time this flips to "shown"
    // (see allTopSongs' own comment); every toggle after that is instant.
    async toggleAllTopSongs() {
      if (this.allSongsShown) {
        this.allSongsShown = false
        return
      }
      if (this.allTopSongs || !this.artist) {
        this.allSongsShown = true
        return
      }
      const artist = this.artist
      const id = artist.id
      this.loadingAllSongs = true
      try {
        const songs = await this.libraryStore.fetchTopSongsForArtist(artist, Infinity)
        if (this.$route.params.id === id) {
          this.allTopSongs = songs
          this.allSongsShown = true
        }
      } catch (error) {
        if (this.$route.params.id === id)
          console.error('[artist-detail] Failed to load all songs:', error)
      } finally {
        if (this.$route.params.id === id) this.loadingAllSongs = false
      }
    },
    // Fired-and-forgotten by loadArtist() rather than awaited inline — these
    // are nice-to-have icon buttons, not something the rest of the page
    // should wait on, and a lookup failure (or nothing found) should just
    // leave them hidden rather than surface an error the user can't do
    // anything about. Independent of the recommendations Settings toggle:
    // that one exists to avoid *unasked-for* background lookups for artists
    // nobody's looking at (HomeView.vue's shelves); this is a single,
    // on-demand lookup for the one artist page actually open right now, not
    // a new category of thing being sent out. Promise.allSettled, not
    // Promise.all — the Deezer and MusicBrainz-links lookups are
    // independent endpoints; one failing shouldn't hide the other's
    // results too.
    // Deezer's is found by name; for an artist who shares it see
    // loadSharedNameDeezerLink().
    async loadExternalLinks(name: string, id: string) {
      const mbid = this.sharedNameMbid
      const [images, links] = await Promise.allSettled([
        getArtistImages(mbid ? [] : [name]),
        mbid ? getArtistLinksByMbid([mbid]) : getArtistLinks([name]),
      ])
      if (this.$route.params.id !== id) return

      const urls: Partial<Record<ExternalLinkKey, string>> = {}
      if (images.status === 'fulfilled') {
        const deezerLink = images.value[name]?.link
        if (deezerLink) urls.deezer = deezerLink
      } else {
        console.error('[artist-detail] Deezer link lookup failed:', images.reason)
      }
      if (links.status === 'fulfilled') {
        Object.assign(urls, links.value[mbid ?? name])
      } else {
        console.error('[artist-detail] Artist links lookup failed:', links.reason)
      }
      this.externalLinkUrls = urls
      if (mbid) await this.loadSharedNameDeezerLink(id)
    },
    /** After the other links: telling the artists apart takes Deezer several
     * requests. */
    async loadSharedNameDeezerLink(id: string) {
      if (!this.artist) return
      try {
        const titles = await this.libraryStore.fetchTellingTitles(this.artist)
        if (!titles.length || this.$route.params.id !== id) return
        const deezer = await getDeezerArtistLink(this.artist.name, titles)
        if (deezer && this.$route.params.id === id) {
          this.externalLinkUrls = { ...this.externalLinkUrls, deezer }
        }
      } catch (error) {
        console.error('[artist-detail] Deezer link lookup failed:', error)
      }
    },
    // Same terms as loadExternalLinks() above: fired and forgotten, and a
    // failure just leaves the paragraph out.
    async loadBio(name: string, id: string) {
      const locale = this.$i18n.locale
      let bio: ArtistBioData | null = null
      try {
        bio = await getArtistBio(name, locale, this.sharedNameMbid)
      } catch (error) {
        console.error('[artist-detail] Artist bio lookup failed:', error)
      }
      if (this.$route.params.id !== id || this.$i18n.locale !== locale) return
      this.bio = bio
    },
    // Same terms as loadBio() above: fired and forgotten, and a failure (or
    // no Fanart.tv key, or no images) simply leaves the page on its blurred
    // cover backdrop and its plain-text name.
    async loadArt(name: string, id: string) {
      // Held back (see artResolved): the backdrop stays empty until the
      // lookup answers, then fades in once - the answer or the cover - rather
      // than showing the cover and swapping it out.
      this.artResolved = false
      if (!useFanartStore().enabled) {
        this.artistArt = null
        this.artResolved = true
        return
      }
      let art: ArtistArt | null = null
      try {
        art = await getArtistArt(name, this.sharedNameMbid)
      } catch (error) {
        console.error('[artist-detail] Fanart.tv lookup failed:', error)
      }
      if (this.$route.params.id !== id) return
      // Preload before setting them: the backdrop fades in and the logo
      // swaps in, and both only read as a fade if the images are already
      // paintable when they are shown.
      await Promise.all(
        [art?.background, art?.logo].filter((url): url is string => Boolean(url)).map(preloadImage),
      )
      if (this.$route.params.id !== id) return
      this.artistArt = art
      this.artResolved = true
    },
    /** Steps to the artist's next Fanart.tv background - the hero's cycle
     * button. Preloaded first, like loadArt(), so the backdrop crossfades
     * to an image rather than to a blank. */
    async cycleBackground() {
      const art = this.artistArt
      const artist = this.artist
      if (!art || !artist) return
      const next = nextBackground(art.backgrounds, art.background)
      if (!next) return
      await preloadImage(next)
      // The page may have moved on to another artist while it loaded.
      if (this.artistArt !== art) return
      this.artistArt = { ...art, background: next }
      rememberBackground(artist.name, next, this.sharedNameMbid)
    },
    async toggleStar() {
      if (!this.artist) return
      await this.libraryStore.toggleFavorite('artist', this.artist)
    },
    async setRating(rating: number) {
      if (this.artist) await this.libraryStore.rate(this.artist, rating)
    },
    async loadPreview(): Promise<Song[]> {
      if (!this.artist) return []
      const titles = await this.libraryStore.fetchTellingTitles(this.artist)
      return artistPreviewSongs(this.artist.name, titles)
    },
    async startArtistRadio() {
      if (!this.artist) return
      try {
        await usePlaybackStore().startArtistRadio(this.artist)
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('library.artistRadio'),
          message: this.$t('library.artistRadioError'),
        })
        console.error('[artist-radio]', error)
      }
    },
  },
}
</script>

<style scoped>
.section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

/* Artist Radio, the preview and the links menu share one row, wrapping
 * onto a second line rather than overflowing on a narrow window. */
.detail-hero__actions-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

/* Its own block, set apart from the tracks above it. */
.section-header {
  margin-top: 32px;
  margin-bottom: 8px;
}

.artist-similar {
  margin-top: 32px;
}
</style>
