<template>
  <!-- Same big-card language as AlbumCard.vue/ArtistCard.vue (160px cover +
   - name below), not the old small-pill row — a real Deezer photo when
   - homeShelves.ts's lookup found one, plain fallback icon otherwise (no
   - cover-art placeholder to fall back to like an owned artist has —
   - CoverArt.vue's own coverArtId path never applies here, only imageUrl).
   - The card itself isn't a link (unlike before) — there is no page in
   - this app to link an artist nobody owns to. What it does have is the
   - artwork click every other picture in the app has (see showArtwork()
   - below) and a menu behind the name with every external service
   - homeShelves.ts's lookup found (the same menu ArtistDetailView.vue shows
   - for an owned artist), instead of picking a single destination
   - (Deezer, or MusicBrainz as a fallback) on the artist's behalf.
   - window.open() is intercepted by main/index.ts's setWindowOpenHandler ->
   - shell.openExternal, same as ServerLoginView.vue's Plex sign-in link. -->
  <card-shelf v-if="artists.length || loading" ref="shelf" :title="title">
    <!-- Passed straight through to CardShelf's own header slot: this shelf
     - is filled by the same request that fills the Discover one (see
     - homeShelves.ts's discoverFromSimilarArtists), so the control for
     - asking again belongs beside both of them, not just beside one. -->
    <template #action><slot name="action" /></template>
    <!-- Placeholder cards matching the real ones' shape, so asking for a
     - different set doesn't collapse the shelf to nothing and push the rest
     - of the page up while the lookup runs — the same reason AlbumShelf.vue
     - has its own. -->
    <template v-if="loading">
      <div v-for="n in skeletonCount" :key="`skeleton-${n}`" class="similar-artists-card">
        <v-skeleton-loader type="image" width="160" height="160" class="rounded" />
        <v-skeleton-loader type="text" width="70%" height="24" class="similar-skeleton__label" />
      </div>
    </template>
    <div v-for="artist in loading ? [] : artists" :key="artist.mbid" class="similar-artists-card">
      <!-- Clicking the photo opens it full size, the same thing clicking
         - artwork does on every detail page and in the tile menus. These
         - cards are the one place with artwork and no other left-click
         - meaning of its own (the card deliberately isn't a link — see the
         - comment at the top), so the viewer gets it rather than nothing
         - happening. A plain <div> for an artist with no photo at all:
         - there would be nothing to open but the fallback icon. -->
      <div class="similar-artists-card-art-wrap">
        <button
          v-if="artist.imageUrl"
          type="button"
          class="similar-artists-card-art-button"
          :title="$t('library.showArtwork')"
          @click="showArtwork(artist)"
        >
          <cover-art
            :image-url="artist.imageUrl"
            :size="160"
            rounded
            fallback-icon="mdi-account-music"
            class="similar-artists-card-art"
          />
        </button>
        <cover-art
          v-else
          :image-url="artist.imageUrl"
          :size="160"
          rounded
          fallback-icon="mdi-account-music"
          class="similar-artists-card-art"
        />
        <!-- The artist's top tracks as previews, the way an album's
         - Preview button plays an album. Beside the photo, not on it: the
         - photo is a button of its own. -->
        <v-btn
          v-if="previewsOffered"
          :icon="previewIcon(artist)"
          :color="isPreviewing(artist) ? 'primary' : undefined"
          :loading="previewLoading === artist.mbid"
          :disabled="!previewAvailable || noPreview.includes(artist.mbid)"
          :title="previewLabel(artist)"
          :aria-label="previewLabel(artist)"
          size="small"
          variant="flat"
          class="similar-artists-card-preview"
          :class="{ 'similar-artists-card-preview--visible': isPreviewing(artist) }"
          @click="togglePreview(artist)"
        />
      </div>
      <div class="similar-artists-card-title">
        <span class="similar-artists-card-name text-body-medium">{{ artist.name }}</span>
        <external-links-menu
          v-if="externalLinks(artist.links).length"
          :links="externalLinks(artist.links)"
          compact
        />
      </div>
    </div>
  </card-shelf>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { emitter } from '@/emitter'
import type { SimilarArtist } from '@/services/connect/recommendations'
import { artistPreviewSongs } from '@/services/playback/preview'
import { previewHeardByGuests } from '@/services/playback/previewAvailability'
import { useDeezerStore } from '@/stores/deezer'
import { usePlaybackStore } from '@/stores/playback'
import { toExternalLinkList, type ExternalLinkKey } from '@/components/library/externalArtistLinks'
import CoverArt from './CoverArt.vue'
import type { PictureCredit } from '@/types/events'
import ExternalLinksMenu from './ExternalLinksMenu.vue'
import CardShelf from './CardShelf.vue'
import { observeCardsAcross, skeletonsAcross } from './cardRowFit'

/** SimilarArtist enriched with what homeShelves.ts's own artist-images +
 * artist-links-by-mbid lookups found (see discoverFromSimilarArtists()) —
 * `links` always has at least a musicbrainz entry (homeShelves.ts's own
 * last-resort fallback when nothing else came back), so this component
 * never has to handle a totally-empty card. */
export interface SimilarArtistDisplay extends SimilarArtist {
  imageUrl: string | null
  /** The same photo, big enough for the artwork viewer — see ArtistImage's
   * own note on why the card does not simply use this one. */
  largeImageUrl: string | null
  credit?: PictureCredit | null
  links: Partial<Record<ExternalLinkKey, string>>
}

export default {
  name: 'SimilarArtistsShelf',
  components: { CoverArt, CardShelf, ExternalLinksMenu },
  data() {
    return {
      // Measured rather than fixed, so the placeholders fill whatever
      // window this is open in — see cardRowFit.ts. This shelf and the
      // Discover album shelf next to it are the two that take long enough
      // to load for anyone to see them, which is why a count that only
      // looked right on a narrow window showed up here first.
      skeletonCount: 15,
      resizeObserver: null as ResizeObserver | null,
      /** The mbid of the card whose top tracks are being fetched. */
      previewLoading: '',
      /** Which song each card's preview started with, so its button can
       * tell whether the preview playing is its own. */
      previewSongIds: {} as Record<string, string>,
      /** Cards without top tracks to preview, so their button says so. */
      noPreview: [] as string[],
    }
  },
  props: {
    title: {
      type: String,
      required: true,
    },
    loading: {
      type: Boolean,
      default: false,
    },
    artists: {
      type: Array as PropType<SimilarArtistDisplay[]>,
      required: true,
    },
  },
  created() {
    void useDeezerStore().ensure()
  },
  mounted() {
    // The row, not this component's own $el: the template leads with a
    // comment, which makes this a fragment whose $el is that comment node.
    const row = (this.$refs.shelf as InstanceType<typeof CardShelf> | undefined)?.rowElement()
    if (!row) return
    this.resizeObserver = observeCardsAcross(row, (width) => {
      this.skeletonCount = skeletonsAcross(width)
    })
  },
  computed: {
    previewsOffered(): boolean {
      return useDeezerStore().previews
    },
    /** Not while guests listening along to a party would hear it - the
     * same rule as an album's Preview button. */
    previewAvailable(): boolean {
      return !previewHeardByGuests()
    },
  },
  beforeUnmount() {
    this.resizeObserver?.disconnect()
  },
  methods: {
    isPreviewing(artist: SimilarArtistDisplay): boolean {
      const playback = usePlaybackStore()
      const id = this.previewSongIds[artist.mbid]
      return !!id && playback.preview?.songs[0]?.id === id
    },
    previewIcon(artist: SimilarArtistDisplay): string {
      if (this.noPreview.includes(artist.mbid)) return 'mdi-music-note-off'
      return this.isPreviewing(artist) ? 'mdi-stop' : 'mdi-headphones'
    },
    previewLabel(artist: SimilarArtistDisplay): string {
      if (this.noPreview.includes(artist.mbid)) return this.$t('builder.noPreview')
      return this.isPreviewing(artist)
        ? this.$t('builder.stopPreview')
        : this.$t('home.previewTopSongs')
    },
    /** Plays the artist's top tracks, 30 seconds each, as one
     * preview (the store's startTracksPreview()). A second click stops it.
     * A failed lookup leaves the button as it was, to be tried again;
     * only an empty answer marks the card. */
    async togglePreview(artist: SimilarArtistDisplay): Promise<void> {
      const playback = usePlaybackStore()
      if (this.isPreviewing(artist)) {
        playback.endPreview()
        return
      }
      if (this.previewLoading) return
      this.previewLoading = artist.mbid
      try {
        const songs = await artistPreviewSongs(artist.name)
        if (!songs.length) {
          this.noPreview.push(artist.mbid)
          return
        }
        this.previewSongIds[artist.mbid] = songs[0]!.id
        await playback.startTracksPreview(songs)
      } catch (error) {
        console.error('[home] Artist preview failed:', error)
      } finally {
        this.previewLoading = ''
      }
    },
    externalLinks(urls: Partial<Record<ExternalLinkKey, string>>) {
      return toExternalLinkList(urls)
    },
    showArtwork(artist: SimilarArtistDisplay): void {
      emitter.emit('showArtwork', {
        // No coverArtId to offer: these artists are not in the library,
        // which is the whole point of the shelf. The photo is whatever
        // homeShelves.ts's own lookup found — at the larger size here, since
        // the viewer fills most of the window and the card's own 250px
        // looked like 250px blown up. Falls back to the card's picture for
        // an artist whose lookup only produced the one.
        imageUrl: artist.largeImageUrl ?? artist.imageUrl,
        // Already on screen in the card that was just clicked, so it fills
        // the viewer instantly while the large one downloads instead of a
        // skeleton appearing over a picture the person could already see.
        placeholderImageUrl: artist.imageUrl,
        credit: artist.credit,
        title: artist.name,
        // Matches how the card itself renders it (CoverArt's rounded
        // branch), so the picture does not change shape on the way into
        // the viewer.
        rounded: true,
        fallbackIcon: 'mdi-account-music',
      })
    },
  },
}
</script>

<style scoped>
.similar-artists-card {
  width: 160px;
}

/* Same reason AlbumShelf.vue and AlbumsView.vue force this: a
 * v-skeleton-loader's bones ignore the component's own width/height props
 * (those size the outer wrapper only) and keep fixed CSS heights plus a
 * 16px margin of their own. Without it this shelf's placeholders were the
 * one set in the app that didn't match the cards they stand in for, and
 * the row changed height as the artists arrived. */
.similar-artists-card :deep(.v-skeleton-loader__bone) {
  margin: 0;
  width: 100%;
  height: 100%;
}

/* Stripped back to the artwork it wraps — a button for the keyboard and
 * for what a click means, not for how it looks.
 *
 * zoom-in rather than a plain pointer: artwork that opens full size says
 * so with the magnifier everywhere else it happens (DetailHeader.vue's own
 * .detail-header__cover--zoomable), and the viewer it opens answers with
 * zoom-out. A pointer here would read as "this goes somewhere", which is
 * the one thing this card deliberately does not do. */
.similar-artists-card-art-button {
  display: block;
  appearance: none;
  border: 0;
  padding: 0;
  background: none;
  cursor: zoom-in;
}

.similar-artists-card-art-button:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
  border-radius: 4px;
}

