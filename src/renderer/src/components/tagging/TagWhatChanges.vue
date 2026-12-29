<template>
  <section>
    <segmented-control
      v-if="mode"
      :model-value="mode"
      :options="modes"
      :label="$t('tagging.bulk.mode.label')"
      dense
      class="tag-what__mode"
      @update:model-value="$emit('update:mode', $event)"
    />
    <component
      :is="folds ? 'button' : 'div'"
      v-bind="folds ? { type: 'button', 'aria-expanded': open } : {}"
      class="tag-what__head"
      @click="folds && (open = !open)"
    >
      <h2 class="eyebrow-label">{{ $t('tagging.whatChanges') }}</h2>
      <span v-if="folds" class="text-body-small text-medium-emphasis tag-what__summary">
        {{ summary }}
      </span>
      <v-icon v-if="folds" :icon="open ? 'mdi-chevron-up' : 'mdi-chevron-down'" size="20" />
    </component>
    <div v-if="open || !folds">
      <p v-if="!groups.length" class="text-body-medium text-medium-emphasis">
        {{ $t('tagging.noChanges') }}
      </p>
      <ul class="tag-what__cards">
        <li
          v-for="group in shownGroups"
          :key="group.key"
          :class="{ 'tag-what__wide': isLong(group) }"
        >
          <component
            :is="ticks ? 'label' : 'div'"
            class="tag-what__card"
            :class="{ 'tag-what__card--off': unticked.includes(group.key) }"
          >
            <span class="tag-what__card-text">
              <span class="text-body-small text-medium-emphasis">
                {{ $t(`tagging.fields.${labelOf(group)}`) }}
              </span>
              <span v-if="group.change" class="text-body-medium tag-what__value">
                <span v-if="!group.change.before.length" class="tag-what__empty">
                  {{ $t('tagging.empty') }}
                </span>
                <tag-change :change="group.change" />
              </span>
              <span
                v-if="!group.change || group.files < files.length"
                class="text-body-small text-medium-emphasis"
              >
                {{ $t('tagging.inSongs', { n: $n(group.files) }, group.files) }}
              </span>
            </span>
            <v-checkbox-btn
              v-if="ticks"
              :model-value="!unticked.includes(group.key)"
              color="primary"
              density="compact"
              class="tag-what__tick"
              @update:model-value="tick(group.key, !!$event)"
            />
          </component>
        </li>
      </ul>
      <v-btn
        v-if="lesser.length && main.length"
        variant="text"
        size="small"
        rounded="pill"
        :append-icon="more ? 'mdi-chevron-up' : 'mdi-chevron-down'"
        :aria-expanded="more"
        class="tag-what__more"
        @click="more = !more"
      >
        {{
          more
            ? $t('tagging.lessFields')
            : $t('tagging.moreDetails', { n: $n(lesser.length) }, lesser.length)
        }}
      </v-btn>
    </div>
    <!-- In sight while the rest is folded: it may be another edition's. -->
    <div v-if="ticks && (cover || coverState)" class="tag-what__card tag-what__cover">
      <img v-if="cover?.thumbnail" :src="cover.thumbnail" alt="" class="tag-what__thumbnail" />
      <div class="tag-what__card-text">
        <p class="text-body-small text-medium-emphasis">{{ $t('tagging.cover.title') }}</p>
        <p v-if="coverState === 'loading'" class="text-body-small text-medium-emphasis">
          {{ $t('tagging.cover.loading') }}
        </p>
        <p v-else-if="coverState === 'failed'" class="text-body-small text-error">
          {{ $t('tagging.cover.failed') }}
        </p>
        <template v-else-if="cover">
          <p class="text-body-small text-medium-emphasis">
            {{ $t('tagging.cover.missingNow', { n: $n(withoutCover) }, withoutCover) }}
            {{ $t('tagging.cover.source', { source: COVER_SOURCES[cover.source] }) }}
          </p>
          <p v-if="cover.source !== 'archive'" class="text-body-small text-warning">
            {{ $t('tagging.cover.otherEdition') }}
          </p>
        </template>
      </div>
      <segmented-control
        v-if="cover"
        :model-value="coverMode"
        :options="coverOptions"
        :label="$t('tagging.cover.title')"
        dense
        class="tag-what__cover-mode"
        @update:model-value="$emit('update:coverMode', $event)"
      />
    </div>
  </section>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import SegmentedControl from '@/components/SegmentedControl.vue'
import { COVER_SOURCES, type ReleaseCover, type TagFile } from '@/services/connect/tagging'
import type { BulkMode } from '@/services/connect/tagBulk'
import type { GroupSummary } from '@/services/library/tagEditing'
import TagChange from './TagChange.vue'

/** What an album is known by. The rest is folded: a barcode is not looked
 * at before every save. */
const MAIN = ['title', 'artist', 'album', 'albumartist', 'date', 'genre']

export type CoverMode = 'missing' | 'replace' | 'leave'

/** What would be written into the songs together, field by field, with the
 * cover. Beside an edition the fields are folded to a line: whether that is
 * the album at all comes first. */
