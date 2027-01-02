<template>
  <div
    class="lyrics-panel"
    :class="[
      `lyrics-panel--${variant}`,
      { 'lyrics-panel--touch': touch, 'lyrics-panel--tools-shown': toolsShown },
    ]"
  >
    <!-- One line of text for both of the states that have no lyrics to
     - show: looking for them, and not having found any.
     -
     - This used to be a column of skeleton bones while loading, which was
     - the wrong promise to make here. A skeleton stands in for content
     - whose shape is known and whose arrival is expected — neither holds
     - for lyrics: how many lines there are is unknown until they arrive,
     - and "this song has none" is a normal outcome rather than a failure
     - (see stores/lyrics.ts, which caches exactly that answer). Six bars of
     - pretend text collapsing into "no lyrics found" said the opposite.
     - There is no layout argument for them either, the way there is on a
     - shelf of cards: this panel is a fixed box, and both states fill it
     - identically. The immersive variant had already dropped the bones for
     - looking wrong over its blurred backdrop, which left the two variants
     - disagreeing; a line of text works in both. -->
    <lyrics-lines
      v-model:autoscroll-paused="autoscrollPaused"
      :lines="source.lyrics.lines"
      :synced="source.lyrics.synced"
      :position="source.position - source.lyrics.offset"
      :playing="source.playing"
      :status="source.lyrics.status"
      :variant="variant"
      :calibrating="calibrating"
      :song-key="source.lyrics.songKey"
      :interactive="source.capabilities.lyricsTools"
      @line-click="onLineClick"
      @touchmove="putToolsAway"
      @wheel="putToolsAway"
    />

    <!-- A party guest has no tools, but keeps the one control that is theirs:
     * handing the list back after scrolling it by hand. Floated where the
     * guest always showed it. -->
    <v-btn
      v-if="!source.capabilities.lyricsTools && autoscrollPaused"
      icon="mdi-format-vertical-align-center"
      size="small"
      variant="text"
      color="primary"
      class="lyrics-panel__resume-float"
      :title="$t('lyrics.resumeAutoscroll')"
      @click="resumeAutoscroll"
    />

    <!-- Without a pointer to hover with, the tools wait behind a button, and
     - only following the song again is at hand while reading. -->
    <div
      v-if="touch && source.capabilities.lyricsTools && !source.lyrics.loading && !toolsShown"
      class="lyrics-panel__float"
    >
      <v-btn
        v-if="autoscrollPaused"
        icon="mdi-format-vertical-align-center"
        size="44"
        variant="text"
        color="primary"
        class="lyrics-panel__float-btn lyrics-panel__float-resume"
        :title="$t('lyrics.resumeAutoscroll')"
        @click="resumeAutoscroll"
      />
      <v-btn
        icon="mdi-text-box-edit-outline"
        size="44"
        variant="text"
        class="lyrics-panel__float-btn lyrics-panel__tools-btn"
        :title="$t('lyrics.showTools')"
        aria-expanded="false"
        @click="toolsOpen = true"
      />
    </div>

    <!-- The host's tools. Not rendered at all for a guest, so none of this
     - markup or behaviour reaches the guest page. -->
    <div
      v-if="source.capabilities.lyricsTools && !source.lyrics.loading"
      class="lyrics-panel__toolbar"
    >
      <div class="lyrics-panel__bar" :class="{ 'lyrics-panel__bar--calibrating': calibrating }">
        <div v-if="calibrating" class="lyrics-panel__calibrate-hint">
          {{ $t('lyrics.calibrateHint') }}
        </div>

        <!-- Source and, under it, whoever the sheet names as having written
         - the song. Those credits arrive as the first few lyric lines,
         - timed milliseconds apart (see parseLrc.ts's splitOffCredits) —
         - unreadable there, so they are shown here for as long as the song
         - plays rather than thrown away. -->
        <div class="lyrics-panel__attribution">
          <a
            v-if="source.lyrics.sourceUrl"
            :href="source.lyrics.sourceUrl"
            target="_blank"
            rel="noopener"
            class="lyrics-panel__source lyrics-panel__source--link"
            :title="$t('library.viewOnService', { service: source.lyrics.sourceLabel })"
            >{{ $t('lyrics.source', { source: source.lyrics.sourceLabel }) }}</a
          >
          <span v-else-if="source.lyrics.sourceLabel" class="lyrics-panel__source">{{
            $t('lyrics.source', { source: source.lyrics.sourceLabel })
          }}</span>
          <span v-if="source.lyrics.shared" class="lyrics-panel__credit">{{
            $t('lyrics.sharedPick')
          }}</span>
          <span v-if="credits" class="lyrics-panel__credit" :title="credits">{{ credits }}</span>
        </div>

        <!-- The matched lyrics are often a slightly different edit/version
         - than this exact audio file — this is the escape hatch for "close
         - but consistently early/late", not something most songs need. -->
        <div v-if="source.lyrics.synced" class="lyrics-panel__sync">
          <!-- Only while autoscroll is off, which is exactly when it means
           - anything: scrolling by hand hands the list to the reader and
           - keeps it there (see onManualScroll), and this is how it goes
           - back to following the song. -->
          <v-btn
            v-if="autoscrollPaused && !calibrating"
            icon="mdi-format-vertical-align-center"
            size="small"
            variant="tonal"
            :density="mobile ? 'default' : 'comfortable'"
            color="primary"
            class="lyrics-panel__resume-btn"
            :title="$t('lyrics.resumeAutoscroll')"
            @click="resumeAutoscroll"
          />
          <v-btn
            icon="mdi-target"
            size="small"
            :variant="calibrating ? 'tonal' : 'text'"
            :density="mobile ? 'default' : 'comfortable'"
            :color="calibrating ? 'primary' : undefined"
            :title="$t('lyrics.calibrate')"
            @click="calibrating = !calibrating"
          />
          <div class="lyrics-panel__stepper">
            <v-btn
              icon="mdi-chevron-left"
              size="small"
              variant="text"
              :density="mobile ? 'default' : 'comfortable'"
              :title="$t('lyrics.syncEarlier')"
              @click="source.setLyricsOffset(source.lyrics.offset - 0.1)"
            />
            <button
              type="button"
              class="lyrics-panel__sync-label"
              :class="{ 'lyrics-panel__sync-label--set': source.lyrics.offset !== 0 }"
              :disabled="source.lyrics.offset === 0"
              :title="source.lyrics.offset !== 0 ? $t('lyrics.syncReset') : undefined"
              @click="source.resetLyricsOffset()"
            >
              {{ offsetLabel }}
            </button>
            <v-btn
              icon="mdi-chevron-right"
              size="small"
              variant="text"
              :density="mobile ? 'default' : 'comfortable'"
              :title="$t('lyrics.syncLater')"
              @click="source.setLyricsOffset(source.lyrics.offset + 0.1)"
            />
          </div>
        </div>

        <!-- The auto-matched lyrics can be for the wrong edit of a song
         - entirely (not just mistimed) — this is the escape hatch for that,
         - also the main way to find lyrics at all when nothing auto-matched.
         - A dropdown menu works fine with a mouse, but on a phone a floating
         - panel anchored to a small toolbar button is fiddly to hit and
         - easy to close by mis-touching; a bottom sheet gives the same list
         - full-width, thumb-reachable real estate instead. -->
        <!-- close-on-content-click stays false so scrolling and mis-taps
         - inside the list don't dismiss it; the one thing that *should*
         - close it is a pick, which closePicker() below does through this
         - v-model. -->
        <v-menu
          v-if="!mobile"
          v-model="desktopPickerOpen"
          :close-on-content-click="false"
          location="top end"
          :offset="[22, 0]"
          @update:model-value="onPickerToggle"
        >
          <template #activator="{ props: menuProps }">
            <v-btn
              v-bind="menuProps"
              size="small"
              variant="tonal"
              prepend-icon="mdi-playlist-music-outline"
              class="lyrics-panel__pick-btn"
            >
              {{ $t('lyrics.pickMatch') }}
            </v-btn>
          </template>
          <div class="lyrics-panel__picker">
            <component :is="source.lyricsCandidateComponent" @select="closePicker" />
          </div>
        </v-menu>
        <v-btn
          v-else
          variant="tonal"
          prepend-icon="mdi-playlist-music-outline"
          class="lyrics-panel__pick-btn"
          @click="openMobilePicker"
        >
          {{ $t('lyrics.pickMatch') }}
        </v-btn>
        <!-- Not where the tools are all there is, see toolsShown. -->
        <v-btn
          v-if="touch && source.lyrics.lines.length > 0"
          icon="mdi-close"
          size="small"
          variant="text"
          class="lyrics-panel__close-btn"
          :title="$t('common.close')"
          @click="closeTools"
        />
      </div>
    </div>

    <!-- @update:model-value handles *closing* (backdrop click, swipe-down —
     - v-bottom-sheet emits that itself on its own state changes) but never
     - fires for openMobilePicker()'s own opening below, which sets
     - mobilePickerOpen from the outside rather than through an interaction
     - this component initiates — see that method's own comment. -->
    <v-bottom-sheet v-if="mobile" v-model="mobilePickerOpen" @update:model-value="onPickerToggle">
      <v-card class="lyrics-panel__mobile-sheet">
        <component :is="source.lyricsCandidateComponent" @select="closePicker" />
      </v-card>
    </v-bottom-sheet>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { LyricLine } from '@/services/lyrics/parseLrc'
import LyricsLines from '@/components/lyrics/LyricsLines.vue'
import { nowPlayingSourceMixin } from '@/components/now-playing/useSource'

export default {
  name: 'LyricsPanel',
  components: { LyricsLines },
  mixins: [nowPlayingSourceMixin],
  props: {
    variant: {
      type: String as PropType<'compact' | 'immersive'>,
      default: 'compact',
    },
    // Swaps the toolbar to bigger touch targets and the match picker from
    // a v-menu dropdown to a full-width v-bottom-sheet — a floating panel
    // anchored to a small button is fine with a mouse but fiddly to hit
    // (and easy to dismiss by mis-touching) on a phone. Named for the
    // input method, not the layout — deliberately independent of `variant`,
    // since compact/immersive is about which host renders this panel, not
    // whether that host is being touched or clicked.
    mobile: {
      type: Boolean,
      default: false,
    },
  },
  data() {
    return {
      // Shared with LyricsLines (v-model): scrolling by hand there pauses
      // it, the resume button and calibration here hand it back.
      autoscrollPaused: false,
      // Armed by the target button — while true, the *next* line click
      // calibrates the offset instead of seeking (see onLineClick below).
      calibrating: false,
      // Without hover only, see `touch`.
      toolsOpen: false,
      canHover: window.matchMedia?.('(hover: hover)').matches ?? true,
      mobilePickerOpen: false,
      desktopPickerOpen: false,
    }
  },
  computed: {
    /** Nothing to hover with: the tools are opened by a button. The phone
     * layout always has it, in a narrow window too. */
    touch(): boolean {
      return this.mobile || !this.canHover
    },
    /** When the tools stay without the pointer over the panel: something of
     * theirs is under way, or there is nothing to read and picking other
     * lyrics is all there is to do. Scrolled lyrics only bring them where
     * the way back has no button of its own. */
    toolsShown(): boolean {
      return (
        this.calibrating ||
        (this.touch ? this.toolsOpen : this.autoscrollPaused) ||
        this.desktopPickerOpen ||
        this.source.lyrics.lines.length === 0
      )
    },
    credits(): string {
      return this.source.lyrics.credits.join(' · ')
    },
    // Spelled out as "later"/"earlier" rather than a +/- sign — the sign
    // requires remembering which direction it maps to (does + mean the
    // lyrics or the audio moves?); the word doesn't.
    offsetLabel() {
      const offset = this.source.lyrics.offset
      if (offset === 0) return this.$t('lyrics.sync')
      const seconds = Math.abs(offset).toFixed(1)
      return offset > 0
        ? this.$t('lyrics.laterBy', { seconds })
        : this.$t('lyrics.earlierBy', { seconds })
    },
  },
  watch: {
    // A new song: calibration and the held match candidates belong to
    // the old one. LyricsLines resets its own scroll.
    'source.lyrics.songKey'() {
      this.closeTools()
      // Scrolled by hand in the last song: this one is followed again.
      this.autoscrollPaused = this.calibrating
      this.source.clearLyricsCandidates()
      // One left open shows the new song's.
      this.onPickerToggle(this.mobilePickerOpen || this.desktopPickerOpen)
    },
    // Freeze autoscroll for the duration of calibration — the list
    // creeping along while the user is trying to click a specific line
    // would make it a moving target. Snaps back to wherever playback
    // actually is once calibration ends, whether that's from a completed
    // click (onLineClick) or the button being toggled back off.
    calibrating(active: boolean) {
      this.autoscrollPaused = active
    },
  },
  methods: {
    closeTools() {
      this.toolsOpen = false
      this.calibrating = false
    },
    /** Scrolling is reading again, unless it is for the line to calibrate
     * with. */
    putToolsAway() {
      if (!this.calibrating) this.toolsOpen = false
    },
    /** Hands the list back to playback (LyricsLines jumps to the line
     * that is playing). */
    resumeAutoscroll() {
      this.autoscrollPaused = false
    },
    // Offset-adjusted the same way activeIndex is — seeking to the line's
    // raw time would land slightly before/after it whenever a manual sync
    // correction is dialed in, undoing the point of adjusting it.
    onLineClick(line: LyricLine) {
      if (this.calibrating) {
        // Solve for the offset that makes *this* line the active one right
        // now: activeIndex compares (position - offset) against line.time,
        // so the offset that makes those equal is their difference at this
        // exact instant.
        this.source.setLyricsOffset(this.source.position - line.time)
        this.calibrating = false
        return
      }
      this.source.seek(line.time + this.source.lyrics.offset)
    },
    // Candidates are fetched on open (not eagerly) — same reasoning as
    // ensureLoaded() itself not being eager: don't hit three third-party
    // search APIs for a picker nobody opened.
    //
    // Closing deliberately keeps them: picking the right sheet usually
    // takes a few tries, and loadCandidates() hands the held list straight
    // back, so every open after the first is instant. The song-change
    // watcher above is what drops them.
    onPickerToggle(open: boolean) {
      if (open) this.source.loadLyricsCandidates()
    },
    // v-bottom-sheet only emits update:model-value for state changes it
    // initiates itself (backdrop click, swipe-down) — setting its v-model
    // from the outside, like this button click does, changes the prop but
    // never fires that event, so onPickerToggle(true) (and therefore
    // loadCandidates()) never ran; the sheet opened empty every time,
    // showing "no candidates" regardless of what was actually available.
    // Called directly here instead of relying on the event for opening.
    openMobilePicker() {
      this.mobilePickerOpen = true
      this.onPickerToggle(true)
    },
    // Both presentations at once rather than branching on `mobile`: only
    // one of the two is ever mounted, so clearing both is the cheaper
    // statement of "the picker is done".
    //
    // No onPickerToggle(false) alongside it — neither container emits
    // update:model-value for a change made from out here (see the bottom
    // sheet's own comment above), and there is nothing left to clear
    // anyway: selecting a candidate empties the list itself.
    closePicker() {
      this.mobilePickerOpen = false
      this.desktopPickerOpen = false
    },
  },
}
</script>

<style scoped>
.lyrics-panel {
  position: relative;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  /* The active line's transform: scale() (see LyricsLines.vue's .lyrics-panel__line)
   * renders past its own layout box without affecting layout — contain it
   * to the panel itself so it doesn't visually bleed into whatever sits
   * next to it (the artwork column in NowPlayingView's split layout, the
   * toolbar above it in the drawer). */
  overflow: hidden;
}

/* Over the lyrics, and out of sight until asked for: the text is what the
 * panel is for. A container, as the panel is far narrower where it is the
 * back of the flip card. */
.lyrics-panel__toolbar {
  position: absolute;
  inset: auto 0 0;
  z-index: 1;
  padding: 8px 12px 12px;
  opacity: 0;
  transform: translateY(8px);
  pointer-events: none;
  transition:
    opacity 0.15s ease,
    transform 0.15s ease;
  container-type: inline-size;
}

/* Hidden altogether, so that nothing behind the button can be focused. Under
 * a mouse the focus is what brings the tools for the keyboard. */
.lyrics-panel--touch .lyrics-panel__toolbar {
  visibility: hidden;
  transform: translateY(100%);
  transition:
    opacity 0.2s ease,
    transform 0.25s ease,
    visibility 0.25s;
}

.lyrics-panel:not(.lyrics-panel--touch):is(:hover, :focus-within) .lyrics-panel__toolbar,
.lyrics-panel.lyrics-panel--tools-shown .lyrics-panel__toolbar {
  visibility: visible;
  opacity: 1;
  transform: none;
  pointer-events: auto;
}

.lyrics-panel__float {
  position: absolute;
  right: 12px;
  bottom: 12px;
  z-index: 1;
  display: flex;
  gap: 8px;
}

.lyrics-panel__float-btn {
  background: rgba(var(--v-theme-background), 0.55);
  backdrop-filter: blur(10px);
}

.lyrics-panel__tools-btn {
  color: rgba(var(--v-theme-on-surface), 0.75);
}

.lyrics-panel__bar {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
  align-items: center;
  gap: 4px 12px;
  padding: 8px 10px 8px 16px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.14);
  border-radius: 14px;
  /* Nearly opaque: on the back of the flip card nothing is blurred. */
  background: rgba(var(--v-theme-background), 0.92);
  backdrop-filter: blur(14px) saturate(140%);
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.35);
  transition: border-color 0.15s ease;
}