/* The lift moves the wrap, so the preview button rises with the photo. */
.similar-artists-card-art-wrap {
  position: relative;
  transition: transform 0.15s ease;
}

.similar-artists-card:hover .similar-artists-card-art-wrap {
  transform: translateY(-3px);
}

/* Like the album card's heart: in the corner, shown on hover, and always
 * while its own preview plays. */
.similar-artists-card-preview {
  position: absolute;
  right: 6px;
  bottom: 6px;
  opacity: 0;
  transition: opacity 0.15s ease;
}

.similar-artists-card-preview:not(.similar-artists-card-preview--visible) {
  background: rgba(11, 13, 19, 0.75) !important;
}

.similar-artists-card:hover .similar-artists-card-preview,
.similar-artists-card-preview:focus-visible,
.similar-artists-card-preview--visible {
  opacity: 1;
}

/* No hover to reveal it with on a touch screen. */
@media (hover: none) {
  .similar-artists-card-preview {
    opacity: 1;
  }
}

.similar-artists-card-art {
  transition: box-shadow 0.15s ease;
}

.similar-artists-card:hover .similar-artists-card-art {
  box-shadow: 0 10px 24px rgba(0, 0, 0, 0.45);
}

/* Centered under the round photo, the links menu right behind the name.
 * A long name gives way, never the button. */
.similar-artists-card-title {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 2px;
  margin-top: 8px;
  min-height: 24px;
}

.similar-artists-card-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Same gap as .similar-artists-card-name, centred like the real one. */
.similar-skeleton__label {
  margin-top: 8px;
  margin-inline: auto;
}
</style>