export default {
  name: 'TagWhatChanges',
  components: { SegmentedControl, TagChange },
  props: {
    /** The songs something is done to. */
    files: { type: Array as PropType<TagFile[]>, required: true },
    groups: { type: Array as PropType<GroupSummary[]>, required: true },
    /** Taken from an edition: each field can be left out, and there may be a
     * cover. */
    ticks: { type: Boolean, default: false },
    folds: { type: Boolean, default: false },
    /** The groups in which a song has a value already. */
    replaces: { type: Array as PropType<string[]>, default: () => [] },
    /** Whether values there are stay; '' where that is no choice. */
    mode: { type: String as PropType<BulkMode | ''>, default: '' },
    unticked: { type: Array as PropType<string[]>, default: () => [] },
    cover: { type: Object as PropType<ReleaseCover | null>, default: null },
    coverState: { type: String as PropType<'' | 'loading' | 'failed'>, default: '' },
    coverMode: { type: String as PropType<CoverMode>, default: 'leave' },
  },
  emits: ['update:unticked', 'update:coverMode', 'update:mode'],
  data() {
    return { COVER_SOURCES, more: false, open: false }
  },
  computed: {
    main(): GroupSummary[] {
      return this.groups.filter(({ key }) => MAIN.includes(key))
    },
    lesser(): GroupSummary[] {
      return this.groups.filter(({ key }) => !MAIN.includes(key))
    },
    shownGroups(): GroupSummary[] {
      return this.more || !this.main.length ? [...this.main, ...this.lesser] : this.main
    },
    summary(): string {
      const taken = [...this.main, ...this.lesser].filter(({ key }) => !this.unticked.includes(key))
      if (!taken.length) return this.$t('tagging.noChanges')
      const named = (key: string, groups: GroupSummary[]) =>
        groups.length
          ? this.$t(`tagging.${key}`, {
              fields: groups
                .map((group) => this.$t(`tagging.fields.${this.labelOf(group)}`))
                .join(', '),
            })
          : ''
      const isReplaced = ({ key }: GroupSummary) => this.replaces.includes(key)
      // What gets lost comes first: the line is cut off where it is long.
      return [
        named('replaces', taken.filter(isReplaced)),
        named(
          'fillsIn',
          taken.filter((group) => !isReplaced(group)),
        ),
      ]
        .filter(Boolean)
        .join(' · ')
    },
    modes() {
      return (['missing', 'all'] as const).map((value) => ({
        value,
        title: this.$t(`tagging.bulk.mode.${value}`),
      }))
    },
    coverOptions() {
      return (['missing', 'replace', 'leave'] as const).map((value) => ({
        value,
        title: this.$t(`tagging.cover.${value}`),
      }))
    },
    withoutCover(): number {
      return this.files.filter(({ hasCover }) => !hasCover).length
    },
  },
  methods: {
    /** A list of genres in a narrow card would make the whole row as high. */
    isLong({ change }: GroupSummary): boolean {
      return !!change && [...change.before, ...change.after].join().length > 36
    },
    /** A group is called after its first field, unless what stands below is
     * the number of tracks or discs: that is not the number of one. */
    labelOf({ key, change }: GroupSummary): string {
      return change?.name.endsWith('total') ? change.name : key
    },
    tick(key: string, on: boolean): void {
      const others = this.unticked.filter((group) => group !== key)
      this.$emit('update:unticked', on ? others : [...others, key])
    },
  },
}
</script>

<style scoped>
.tag-what__head {
  display: flex;
  align-items: center;
  gap: 4px 14px;
  width: 100%;
  min-height: 28px;
  margin-bottom: 8px;
}

button.tag-what__head {
  appearance: none;
  padding: 10px 14px;
  border: 1px solid var(--beacon-hairline);
  border-radius: 12px;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition: background 0.15s ease;
}

button.tag-what__head:hover {
  background: var(--beacon-hover);
}

button.tag-what__head:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}

.tag-what__mode {
  margin-bottom: 10px;
}

.tag-what__summary {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag-what__cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
  gap: 10px;
  list-style: none;
  margin: 0;
  padding: 0;
}

.tag-what__wide {
  grid-column: span 2;
}

.tag-what__card {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  height: 100%;
  padding: 10px 10px 12px 14px;
  border: 1px solid var(--beacon-hairline);
  border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), 0.03);
  transition:
    background 0.15s ease,
    opacity 0.15s ease;
}

label.tag-what__card {
  cursor: pointer;
}

label.tag-what__card:hover {
  background: var(--beacon-hover);
}

.tag-what__card--off .tag-what__card-text {
  opacity: 0.45;
}

.tag-what__card-text {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.tag-what__value {
  font-weight: 600;
}

.tag-what__empty {
  margin-inline-end: 4px;
  color: rgba(var(--v-theme-on-surface), 0.5);
  font-weight: 400;
}

.tag-what__tick {
  flex: none;
}

.tag-what__more {
  margin-top: 8px;
}

.tag-what__cover {
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 14px;
  height: auto;
  margin-top: 10px;
}

.tag-what__thumbnail {
  width: 56px;
  height: 56px;
  border-radius: 6px;
  object-fit: cover;
}

.tag-what__cover-mode {
  flex: none;
  white-space: nowrap;
}
</style>
