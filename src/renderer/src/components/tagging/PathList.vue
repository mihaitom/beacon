<template>
  <div class="path-list">
    <div v-if="failure" class="path-list__failure">
      <p class="text-body-small text-error" role="alert">{{ failure }}</p>
      <v-btn variant="text" size="small" @click="fetchAround(top)">{{ $t('common.retry') }}</v-btn>
    </div>
    <!-- Each row says it too, for a screen reader and where it is narrow. -->
    <div v-if="heads" class="path-list__heads text-body-small" aria-hidden="true">
      <span>{{ heads.from }}</span>
      <span>{{ heads.wanted }}</span>
    </div>
    <v-virtual-scroll
      ref="scroller"
      :items="indexes"
      :height="Math.min(total * ROW, HEIGHT)"
      :item-height="ROW"
      class="beacon-panel beacon-panel--flush path-list__rows"
      tabindex="0"
      role="list"
      :aria-label="label"
      @scroll.passive="onScroll"
    >
      <template #default="{ item: index }">
        <div
          class="path-list__row"
          :class="{ 'path-list__row--staying': heads }"
          role="listitem"
          :aria-setsize="total"
          :aria-posinset="index + 1"
          :aria-label="rows[index] ? undefined : $t('common.loading')"
        >
          <template v-if="rows[index] && heads">
            <span class="path-list__song" :title="rows[index].from">
              <span class="path-list__name text-body-medium">{{ fileName(rows[index].from) }}</span>
              <span class="path-list__name text-body-small text-medium-emphasis">
                {{ folderOf(rows[index].from).slice(0, -1) }}
              </span>
            </span>
            <span class="path-list__name text-body-medium" :title="rows[index].wanted">
              <span class="path-list__label">{{ heads.wanted }}: </span>{{ rows[index].wanted }}
            </span>
          </template>
          <template v-else-if="rows[index]">
            <span class="path-list__line text-body-small" :title="rows[index].from">
              <span class="path-list__folder">{{ folderOf(rows[index].from) }}</span>
              <span class="path-list__file">{{ fileName(rows[index].from) }}</span>
            </span>
            <span
              v-if="rows[index].to"
              class="path-list__line text-body-medium"
              :title="rows[index].to"
            >
              <v-icon icon="mdi-arrow-right" size="16" :aria-label="$t('tagging.rename.to')" />
              <span class="path-list__folder">{{ folderOf(rows[index].to) }}</span>
              <span class="path-list__file">{{ fileName(rows[index].to) }}</span>
            </span>
            <span
              v-if="rows[index].note"
              class="path-list__note text-body-small text-warning"
              :title="rows[index].note"
            >
              {{ rows[index].note }}
            </span>
          </template>
          <span v-else class="path-list__blank" />
        </div>
      </template>
    </v-virtual-scroll>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { describeTagError } from '@/services/connect/tagging'
import { fileName } from '@/services/library/tagEditing'

export interface PathRow {
  from: string
  to?: string
  /** Why it stayed. */
  note?: string
  /** What the second column says of one that stays. */
  wanted?: string
}

/** Every row is this high: only then does a list whose rows are not there
 * yet know where each one is. */
const ROW = 72
const HEIGHT = 480
const PAGE = 200
/** How long scrolling rests before rows are asked for: dragging through
 * thousands must not fetch everything on the way. */
const REST_MS = 80

/**
 * Any number of files with where each goes. Only the rows in view are
 * drawn, and only the pages looked at are fetched.
 */
export default {
  name: 'PathList',
  props: {
    total: { type: Number, required: true },
    load: {
      type: Function as PropType<(offset: number, limit: number) => Promise<PathRow[]>>,
      required: true,
    },
    label: { type: String, required: true },
    /** For files that stay: what the two columns are. */
    heads: { type: Object as PropType<{ from: string; wanted: string } | null>, default: null },
  },
  data() {
    return {
      ROW,
      HEIGHT,
      rows: {} as Record<number, PathRow>,
      /** Pages under way, by where they start. */
      asked: new Set<number>(),
      failure: '',
      timer: null as ReturnType<typeof setTimeout> | null,
      top: 0,
      // An answer can come after the list was closed.
      gone: false,
    }
  },
  computed: {
    indexes(): number[] {
      return Array.from({ length: this.total }, (_, index) => index)
    },
  },
  created() {
    void this.fetchAround(0)
  },
  beforeUnmount() {
    this.gone = true
    if (this.timer !== null) clearTimeout(this.timer)
  },
  methods: {
    fileName,
    folderOf(path: string): string {
      return path.slice(0, path.lastIndexOf('/') + 1)
    },
    onScroll(event: Event): void {
      this.top = (event.target as HTMLElement).scrollTop
      if (this.timer !== null) clearTimeout(this.timer)
      this.timer = setTimeout(() => void this.fetchAround(this.top), REST_MS)
    },
    async fetchAround(top: number): Promise<void> {
      // Half a view ahead both ways.
      const first = Math.max(0, Math.floor((top - HEIGHT / 2) / ROW))
      const last = Math.min(this.total - 1, Math.ceil((top + HEIGHT * 1.5) / ROW))
      const asks: Promise<void>[] = []
      for (let page = Math.floor(first / PAGE); page <= Math.floor(last / PAGE); page++) {
        const offset = page * PAGE
        if (!this.rows[offset] && !this.asked.has(offset)) asks.push(this.fetchPage(offset))
      }
      this.failure = ''
      await Promise.all(asks)
    },
    async fetchPage(offset: number): Promise<void> {
      this.asked.add(offset)
      try {
        const rows = await this.load(offset, PAGE)
        rows.forEach((row, index) => {
          this.rows[offset + index] = row
        })
      } catch (error) {
        if (!this.gone) this.failure = describeTagError(error, this.$t)
      } finally {
        this.asked.delete(offset)
      }
    },
  },
}
</script>

<style scoped>
.path-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
}

/* Low enough for the dialog around it not to scroll as well. */
.path-list__rows {
  max-height: 45vh;
  /* The flush panel cuts off what is outside it, and with that scrolling. */
  overflow-y: auto;
}

.path-list__line .v-icon {
  flex: none;
  margin-right: 6px;
}

.path-list__failure {
  display: flex;
  align-items: center;
  gap: 8px;
}

.path-list__rows:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.path-list__row {
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 2px;
  height: 72px;
  padding: 0 14px;
  border-bottom: 1px solid var(--beacon-hairline);
}

.path-list__heads,
.path-list__row--staying {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 2px 24px;
  align-items: center;
  align-content: center;
}

.path-list__heads {
  padding: 0 15px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.path-list__song {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.path-list__name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.path-list__label {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
}

@container (max-width: 640px) {
  .path-list__heads {
    display: none;
  }

  .path-list__row--staying {
    grid-template-columns: minmax(0, 1fr);
    gap: 0;
  }

  .path-list__song {
    gap: 0;
  }

  .path-list__label {
    position: static;
    clip-path: none;
  }
}

.path-list__line {
  display: flex;
  align-items: center;
  min-width: 0;
  white-space: pre;
}

/* The file's name says more than its folders, so those give way first. */
.path-list__folder {
  flex: 0 1000 auto;
  min-width: 2.5em;
  overflow: hidden;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
  text-overflow: ellipsis;
}

.path-list__folder:empty {
  min-width: 0;
}

.path-list__file,
.path-list__note {
  flex: 0 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.path-list__file {
  white-space: pre;
}

.path-list__blank {
  width: 60%;
  height: 12px;
  border-radius: 6px;
  background: rgba(var(--v-theme-on-surface), 0.08);
}
</style>
