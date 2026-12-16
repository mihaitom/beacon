<template>
  <!-- Each side a stack of rows whose lines run into a rail, the rail
     - joined to the centre box at its middle by a short line of its own. No
     - arrowheads: the column heads say which way it goes. On a phone one
     - column, the box first. -->
  <figure class="setup-figure" :class="{ 'setup-figure--focusing': !!lit }">
    <div
      class="setup-figure__grid"
      :class="right.length ? 'setup-figure__grid--hub' : 'setup-figure__grid--fan'"
    >
      <div class="setup-figure__head setup-figure__head--left">{{ leftHead }}</div>
      <div v-if="right.length" class="setup-figure__head setup-figure__head--right">
        {{ rightHead }}
      </div>

      <div
        v-for="side in sides"
        :key="side.name"
        class="setup-figure__side"
        :class="`setup-figure__side--${side.name}`"
      >
        <div
          v-for="(node, index) in side.nodes"
          :key="node.id"
          class="setup-figure__row"
          :class="{
            'setup-figure__row--first': index === 0,
            'setup-figure__row--last': index === side.nodes.length - 1,
            'setup-figure__row--lit': lit === node.id,
          }"
          @mouseenter="lit = node.id"
          @mouseleave="lit = null"
        >
          <div class="setup-figure__node">
            <span class="setup-figure__icon">
              <figure-icon :icon="node.icon" />
            </span>
            <span class="setup-figure__text">
              <span class="setup-figure__name">{{ node.name }}</span>
              <span class="setup-figure__sub text-body-small text-medium-emphasis">
                {{ subOf(node) }}
              </span>
            </span>
          </div>
          <span
            class="setup-figure__link"
            :class="{ 'setup-figure__link--sync': node.kind === 'sync' }"
            aria-hidden="true"
          >
            <span class="setup-figure__chip" :class="`setup-figure__tone--${node.kind}`">
              <v-icon :icon="ACCESS_KINDS[node.kind].icon" size="14" />
            </span>
          </span>
        </div>
      </div>

      <div class="setup-figure__center">
        <div class="setup-figure__group">
          <div class="setup-figure__group-head">
            <span class="setup-figure__group-icon">
              <figure-icon :icon="center.icon ?? 'mdi-server'" />
            </span>
            <span class="setup-figure__text">
              <span class="setup-figure__group-name">{{ center.name }}</span>
              <span
                v-if="center.where"
                class="setup-figure__where text-body-small text-medium-emphasis"
              >
                {{ center.where }}
              </span>
            </span>
          </div>
          <div v-for="part in center.parts ?? []" :key="part.name" class="setup-figure__part">
            <figure-icon :icon="part.icon" :size="16" class="setup-figure__part-icon" />
            <span class="setup-figure__text">
              <span class="setup-figure__part-name">{{ part.name }}</span>
              <span v-if="part.sub" class="text-body-small text-medium-emphasis">
                {{ part.sub }}
              </span>
            </span>
          </div>
          <div v-if="center.facts?.length" class="setup-figure__facts">
            <span v-for="fact in center.facts" :key="fact" class="setup-figure__fact">
              {{ fact }}
            </span>
          </div>
        </div>
      </div>
    </div>

    <div v-if="kindsUsed.length" class="setup-figure__legend">
      <span v-for="kind in kindsUsed" :key="kind" class="setup-figure__legend-item">
        <v-icon :icon="ACCESS_KINDS[kind].icon" size="13" :class="`setup-figure__tone--${kind}`" />
        {{ ACCESS_KINDS[kind].label }}
      </span>
    </div>
  </figure>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import FigureIcon from './FigureIcon.vue'
import { ACCESS_KINDS, type AccessKind, type FigureGroup, type FigureNode } from './figure'

/**
 * Who reaches an installation and what it reaches, as boxes and lines, for
 * the help (docs/styleguide.md, Figures). Without a right side it is a fan:
 * every line runs into the box.
 */
export default {
  name: 'SetupFigure',
  components: { FigureIcon },
  props: {
    leftHead: { type: String, required: true },
    rightHead: { type: String, default: '' },
    left: { type: Array as PropType<FigureNode[]>, required: true },
    right: { type: Array as PropType<FigureNode[]>, default: () => [] },
    center: { type: Object as PropType<FigureGroup>, required: true },
  },
  data() {
    return {
      lit: null as string | null,
      ACCESS_KINDS,
    }
  },
  computed: {
    sides(): { name: 'left' | 'right'; nodes: FigureNode[] }[] {
      const sides: { name: 'left' | 'right'; nodes: FigureNode[] }[] = [
        { name: 'left', nodes: this.left },
      ]
      if (this.right.length) sides.push({ name: 'right', nodes: this.right })
      return sides
    },
    kindsUsed(): AccessKind[] {
      const used = new Set([...this.left, ...this.right].map((node) => node.kind))
      return (Object.keys(ACCESS_KINDS) as AccessKind[]).filter((kind) => used.has(kind))
    },
  },
  methods: {
    subOf(node: FigureNode): string {
      const kind = node.via ?? ACCESS_KINDS[node.kind].label
      return node.sub ? `${node.sub} · ${kind}` : kind
    },
  },
}
</script>

