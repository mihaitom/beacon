<template>
  <transition-group
    ref="panels"
    name="next-up"
    tag="div"
    class="now-playing__panels"
    :class="{
      'now-playing__panels--corner': corner,
      'now-playing__panels--compact': compact,
      'now-playing__panels--landscape': landscape,
      'now-playing__panels--start': alignStart,
      'now-playing__panels--mini-cover': miniCover,
    }"
    @before-leave="pinLeaving"
  >
    <div
      v-for="panel in source.panels"
      :key="panel.key"
      class="now-playing__panel"
      data-over-picture
      :class="{ 'now-playing__panel--chevrons': panel.kind === 'chevrons' }"
    >
      <next-up-marker v-if="panel.kind === 'chevrons'" :size="compact ? 30 : 44" />
      <template v-else>
        <!-- One cover for the playing song and the next one alike: when the
         - next becomes the current, a cover of its own per case would be
         - replaced, and load again in the middle of the slide. -->
        <div v-if="(corner || miniCover) && panel.song" class="now-playing__mini-art-frame">
          <component
            :is="source.cover"
            :cover-art-id="panel.song.coverArtId"
            :src="panel.song.coverUrl"
            :size="miniArtSize || 72"
            class="cover-shadow now-playing__mini-art"
          />
          <!-- The small cover stands in for the hidden artwork, so clicking
           - it brings the artwork back - the toolbar's toggle, where the eye
           - already is. Only the playing song's: the next one announced
           - beside it is not what would appear. Not under Milkdrop either,
           - which keeps the artwork hidden. -->
          <button
            v-if="isPlaying(panel) && !source.milkdrop.active"
            type="button"
            class="now-playing__mini-art-button"
            :aria-label="$t('nowPlaying.showArtworkLarge')"
            :title="$t('nowPlaying.showArtworkLarge')"
            @click="source.toggleArtwork()"
          />
        </div>
        <div
          ref="info"
          class="now-playing__info"
          :class="{ 'now-playing__info--actions': offersActions(panel) }"
        >
          <!-- The phone's heart, beside the song that is playing. Out of the
           - flow: the stage sizes the artwork by this block's height. -->
          <v-btn
            v-if="offersActions(panel) && source.capabilities.favorite"
            :icon="panel.song?.starred ? 'mdi-heart' : 'mdi-heart-outline'"
            :color="panel.song?.starred ? 'primary' : undefined"
            variant="text"
            :aria-label="$t(panel.song?.starred ? 'library.unstar' : 'library.star')"
            class="now-playing__favorite"
            @click="source.toggleFavorite()"
          />
          <!-- What a long press on the song offers in the queue, playlists
           - included, for anyone who does not think to look there. -->
          <v-btn
            v-if="offersActions(panel) && source.capabilities.songMenu"
            icon="mdi-dots-vertical"
            variant="text"
            :aria-label="$t('common.moreActions')"
            class="now-playing__more"
            @click="source.openSongMenu()"
          />
          <div class="eyebrow-label">
            {{ panel.eyebrow }}
            <next-up-transition-label v-if="panel.transition" :transition="panel.transition" />
          </div>
          <h1 class="detail-title now-playing__title">{{ panel.title }}</h1>
          <!-- Each shell to its own artist pages, like the album line below;
           - a party guest gets the plain line, having no library at all. -->
          <component
            :is="source.artistCreditComponent"
            v-if="panel.song && source.capabilities.artistLinks && source.artistCreditComponent"
            :credit="panel.song.artist"
            :artist-id="panel.song.artistId"
            :mobile="compact"
            class="text-title-large text-medium-emphasis now-playing__artist-link"
          />
          <div
            v-else-if="panel.song"
            class="text-title-large text-medium-emphasis now-playing__artist-label"
          >
            {{ panel.song.artist }}
          </div>
          <!-- Station name, not the ICY tag — swapped with the title above so
           - the tag (what's actually playing right now) is the prominent
           - label and the station is the secondary one, same as SongInfo.vue's
           - own player-bar label for consistency. Only shown once there's a
           - tag to go with it. -->
          <div
            v-else-if="panel.radioTag"
            class="text-title-large text-medium-emphasis now-playing__radio-tag"
          >
            {{ panel.radioTag }}
          </div>
          <div v-else class="text-title-large text-medium-emphasis" />
          <!-- Party only: who asked for the song. The app's own panels never
             - carry one. -->
          <div v-if="panel.song?.wishedBy" class="now-playing__wish">
            <v-icon icon="mdi-party-popper" size="14" />
            {{ $t('party.wishedBy', { name: panel.song.wishedBy }) }}
          </div>
          <!-- Each shell to its own album page - see
           - views/mobile/MobileAlbumDetailView.vue. A party guest gets the
           - plain line, having no album page. -->
          <router-link
            v-if="panel.song && source.capabilities.artistLinks"
            :to="compact ? `/m/albums/${panel.song.albumId}` : `/albums/${panel.song.albumId}`"
            class="text-body-medium text-medium-emphasis now-playing__album-link"
          >
            {{ panel.song.album }}
          </router-link>
          <div
            v-else-if="panel.song"
            class="text-body-medium text-medium-emphasis now-playing__album-link"
          >
            {{ panel.song.album }}
          </div>
          <!-- Under the artwork, where the corner has no room for a second
           - panel: the next song as one line, announced as the corner
           - would. Out of the flow, so the artwork does not jump when it
           - appears. -->
          <transition name="next-up-line">
            <div
              v-if="panel.nextUp"
              class="text-body-medium text-medium-emphasis now-playing__next-up-line"
            >
              <next-up-marker :size="18" />
              <span class="now-playing__next-up-text">
                {{ $t('home.nextUp')
                }}<next-up-transition-label
                  v-if="panel.nextUp.transition"
                  :transition="panel.nextUp.transition"
                />: {{ panel.nextUp.title }} · {{ panel.nextUp.artist }}
              </span>
            </div>
          </transition>
        </div>
      </template>
    </div>
  </transition-group>
</template>

<script lang="ts">
import { markRaw, type ComponentPublicInstance } from 'vue'
import { nowPlayingSourceMixin } from '@/components/now-playing/useSource'
import NextUpMarker from './NextUpMarker.vue'
import NextUpTransitionLabel from './NextUpTransitionLabel.vue'
import type { NowPlayingPanel } from './source'

interface PanelBox {
  left: number
  top: number
  width: number
}

export default {
  name: 'NowPlayingTrackPanels',
  components: { NextUpMarker, NextUpTransitionLabel },
  mixins: [nowPlayingSourceMixin],
  props: {
    compact: {
      type: Boolean,
      default: false,
    },
    /** On a phone on its side, beside the artwork rather than under it. */
    landscape: {
      type: Boolean,
      default: false,
    },
    /** Read from the left edge instead of centred. */
    alignStart: {
      type: Boolean,
      default: false,
    },
    /** The small cover beside the text, as the corner card has it, but
     * without the card. */
    miniCover: {
      type: Boolean,
      default: false,
    },
  },
  data() {
    return {
      // The hidden-artwork corner shows a small cover whose height matches
      // the track text beside it — measured, since that block grows and
      // shrinks with the title. See observeInfo()/measureInfo().
      infoObserver: null as ResizeObserver | null,
      miniArtSize: 0,
      // Where each panel stood before the last change - see pinLeaving().
      panelBoxes: markRaw(new Map<Element, PanelBox>()),
    }
  },
  computed: {
    /** The desktop's hidden-artwork corner: the small cover beside the
     * text, and near a track's end the next one beside it. (The phone has
     * its own placements - see `landscape` and `miniCover`.) */
    corner(): boolean {
      return this.source.ui.artworkHidden && !this.compact
    },
  },
  watch: {
    // The panels are keyed by song, so the current panel's info element is
    // replaced on every track change — the observer has to be re-pointed at
    // the new one.
    'source.panels': {
      handler() {
        this.measurePanels()
        void this.$nextTick(() => this.observeInfo())
      },
    },
  },
  mounted() {
    void this.$nextTick(() => this.observeInfo())
  },
  beforeUnmount() {
    this.infoObserver?.disconnect()
  },
  methods: {
    /** On the upright phone only (sideways is the car mount, where a stray
     * tap should not change the library), and only on the song that is
     * playing. */
    offersActions(panel: NowPlayingPanel): boolean {
      return (
        this.compact &&
        !this.landscape &&
        (this.source.capabilities.favorite || this.source.capabilities.songMenu) &&
        this.isPlaying(panel)
      )
    },
    /** The song that is playing - not the next one announced beside it
     * near the end of a track. */
    isPlaying(panel: NowPlayingPanel): boolean {
      return panel.kind === 'song' && !!panel.song && panel.song.id === this.source.song?.id
    },
    /** (Re)points the info observer at the track-text block. */
    observeInfo(): void {
      if (!this.infoObserver) {
        this.infoObserver = new ResizeObserver(() => this.measureInfo())
      }
      this.infoObserver.disconnect()
      const info = this.currentInfoEl()
      if (info) {
        this.infoObserver.observe(info)
        this.measureInfo()
      }
    },
    /** The current panel's info block. `ref="info"` sits inside the panels
     * v-for, so `$refs.info` is an array in DOM order; the current panel is
     * the first song panel (see the parent's cornerPanels). */
    currentInfoEl(): HTMLElement | undefined {
      const refs = this.$refs.info as HTMLElement | HTMLElement[] | undefined
      const list = Array.isArray(refs) ? refs : refs ? [refs] : []
      return list[0]
    },
    /** The hidden-artwork corner's mini cover is square at the track text's
     * own height, so it lines up with the labels instead of sitting at a
     * size of its own. */
    measureInfo(): void {
      const info = this.currentInfoEl()
      if (info) this.miniArtSize = Math.round(info.getBoundingClientRect().height)
    },
    /** Notes where the panels stand while the DOM is still the old one (the
     * watcher runs before the patch). Too late in before-leave: with two
     * panels leaving, the first is out of the flow by the time the second is
     * asked, which has moved into its place. */
    measurePanels(): void {
      this.panelBoxes.clear()
      const root = (this.$refs.panels as ComponentPublicInstance | undefined)?.$el as
        HTMLElement | undefined
      for (const panel of Array.from(root?.children ?? []) as HTMLElement[]) {
        this.panelBoxes.set(panel, {
          left: panel.offsetLeft,
          top: panel.offsetTop,
          width: panel.getBoundingClientRect().width,
        })
      }
    },
    /** Holds a leaving panel where it stood and at the width it had once it
     * is out of the flow (see the next-up leave class), so it fades in place. */
    pinLeaving(el: Element): void {
      const box = this.panelBoxes.get(el)
      if (!box) return
      const { style } = el as HTMLElement
      style.left = `${box.left}px`
      style.top = `${box.top}px`
      style.width = `${box.width}px`
    },
  },
}
</script>

<style scoped>
.now-playing__panels {
  /* The artwork's own width (see the stage's artSize), which the track text
   * and the next-up line under it may take. */
  --now-playing-text-width: min(clamp(180px, min(70cqh, 50cqw), 900px), 58cqw);
  display: flex;
  flex-direction: column;
  align-items: center;
  position: relative;
}

.now-playing__panel {
  display: flex;
  flex-direction: column;
  align-items: center;
}

/* With the artwork hidden each panel sits in the bottom-left corner: the
 * small cover beside the track text, over the presentation's scrim. The current one, then - near the end
 * of a track - animated chevrons and the next one to its right. */
.now-playing__panels--corner {
  flex-direction: row;
  align-items: flex-end;
  gap: 12px;
}

.now-playing__panels--corner .now-playing__panel {
  flex-direction: row;
  align-items: flex-end;
  gap: 16px;
  text-align: left;
  /* Layers of their own from the start: Firefox made them only as the slide
   * began, and with Milkdrop running the cover flickered as if it loaded
   * again. */
  will-change: transform, opacity;
}

/* The "next" marker between the two panels (NextUpMarker). In the accent, which
 * follows the bars' colour - lifted where it would vanish into the photo
 * (see NowPlayingPresentation's accent), which the bars' own is not. */
.now-playing__panels--corner .now-playing__panel--chevrons {
  gap: 0;
  color: rgb(var(--v-theme-primary));
  /* A fixed marker between the two, never grown or shrunk by them. */
  flex: none;
  /* Same soft shadow the track text carries, so the marker stays legible
   * where it sits directly on the artist background. */
  filter: drop-shadow(0 1px 5px rgba(0, 0, 0, 0.7));
  align-self: center;
}

/* As wide as the artwork above (the same cap .now-playing__info has), not
 * as the text block, which is only as wide as its longest line. */
.now-playing__next-up-line {
  position: absolute;
  top: 100%;
  left: 50%;
  transform: translateX(-50%);
  width: max-content;
  max-width: var(--now-playing-text-width);
  margin-top: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  white-space: nowrap;
}

.now-playing__next-up-line .next-up-marker {
  flex: none;
  color: rgb(var(--v-theme-primary));
}

.now-playing__next-up-text {
  overflow: hidden;
  text-overflow: ellipsis;
}

.next-up-line-enter-active,
.next-up-line-leave-active {
  transition: opacity 0.6s ease;
}

.next-up-line-enter-from,
.next-up-line-leave-to {
  opacity: 0;
}

/* The next panel appears to the right near the end of a track; on the change
 * the old current fades out while the next moves left into its place. The
 * move is the FLIP a transition-group gives the keyed panel whose position
 * changed; the leaving panels are taken out of the flow (held in place by
 * pinLeaving) so the next can actually move into the gap they leave. They go
 * the way the next one comes, and faster, so it does not slide across text
 * that is still readable. */
.next-up-enter-active {
  transition:
    opacity 0.5s ease,
    transform 0.5s ease;
}

.next-up-leave-active {
  transition:
    opacity 0.25s ease-out,
    transform 0.25s ease-out;
}

/* Not on a leaving panel: half a pixel of rounding counts as a move, and
 * this transition would replace the fade, making the panel vanish at once. */
.next-up-move:not(.next-up-leave-active) {
  transition: transform 0.5s ease;
}

.next-up-enter-from {
  opacity: 0;
  transform: translateX(24px);
}

.next-up-leave-to {
  opacity: 0;
  transform: translateX(-24px);
}

.next-up-leave-active {
  position: absolute;
}

/* The small cover the hidden-artwork corner shows beside the text - see the
 * template. Rounded like the artwork on the cover cards. */
.now-playing__mini-art {
  flex-shrink: 0;
  border-radius: 8px;
}

.now-playing__mini-art-frame {
  position: relative;
  flex-shrink: 0;
}

/* Laid over the cover rather than around it - see the template. */
.now-playing__mini-art-button {
  position: absolute;
  inset: 0;
  padding: 0;
  border: 0;
  border-radius: 8px;
  background: none;
  cursor: zoom-in;
}

.now-playing__mini-art-button:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.now-playing__info {
  /* The anchor of the next-up line, which hangs below it. */
  position: relative;
  /* Capped to the artwork's own width (see the parent's artSize) so a long
   * unbroken title/artist has something concrete to wrap against instead of
   * growing the row past .now-playing__content's max-width. */
  max-width: var(--now-playing-text-width);
  /* A soft dark shadow under the track text, so it stays readable when the
   * artwork is hidden and it sits directly on the artist background. A
   * drop-shadow on this block, not a text-shadow on each line: the title
   * and the artist/album links clip their own overflow (line-clamp and
   * ellipsis), which cuts a text-shadow off flat at their left and right
   * edges. This block does not clip, so the shadow follows the glyphs. */
  filter: drop-shadow(0 1px 5px rgba(0, 0, 0, 0.7));
}

/* Scoped to .now-playing__info, not the bare global class — .eyebrow-label
 * is used all over the app (DetailHeader.vue, HomeView.vue's hero, ...)
 * with its own fixed size; this only overrides it here, and only for
 * responsive sizing (letter-spacing/weight/color stay whatever the global
 * class already sets). */
.now-playing__info .eyebrow-label {
  font-size: var(--now-playing-eyebrow-size);
}

/* The stage's type scale (see .now-playing__stage in NowPlayingPresentation):
 * in container units, so the title scales with the same container the
 * artwork does - a fixed 2.5rem looked huge in a small stage and tiny in a
 * large one - and a *short* container shrinks it as much as a narrow one. */
.now-playing__title {
  font-size: var(--now-playing-title-size);
  line-height: 1.15;
  overflow-wrap: break-word;
  /* Cut off after three lines rather than growing without limit. This line
   * is not always a song title: a radio station's ICY tag lands here too,
   * and some stations send their playout system's whole record in it (see
   * connect/core/icy_metadata.py's clean_stream_title — what survives that
   * can still be long). Nothing is lost: the station's full tag is one line
   * down in the title log.
   *
   * Both spellings: the unprefixed property is the standard one, the
   * -webkit- pair is what actually does the work in Chromium today, and
   * -webkit-box display is required for either to apply at all. */
  display: -webkit-box;
  -webkit-box-orient: vertical;
  line-clamp: 3;
  -webkit-line-clamp: 3;
  overflow: hidden;
}

/* .now-playing__info .now-playing__artist-link (compound), not the class
 * alone. Under Vuetify 3 this was load-bearing: .text-title-large was a
 * single class at the same specificity, so without a compound selector to
 * outrank it, whichever of the two landed later in the built stylesheet
 * won. Vuetify 4 puts its utilities in a cascade layer, and this scoped
 * rule is unlayered, so it now wins on that alone regardless of
 * specificity — the compound selector is belt-and-braces rather than
 * required. Kept because it costs nothing. */
.now-playing__info .now-playing__artist-link,
/* The same line where it is not a link (see the template's compact
 * branch) - only the sizing matters, and it has to be the identical
 * number: the parent's artSize measures this block's height. */
.now-playing__info .now-playing__artist-label {
  font-size: var(--now-playing-artist-size);
  /* Block, not ArtistCredit's own inline — inline elements ignore
   * vertical margin and this also keeps the centered text-align behaving
   * exactly like the plain <div> this replaced. */
  display: block;
  text-decoration: none;
  overflow-wrap: break-word;
}

.now-playing__info .now-playing__album-link {
  font-size: var(--now-playing-album-size);
  text-decoration: none;
  overflow-wrap: break-word;
}

/* Radio's own equivalent of the artist link above (a station has no
 * artist/album) — same sizing, just never a link. */
.now-playing__radio-tag {
  font-size: var(--now-playing-artist-size);
  overflow-wrap: break-word;
}

.now-playing__album-link:hover {
  color: rgb(var(--v-theme-primary));
}

/* Who wished for the song, on the party guest page only. */
.now-playing__wish {
  display: flex;
  align-items: center;
  gap: 4px;
  color: rgb(var(--v-theme-primary));
}

/* Title/artist/album otherwise inherit the desktop clamp()s above verbatim
 * — reasonable there, but on the compact container's much narrower/shorter
 * cqw/cqh this landed with artist/album reading oversized next to a title
 * that, by comparison, could afford to be a touch bigger itself. */
.now-playing__panels--compact .now-playing__info {
  max-width: 88cqw;
}

/* The heart on the left, the menu on the right, where the song lists have
 * it. Room on both sides even for one of them alone, so the text stays centred. */
.now-playing__info--actions {
  position: relative;
  padding-inline: 44px;
}

.now-playing__favorite,
.now-playing__more {
  position: absolute;
  top: 50%;
  transform: translateY(-50%);
}

.now-playing__favorite {
  left: 0;
}

.now-playing__more {
  right: 0;
}

.now-playing__panels--compact .now-playing__title {
  font-size: clamp(1.2rem, min(2.4cqw, 9cqh), 2.75rem);
  /* Two, not three: the phone shell has the artwork and the controls in
   * the same column, so a third line costs proportionally far more here. */
  line-clamp: 2;
  -webkit-line-clamp: 2;
}

.now-playing__panels--compact .now-playing__info .now-playing__artist-link,
.now-playing__panels--compact .now-playing__info .now-playing__artist-label {
  font-size: clamp(0.8rem, min(2.4cqw, 3.2cqh), 1.5rem);
}

.now-playing__panels--compact .now-playing__radio-tag {
  font-size: clamp(0.8rem, min(2.4cqw, 3.2cqh), 1.5rem);
}

.now-playing__panels--compact .now-playing__info .now-playing__album-link {
  font-size: clamp(0.68rem, min(1.8cqw, 2.4cqh), 1rem);
}

/* Beside the artwork the text may take its column's whole width (which is
 * what cqw measures here, see NowPlayingPresentation's
 * .now-playing__side-info), a step up from the upright phone's sizes. */
.now-playing__panels--landscape .now-playing__info {
  max-width: 100%;
  /* Upright the stage centres it; out here there is nothing to inherit. */
  text-align: center;
}

.now-playing__panels--landscape .now-playing__title {
  font-size: clamp(1.25rem, 6cqw, 2rem);
}

.now-playing__panels--landscape .now-playing__info .now-playing__artist-link,
.now-playing__panels--landscape .now-playing__info .now-playing__artist-label,
.now-playing__panels--landscape .now-playing__radio-tag {
  font-size: clamp(0.9rem, 3.6cqw, 1.25rem);
}

.now-playing__panels--start,
.now-playing__panels--start .now-playing__panel {
  align-items: flex-start;
}

.now-playing__panels--start .now-playing__next-up-line {
  left: 0;
  transform: none;
}

.now-playing__panels--start .now-playing__info {
  text-align: left;
}

.now-playing__panels--mini-cover .now-playing__panel {
  min-width: 0;
  max-width: 100%;
  flex-direction: row;
  align-items: flex-end;
  gap: 14px;
}

.now-playing__panels--mini-cover .now-playing__info {
  min-width: 0;
}

/* The eyebrow, the title and the artist line, evenly spaced. The parent's
 * artSize counts on this block's height, so the gaps live here as one rule
 * rather than as a margin on each line. */
.now-playing__info > * {
  margin-bottom: 8px;
}

/* The corner's labels are one ellipsised line each — a wrapped line would
 * grow the block, and with it the mini cover measured from its height. The
 * sideways phone's mini cover is measured the same way: wrapping there
 * narrowed the text, which grew the cover, which narrowed the text. */
.now-playing__panels--corner .now-playing__info > *,
.now-playing__panels--mini-cover .now-playing__info > * {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* The title drops its three-line clamp for that single line (see its own
 * rule), and the album link has to be a real block for the ellipsis to
 * apply at all — text-overflow does nothing on an inline box. */
.now-playing__panels--corner .now-playing__title,
.now-playing__panels--mini-cover .now-playing__title {
  display: block;
}

.now-playing__panels--corner .now-playing__album-link,
.now-playing__panels--mini-cover .now-playing__album-link {
  display: block;
}

/* Allowed to shrink so the next-up panel has something to bite into instead
 * of overflowing the row. */
.now-playing__panels--corner {
  min-width: 0;
  max-width: 100%;
}

/* A card is as wide as its own text wants, not a forced equal share: while
 * the row has room the two cards keep their natural, possibly different
 * widths. Only when it runs out do they give, and it is the wider card that
 * gives first - a flex-basis of 0 grows both into the free space equally,
 * but max-content caps that growth at what each card actually needs, so the
 * narrower one stops growing (and later stops shrinking) at its own width
 * while the wider one takes the rest. min-width: 0 lets a card and its
 * labels shrink below their content and ellipsise. */
.now-playing__panels--corner .now-playing__panel {
  flex: 1 1 0;
  min-width: 0;
  max-width: max-content;
}

.now-playing__panels--corner .now-playing__info {
  min-width: 0;
}
</style>
