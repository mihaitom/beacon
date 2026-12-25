<template>
  <!-- One group of duplicates on the tools page (DuplicatesSection.vue):
   - which copy to keep, and the two decisions. -->
  <div class="beacon-panel dupes__group">
    <div class="dupes__group-head">
      <span class="dupes__group-title">{{ titleOf(group) }}</span>
      <span class="text-body-small text-medium-emphasis">
        {{ $t(`tools.duplicates.kinds.${group.kind}`) }}
      </span>
    </div>
    <!-- Picked by its cover: in colour and framed the one kept, the
     - others in grey. A native radio underneath keeps the arrow keys
     - and what a screen reader says. -->
    <div
      role="radiogroup"
      :aria-label="$t('tools.duplicates.keepWhich', { title: titleOf(group) })"
      class="dupes__copies"
    >
      <label
        v-for="copy in group.songs"
        :key="copy.id"
        class="dupes__copy"
        :class="{ 'dupes__copy--kept': kept === copy.id }"
        @contextmenu.prevent="$emit('menu', $event, copy)"
      >
        <input
          :checked="kept === copy.id"
          type="radio"
          :name="`keep-${group.id}`"
          :value="copy.id"
          class="dupes__choice"
          @change="$emit('update:kept', copy.id)"
        />
        <cover-art
          :cover-art-id="copy.id"
          :size="56"
          fallback-icon="mdi-music-note"
          class="dupes__cover"
        />
        <span class="dupes__copy-text">
          <!-- Here the names are what tells the copies apart. -->
          <span v-if="group.kind === 'sound'" class="dupes__name">{{ nameOf(copy) }}</span>
          <span class="dupes__facts">
            <span
              v-for="fact in factsOf(copy, group)"
              :key="fact.key"
              class="dupes__fact"
              :class="{ 'dupes__fact--differs': fact.differs }"
            >
              {{ fact.text }}
            </span>
            <span v-if="copy.id === group.suggested" class="dupes__suggested">
              {{ $t('tools.duplicates.suggested') }}
            </span>
          </span>
          <span v-if="copy.damaged" class="text-body-small text-warning">
            {{ $t('tools.duplicates.damaged') }}
          </span>
          <span v-if="copy.misnamed" class="text-body-small text-warning">
            {{ $t('tools.duplicates.misnamed') }}
          </span>
          <span class="text-body-small text-medium-emphasis dupes__copy-path">
            {{ whereOf(copy) }}
          </span>
          <span v-if="marksOf(copy)" class="text-body-small text-medium-emphasis">
            {{ marksOf(copy) }}
          </span>
        </span>
        <!-- The same excerpt of each copy, so they can be told apart
         - by ear; the queue waits meanwhile. -->
        <v-btn
          icon="mdi-headphones"
          variant="text"
          size="small"
          :loading="listening === copy.id"
          :disabled="!canListen"
          :title="$t('tools.duplicates.listen', { what: whereOf(copy) })"
          :aria-label="$t('tools.duplicates.listen', { what: whereOf(copy) })"
          class="dupes__listen"
          @click.prevent.stop="$emit('listen', copy)"
        />
        <v-btn
          v-if="group.kind === 'sound' && copy.albumId"
          icon="mdi-pencil-outline"
          variant="text"
          size="small"
          :to="{ name: 'tag-album', params: { id: copy.albumId } }"
          :title="$t('tagging.menu')"
          :aria-label="`${$t('tagging.menu')}: ${nameOf(copy)}`"
          class="dupes__listen"
        />
      </label>
    </div>
    <p v-if="group.kind === 'sound'" class="text-body-small text-medium-emphasis dupes__losing">
      {{ $t('tools.duplicates.soundHint') }}
    </p>
    <!-- Libraries are how songs are given to some accounts and not
       - others: what they had on a copy kept where they cannot see it is
       - gone for them. -->
    <p v-if="losing.length" class="text-body-small text-warning dupes__losing">
      {{ $t('tools.duplicates.losingReach', { names: losing.join(', ') }) }}
    </p>
    <div class="dupes__actions">
      <v-btn
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-check"
        :loading="resolving"
        :disabled="acting && !resolving"
        class="dupes__resolve"
        @click="$emit('resolve')"
      >
        {{ $t('tools.duplicates.keep') }}
      </v-btn>
      <v-btn
        variant="text"
        rounded="pill"
        prepend-icon="mdi-check-all"
        :loading="parting"
        :disabled="acting && !parting"
        class="dupes__apart"
        @click="$emit('apart')"
      >
        {{ $t('tools.duplicates.apart', { n: $n(group.songs.length) }, group.songs.length - 1) }}
      </v-btn>
    </div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import CoverArt from '@/components/library/CoverArt.vue'
import type { DuplicateCopy, DuplicateGroup } from '@/services/connect/ownLibrary'
import { formatDuration, formatSampleRate, formatSize } from '@/services/library/songFormat'
import { describeHeld } from './held'

type FactKey = 'format' | 'bitrate' | 'sampleRate' | 'bitDepth' | 'duration' | 'album' | 'library'

interface CopyFact {
  key: FactKey
  text: string
  differs: boolean
}

const FACTS: { key: FactKey; always: boolean }[] = [
  { key: 'format', always: true },
  { key: 'bitrate', always: true },
  { key: 'sampleRate', always: false },
  { key: 'bitDepth', always: false },
  { key: 'duration', always: true },
  { key: 'album', always: false },
  { key: 'library', always: false },
]

