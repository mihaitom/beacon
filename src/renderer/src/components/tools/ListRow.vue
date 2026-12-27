<template>
  <div class="list-row" :class="{ 'list-row--current': current, 'list-row--opens': opens }">
    <span class="list-row__cover">
      <slot name="cover"><v-icon icon="mdi-music-note" size="20" /></slot>
      <listen-button v-if="load" ref="listen" on-cover :song-id="hears" :name="name" :load="load" />
    </span>
    <div class="list-row__middle">
      <component
        :is="opens ? 'button' : 'div'"
        v-bind="main"
        class="list-row__main"
        :class="{ 'list-row__main--whole': whole }"
        @click="opens && $emit('open')"
        @keydown.space="hear"
      >
        <span class="list-row__name">{{ name }}</span>
        <span v-if="line" class="text-body-small text-medium-emphasis">{{ line }}</span>
        <span
          v-if="refusal || state"
          class="text-body-small"
          :class="refusal ? 'text-error' : chosen ? 'text-primary' : 'text-medium-emphasis'"
          :role="refusal ? 'alert' : undefined"
        >
          {{ refusal || state }}
        </span>
      </component>
      <slot />
    </div>
    <v-checkbox-btn
      v-if="tickable"
      :model-value="ticked"
      :indeterminate="partly"
      :disabled="locked"
      :aria-label="$t('importing.pick', { name })"
      color="primary"
      density="compact"
      class="list-row__tick"
      @update:model-value="$emit('tick', !!$event)"
    />
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import ListenButton from '@/components/tagging/ListenButton.vue'
import type { Song } from '@/types/library'

/** An album or a song in a list to work through: its cover, which plays it,
 * which one it is, what is special about it, and a tick where it can be left
 * out. All there is to do about it is in the detail beside (ListAndDetail). */
export default {
  name: 'ListRow',
  components: { ListenButton },
  props: {
    name: { type: String, required: true },
    line: { type: String, default: '' },
    /** What sets it apart from the others in its list. */
    state: { type: String, default: '' },
    /** The state is what somebody decided. */
    chosen: { type: Boolean, default: false },
    /** Why nothing came of it, in place of the state. */
    refusal: { type: String, default: '' },
    /** Nothing is cut off: for a row inside a detail. */
    whole: { type: Boolean, default: false },
    /** A click opens its detail, which is there while it is `current`. */
    opens: { type: Boolean, default: false },
    current: { type: Boolean, default: false },
    /** What is played, without `load` nothing is. */
    hears: { type: [String, Array] as PropType<string | string[]>, default: '' },
    load: { type: Function as PropType<(() => Promise<Song[]>) | null>, default: null },
    tickable: { type: Boolean, default: false },
    ticked: { type: Boolean, default: false },
    partly: { type: Boolean, default: false },
    locked: { type: Boolean, default: false },
  },
  emits: { open: () => true, tick: (on: boolean) => typeof on === 'boolean' },
  computed: {
    main(): Record<string, unknown> {
      if (!this.opens) return {}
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

.list-row__main:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.list-row__main > * {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.list-row__main--whole > * {
  overflow-wrap: anywhere;
  white-space: normal;
}

.list-row__name {
  font-weight: 600;
}

.list-row__tick {
  flex: none;
}
</style>