.lyrics-panel__bar--calibrating {
  border-color: rgba(var(--v-theme-primary), 0.6);
}

@media (prefers-reduced-motion: reduce) {
  .lyrics-panel .lyrics-panel__toolbar {
    transition: none;
  }
}

.lyrics-panel__calibrate-hint {
  grid-column: 1 / -1;
  text-align: center;
  font-size: 0.8125rem;
  color: rgb(var(--v-theme-primary));
}

.lyrics-panel__sync {
  display: flex;
  grid-column: 2;
  align-items: center;
  justify-content: center;
  gap: 6px;
}

.lyrics-panel__stepper {
  display: flex;
  align-items: center;
  border-radius: 999px;
  background: rgba(var(--v-theme-on-surface), 0.07);
}

.lyrics-panel__sync-label {
  min-width: 5em;
  padding: 4px 2px;
  border: none;
  background: none;
  color: rgba(var(--v-theme-on-surface), 0.75);
  font: inherit;
  font-size: 0.8125rem;
  font-variant-numeric: tabular-nums;
  text-align: center;
  white-space: nowrap;
}

.lyrics-panel__sync-label--set {
  color: rgb(var(--v-theme-primary));
  font-weight: 600;
  cursor: pointer;
}

.lyrics-panel__sync-label--set:hover {
  text-decoration: line-through;
}

