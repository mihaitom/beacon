<template>
  <section>
    <h3 class="eyebrow-label panel-title">{{ title }}</h3>
    <dl class="beacon-panel beacon-panel--flush info-rows">
      <template v-for="row in rows" :key="row.key">
        <dt class="info-rows__label">{{ row.label }}</dt>
        <dd v-if="row.field" class="info-rows__field">
          <slot name="field" :field="row.field" :label="row.label" />
        </dd>
        <!-- Genres and moods arrive as a list rather than one string (see
           - songDetails.ts) and read as one: three chips, not "Indie Rock,
           - Shoegaze, Dream Pop" run together in a sentence. -->
        <dd v-else-if="row.values" class="info-rows__value info-rows__chips">
          <v-chip v-for="tag in row.values" :key="tag" size="small" variant="tonal" color="primary">
            {{ tag }}
          </v-chip>
        </dd>
        <!-- Selectable, unlike the rest of the app's rows: a file path or a
           - MusicBrainz id is here to be copied out, and those same rows are
           - set in a monospaced face so the reader can tell an l from a 1
           - while doing it. -->
        <dd v-else class="info-rows__value" :class="{ 'info-rows__value--code': row.code }">
          {{ row.value }}
        </dd>
      </template>
    </dl>
  </section>
</template>

<script lang="ts">
import type { PropType } from 'vue'

export interface InfoRow {
  key: string
  label: string
  value?: string
  values?: string[]
  /** An identifier rather than prose. */
  code?: boolean
  /** Edited in place: the `field` slot draws it. */
  field?: string
}

/** Labels and values in a panel. The info dialog reads and edits a song in
 * the same rows, so turning one into the other moves nothing. */
export default {
  name: 'InfoRows',
  props: {
    title: { type: String, required: true },
    rows: { type: Array as PropType<InfoRow[]>, required: true },
  },
}
</script>

<style scoped>
/* One label width for reading and editing, whichever rows are there: the
 * values must not jump when the pencil is pressed. */
.info-rows {
  display: grid;
  grid-template-columns: 11rem minmax(0, 1fr);
  margin: 0;
}

.info-rows__label,
.info-rows__value {
  padding: 10px 18px;
  font-size: 0.8125rem;
  line-height: 1.5;
}

/* The same hairline Settings draws between two settings in a panel - one
 * rule for "these belong together but are separate entries", wherever a
 * panel holds more than one thing. */
.info-rows > * {
  border-top: 1px solid var(--beacon-hairline);
}

/* dt and dd of the first row, which have the panel's own border above them
 * already. */
.info-rows > :nth-child(-n + 2) {
  border-top: none;
}

.info-rows__label {
  color: rgba(var(--v-theme-on-surface), 0.55);
  overflow-wrap: anywhere;
}

.info-rows__value {
  margin: 0;
  min-width: 0;
  /* A file path has no spaces to break at and would otherwise push the
   * dialog wider than the window. */
  overflow-wrap: anywhere;
  user-select: text;
}

/* With the field's own padding its text stands where the value stood. */
.info-rows__field {
  margin: 0;
  min-width: 0;
  padding: 4px 8px;
}

/* Tighter than the text rows above: a chip brings its own height, and the
 * row would otherwise measure a good deal taller than its neighbours. */
.info-rows__chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  padding-top: 6px;
  padding-bottom: 6px;
}

.info-rows__value--code {
  font-family: 'JetBrains Mono', 'SF Mono', ui-monospace, monospace;
  font-size: 0.78rem;
  color: rgba(var(--v-theme-on-surface), 0.82);
}

@media (max-width: 480px) {
  .info-rows {
    grid-template-columns: minmax(0, 1fr);
  }

  .info-rows__label {
    padding-bottom: 0;
  }

  /* One column means every cell is its own row, so the separator has to be
   * drawn between *pairs* rather than between cells - the label keeps its
   * line, the value under it gives its own up. */
  .info-rows__value {
    padding-top: 2px;
  }

  .info-rows > dd {
    border-top: none;
  }
}
</style>