<style scoped>
.setup-figure {
  --line: rgba(var(--v-theme-on-surface), 0.25);
  /* Between a rail and the box: the line that joins them, so the rail does
   * not run along the box's edge. */
  --stub: 22px;
  margin: 0;
  container-type: inline-size;
}

.setup-figure__grid {
  display: grid;
  align-items: center;
  gap: 4px 0;
}

.setup-figure__grid--hub {
  grid-template-columns: minmax(0, 1fr) minmax(210px, 0.95fr) minmax(0, 1fr);
}

.setup-figure__grid--fan {
  grid-template-columns: minmax(0, 1.15fr) minmax(0, 1fr);
}

.setup-figure__head {
  grid-row: 1;
  padding: 0 2px 2px;
  font-size: 0.72rem;
  font-weight: 600;
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: rgba(var(--v-theme-on-surface), 0.5);
}

.setup-figure__head--left {
  grid-column: 1;
}

.setup-figure__head--right {
  grid-column: 3;
}

.setup-figure__side {
  grid-row: 2;
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.setup-figure__side--left {
  grid-column: 1;
}

.setup-figure__side--right {
  grid-column: 3;
}

.setup-figure__center {
  position: relative;
  grid-row: 2;
  grid-column: 2;
  min-width: 0;
  padding-inline: var(--stub);
}

.setup-figure__grid--fan .setup-figure__center {
  padding-inline-end: 0;
}

/* The stubs, from the rail to the box at its middle. */
.setup-figure__center::before,
.setup-figure__center::after {
  content: '';
  position: absolute;
  top: calc(50% - 1px);
  width: var(--stub);
  border-top: 2px solid var(--line);
}

.setup-figure__center::before {
  left: 0;
}

.setup-figure__center::after {
  right: 0;
}

.setup-figure__grid--fan .setup-figure__center::after {
  display: none;
}

.setup-figure__row {
  display: grid;
  align-items: center;
  padding: 5px 0;
  transition: opacity 0.15s ease;
}

.setup-figure__side--left .setup-figure__row {
  grid-template-columns: minmax(0, 1fr) 44px;
}

.setup-figure__side--right .setup-figure__row {
  grid-template-columns: 44px minmax(0, 1fr);
}

.setup-figure__side--right .setup-figure__link {
  order: -1;
}

/* Pointing at a row lights it and its line, and the rest steps back a
 * little. */
.setup-figure--focusing .setup-figure__row {
  opacity: 0.5;
}

.setup-figure--focusing .setup-figure__row--lit {
  opacity: 1;
}

.setup-figure__row--lit .setup-figure__node {
  border-color: rgba(var(--v-theme-primary), 0.45);
  background: rgba(var(--v-theme-primary), 0.06);
}

.setup-figure__row--lit .setup-figure__chip {
  border-color: rgba(var(--v-theme-primary), 0.6);
}

/* ── a box ── */
.setup-figure__node {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  min-height: 52px;
  padding: 8px 10px;
  border-radius: 12px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.08);
  background: rgba(var(--v-theme-on-surface), 0.035);
  transition:
    background-color 0.15s ease,
    border-color 0.15s ease;
}

.setup-figure__icon,
.setup-figure__group-icon {
  flex: none;
  display: grid;
  place-items: center;
  /* Wider for the three logos of "one of these". */
  min-width: 32px;
  padding-inline: 7px;
  height: 32px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.07);
  color: rgba(var(--v-theme-on-surface), 0.75);
}

.setup-figure__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.setup-figure__name,
.setup-figure__group-name {
  font-weight: 600;
  line-height: 1.25;
  overflow-wrap: anywhere;
}

.setup-figure__sub {
  line-height: 1.35;
}

/* ── a line, with the kind of access on it ── */
.setup-figure__link {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  align-self: stretch;
  min-height: 40px;
}

.setup-figure__link::before {
  content: '';
  position: absolute;
  left: 0;
  right: 0;
  top: calc(50% - 1px);
  border-top: 2px solid var(--line);
}

/* The rail, on the side facing the box: through the row's padding, so
 * the rows' rails join. */
