<template>
  <v-dialog
    :model-value="visible"
    max-width="640"
    scrollable
    class="song-info"
    @update:model-value="close"
  >
    <v-card v-if="song" class="song-info__card beacon-dialog">
      <!-- The same lit-artwork header every album, artist and playlist page
         - opens with (DetailHeader.vue), at dialog scale: blurred cover
         - behind a scrim, amber eyebrow, serif title. This used to be a
         - plain v-card-title with a 56px thumbnail, which read as a stock
         - Material dialog that happened to be shown by this app rather than
         - as a part of it. -->
      <header class="song-info__hero">
        <div
          v-if="backdropUrl"
          class="song-info__backdrop"
          :style="{ backgroundImage: `url(${backdropUrl})` }"
        />
        <!-- Drawn whether or not there is a backdrop behind it: on a track
           - with no artwork the gradient alone is still the header, rather
           - than the hero collapsing into a bare surface. -->
        <div class="song-info__scrim" />
        <div class="song-info__buttons">
          <v-btn
            v-if="editable && !editing"
            icon="mdi-pencil-outline"
            variant="text"
            density="comfortable"
            :title="$t('tagging.menu')"
            @click="editing = true"
          />
          <v-btn
            icon="mdi-close"
            variant="text"
            density="comfortable"
            :title="$t('common.close')"
            @click="close"
          />
        </div>
        <div class="song-info__hero-body">
          <cover-art
            :cover-art-id="song.coverArtId"
            :size="88"
            class="song-info__art cover-shadow"
          />
          <div class="song-info__heading">
            <div v-if="song.album" class="eyebrow-label song-info__eyebrow">{{ song.album }}</div>
            <h2 class="display-title song-info__title">{{ song.title }}</h2>
            <!-- Unlinked: a page opening behind the dialog would go unseen. -->
            <p v-if="song.artist" class="song-info__subtitle">
              <artist-credit :credit="song.artist" :artist-id="song.artistId" :linked="false" />
            </p>
          </div>
        </div>
      </header>

      <tag-song-editor
        v-if="editing"
        ref="editor"
        :key="song.id"
        :song="song"
        @close="editing = false"
        @saved="editing = false"
      />
      <v-card-text v-else class="song-info__body">
        <div v-if="loading" class="song-info__state">
          <v-progress-circular indeterminate size="28" width="2" color="primary" />
        </div>
        <p v-else-if="error" class="song-info__state song-info__state--text">
          {{ $t('songInfo.error') }}
        </p>
        <p v-else-if="!sections.length" class="song-info__state song-info__state--text">
          {{ $t('songInfo.empty') }}
        </p>
        <template v-else>
          <section v-for="group in sections" :key="group.titleKey" class="song-info__group">
            <h3 class="eyebrow-label panel-title">{{ $t(group.titleKey) }}</h3>
            <dl class="beacon-panel beacon-panel--flush song-info__rows">
              <template v-for="row in group.rows" :key="row.labelKey">
                <dt class="song-info__label">{{ $t(row.labelKey) }}</dt>
                <!-- Selectable, unlike the rest of the app's rows: a file
                   - path or a MusicBrainz id is here to be copied out, and
                   - those same rows are set in a monospaced face so the
                   - reader can tell an l from a 1 while doing it. -->
                <!-- Genres and moods arrive as a list rather than one
                   - string (see songDetails.ts) and read as one: three
                   - chips, not "Indie Rock, Shoegaze, Dream Pop" run
                   - together in a sentence. -->
                <dd v-if="row.values" class="song-info__value song-info__chips">
                  <v-chip
                    v-for="tag in row.values"
                    :key="tag"
                    size="small"
                    variant="tonal"
                    color="primary"
                  >
                    {{ tag }}
                  </v-chip>
                </dd>
                <dd
                  v-else
                  class="song-info__value"
                  :class="{ 'song-info__value--code': isCode(row.labelKey) }"
                >
                  {{ row.value }}
                </dd>
              </template>
            </dl>
          </section>
        </template>
      </v-card-text>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
// Everything the media server holds about one track. Mounted once in
// App.vue and opened over the emitter, same as ArtworkLightbox.vue - see
// types/events.ts's showSongInfo for why.
//
// The fields are fetched when it opens rather than read off the Song the
// row already has: that model deliberately keeps only what the lists need
// (see subsonic/types.ts's RawSongDetail), and this is the one place that
// wants the rest.
import ArtistCredit from './ArtistCredit.vue'
import CoverArt from './CoverArt.vue'
import TagSongEditor from '@/components/tagging/TagSongEditor.vue'
import { emitter } from '@/emitter'
import { useLibraryStore } from '@/stores/library'
import { songDetailSections, type SongDetailSection } from '@/services/library/songDetails'
import { canEditTags } from '@/services/library/tagEditing'
import type { Song } from '@/types/library'

