<template>
  <div class="tag-review">
    <div v-if="match" class="tag-review__release">
      <p class="text-body-large tag-review__release-name">{{ match.release.title }}</p>
      <p class="text-body-small text-medium-emphasis">{{ releaseLine }}</p>
    </div>

    <section>
      <h3 class="eyebrow-label panel-title">{{ $t('tagging.whatChanges') }}</h3>
      <p v-if="!groups.length" class="text-body-medium text-medium-emphasis">
        {{ $t('tagging.noChanges') }}
      </p>
      <ul v-else class="beacon-panel beacon-panel--flush tag-review__list">
        <li v-for="group in groups" :key="group.key">
          <component :is="match ? 'label' : 'div'" class="tag-review__group">
            <v-checkbox-btn
              v-if="match"
              :model-value="!unticked.includes(group.key)"
              color="primary"
              density="compact"
              class="tag-review__tick"
              @update:model-value="tick(group.key, !!$event)"
            />
            <!-- By the field whose values stand beside it: a group's first change
               - can be its second field, the number of tracks for one. -->
            <span class="text-body-medium tag-review__group-name">
              {{ $t(`tagging.fields.${group.change?.name ?? group.key}`) }}
            </span>
            <span class="text-body-small tag-review__group-change">
              <tag-change v-if="group.change" :change="group.change" />
              <span class="text-medium-emphasis">
                {{ $t('tagging.inSongs', { n: $n(group.files) }, group.files) }}
              </span>
            </span>
          </component>
        </li>
      </ul>
    </section>

    <section v-if="match">
      <h3 class="eyebrow-label panel-title">{{ $t('tagging.cover.title') }}</h3>
      <div class="beacon-panel tag-review__cover">
        <img v-if="cover" :src="cover.thumbnail" alt="" class="tag-review__thumbnail" />
        <div class="tag-review__cover-choice">
          <p v-if="coverState === 'loading'" class="text-body-small text-medium-emphasis">
            {{ $t('tagging.cover.loading') }}
          </p>
          <p v-else-if="coverState === 'failed'" class="text-body-small text-error">
            {{ $t('tagging.cover.failed') }}
          </p>
          <p v-else-if="!cover" class="text-body-small text-medium-emphasis">
            {{ $t('tagging.cover.none') }}
          </p>
          <template v-else>
            <p class="text-body-small text-medium-emphasis">
              {{ $t('tagging.cover.source', { source: COVER_SOURCES[cover.source] }) }}
            </p>
            <p v-if="cover.source !== 'archive'" class="text-body-small text-warning">
              {{ $t('tagging.cover.otherEdition') }}
            </p>
            <segmented-control
              :model-value="coverMode"
              :options="coverOptions"
              :label="$t('tagging.cover.title')"
              dense
              @update:model-value="$emit('update:coverMode', $event)"
            />
            <p class="text-body-small text-medium-emphasis">
              {{ $t('tagging.cover.missingNow', { n: $n(withoutCover) }, withoutCover) }}
            </p>
          </template>
        </div>
      </div>
    </section>

    <section>
      <h3 class="eyebrow-label panel-title">{{ $t('tagging.songs') }}</h3>
      <div v-if="doubtful" class="tag-review__doubtful">
        <span class="text-body-small text-warning">
          {{ $t('tagging.pair.toCheck', { n: $n(doubtful) }, doubtful) }}
        </span>
        <v-btn
          variant="text"
          size="small"
          :aria-pressed="onlyDoubtful"
          @click="onlyDoubtful = !onlyDoubtful"
        >
          {{ $t(onlyDoubtful ? 'tagging.pair.showAll' : 'tagging.pair.showDoubtful') }}
        </v-btn>
      </div>
      <ul class="beacon-panel beacon-panel--flush tag-review__list">
        <tag-review-row
          v-for="file in shownFiles"
          :key="file.id"
          :file="file"
          :changes="changesOf.get(file.id)"
          :paired="!!match"
          :pair="match?.pairs[file.id]"
          :track="trackOf(file.id)"
          :locked="!writable(file)"
          :busy="busy"
          :start-open="files.length <= 3"
          @choose="openTracks"
        />
      </ul>
    </section>

    <!-- One menu for every row, at the button it was opened from: a select
       - in each would be the release's tracks as many times over. -->
    <v-menu
      v-model="choosing"
      :target="anchor ?? undefined"
      location="bottom end"
      max-height="360"
      max-width="420"
    >
      <v-list v-if="match" density="compact" role="listbox">
        <v-list-item :active="!chosenTrack" @click="choose(null)">
          <v-list-item-title>{{ $t('tagging.pair.none') }}</v-list-item-title>
        </v-list-item>
        <v-list-item
          v-for="track in match.tracks"
          :key="track.id"
          :active="track.id === chosenTrack"
          @click="choose(track.id)"
        >
          <v-list-item-title>
            {{ track.disc }}-{{ track.number || track.position }} · {{ track.title }}
          </v-list-item-title>
          <v-list-item-subtitle v-if="takenBy.has(track.id) && track.id !== chosenTrack">
            {{ $t('tagging.pair.taken', { file: takenBy.get(track.id) }) }}
          </v-list-item-subtitle>
        </v-list-item>
      </v-list>
    </v-menu>
  </div>
</template>

