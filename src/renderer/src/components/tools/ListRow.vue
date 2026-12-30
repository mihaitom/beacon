<template>
  <div
    class="list-row"
    :class="{
      'list-row--current': current || (pickable && picked),
      'list-row--opens': clickable,
      'list-row--pickable': pickable,
      'list-row--muted': muted,
    }"
  >
    <span class="list-row__cover">
      <slot name="cover"><v-icon icon="mdi-music-note" size="20" /></slot>
      <listen-button v-if="load" ref="listen" on-cover :song-id="hears" :name="name" :load="load" />
    </span>
    <div class="list-row__middle">
      <component
        :is="opens || pickable ? 'button' : 'div'"
        v-bind="main"
        class="list-row__main"
        :class="{ 'list-row__main--whole': whole }"
        @click="opens ? $emit('open') : pickable && $emit('pick')"
        @keydown.space="hear"
      >
        <name-and-artist :name="name" :artist="artist" />
        <span v-if="which" class="text-body-small list-row__line">{{ which }}</span>
        <span v-if="line" class="text-body-small text-medium-emphasis list-row__line">
          {{ line }}
        </span>
        <slot name="state">
          <span
            v-if="refusal || state"
            class="text-body-small"
            :class="`text-${refusal ? 'error' : tone || (chosen ? 'primary' : 'medium-emphasis')}`"
            :role="refusal ? 'alert' : undefined"
          >
            {{ refusal || state }}
          </span>
        </slot>
      </component>
      <slot />
    </div>
    <div v-if="$slots.end" class="list-row__end"><slot name="end" /></div>
    <v-icon
      v-if="pickable"
      :icon="picked ? 'mdi-check-circle' : 'mdi-circle-outline'"
      :color="picked ? 'primary' : undefined"
      size="22"
      class="list-row__pick"
    />
    <v-checkbox-btn
      v-if="tickable"
      :model-value="ticked"
      :indeterminate="partly"
      :disabled="locked"
      :aria-label="tickLabel || $t('importing.pick', { name })"
      color="primary"
      density="compact"
      class="list-row__tick"
      @update:model-value="$emit('tick', !!$event)"
    />
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import NameAndArtist from '@/components/tools/NameAndArtist.vue'
import ListenButton from '@/components/tagging/ListenButton.vue'
import type { Song } from '@/types/library'

/** An album or a song in a list to work through: its cover, which plays it,
 * which one it is, what is special about it, and a tick where it can be left
 * out. All there is to do about it is in the detail beside (ListAndDetail).
 * There the same row is one of several to pick from. */
export default {
  name: 'ListRow',
  components: { ListenButton, NameAndArtist },
  props: {
    name: { type: String, required: true },
    artist: { type: String, default: '' },
    line: { type: String, default: '' },
    /** Tells it from another entry of the same name. */
    which: { type: String, default: '' },
    /** What sets it apart from the others in its list. */
    state: { type: String, default: '' },
    /** The state is what somebody decided. */
    chosen: { type: Boolean, default: false },
    /** The state asks for somebody, or says how it went. */
    tone: { type: String as PropType<'' | 'warning' | 'success' | 'error'>, default: '' },
    /** Why nothing came of it, in place of the state. */
    refusal: { type: String, default: '' },
    /** Nothing is cut off: for a row inside a detail. */
    whole: { type: Boolean, default: false },
    /** A click opens its detail, which is there while it is `current`. */
    opens: { type: Boolean, default: false },
    current: { type: Boolean, default: false },
    /** One of several, of which a click anywhere on the row picks this one. */
    pickable: { type: Boolean, default: false },
    picked: { type: Boolean, default: false },
    /** What is played, without `load` nothing is. */
    hears: { type: [String, Array] as PropType<string | string[]>, default: '' },
    load: { type: Function as PropType<(() => Promise<Song[]>) | null>, default: null },
    tickable: { type: Boolean, default: false },
    ticked: { type: Boolean, default: false },
    partly: { type: Boolean, default: false },
    /** What the tick does, where that is more than picking the entry. */
    tickLabel: { type: String, default: '' },
    /** Nothing is done to it, or there is no file: what the row says about
     * that stays as clear as the others, and so does its tick. */
    muted: { type: Boolean, default: false },
    /** It cannot be ticked or picked. */
    locked: { type: Boolean, default: false },
  },
  emits: { open: () => true, pick: () => true, tick: (on: boolean) => typeof on === 'boolean' },
  computed: {
    clickable(): boolean {
      return this.opens || (this.pickable && !this.locked)
    },
    main(): Record<string, unknown> {
      if (!this.opens)
        return this.pickable
          ? { type: 'button', 'aria-pressed': this.picked, disabled: this.locked }
          : {}
      return {
        type: 'button',
        'data-list-row': '',
        'aria-current': this.current || undefined,
        'aria-keyshortcuts': this.load ? 'Space' : undefined,
      }
    },
  },
  methods: {
    /** In a list gone through by keyboard; Enter opens the row. */
    hear(event: KeyboardEvent): void {
      if (!this.opens || !this.load) return
      event.preventDefault()
      if (!event.repeat) void (this.$refs.listen as InstanceType<typeof ListenButton>).toggle()
    },
  },
}
</script>

