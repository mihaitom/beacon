<template>
  <div class="album-worklist">
    <div class="album-worklist__top">
      <div class="album-worklist__groups" role="group" :aria-label="label">
        <v-chip
          v-for="tab in tabs"
          :key="tab.key"
          :variant="tab.key === group ? 'flat' : 'tonal'"
          :color="tab.key === group ? 'primary' : tab.key === 'failed' ? 'error' : undefined"
          :aria-pressed="tab.key === group"
          @click="$emit('open', tab.key)"
        >
          {{ tab.title }}
          <strong class="album-worklist__count">{{ $n(tab.count) }}</strong>
        </v-chip>
      </div>
      <slot name="beside" />
    </div>

    <section class="album-worklist__group">
      <div class="album-worklist__head">
        <p class="text-body-medium text-medium-emphasis album-worklist__hint">{{ hint }}</p>
        <slot name="controls" :picked="picked" :shown="shown" />
      </div>
      <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>

      <slot v-if="!albums" name="instead" />
      <template v-else>
        <div v-if="tickable || searchable" class="library-filter album-worklist__tools">
          <v-checkbox-btn
            v-if="tickable"
            :model-value="allTicked"
            :indeterminate="picked.length > 0 && !allTicked"
            :label="
              picked.length
                ? $t('importing.picked', { n: $n(picked.length) }, picked.length)
                : $t('importing.pickAll')
            "
            color="primary"
            density="compact"
            class="album-worklist__all"
            @update:model-value="tickAll"
          />
          <v-text-field
            v-if="searchable"
            v-model="words"
            :placeholder="$t('importing.search')"
            :aria-label="$t('importing.search')"
            prepend-inner-icon="mdi-magnify"
            variant="solo-filled"
            density="compact"
            rounded="pill"
            flat
            clearable
            hide-details
            class="library-search"
          />
        </div>
        <p v-if="!shown.length" class="text-body-medium">{{ $t('importing.noHits') }}</p>
        <list-and-detail v-else :opened="opened" :current="current!.id" @close="opened = false">
          <template #list>
            <div class="beacon-panel beacon-panel--flush">
              <v-virtual-scroll
                :key="group"
                renderless
                :items="shown"
                :item-height="ROW_ESTIMATE"
                :overscan="SPARE_ROWS"
              >
                <template #default="{ item: album, itemRef }">
                  <div :ref="itemRef" class="album-worklist__row">
                    <slot
                      name="row"
                      :album="album"
                      :current="album.id === current!.id"
                      :open="() => openRow(album.id)"
                      :ticked="ticked.has(album.id)"
                      :tick="(on: boolean) => tick(album.id, on)"
                    />
                  </div>
                </template>
              </v-virtual-scroll>
            </div>
          </template>
          <template #detail><slot name="detail" :album="current!" /></template>
        </list-and-detail>
      </template>
    </section>
  </div>
</template>

<script lang="ts">
import type { PropType, SlotsType } from 'vue'
import ListAndDetail from './ListAndDetail.vue'

export interface WorkGroup {
  key: string
  title: string
  count: number
}

// Whoever fills the slots knows what kind of album it handed over; a
// component of the Options API cannot say "the same one".
// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Album = any

const ROW_ESTIMATE = 72
// Beyond the screen on both sides. What stands above the list comes and goes
// (progress, hints), which v-virtual-scroll only notices when scrolled.
const SPARE_ROWS = 5
const SEARCH_FROM = 12

/**
 * Albums something is done to many of at once, thousands if need be: one
 * group at a time, a search, a tick at each, and only the rows on screen, with
 * all about the current one beside them.
 * What is done to them is its user's (ImportSection.vue, TagBulkView.vue),
 * which gets those ticked and those shown.
 */
