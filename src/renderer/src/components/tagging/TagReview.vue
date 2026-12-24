<template>
  <div class="tag-review">
    <section>
      <div class="tag-review__head">
        <h2 class="eyebrow-label">{{ $t('tagging.whatChanges') }}</h2>
      </div>
      <p v-if="!groups.length" class="text-body-medium text-medium-emphasis">
        {{ $t('tagging.noChanges') }}
      </p>
      <ul class="tag-review__cards">
        <li
          v-for="group in shownGroups"
          :key="group.key"
          :class="{ 'tag-review__wide': isLong(group) }"
        >
          <component
            :is="match ? 'label' : 'div'"
            class="tag-review__card"
            :class="{ 'tag-review__card--off': unticked.includes(group.key) }"
          >
            <span class="tag-review__card-text">
              <span class="text-body-small text-medium-emphasis">
                {{ $t(`tagging.fields.${labelOf(group)}`) }}
              </span>
              <span v-if="group.change" class="text-body-medium tag-review__value">
                <span v-if="!group.change.before.length" class="tag-review__empty">
                  {{ $t('tagging.empty') }}
                </span>
                <tag-change :change="group.change" />
              </span>
              <span
                v-if="!group.change || group.files < files.length - leftOut.length"
                class="text-body-small text-medium-emphasis"
              >
                {{ $t('tagging.inSongs', { n: $n(group.files) }, group.files) }}
              </span>
            </span>
            <v-checkbox-btn
              v-if="match"
              :model-value="!unticked.includes(group.key)"
              color="primary"
              density="compact"
              class="tag-review__tick"
              @update:model-value="tick(group.key, !!$event)"
            />
          </component>
        </li>
      </ul>
      <div v-if="match && (cover || coverState)" class="tag-review__card tag-review__cover">
        <img v-if="cover?.thumbnail" :src="cover.thumbnail" alt="" class="tag-review__thumbnail" />
        <div class="tag-review__card-text">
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
          class="tag-review__cover-mode"
          @update:model-value="$emit('update:coverMode', $event)"
        />
      </div>
      <v-btn
        v-if="lesser.length && main.length"
        variant="text"
        size="small"
        rounded="pill"
        :append-icon="more ? 'mdi-chevron-up' : 'mdi-chevron-down'"
        :aria-expanded="more"
        class="tag-review__more"
        @click="more = !more"
      >
        {{
          more
            ? $t('tagging.lessFields')
            : $t('tagging.moreDetails', { n: $n(lesser.length) }, lesser.length)
        }}
      </v-btn>
    </section>

    <section>
      <div class="tag-review__head">
        <h2 class="eyebrow-label">{{ $t('tagging.songs') }}</h2>
        <span v-if="doubtful" class="text-body-small text-warning">
          {{ $t('tagging.pair.toCheck', { n: $n(doubtful) }, doubtful) }}
        </span>
        <span v-else-if="!shownFiles.length" class="text-body-small text-medium-emphasis">
          {{ $t(leftOut.length ? 'tagging.songsQuiet' : 'tagging.songsFine') }}
        </span>
        <v-btn
          v-if="match && worthALook.length < files.length"
          variant="text"
          size="small"
          rounded="pill"
          :append-icon="all ? 'mdi-chevron-up' : 'mdi-chevron-down'"
          :aria-expanded="all"
          class="tag-review__all"
          @click="all = !all"
        >
          {{
            all
              ? $t('tagging.fewerSongs')
              : $t('tagging.allSongs', { n: $n(files.length) }, files.length)
          }}
        </v-btn>
      </div>
      <div
        v-if="shownFiles.length"
        role="list"
        class="beacon-panel beacon-panel--flush tag-review__songs"
      >
        <!-- The rows say it themselves; this is for the eye. -->
        <div
          v-if="match"
          class="text-body-small text-medium-emphasis tag-review__columns"
          aria-hidden="true"
        >
          <span>{{ $t('tagging.columns.file') }}</span>
          <span class="tag-review__column-track">{{ $t('tagging.columns.track') }}</span>
          <span class="tag-review__column-changes">{{ $t('tagging.columns.changes') }}</span>
        </div>
        <!-- A folder of loose songs is one album here, however many. -->
        <v-virtual-scroll renderless :items="shownFiles" :item-height="ROW_ESTIMATE">
          <template #default="{ item: file, itemRef }">
            <tag-review-row
              :ref="itemRef"
              :key="file.id"
              role="listitem"
              :file="file"
              :changes="changesOf.get(file.id)"
              :paired="!!match"
              :pair="match?.pairs[file.id]"
              :track="trackOf(file.id)"
              :given-to="takenBy.get(match?.pairs[file.id]?.given ?? '')"
              :discs="discs"
              :locked="!writable(file)"
              :busy="busy"
              :written="written.includes(file.id)"
              :start-open="files.length <= 3 && !match"
              :optional="optional"
              :left-out="leftOut.includes(file.id)"
              @take="take(file.id, $event)"
              :waiting="waiting"
              @choose="openTracks"
              @menu="(event: MouseEvent, of: TagFile) => $emit('menu', event, of)"
            >
              <template v-if="$slots.about" #about>
                <slot name="about" :file="file" />
              </template>
            </tag-review-row>
          </template>
        </v-virtual-scroll>
      </div>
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
  inTrackOrder,
  isWritable,
  placeOf,
  type FileChange,
  type GroupSummary,
} from '@/services/library/tagEditing'
import TagChange from './TagChange.vue'
import TagReviewRow from './TagReviewRow.vue'

