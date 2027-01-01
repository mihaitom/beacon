<template>
  <div
    class="mobile-queue-row mobile-row"
    :data-index="index"
    :class="{
      'mobile-queue-row--current': isCurrent,
      'mobile-queue-row--drag-over-before': dragOverPosition === 'before',
      'mobile-queue-row--drag-over-after': dragOverPosition === 'after',
      'mobile-queue-row--dragging': dragging,
      'mobile-queue-row--lifted': lifted,
    }"
    @click="!dragging && $emit('play')"
    @pointerdown="longPress.down($event)"
    @pointermove="longPress.move($event)"
    @pointerup="longPress.up()"
    @pointercancel="longPress.cancel()"
    @pointerleave="longPress.cancel()"
    @contextmenu="longPress.contextMenu($event)"
  >
    <div class="mobile-queue-row__index text-body-small text-medium-emphasis">
      <!-- See QueueRow.vue's identical split: `audible`, not `isCurrent`,
       - so a station playing over the queue doesn't leave a speaker icon
       - on a song nobody is hearing. -->
      <v-icon
        v-if="audible && repeatingOne"
        icon="mdi-repeat-once"
        :title="$t('player.repeatOne')"
        size="16"
        color="primary"
      />
      <v-icon v-else-if="audible" icon="mdi-volume-high" size="14" color="primary" />
      <template v-else>{{ index + 1 }}</template>
    </div>
    <cover-art
      :cover-art-id="song.coverArtId"
      :size="MOBILE_ROW_ART_SIZE"
      class="mobile-row__art mobile-queue-row__art"
    />
    <div class="mobile-row__text">
      <div class="text-body-medium" :class="{ 'text-primary': isCurrent }">
        {{ song.title }}
      </div>
      <artist-credit
        :credit="song.artist"
        :artist-id="song.artistId"
        :linked="false"
        class="text-body-small text-medium-emphasis"
      />
    </div>
    <v-btn
      icon="mdi-close"
      size="small"
      variant="text"
      :disabled="isCurrent || lockedNext"
      @click.stop="$emit('remove')"
    />
    <!-- No drag handle: the whole row is picked up (see the LongPress
     - below). Only what cannot be moved says so. -->
    <v-icon
      v-if="lockedNext"
      icon="mdi-lock-outline"
      :title="$t('queue.nextLocked')"
      size="22"
      class="mobile-queue-row__lock text-medium-emphasis"
    />
  </div>
</template>

<script lang="ts">
import ArtistCredit from '@/components/library/ArtistCredit.vue'
import CoverArt from '@/components/library/CoverArt.vue'
import { MOBILE_ROW_ART_SIZE } from './rowMetrics'
import { LongPress } from '@/services/longPress'
import { markRaw } from 'vue'
import type { Song } from '@/types/library'

export default {
  name: 'MobileQueueRow',
  components: { ArtistCredit, CoverArt },
  data() {
    return {
      MOBILE_ROW_ART_SIZE,
      lifted: false,
    }
  },
  computed: {
    /** Held still, the row lifts; moved then, it drags, and let go without
     * moving, it opens the song's actions. A computed rather than data only
     * so its callbacks can reach the component's own state; it reads
     * nothing reactive, so it is built once. */
    longPress(): LongPress {
      return markRaw(
        new LongPress(() => this.$emit('menu'), {
          enabled: () => !this.lockedNext,
          onLift: (lifted) => (this.lifted = lifted),
          onDrag: (event) => this.$emit('drag-start', event),
        }),
      )
    },
  },
  props: {
    song: {
      type: Object as () => Song,
      required: true,
    },
    index: {
      type: Number,
      required: true,
    },
    isCurrent: {
      type: Boolean,
      default: false,
    },
    /** Whether this is what's actually audible — not isCurrent's row while a
     * radio station plays over the queue, or while the picked song waits to
     * fade in over another. Only the speaker icon turns on
     * this; the highlight and the un-removable current row follow
     * isCurrent either way. */
    audible: {
      type: Boolean,
      default: false,
    },
    /** Repeat-one is on: the audible row shows that instead of the speaker. */
    repeatingOne: {
      type: Boolean,
      default: false,
    },
    // Which side of *this* row the dragged item would land on if dropped
    // right now — see services/rowReorder.ts for why a
    // single boolean isn't enough to represent that.
    dragOverPosition: {
      type: String as () => 'before' | 'after' | null,
      default: null,
    },
    dragging: {
      type: Boolean,
      default: false,
    },
    /** The mix has settled on this song as the next one: it can be neither
     * removed nor moved - see the playback store's lockedNextIndex. */
    lockedNext: {
      type: Boolean,
      default: false,
    },
  },
  emits: ['play', 'remove', 'drag-start', 'menu'],

  mounted() {
    this.longPress.bindScrollBlock(this.$el)
  },
  beforeUnmount() {
    this.longPress.dispose()
  },
}
</script>

<style scoped>
.mobile-queue-row {
  border-top: 2px solid transparent;
  touch-action: pan-y;
  /* A long press opens the song's actions, not iOS's text selection or
   * its image callout on the cover. */
  -webkit-touch-callout: none;
  -webkit-user-select: none;
  user-select: none;
}

.mobile-queue-row--current {
  background: rgba(var(--v-theme-primary), 0.08);
}

/* Doubled class, deliberately: .mobile-row (assets/base.css) now draws a
 * hairline on this same edge, and a single class would only tie with it —
 * leaving which one wins up to stylesheet order, i.e. up to a drop
 * indicator quietly rendering as a hairline. */
.mobile-queue-row--drag-over-before.mobile-queue-row--drag-over-before {
  border-top-color: rgb(var(--v-theme-primary));
}

.mobile-queue-row--drag-over-after.mobile-queue-row--drag-over-after {
  border-bottom: 2px solid rgb(var(--v-theme-primary));
}

.mobile-queue-row--dragging {
  opacity: 0.4;
}

.mobile-queue-row__index {
  flex: 0 0 20px;
  text-align: center;
}

.mobile-queue-row--lifted {
  background: rgba(var(--v-theme-primary), 0.16);
}

.mobile-queue-row__lock {
  margin-left: 4px;
}
</style>