function factText(copy: DuplicateCopy, key: FactKey): string | null {
  switch (key) {
    case 'format':
      return copy.suffix.toUpperCase() || null
    case 'bitrate':
      return copy.bitrate ? `${copy.bitrate} kbps` : null
    case 'sampleRate':
      return formatSampleRate(copy.sampleRate)
    case 'bitDepth':
      return copy.bitDepth ? `${copy.bitDepth} bit` : null
    case 'duration':
      return formatDuration(copy.duration)
    case 'album':
      return copy.album || null
    case 'library':
      return copy.library || null
  }
}

/** Compared as shown: two lengths a fraction of a second apart read the
 * same, and are not marked as different. */
function differingFacts(group: DuplicateGroup): Set<FactKey> {
  const keys = FACTS.map((f) => f.key).filter(
    (key) => new Set(group.songs.map((copy) => factText(copy, key))).size > 1,
  )
  return new Set(keys)
}

export default {
  name: 'DuplicateGroupCard',
  components: { CoverArt },
  props: {
    group: { type: Object as PropType<DuplicateGroup>, required: true },
    /** The copy chosen to keep. */
    kept: { type: String as PropType<string | null>, default: null },
    /** The copy whose excerpt is being fetched, in any group. */
    listening: { type: String as PropType<string | null>, default: null },
    canListen: { type: Boolean, default: true },
    resolving: { type: Boolean, default: false },
    parting: { type: Boolean, default: false },
    /** A decision under way somewhere: one at a time. */
    acting: { type: Boolean, default: false },
  },
  emits: ['update:kept', 'resolve', 'apart', 'listen', 'menu'],
  computed: {
    /** The accounts the copy chosen is out of reach of. */
    losing(): string[] {
      return this.group.songs.find((copy) => copy.id === this.kept)?.losingIfKept ?? []
    },
  },

  methods: {
    titleOf(group: DuplicateGroup): string {
      const first = group.songs.find((s) => s.id === group.suggested) ?? group.songs[0]
      return first ? this.nameOf(first) : ''
    },
    nameOf({ artist, title }: DuplicateCopy): string {
      return artist ? `${artist} – ${title}` : title
    },
    /** What tells the copies apart, in the order one picks by. Format,
     * bitrate and length always; the rest only where the copies differ,
     * since a value they share says nothing about which to keep. */
    factsOf(copy: DuplicateCopy, group: DuplicateGroup): CopyFact[] {
      const differing = differingFacts(group)
      return FACTS.flatMap(({ key, always }) => {
        const text = factText(copy, key)
        const differs = differing.has(key)
        return text && (always || differs) ? [{ key, text, differs }] : []
      })
    },
    whereOf(copy: DuplicateCopy): string {
      return [copy.path, formatSize(copy.size)].filter(Boolean).join(' · ')
    },
    marksOf(copy: DuplicateCopy): string {
      return describeHeld(copy, this.$t)
    },
  },
}
</script>

<style scoped>
/* A row's cards side by side keep their own height. */
.dupes__group {
  min-width: 0;
}

.dupes__group-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 12px;
  margin-bottom: 8px;
}

.dupes__group-title {
  font-weight: 600;
}

.dupes__copies {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.dupes__copy {
  position: relative;
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 6px 8px;
  margin: 0 -8px;
  border-radius: 10px;
  cursor: pointer;
}

.dupes__copy:hover {
  background: rgba(var(--v-theme-on-surface), 0.04);
}

/* Present for the keyboard and screen readers, shown through the cover. */
.dupes__choice {
  position: absolute;
  opacity: 0;
  pointer-events: none;
}

.dupes__cover {
  flex: none;
  border-radius: 8px;
  outline: 2px solid transparent;
  outline-offset: 2px;
  filter: grayscale(1);
  opacity: 0.55;
  transition:
    filter 0.15s,
    opacity 0.15s,
    outline-color 0.15s;
}

.dupes__copy:hover .dupes__cover {
  opacity: 0.8;
}

.dupes__copy--kept .dupes__cover,
.dupes__copy--kept:hover .dupes__cover {
  filter: none;
  opacity: 1;
  outline-color: rgb(var(--v-theme-primary));
}

.dupes__choice:focus-visible + .dupes__cover {
  outline: 2px dashed rgb(var(--v-theme-primary));
}

.dupes__copy-text {
  display: flex;
  flex: 1;
  min-width: 0;
  flex-direction: column;
  gap: 2px;
}

.dupes__listen {
  flex: none;
}

.dupes__facts {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  column-gap: 6px;
  font-variant-numeric: tabular-nums;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.dupes__fact + .dupes__fact::before {
  content: '·';
  margin-right: 6px;
  font-weight: 400;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

/* What sets this copy apart from the others in the group. */
.dupes__fact--differs {
  font-weight: 600;
  color: rgb(var(--v-theme-on-surface));
}

.dupes__name {
  font-weight: 600;
  overflow-wrap: anywhere;
}

.dupes__copy-path {
  overflow-wrap: anywhere;
}

.dupes__suggested {
  margin-left: 6px;
  font-size: 0.75rem;
  font-weight: 600;
  color: rgb(var(--v-theme-primary));
}

.dupes__losing {
  margin-top: 8px;
}

.dupes__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  margin-top: 12px;
}
</style>
