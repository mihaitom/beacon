<template>
  <v-avatar v-if="rounded" :size="sizeCss" rounded="0">
    <img
      v-if="src"
      ref="image"
      :src="src"
      alt=""
      :decoding="decoding"
      class="cover-image"
      :class="imageClasses"
      @load="onLoad"
      @error="onError"
    />
    <img v-if="previewShown" :src="lazySrc" alt="" class="cover-image" :class="previewClasses" />
    <v-skeleton-loader
      v-if="skeletonShown"
      type="image"
      :boilerplate="still"
      class="cover-art-skeleton"
      :class="{ 'cover-layer--leaving': loaded }"
    />
    <v-icon v-else-if="empty" :size="iconSizeCss(0.6)" :icon="fallbackIcon" />
  </v-avatar>
  <div v-else class="cover-art" :style="{ width: sizeCss, height: sizeCss }">
    <!-- The same layers as above. They fill this box instead of being given
     - its size: a CSS transition on the box (Now Playing's artwork shrinking
     - for the lyrics) carries them along. Inside the box rather than above
     - it: a comment between the two branches would make this one a fragment,
     - and CoverArt observes this element. -->
    <img
      v-if="src"
      ref="image"
      :src="src"
      alt=""
      :decoding="decoding"
      class="cover-image"
      :class="imageClasses"
      @load="onLoad"
      @error="onError"
    />
    <img v-if="previewShown" :src="lazySrc" alt="" class="cover-image" :class="previewClasses" />
    <v-skeleton-loader
      v-if="skeletonShown"
      type="image"
      :boilerplate="still"
      class="cover-art-skeleton"
      :class="{ 'cover-layer--leaving': loaded }"
    />
    <div v-else-if="empty" class="cover-art-fallback">
      <v-icon :size="iconSizeCss(0.5)" :icon="fallbackIcon" />
    </div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { isScrolling } from '@/services/scrolling'

/** How long an arriving image takes to fade in, as in the styles below. */
const FADE_MS = 300

/** How a cover looks: the box, the image, the skeleton while one is on its
 * way and the icon when there is none. Knows nothing about where the image
 * comes from, so the app's batched CoverArt and the party guest page's
 * GuestCover draw the very same thing - the guest bundle must not carry
 * CoverArt's library store, and a second copy of this markup is what kept
 * drifting.
 *
 * Plain images rather than v-img: its transitions and wrappers came to sixteen
 * components per cover, and a page of rows holds dozens of covers. */