// The rows whose value is an identifier rather than prose. Named by their
// label key rather than by their section, because that is what they
// actually have in common: the ISRC list and the path are the same kind of
// value even though they sit in two different sections.
const CODE_ROWS = new Set(['songInfo.path', 'songInfo.musicBrainzId', 'songInfo.isrc'])

export default {
  name: 'SongInfoDialog',
  components: { ArtistCredit, CoverArt, TagSongEditor },
  data() {
    return {
      visible: false,
      // Kept while the dialog fades out rather than cleared with `visible`,
      // same as ArtworkLightbox.vue - blanking it on the same tick empties
      // the sheet that is still on screen.
      song: null as Song | null,
      sections: [] as SongDetailSection[],
      loading: false,
      error: false,
      /** Asked when it opens: the shell can change with the window. */
      editable: false,
      /** The pencil turned the rows into a form. */
      editing: false,
      listener: null as ((song: Song) => void) | null,
    }
  },
  computed: {
    /** The artwork behind the header. 300px like every other backdrop in
     * the app (see DetailHeader.vue): it is blurred past recognition, so a
     * larger fetch would only cost bytes - and asking for a size the rest
     * of the app already asks for keeps it a cache hit rather than a
     * fifth stored resolution of the same cover. */
    backdropUrl(): string | null {
      if (!this.song?.coverArtId) return null
      return useLibraryStore().client().coverArtUrl(this.song.coverArtId, 300)
    },
  },
  mounted() {
    this.listener = (song: Song) => {
      this.song = song
      this.editable = canEditTags([song.id])
      this.editing = false
      this.visible = true
      void this.load(song)
    }
    emitter.on('showSongInfo', this.listener)
    emitter.on('tagsChanged', this.reload)
  },
  beforeUnmount() {
    if (this.listener) emitter.off('showSongInfo', this.listener)
    emitter.off('tagsChanged', this.reload)
  },
  methods: {
    /** Asks first when the form holds something not saved. */
    async close(): Promise<void> {
      const editor = this.$refs.editor as InstanceType<typeof TagSongEditor> | undefined
      if (editor && !(await editor.mayClose())) return
      this.visible = false
    },
    reload(): void {
      if (this.visible && this.song) void this.load(this.song)
    },
    isCode(labelKey: string): boolean {
      return CODE_ROWS.has(labelKey)
    },
    async load(song: Song): Promise<void> {
      this.loading = true
      this.error = false
      this.sections = []
      try {
        const detail = await useLibraryStore().client().getSongDetails(song.id)
        // A second open while the first request was still running would
        // otherwise paint the wrong track's fields into the dialog.
        if (this.song?.id !== song.id) return
        this.sections = songDetailSections(detail, this.$i18n.locale)
        // Its tags may be newer than the list it was opened from.
        if (this.editable) {
          this.song = {
            ...song,
            title: detail.title ?? song.title,
            artist: detail.artist ?? song.artist,
            album: detail.album ?? song.album,
            coverArtId: detail.coverArt ?? song.coverArtId,
          }
        }
      } catch {
        if (this.song?.id !== song.id) return
        this.error = true
      } finally {
        if (this.song?.id === song.id) this.loading = false
      }
    },
  },
}
</script>

<style scoped>
/* The height cap and the scrolling come from .beacon-dialog; this sheet
 * used to carry its own 76vh, which made it the one content dialog in the
 * app standing 6vh taller than the rest for no reason anyone could name. */
.song-info__card {
  /* Same 16px as DetailHeader's own frame - one step rounder than the
   * panels inside it, so the sheet reads as the container of the column
   * rather than as one more panel in it. */
  border-radius: 16px;
}

/* ── Header ─────────────────────────────────────────────────────────── */

/* Inset and rounded rather than bleeding to the card's own edges: the
 * field panels below it are a column of surfaces sharing one left and
 * right edge, and the header is the first of them. Running it full-bleed
 * instead left it as the one element in the dialog that answered to
 * neither the card's edge nor the column's. */
.song-info__hero {
  position: relative;
  flex: 0 0 auto;
  isolation: isolate;
  margin: 20px 20px 0;
  border-radius: 14px;
  /* Same edge as the panels below, so the column has one outline rather
   * than a picture at the top and bordered surfaces under it. */
  border: 1px solid var(--beacon-hairline);
  overflow: hidden;
}

/* Inset past its own edges and scaled up, so the blur has real image to
 * work with at the borders instead of fading into the box's transparent
 * edge - identical treatment to DetailHeader.vue and HeroBand.vue. */
