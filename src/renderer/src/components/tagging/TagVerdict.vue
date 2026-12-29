<template>
  <section class="beacon-panel tag-verdict" :class="`tag-verdict--${verdict}`">
    <v-icon :icon="ICONS[verdict]" size="28" class="tag-verdict__icon" />
    <div class="tag-verdict__text">
      <h2 class="tag-verdict__title">{{ $t(`tagging.fit.verdict.${verdict}`) }}</h2>
      <p class="text-body-medium text-medium-emphasis">{{ facts }}</p>
    </div>
    <slot :verdict="verdict" />
  </section>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { ReleaseMatch, TagFile, TrackFit } from '@/services/connect/tagging'
import { belongs, doubtOf, fitOf, verdictOf, type Verdict } from '@/services/library/tagFit'

const ICONS: Record<Verdict, string> = {
  all: 'mdi-check-circle-outline',
  partly: 'mdi-alert-circle-outline',
  doubtful: 'mdi-alert-circle-outline',
  wrong: 'mdi-close-circle-outline',
}

/** Whether the files are the edition they lie beside, in a sentence and in
 * numbers. */
export default {
  name: 'TagVerdict',
  props: {
    files: { type: Array as PropType<TagFile[]>, required: true },
    match: { type: Object as PropType<ReleaseMatch>, required: true },
    /** Songs whose track was chosen by hand. */
    chosen: { type: Array as PropType<string[]>, default: () => [] },
  },
  data() {
    return { ICONS }
  },
  computed: {
    fits(): TrackFit[] {
      return this.files.map(({ id }) => fitOf(this.match, id))
    },
    fitting(): number {
      return this.fits.filter(belongs).length
    },
    verdict(): Verdict {
      return verdictOf(this.fitting, this.files.length)
    },
    facts(): string {
      const { fits, files, fitting, match } = this
      const count = (wanted: TrackFit) => fits.filter((fit) => fit === wanted).length
      const otherTitle = files.filter(
        ({ id }) => !this.chosen.includes(id) && doubtOf(match, id) === 'title',
      ).length
      const taken = new Set(files.map(({ id }) => match.pairs[id]?.track).filter(Boolean))
      const without = match.tracks.filter(({ id }) => !taken.has(id))
      const there = without.filter(({ id }) => match.there?.[id]).length
      const some = (key: string, n: number) =>
        n ? this.$t(`tagging.fit.facts.${key}`, { n: this.$n(n) }, n) : ''
      return [
        this.$t('tagging.fit.files', { n: this.$n(fitting), total: this.$n(files.length) }),
        some('title', otherTitle),
        some('length', count('length')),
        some('other', count('other')),
        some('unsure', count('unsure')),
        some('double', count('double')),
        some('none', count('none')),
        some('there', there),
        some('missing', without.length - there),
      ]
        .filter(Boolean)
        .join(' · ')
    },
  },
}
</script>

<style scoped>
.tag-verdict {
  --verdict: var(--v-theme-warning);

  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 16px;
  border-inline-start: 4px solid rgb(var(--verdict));
}

.tag-verdict--all {
  --verdict: var(--v-theme-success);
}

.tag-verdict--wrong {
  --verdict: var(--v-theme-error);
}

.tag-verdict__icon {
  color: rgb(var(--verdict));
}

.tag-verdict__text {
  flex: 1 1 260px;
  min-width: 0;
}

.tag-verdict__title {
  font-size: 1.05rem;
  font-weight: 600;
}
</style>
