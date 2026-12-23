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
      <v-icon v-else icon="mdi-album" size="22" />
    </span>
    <span class="tag-edition__text">
      <span class="text-body-medium tag-edition__name">{{ name }}</span>
      <span v-if="kind" class="text-body-small">{{ kind }}</span>
      <span class="text-body-small text-medium-emphasis tag-edition__pressing" :title="pressing">
        {{ pressing }}
      </span>
      <span v-if="edition.trackCount !== songs" class="text-body-small text-warning">
        {{ $t('tagging.match.songCount', { n: edition.trackCount }, edition.trackCount) }}
      </span>
      <span v-if="edition.own" class="text-body-small tag-edition__good">
        {{ $t('tagging.match.own') }}
      </span>
      <span v-else-if="best" class="text-body-small tag-edition__good">
        {{ $t('tagging.match.best') }}
      </span>
    </span>
    <v-progress-circular v-if="loading" indeterminate size="20" width="2" color="primary" />
  </button>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { ReleaseCandidate } from '@/services/connect/tagging'
import { editionCover } from '@/services/library/editionCovers'
import { countryName } from '@/services/library/releaseCountries'
import { releaseTypeName } from '@/services/library/releaseTypes'

/** A release for the whole world may list a hundred. */
const COUNTRIES_SHOWN = 3

/** One release of the album, named by what tells it from the others: when
 * and where it came out, then on what. */
export default {
  name: 'TagEdition',
  props: {
    edition: { type: Object as PropType<ReleaseCandidate>, required: true },
    /** How many songs the album has here. */
    songs: { type: Number, required: true },
    /** What was searched for: only another title is worth a line. */
    album: { type: String, default: '' },
    best: { type: Boolean, default: false },
    picked: { type: Boolean, default: false },
    loading: { type: Boolean, default: false },
  },
  emits: ['pick'],
  data() {
    return { cover: '', left: new AbortController() }
  },
  computed: {
    name(): string {
      const { countries, date } = this.edition
      const more = countries.length - COUNTRIES_SHOWN
      const named = countries
        .slice(0, COUNTRIES_SHOWN)
        .map((code) => countryName(code, this.$i18n.locale, this.$t))
        .join(', ')
      const where = more > 0 ? `${named} +${this.$n(more)}` : named
      return [date.slice(0, 4), where].filter(Boolean).join(' · ') || this.edition.title
    },
    /** What sort of edition, where that is not simply the album. */
    kind(): string {
      const { title, disambiguation, types } = this.edition
      const other = title.toLowerCase() !== this.album.trim().toLowerCase() ? title : ''
      const special =
        types.length > 1 || (types[0] && types[0].toLowerCase() !== 'album')
          ? types.map((type) => releaseTypeName(type, this.$t, this.$te)).join(' + ')
          : ''
      return [other, disambiguation, special].filter(Boolean).join(' · ')
    },
    pressing(): string {
      const { formats, label, catalogNumber } = this.edition
      return [formats, [label, catalogNumber].filter(Boolean).join(' ')].filter(Boolean).join(' · ')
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
  appearance: none;
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  padding: 10px 12px;
  border: 1px solid transparent;
  border-radius: 12px;
  background: none;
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
  display: grid;
  flex: none;
  place-items: center;
  width: 52px;
  height: 52px;
  overflow: hidden;
  border-radius: 6px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.35);
}

.tag-edition__image {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.tag-edition__text {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
  overflow-wrap: anywhere;
}

.tag-edition__name {
  font-weight: 600;
}

.tag-edition__good {
  color: rgb(var(--v-theme-success));
  font-weight: 600;
}

.tag-edition__pressing {
  display: -webkit-box;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}
</style>