/* Where the guest's one control sits, with no toolbar to hold it: the
 * bottom-right corner of the panel, as the guest page always showed it. */
.lyrics-panel__resume-float {
  position: absolute;
  right: 8px;
  bottom: 8px;
  z-index: 1;
}

/* Source and credits stack, so a song with three of them doesn't push the
 * picker button off the row. */
.lyrics-panel__attribution {
  display: flex;
  grid-column: 1;
  min-width: 0;
  flex-direction: column;
  align-items: flex-start;
  /* Explicit, not inherited: the panel centres its lyric lines. */
  text-align: left;
}

.lyrics-panel__source,
.lyrics-panel__credit {
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.lyrics-panel__source {
  font-size: 0.8125rem;
  color: rgba(var(--v-theme-on-surface), 0.75);
}

.lyrics-panel__source--link {
  text-decoration: none;
}

.lyrics-panel__source--link:hover {
  color: rgb(var(--v-theme-on-surface));
  text-decoration: underline;
}

.lyrics-panel__credit {
  font-size: 0.7rem;
  color: rgba(var(--v-theme-on-surface), 0.55);
}

.lyrics-panel__pick-btn {
  grid-column: 3;
  justify-self: end;
}

/* No room for the three beside each other: the timing gets a row of its own. */
@container (max-width: 459px) {
  .lyrics-panel__bar {
    grid-template-columns: minmax(0, 1fr) auto;
  }

  .lyrics-panel__sync {
    grid-row: 2;
    grid-column: 1 / -1;
  }

  .lyrics-panel__bar--calibrating .lyrics-panel__sync {
    grid-row: 3;
  }

  .lyrics-panel__pick-btn {
    grid-column: 2;
  }

  .lyrics-panel--touch .lyrics-panel__bar {
    grid-template-columns: minmax(0, 1fr) auto auto;
  }
}

.lyrics-panel__picker {
  display: flex;
  width: min(700px, calc(100vw - 32px));
  max-height: min(620px, 70vh);
  flex-direction: column;
  overflow: hidden;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.14);
  border-radius: 16px;
  background: rgba(var(--v-theme-surface), 0.88);
  backdrop-filter: blur(20px) saturate(140%);
  box-shadow: 0 16px 48px rgba(0, 0, 0, 0.5);
}

.lyrics-panel__mobile-sheet {
  display: flex;
  max-height: 75vh;
  flex-direction: column;
}
</style>