export default {
  name: 'AlbumWorklist',
  components: { ListAndDetail },
  props: {
    label: { type: String, required: true },
    tabs: { type: Array as PropType<WorkGroup[]>, required: true },
    group: { type: String, required: true },
    /** Of the group that is open; null for one shown in another way. */
    albums: { type: Array as PropType<Album[] | null>, default: null },
    /** What the search looks through. */
    textOf: { type: Function as PropType<(album: Album) => string>, required: true },
    tickable: { type: Boolean, default: false },
    hint: { type: String, default: '' },
    failure: { type: String, default: '' },
  },
  emits: { open: (group: string) => !!group },
  slots: Object as SlotsType<{
    beside: object
    controls: { picked: Album[]; shown: Album[] }
    instead: object
    row: {
      album: Album
      current: boolean
      open: () => void
      ticked: boolean
      tick: (on: boolean) => void
    }
    detail: { album: Album }
  }>,
  data() {
    return {
      ROW_ESTIMATE,
      SPARE_ROWS,
      words: '' as string | null,
      ticked: new Set<string>(),
      /** The album clicked last, and where it stood in the list. */
      row: '',
      at: 0,
      /** Its detail was asked for, in a window too narrow for both. */
      opened: false,
    }
  },
  computed: {
    searchable(): boolean {
      return (this.albums?.length ?? 0) > SEARCH_FROM
    },
    shown(): Album[] {
      const albums = this.albums ?? []
      const words = this.searchable ? (this.words ?? '').trim().toLocaleLowerCase() : ''
      if (!words) return albums
      return albums.filter((album) => this.textOf(album).toLocaleLowerCase().includes(words))
    },
    /** The one with its detail beside it. Once it has left the list, the one
     * that took its place. */
    current(): Album | undefined {
      const { shown } = this
      return shown.find(({ id }) => id === this.row) ?? shown[Math.min(this.at, shown.length - 1)]
    },
    /** Also those the search hides: what is done must not turn from them to
     * whatever is shown. */
    picked(): Album[] {
      return (this.albums ?? []).filter(({ id }) => this.ticked.has(id))
    },
    allTicked(): boolean {
      return this.shown.length > 0 && this.shown.every(({ id }) => this.ticked.has(id))
    },
  },
  watch: {
    group() {
      this.clear()
      this.words = ''
      this.row = ''
      this.at = 0
      this.opened = false
    },
    shown(shown: Album[]) {
      const at = shown.findIndex(({ id }) => id === this.row)
      if (at >= 0) this.at = at
      else this.opened = false
    },
  },
  methods: {
    openRow(id: string): void {
      this.row = id
      this.at = this.shown.findIndex((album) => album.id === id)
      this.opened = true
    },
    clear(): void {
      this.ticked = new Set()
    },
    tick(id: string, on: boolean): void {
      const ticked = new Set(this.ticked)
      if (on) ticked.add(id)
      else ticked.delete(id)
      this.ticked = ticked
    },
    tickAll(): void {
      const ticked = new Set(this.ticked)
      const off = this.allTicked
      for (const { id } of this.shown) {
        if (off) ticked.delete(id)
        else ticked.add(id)
      }
      this.ticked = ticked
    },
  },
}
</script>

<style scoped>
.album-worklist {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.album-worklist__top,
.album-worklist__head,
.album-worklist__tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
}

.album-worklist__top,
.album-worklist__tools {
  justify-content: space-between;
}

.album-worklist__groups {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.album-worklist__count {
  margin-inline-start: 6px;
  font-variant-numeric: tabular-nums;
}

/* A choice of words beside the groups stays on one line. */
.album-worklist :deep(.segmented__option) {
  white-space: nowrap;
}

.album-worklist__group {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.album-worklist__hint {
  flex: 1 1 280px;
  min-width: 0;
}

.album-worklist__tools {
  gap: 8px 24px;
}

.album-worklist__all {
  flex: none;
}

/* Each row is alone in the box it is measured by. Not a border: the panel's
 * edge clips it under the last one. */
.album-worklist__row {
  box-shadow: 0 1px var(--beacon-hairline);
}
</style>
