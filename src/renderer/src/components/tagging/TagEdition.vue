<template>
  <button
    type="button"
    class="tag-edition"
    :class="{ 'tag-edition--picked': picked }"
    :aria-pressed="picked"
    @click="$emit('pick')"
  >
    <span class="tag-edition__cover">
      <img v-if="cover" :src="cover" alt="" class="tag-edition__image" />
      <v-icon v-else icon="mdi-album" size="36" />
      <v-progress-circular
        v-if="loading"
        indeterminate
        size="28"
        width="3"
        color="primary"
        class="tag-edition__loading"
      />
    </span>
    <span class="tag-edition__text">
      <span class="text-body-medium tag-edition__artist" :title="edition.artist">
        {{ edition.artist }}
      </span>
      <span class="text-body-medium" :title="name">{{ name }}</span>
      <span class="text-body-small text-medium-emphasis" :title="released">{{ released }}</span>
      <span class="text-body-small text-medium-emphasis" :title="pressing">{{ pressing }}</span>
      <span v-if="there" class="text-body-small tag-edition__there" :title="there">
        {{ there }}
      </span>
      <span class="tag-edition__bar" aria-hidden="true">
        <span
          v-if="fit"
          class="tag-edition__fits"
          :style="{ width: `${(fit.fits / fit.files) * 100}%` }"
        />
        <span
          v-if="fit"
          class="tag-edition__off"
          :style="{ width: `${(fit.off / fit.files) * 100}%` }"
        />
      </span>
      <span class="text-body-small">
        <span v-if="fit" :class="`tag-edition__say--${verdict}`">
          {{ $t('tagging.fit.files', { n: $n(fit.fits), total: $n(fit.files) }) }}
        </span>
        <span v-else class="text-medium-emphasis">
          {{ comparing ? $t('tagging.fit.comparing') : $t('tagging.fit.notCompared') }}
        </span>
      </span>
    </span>
  </button>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { EditionFit, ReleaseCandidate } from '@/services/connect/tagging'
import { editionCover } from '@/services/library/editionCovers'
import { countryName } from '@/services/library/releaseCountries'
import { releaseTypeName } from '@/services/library/releaseTypes'
import { verdictOf } from '@/services/library/tagFit'

/** A release for the whole world may list a hundred. */
const COUNTRIES_SHOWN = 3

/** One release the files could be: whose it is, when and where it came out,
 * and how many of the files it fits. All are as high as each other, so what
 * does not fit on its line is cut and said on hover. */
export default {
  name: 'TagEdition',
  props: {
    edition: { type: Object as PropType<ReleaseCandidate>, required: true },
    /** Null until it was compared with the files. */
    fit: { type: Object as PropType<EditionFit | null>, default: null },
    /** That is still to come. */
    comparing: { type: Boolean, default: false },
    picked: { type: Boolean, default: false },
    loading: { type: Boolean, default: false },
  },
  emits: ['pick'],
  data() {
    return { cover: '', left: new AbortController() }
  },
  computed: {
    /** With what sort of edition it is, where that is not simply the album. */
    name(): string {
      const { title, disambiguation, types } = this.edition
      const special =
        types.length > 1 || (types[0] && types[0].toLowerCase() !== 'album')
          ? types.map((type) => releaseTypeName(type, this.$t, this.$te)).join(' + ')
          : ''
      return [title, disambiguation, special].filter(Boolean).join(' · ')
    },
    released(): string {
      const { countries, date, trackCount } = this.edition
      const more = countries.length - COUNTRIES_SHOWN
      const named = countries
        .slice(0, COUNTRIES_SHOWN)
        .map((code) => countryName(code, this.$i18n.locale, this.$t))
        .join(', ')
      const songs = this.$t('tagging.match.songCount', { n: this.$n(trackCount) }, trackCount)
      return [songs, date.slice(0, 4), more > 0 ? `${named} +${this.$n(more)}` : named]
        .filter(Boolean)
        .join(' · ')
    },
    pressing(): string {
      const { formats, label, catalogNumber, source } = this.edition
      const from = source ? this.$t(`tagging.single.from.${source}`) : ''
      const own = this.edition.own ? this.$t('tagging.match.own') : ''
      return [own, from, formats, [label, catalogNumber].filter(Boolean).join(' ')]
        .filter(Boolean)
        .join(' · ')
    },
    /** Picking it puts the songs into that album. */
    there(): string {
      const { there, trackCount } = this.edition
      if (!there) return ''
      const counts = { n: this.$n(there.songs), total: this.$n(trackCount) }
      return there.completes
        ? this.$t('tagging.match.completes', counts)
        : this.$t('tagging.match.there', counts)
    },
    verdict(): string {
      return this.fit ? verdictOf(this.fit.fits, this.fit.files) : ''
    },
  },
  async created() {
    try {
      this.cover = await editionCover(this.edition.id, this.left.signal)
    } catch (error) {
      if (this.left.signal.aborted) return
      // Only there to recognise the edition by.
      console.warn('[tagging] no small cover:', error)
    }
  },
  beforeUnmount() {
    this.left.abort()
  },
}
</script>

<style scoped>
.tag-edition {
  --edition-height: 140px;

  appearance: none;
  display: flex;
  align-items: stretch;
  gap: 14px;
  width: 100%;
  height: var(--edition-height);
  padding: 0;
  overflow: hidden;
  border: 1px solid transparent;
  border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), 0.03);
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition:
    background 0.15s ease,
    border-color 0.15s ease;
}

.tag-edition:hover {
  background: var(--beacon-hover);
}

.tag-edition:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}

.tag-edition--picked {
  border-color: rgba(var(--v-theme-primary), 0.45);
  background: rgba(var(--v-theme-primary), 0.1);
}

.tag-edition__cover {
  position: relative;
  display: grid;
  flex: none;
  place-items: center;
  width: var(--edition-height);
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.35);
}

.tag-edition__image {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.tag-edition__loading {
  position: absolute;
  padding: 4px;
  border-radius: 50%;
  background: rgba(0, 0, 0, 0.55);
}

.tag-edition__text {
  display: flex;
  flex: 1;
  flex-direction: column;
  justify-content: center;
  min-width: 0;
  padding-inline-end: 12px;
}

.tag-edition__text > * {
  flex: none;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag-edition__artist {
  font-weight: 600;
}

.tag-edition__there {
  font-weight: 600;
  color: rgb(var(--v-theme-primary));
}

.tag-edition__bar {
  display: flex;
  height: 4px;
  margin: 8px 0 4px;
  border-radius: 2px;
  background: rgba(var(--v-theme-on-surface), 0.1);
}

.tag-edition__fits {
  background: rgb(var(--v-theme-success));
}

.tag-edition__off {
  background: rgb(var(--v-theme-error));
}

.tag-edition__say--all {
  color: rgb(var(--v-theme-success));
}

.tag-edition__say--partly {
  color: rgb(var(--v-theme-warning));
}

.tag-edition__say--doubtful,
.tag-edition__say--wrong {
  color: rgb(var(--v-theme-error));
}
</style>
