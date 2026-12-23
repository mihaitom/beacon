<template>
  <div class="path-trees">
    <template v-for="side in sides" :key="side.name">
      <v-icon
        v-if="side.name === 'after'"
        icon="mdi-arrow-right"
        color="primary"
        class="path-trees__arrow"
        aria-hidden="true"
      />
      <section class="beacon-panel path-trees__side">
        <h3 class="eyebrow-label panel-title">{{ $t(`tagging.rename.${side.name}`) }}</h3>
        <ul class="path-trees__rows">
          <li
            v-for="(row, line) in side.rows"
            :key="row.key"
            class="path-trees__row text-body-medium"
            :class="`path-trees__row--${row.kind}`"
            :style="{ '--depth': row.depth }"
            :title="row.path || undefined"
            tabindex="-1"
          >
            <template v-if="row.kind === 'more'">
              <v-btn v-if="row.here" variant="text" size="small" @click="showAll($event, line)">
                {{ $t('tagging.rename.moreFiles', { n: $n(row.count) }) }}
              </v-btn>
              <!-- Only in the full list. -->
              <span v-else class="text-medium-emphasis path-trees__rest">
                {{ $t('tagging.rename.moreFiles', { n: $n(row.count) }) }}
              </span>
            </template>
            <template v-else>
              <v-icon
                :icon="iconOf(row)"
                size="18"
                class="path-trees__icon"
                :class="{ 'path-trees__icon--new': side.name === 'after' && isNew(row) }"
              />
              <span class="path-trees__name">
                <template v-for="(part, index) in row.parts" :key="index">
                  <template v-if="spaced(row, index)">{{ ' ' }}</template>
                  <component
                    :is="part.marked ? markOf(row, side.mark) : 'span'"
                    :class="{ [`path-trees__mark--${side.name}`]: part.marked }"
                    >{{ part.text }}</component
                  >
                </template>
              </span>
            </template>
          </li>
        </ul>
      </section>
    </template>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { pathTrees, type TreePlan, type TreeRow } from '@/services/library/pathTree'

/** Files before and after a renaming, as folders side by side. Only what
 * differs is coloured, as in TagChange.vue. For as many files as fit a look;
 * PathList.vue takes any number. */
export default {
  name: 'PathTrees',
  props: {
    plan: { type: Object as PropType<TreePlan>, required: true },
  },
  data() {
    // For both at once: what is compared has to be in both.
    return { all: false }
  },
  computed: {
    sides() {
      const { before, after } = pathTrees(this.plan, this.all)
      return [
        { name: 'now', mark: 'del', rows: before },
        { name: 'after', mark: 'ins', rows: after },
      ] as const
    },
  },
  watch: {
    plan() {
      this.all = false
    },
  },
  methods: {
    /** The button is gone then: the focus goes to the file in its place. */
    async showAll(event: MouseEvent, line: number): Promise<void> {
      const rows = (event.currentTarget as HTMLElement).closest('ul')
      this.all = true
      await this.$nextTick()
      ;(rows?.children[line] as HTMLElement | undefined)?.focus()
    },
    /** A folder these files leave may keep others: not struck through. */
    markOf(row: TreeRow, mark: 'del' | 'ins'): string {
      return row.kind === 'folder' && mark === 'del' ? 'span' : mark
    },
    isNew(row: TreeRow): boolean {
      return row.kind === 'folder' && row.parts.some(({ marked }) => marked)
    },
    iconOf(row: TreeRow): string {
      if (row.kind === 'folder') return 'mdi-folder'
      return row.beside ? 'mdi-file-outline' : 'mdi-music-note'
    },
    /** Between words, not before a file's ending. */
    spaced(row: TreeRow, index: number): boolean {
      return index > 0 && index < row.parts.length - 1
    },
  },
}
</script>

<style scoped>
.path-trees {
  display: grid;
  flex-shrink: 0;
  grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
  gap: 10px;
  align-items: stretch;
}

.path-trees__arrow {
  align-self: center;
}

.path-trees__rows {
  margin: 0;
  padding: 0;
  list-style: none;
}

.path-trees__row {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 4px 0 4px calc(var(--depth) * 20px);
}

.path-trees__row--file {
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.path-trees__row--more {
  /* The button's text under the names, not its edge. */
  margin-left: 14px;
}

.path-trees__icon {
  flex: none;
  margin-top: 1px;
  opacity: 0.6;
}

.path-trees__icon--new {
  color: rgb(var(--v-theme-primary));
  opacity: 1;
}

.path-trees__row:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.path-trees__rest {
  /* Where the button's text is. */
  padding-left: 12px;
}

.path-trees__name {
  /* Two spaces instead of one are a change as well. */
  white-space: pre-wrap;
  min-width: 0;
  overflow-wrap: anywhere;
}

.path-trees__mark--now {
  color: rgba(var(--v-theme-on-surface), 0.5);
  text-decoration-color: rgb(var(--v-theme-error));
}

.path-trees__mark--after {
  color: rgb(var(--v-theme-success));
  text-decoration: none;
}

/* Measured on the dialog's text. */
@container (max-width: 639px) {
  .path-trees {
    grid-template-columns: minmax(0, 1fr);
  }

  .path-trees__arrow {
    justify-self: center;
    transform: rotate(90deg);
  }
}
</style>