export default {
  name: 'CoverFrame',
  props: {
    /** The image to show, or null while there is none. */
    src: {
      type: String as PropType<string | null>,
      default: null,
    },
    /** A smaller copy shown until `src` has decoded - see CoverArt's own. */
    lazySrc: {
      type: String,
      default: '',
    },
    /** Still fetching: a skeleton rather than the fallback icon. */
    pending: {
      type: Boolean,
      default: false,
    },
    /** A skeleton that does not move, for a cover nobody can see: the
     * browser animates the ones off screen too, and the few hundred of a
     * long playlist took most of every frame. */
    still: {
      type: Boolean,
      default: false,
    },
    /** Show the image as soon as it has decoded, without fading it in: for
     * one that was there all along. */
    instant: {
      type: Boolean,
      default: false,
    },
    /** Pixels, or a whole CSS size (e.g. "70vh") used as-is. */
    size: {
      type: [Number, String] as PropType<number | string>,
      default: 160,
    },
    rounded: {
      type: Boolean,
      default: false,
    },
    contain: {
      type: Boolean,
      default: false,
    },
    fallbackIcon: {
      type: String,
      default: 'mdi-album',
    },
  },
  emits: ['error'],
  data() {
    return {
      // The image has arrived and is decoded. Until then it is transparent:
      // what it is replacing stays on screen, and one that fails never shows
      // the browser's broken-image icon.
      loaded: false,
      // It has also finished fading in, so whatever was there before can go.
      settled: false,
      fadeTimer: null as number | null,
    }
  },
  computed: {
    /** Once there is an image on screen, another one put in its place (a
     * larger copy for a larger box) has to be painted in the same frame, or
     * the cover blinks. */
    decoding(): 'async' | 'sync' {
      return this.loaded ? 'sync' : 'async'
    },
    previewShown(): boolean {
      return !!this.lazySrc && !this.settled
    },
    skeletonShown(): boolean {
      return !this.lazySrc && !this.settled && (!!this.src || this.pending)
    },
    empty(): boolean {
      return !this.src && !this.lazySrc && !this.pending
    },
    imageClasses(): Record<string, boolean> {
      return {
        'cover-image--contain': this.contain,
        'cover-image--waiting': !this.loaded,
        'cover-image--arriving': this.loaded && !this.settled,
      }
    },
    previewClasses(): Record<string, boolean> {
      return {
        'cover-image--contain': this.contain,
        'cover-image--preview': true,
        'cover-layer--leaving': this.loaded,
      }
    },
    // This component's own CSS box (width/height, both branches) — a
    // number needs "px" appended, a string (already a full CSS value) is
    // used as-is.
    sizeCss(): string {
      return typeof this.size === 'number' ? `${this.size}px` : this.size
    },
  },
  watch: {
    src(src: string | null) {
      if (!src) this.reset()
    },
  },
  beforeUnmount() {
    this.stopFade()
  },
  methods: {
    stopFade() {
      if (this.fadeTimer !== null) window.clearTimeout(this.fadeTimer)
      this.fadeTimer = null
    },
    reset() {
      this.stopFade()
      this.loaded = false
      this.settled = false
    },
    async onLoad(event: Event) {
      if (this.loaded) return
      const image = event.target as HTMLImageElement
      const src = image.src
      try {
        await image.decode()
      } catch {
        // Replaced in the meantime, or a format decode() has no answer for:
        // it did load, so it can be shown.
      }
      if (this.loaded || this.$refs.image !== image || image.src !== src) return
      this.loaded = true
      // While scrolling, the fades of all the covers coming in were most of
      // what made the page stutter, and nobody can see them.
      if (this.instant || isScrolling()) {
        this.settled = true
        return
      }
      this.fadeTimer = window.setTimeout(() => {
        this.fadeTimer = null
        this.settled = true
      }, FADE_MS)
    },
    onError() {
      this.reset()
      this.$emit('error')
    },
    // Fallback icon's proportional size (0.6 for the rounded avatar
    // variant, 0.5 for the plain box — see the template). CSS calc(),
    // not arithmetic on `size` directly, so this still works when `size`
    // is a viewport-relative string rather than a plain pixel number.
    iconSizeCss(fraction: number): string {
      return typeof this.size === 'number'
        ? `${this.size * fraction}px`
        : `calc(${this.size} * ${fraction})`
    },
  },
}
</script>

<style scoped>
.cover-art {
  position: relative;
  border-radius: 4px;
  overflow: hidden;
  background: rgba(var(--v-theme-on-surface), 0.06);
}

/* In the order v-img stacked them: the image at the bottom, what it replaces
 * fading out above it. */
.cover-image {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.cover-image--contain {
  object-fit: contain;
}

.cover-image--waiting {
  opacity: 0;
}

/* Animations, not transitions: a transition needs a frame drawn without the
 * image first, and one from memory has often loaded before that. It would
 * appear without a fade. */
.cover-image--arriving {
  animation: cover-fade-in 0.3s cubic-bezier(0.4, 0, 0.2, 1);
}

.cover-image--preview {
  filter: blur(4px);
}

.cover-layer--leaving {
  opacity: 0;
  animation: cover-fade-out 0.3s cubic-bezier(0.4, 0, 0.2, 1);
}

@keyframes cover-fade-in {
  from {
    opacity: 0;
  }
}

@keyframes cover-fade-out {
  from {
    opacity: 1;
  }
}

@media (prefers-reduced-motion: reduce) {
  .cover-image--arriving,
  .cover-layer--leaving {
    animation: none;
  }
}

.cover-art-fallback {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  color: rgba(var(--v-theme-on-surface), 0.3);
}

/* Shown until the image is there to be seen - without this, the cover
 * briefly renders empty between "data arrived" and "image arrived". */
.cover-art-skeleton {
  /* Its shimmer has a z-index of its own, which would lift it over a button
   * on the cover. */
  z-index: 0;
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  border-radius: 0;
}

.cover-art-skeleton :deep(.v-skeleton-loader__bone) {
  margin: 0;
  width: 100%;
  height: 100%;
}
</style>