<style scoped>
.list-row {
  display: flex;
  align-items: center;
  gap: 14px;
  min-height: 68px;
  padding: 8px 14px;
}

.list-row:not(:last-child) {
  border-bottom: 1px solid var(--beacon-hairline);
}

.list-row--opens:hover {
  background: var(--beacon-hover);
}

.list-row--current,
.list-row--current:hover {
  background: rgba(var(--v-theme-primary), 0.1);
  box-shadow: inset 3px 0 rgb(var(--v-theme-primary));
}

.list-row__cover {
  position: relative;
  display: grid;
  flex: none;
  place-items: center;
  width: 44px;
  height: 44px;
  overflow: hidden;
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.35);
}

/* Only over the cover of the row pointed at or gone to by keyboard, or in all
 * of them there is something in front of the picture. Touch has no hover. */
@media (hover: hover) {
  .list-row__cover > .listen-button--on-cover {
    opacity: 0;
    transition: opacity 0.15s ease;
  }

  .list-row:hover .listen-button--on-cover,
  .list-row:has(:focus-visible) .listen-button--on-cover,
  .list-row .listen-button--playing,
  .list-row .listen-button--on-cover.v-btn--loading {
    opacity: 1;
  }
}

.list-row--muted .list-row__cover,
.list-row--muted .name-and-artist,
.list-row--muted .list-row__line {
  opacity: 0.55;
}

.list-row__middle {
  display: flex;
  flex: 1;
  flex-direction: column;
  align-items: flex-start;
  align-self: stretch;
  justify-content: center;
  min-width: 0;
}

.list-row__main {
  display: flex;
  flex-direction: column;
  justify-content: center;
  width: 100%;
  padding: 0;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: start;
}

/* The whole height of the row takes the click. */
button.list-row__main {
  flex: 1;
  cursor: pointer;
}

/* And its whole width, but for the buttons in it. */
.list-row--pickable {
  position: relative;
}

.list-row--pickable .list-row__main::after {
  position: absolute;
  inset: 0;
  content: '';
}

.list-row--pickable .list-row__cover {
  z-index: 1;
}

.list-row--pickable .list-row__cover:not(:has(button)) {
  pointer-events: none;
}

/* Vuetify's lie above, and would keep the click from the row. */
.list-row--pickable :deep(.v-icon) {
  pointer-events: none;
}

.list-row__main:disabled {
  cursor: default;
}

.list-row__main:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.list-row__main > * {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* A long name is cut off before the artist is. */
.list-row__main:not(.list-row__main--whole) > .name-and-artist {
  display: flex;
}

.list-row__main:not(.list-row__main--whole) > .name-and-artist > :deep(*) {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: pre;
}

.list-row__main:not(.list-row__main--whole) > .name-and-artist > :deep(:nth-child(2)) {
  flex: none;
  max-width: 50%;
}

.list-row__main--whole > * {
  overflow-wrap: anywhere;
  white-space: normal;
}

.list-row__end {
  display: flex;
  flex: none;
  align-items: center;
  gap: 8px;
}

.list-row__pick,
.list-row__tick {
  flex: none;
}
</style>