<script lang="ts">
import { markRaw, type PropType } from 'vue'
import SegmentedControl from '@/components/SegmentedControl.vue'
import type {
  ReleaseCover,
  ReleaseMatch,
  ReleaseTrack,
  TagFile,
  TagValueChange,
} from '@/services/connect/tagging'
import {
  fileName,
  isWritable,
  type FileChange,
  type GroupSummary,
} from '@/services/library/tagEditing'
import { countryName } from '@/services/library/releaseCountries'
import TagChange from './TagChange.vue'
import TagReviewRow from './TagReviewRow.vue'

/** Names, the same in every language. */
const COVER_SOURCES = {
  archive: 'Cover Art Archive',
  deezer: 'Deezer',
  itunes: 'iTunes Store',
}

export type CoverMode = 'missing' | 'replace' | 'leave'

/** What would be written, before it is: per field for the whole album,
 * and per song, with the track each one was taken for. Nothing is decided
 * here, only shown and passed on. */
export default {
  name: 'TagReview',
  components: { SegmentedControl, TagChange, TagReviewRow },
  props: {
    files: { type: Array as PropType<TagFile[]>, required: true },
    changes: { type: Array as PropType<FileChange[]>, required: true },
    groups: { type: Array as PropType<GroupSummary[]>, required: true },
    unticked: { type: Array as PropType<string[]>, required: true },
    match: { type: Object as PropType<ReleaseMatch | null>, default: null },
    hardlinks: { type: Boolean, default: false },
    /** The pairs are being worked out anew. */
    busy: { type: Boolean, default: false },
    cover: { type: Object as PropType<ReleaseCover | null>, default: null },
    coverState: { type: String as PropType<'' | 'loading' | 'failed'>, default: '' },
    coverMode: { type: String as PropType<CoverMode>, required: true },
  },
  emits: ['update:unticked', 'update:coverMode', 'pair'],
  data() {
    return {
      COVER_SOURCES,
      onlyDoubtful: false,
      choosing: false,
      choosingFor: '',
      anchor: null as HTMLElement | null,
    }
  },
  computed: {
    changesOf(): Map<string, TagValueChange[]> {
      return new Map(this.changes.map(({ file, fields }) => [file.id, fields]))
    },
    tracks(): Map<string, ReleaseTrack> {
      return new Map(this.match?.tracks.map((track) => [track.id, track]))
    },
    /** The file each track went to, by its name. */
    takenBy(): Map<string, string> {
      const taken = new Map<string, string>()
      for (const file of this.files) {
        const track = this.match?.pairs[file.id]?.track
        if (track) taken.set(track, fileName(file.path))
      }
      return taken
    },
    chosenTrack(): string | null {
      return this.match?.pairs[this.choosingFor]?.track ?? null
    },
    doubtful(): number {
      return this.files.filter(this.isDoubtful).length
    },
    shownFiles(): TagFile[] {
      return this.onlyDoubtful && this.doubtful ? this.files.filter(this.isDoubtful) : this.files
    },
    releaseLine(): string {
      if (!this.match) return ''
      const { artist, date, country, formats, label, catalogNumber } = this.match.release
      const from = country && countryName(country, this.$i18n.locale, this.$t)
      return [artist, date, from, formats, label, catalogNumber].filter(Boolean).join(' · ')
    },
    coverOptions() {
      return (['missing', 'replace', 'leave'] as const).map((value) => ({
        value,
        title: this.$t(`tagging.cover.${value}`),
      }))
    },
    withoutCover(): number {
      return this.files.filter((file) => !file.hasCover).length
    },
  },
  methods: {
    writable(file: TagFile): boolean {
      return isWritable(file, this.hardlinks)
    },
    /** Not certain, or on no track at all. */
    isDoubtful(file: TagFile): boolean {
      return !!this.match && this.match.pairs[file.id]?.confidence !== 'high'
    },
    trackOf(file: string): ReleaseTrack | undefined {
      return this.tracks.get(this.match?.pairs[file]?.track ?? '')
    },
    tick(key: string, on: boolean): void {
      const others = this.unticked.filter((group) => group !== key)
      this.$emit('update:unticked', on ? others : [...others, key])
    },
    openTracks(file: string, anchor: HTMLElement): void {
      this.choosingFor = file
      this.anchor = markRaw(anchor)
      this.choosing = true
    },
    choose(track: string | null): void {
      this.choosing = false
      this.anchor?.focus()
      if (track !== this.chosenTrack) this.$emit('pair', this.choosingFor, track)
    },
  },
}
</script>

<style scoped>
.tag-review {
  display: flex;
  flex-direction: column;
  gap: 22px;
}

.tag-review__release-name {
  font-weight: 600;
}

.tag-review__list {
  list-style: none;
  margin: 0;
}

.tag-review__list > li + li {
  border-top: 1px solid var(--beacon-hairline);
}

.tag-review__group {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 8px 18px;
}

label.tag-review__group {
  cursor: pointer;
}

.tag-review__tick {
  flex: none;
}

.tag-review__group-name {
  flex: 0 0 11rem;
}

.tag-review__group-change {
  display: flex;
  flex: 1;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 2px 16px;
  min-width: 0;
}

.tag-review__cover {
  display: flex;
  align-items: center;
  gap: 18px;
}

.tag-review__thumbnail {
  width: 88px;
  height: 88px;
  border-radius: 4px;
  object-fit: cover;
}

.tag-review__cover-choice {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
}

.tag-review__doubtful {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 8px;
}
</style>