/** Names, the same in every language. */
const COVER_SOURCES = {
  archive: 'Cover Art Archive',
  deezer: 'Deezer',
  itunes: 'iTunes Store',
}

/** What an album is known by. The rest is folded: a barcode is not looked
 * at before every save. */
const MAIN = ['title', 'artist', 'album', 'albumartist', 'date', 'genre']

const ROW_ESTIMATE = 49

export type CoverMode = 'missing' | 'replace' | 'leave'

/** What would be written, before it is: per field for the whole album,
 * and per song, with the track each one was taken for. Nothing is decided
 * here, only shown and passed on. */
export default {
  name: 'TagReview',
  components: { SegmentedControl, TagChange, TagReviewRow },
  props: {
    files: { type: Array as PropType<TagFile[]>, required: true },
    /** They wait in the import folder. */
    waiting: { type: Boolean, default: false },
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
    /** The songs whose files have their new values by now. */
    written: { type: Array as PropType<string[]>, default: () => [] },
    /** Songs nothing is done to, by id. */
    leftOut: { type: Array as PropType<string[]>, default: () => [] },
    /** Songs shown at once although nothing speaks against their match. */
    notable: { type: Array as PropType<string[]>, default: () => [] },
    /** Which ones those are is the administrator's choice. */
    optional: { type: Boolean, default: false },
  },
  emits: ['update:unticked', 'update:coverMode', 'update:leftOut', 'pair', 'menu'],
  data() {
    return {
      COVER_SOURCES,
      ROW_ESTIMATE,
      more: false,
      /** Every song, not only those worth a look. */
      all: false,
      choosing: false,
      choosingFor: '',
      anchor: null as HTMLElement | null,
    }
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
    changesOf(): Map<string, TagValueChange[]> {
      return new Map(this.changes.map(({ file, fields }) => [file.id, fields]))
    },
    tracks(): Map<string, ReleaseTrack> {
      return new Map(this.match?.tracks.map((track) => [track.id, track]))
    },
    discs(): number {
      return Math.max(1, ...(this.match?.tracks.map(({ disc }) => disc) ?? []))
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
    worthALook(): TagFile[] {
      const notable = new Set(this.notable)
      return this.files.filter(
        (file) => this.isDoubtful(file) || !this.writable(file) || notable.has(file.id),
      )
    },
    /** Without a match there is no saying which ones those are. In the
     * order of the release, which can number them in another way. */
    shownFiles(): TagFile[] {
      if (!this.match) return this.files
      return inTrackOrder(this.all ? this.files : this.worthALook, (file) => {
        const track = this.trackOf(file.id)
        return track ? { disc: track.disc, track: track.position } : placeOf(file)
      })
    },
    coverOptions() {
      return (['missing', 'replace', 'leave'] as const).map((value) => ({
        value,
        title: this.$t(`tagging.cover.${value}`),
      }))
    },
    withoutCover(): number {
      return this.files.filter(({ id, hasCover }) => !hasCover && !this.leftOut.includes(id)).length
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
    writable(file: TagFile): boolean {
      return isWritable(file, this.hardlinks)
    },
    /** Not certain, or on no track at all. */
    isDoubtful(file: TagFile): boolean {
      if (this.leftOut.includes(file.id)) return false
      return !!this.match && this.match.pairs[file.id]?.confidence !== 'high'
    },
    trackOf(file: string): ReleaseTrack | undefined {
      return this.tracks.get(this.match?.pairs[file]?.track ?? '')
    },
    tick(key: string, on: boolean): void {
      const others = this.unticked.filter((group) => group !== key)
      this.$emit('update:unticked', on ? others : [...others, key])
    },
    take(file: string, on: boolean): void {
      const others = this.leftOut.filter((id) => id !== file)
      this.$emit('update:leftOut', on ? others : [...others, file])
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
  gap: 24px;
}

.tag-review__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 14px;
  min-height: 28px;
  margin-bottom: 8px;
}

.tag-review__all {
  margin-inline-start: auto;
}

.tag-review__cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
  gap: 10px;
  list-style: none;
  margin: 0;
  padding: 0;
}

.tag-review__wide {
  grid-column: span 2;
}

.tag-review__card {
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

label.tag-review__card {
  cursor: pointer;
}

label.tag-review__card:hover {
  background: var(--beacon-hover);
}

.tag-review__card--off .tag-review__card-text {
  opacity: 0.45;
}

.tag-review__card-text {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.tag-review__value {
  font-weight: 600;
}

.tag-review__empty {
  margin-inline-end: 4px;
  color: rgba(var(--v-theme-on-surface), 0.5);
  font-weight: 400;
}

.tag-review__tick {
  flex: none;
}

.tag-review__more {
  margin-top: 8px;
}

.tag-review__cover {
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 14px;
  height: auto;
  margin-top: 10px;
}

.tag-review__thumbnail {
  width: 56px;
  height: 56px;
  border-radius: 6px;
  object-fit: cover;
}

/* As TagReviewRow.vue's. */
.tag-review__columns {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 3fr) minmax(7rem, auto);
  gap: 14px;
  padding: 8px 16px;
  border-bottom: 1px solid var(--beacon-hairline);
}

.tag-review__column-track {
  padding-inline: 10px;
}

.tag-review__column-changes {
  justify-self: end;
}

@container (max-width: 620px) {
  .tag-review__columns {
    display: none;
  }
}

.tag-review__cover-mode {
  flex: none;
  white-space: nowrap;
}
</style>