.song-info__backdrop {
  position: absolute;
  inset: -20px;
  background-size: cover;
  background-position: center;
  filter: blur(38px) saturate(1.4) brightness(0.55);
  transform: scale(1.15);
}

.song-info__scrim {
  position: absolute;
  inset: 0;
  background:
    linear-gradient(
      120deg,
      rgba(var(--v-theme-background), 0.94) 0%,
      rgba(var(--v-theme-background), 0.74) 48%,
      rgba(var(--v-theme-primary), 0.18) 100%
    ),
    linear-gradient(to bottom, transparent 55%, rgba(var(--v-theme-background), 0.55));
}

.song-info__buttons {
  display: flex;
  position: absolute;
  top: 8px;
  right: 8px;
  z-index: 2;
}

.song-info__hero-body {
  position: relative;
  display: flex;
  align-items: center;
  gap: 18px;
  /* Right side kept clear of the buttons above it. */
  padding: 20px 88px 20px 20px;
}

.song-info__art {
  flex-shrink: 0;
}

.song-info__heading {
  flex: 1 1 auto;
  min-width: 0;
}

.song-info__eyebrow {
  margin-bottom: 6px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Two lines rather than one: track titles run long ("... - 2011 Remaster"),
 * and this is the one place in the app whose entire subject is that one
 * title. Beyond two it truncates rather than pushing the artwork's row
 * taller than the artwork. */
.song-info__title {
  font-size: 1.4rem;
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  overflow: hidden;
}

.song-info__subtitle {
  margin: 6px 0 0;
  font-size: 0.875rem;
  color: rgba(var(--v-theme-on-surface), 0.72);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* ── Fields ─────────────────────────────────────────────────────────── */

.song-info__body {
  /* Same 20px as the header's margin above, so the column of panels has
   * one edge from top to bottom. */
  padding: 20px;
}

.song-info__state {
  display: flex;
  justify-content: center;
  padding: 32px 0;
}

.song-info__state--text {
  max-width: 34ch;
  margin: 0 auto;
  font-size: 0.8125rem;
  text-align: center;
  color: rgba(var(--v-theme-on-surface), 0.6);
}

.song-info__group + .song-info__group {
  margin-top: 22px;
}

/* Labels sized to the longest of them, values taking the rest - a table
 * would line the columns up across all four sections, which is wrong: each
 * section's labels are their own set. The surface itself is .beacon-panel,
 * the same one Settings' sections sit on. */
.song-info__rows {
  display: grid;
  grid-template-columns: minmax(7rem, max-content) minmax(0, 1fr);
  margin: 0;
}

.song-info__label,
.song-info__value {
  padding: 10px 18px;
  font-size: 0.8125rem;
  line-height: 1.5;
  /* The same hairline Settings draws between two settings in a panel -
   * one rule for "these belong together but are separate entries",
   * wherever a panel holds more than one thing. */
  border-top: 1px solid var(--beacon-hairline);
}

/* dt and dd of the first row, which have the panel's own border above them
 * already. */
.song-info__rows > :nth-child(-n + 2) {
  border-top: none;
}

.song-info__label {
  color: rgba(var(--v-theme-on-surface), 0.55);
}

.song-info__value {
  margin: 0;
  min-width: 0;
  /* A file path has no spaces to break at and would otherwise push the
   * dialog wider than the window. */
  overflow-wrap: anywhere;
  user-select: text;
}

/* Tighter than the text rows above: a chip brings its own height, and the
 * row would otherwise measure a good deal taller than its neighbours. */
.song-info__chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  padding-top: 6px;
  padding-bottom: 6px;
}

.song-info__value--code {
  font-family: 'JetBrains Mono', 'SF Mono', ui-monospace, monospace;
  font-size: 0.78rem;
  color: rgba(var(--v-theme-on-surface), 0.82);
}

/* On a phone-width window the dialog is nearly the full screen, and 88px
 * of artwork next to two columns of fields leaves neither enough room. */
@media (max-width: 480px) {
  .song-info__hero {
    margin: 16px 16px 0;
  }

  .song-info__hero-body {
    flex-direction: column;
    align-items: flex-start;
    gap: 14px;
    padding: 18px 16px;
  }

  .song-info__body {
    padding: 16px;
  }

  .song-info__rows {
    grid-template-columns: minmax(0, 1fr);
  }

  .song-info__label {
    padding-bottom: 0;
    border-top: 1px solid var(--beacon-hairline);
  }

  /* One column means every cell is its own row, so the separator has to be
   * drawn between *pairs* rather than between cells - the label keeps its
   * line, the value under it gives its own up. */
  .song-info__value {
    padding-top: 2px;
    border-top: none;
  }

  .song-info__rows > :nth-child(-n + 2) {
    border-top: none;
  }
}
</style>