.setup-figure__link::after {
  content: '';
  position: absolute;
  top: -5px;
  bottom: -5px;
  border-left: 2px solid var(--line);
}

.setup-figure__side--left .setup-figure__link::after {
  right: 0;
}

.setup-figure__side--right .setup-figure__link::after {
  left: 0;
}

.setup-figure__row--first .setup-figure__link::after {
  top: calc(50% - 1px);
}

.setup-figure__row--last .setup-figure__link::after {
  bottom: calc(50% - 1px);
}

.setup-figure__row--first.setup-figure__row--last .setup-figure__link::after {
  display: none;
}

.setup-figure__link--sync::before {
  border-top-style: dashed;
}

.setup-figure__chip {
  position: relative;
  z-index: 1;
  display: grid;
  place-items: center;
  width: 26px;
  height: 26px;
  border-radius: 50%;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.14);
  background: rgb(var(--v-theme-surface-bright));
  transition: border-color 0.15s ease;
}

.setup-figure__tone--password,
.setup-figure__tone--signIn {
  color: rgb(var(--v-theme-secondary));
}

.setup-figure__tone--app {
  color: rgba(var(--v-theme-on-surface), 0.8);
}

.setup-figure__tone--key {
  color: rgb(var(--v-theme-primary));
}

.setup-figure__tone--sync {
  color: rgb(var(--v-theme-success));
}

.setup-figure__tone--server,
.setup-figure__tone--music,
.setup-figure__tone--stream {
  color: rgba(var(--v-theme-on-surface), 0.6);
}

/* ── the box every line runs into ── */
.setup-figure__group {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
  padding: 10px;
  border-radius: 14px;
  border: 1px solid rgba(var(--v-theme-primary), 0.45);
  background: rgba(var(--v-theme-primary), 0.06);
}

.setup-figure__group-head {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 2px 2px 0;
}

.setup-figure__group-icon {
  background: rgba(var(--v-theme-primary), 0.14);
  color: rgb(var(--v-theme-primary));
}

.setup-figure__where {
  overflow-wrap: anywhere;
}

.setup-figure__part {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 6px 4px 0;
  border-top: 1px solid rgba(var(--v-theme-on-surface), 0.06);
}

.setup-figure__part-icon {
  margin-top: 1px;
  color: rgba(var(--v-theme-on-surface), 0.6);
}

.setup-figure__part-name {
  font-size: 0.8125rem;
  font-weight: 600;
  line-height: 1.3;
}

.setup-figure__facts {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 6px;
  padding: 0 4px 2px;
}

.setup-figure__fact {
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 0.75rem;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.72);
}

/* ── the legend of the kinds used ── */
.setup-figure__legend {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 8px;
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid var(--beacon-hairline);
}

.setup-figure__legend-item {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: 999px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.14);
  font-size: 0.75rem;
  font-weight: 550;
  color: rgba(var(--v-theme-on-surface), 0.82);
}

/* ── a phone: one column, the box first, each side a list along a
 * vertical line, dashed for sync ── */
@container (max-width: 560px) {
  .setup-figure__grid--hub,
  .setup-figure__grid--fan {
    grid-template-columns: minmax(0, 1fr);
    gap: 6px;
  }

  .setup-figure__head,
  .setup-figure__side,
  .setup-figure__center {
    grid-row: auto;
    grid-column: 1;
  }

  .setup-figure__center {
    order: -1;
    padding-inline: 0;
  }

  .setup-figure__center::before,
  .setup-figure__center::after {
    display: none;
  }

  .setup-figure__head {
    margin-top: 8px;
  }

  .setup-figure__head--left {
    order: 0;
  }

  .setup-figure__side--left {
    order: 1;
  }

  .setup-figure__head--right {
    order: 2;
  }

  .setup-figure__side--right {
    order: 3;
  }

  .setup-figure__side .setup-figure__row {
    grid-template-columns: 26px minmax(0, 1fr);
    padding: 3px 0;
  }

  .setup-figure__side .setup-figure__link {
    order: -1;
  }

  .setup-figure__side .setup-figure__link::before,
  .setup-figure__side .setup-figure__chip {
    display: none;
  }

  .setup-figure__side .setup-figure__row .setup-figure__link::after {
    display: block;
    top: -3px;
    bottom: -3px;
    left: 12px;
    right: auto;
  }

  .setup-figure__side .setup-figure__link--sync::after {
    border-left-style: dashed;
  }
}

@media (prefers-reduced-motion: reduce) {
  .setup-figure__row,
  .setup-figure__node,
  .setup-figure__chip {
    transition: none;
  }
}
</style>
