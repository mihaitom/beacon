<template>
  <div class="tag-compare">
    <section>
      <div role="list" class="beacon-panel beacon-panel--flush">
        <!-- The rows say it themselves; this is for the eye. -->
        <div class="text-body-small text-medium-emphasis tag-compare__columns" aria-hidden="true">
          <span>{{ $t('tagging.fit.columns.yours') }}</span>
          <span class="tag-compare__theirs">{{ $t('tagging.fit.columns.theirs') }}</span>
        </div>
        <!-- A folder of loose songs is one album here, however many. -->
        <v-virtual-scroll renderless :items="rows" :item-height="ROW_ESTIMATE">
          <template #default="{ item, itemRef }">
            <tag-compare-row
              :ref="itemRef"
              :key="item.key"
              role="listitem"
              v-bind="item.file ? aboutFile(item.file) : {}"
              :track="item.track"
              :there="there[item.track.id]"
              :discs="discs"
              @take="take(item.key, $event)"
              @choose="openTracks"
              @menu="(event: MouseEvent, of: TagFile) => $emit('menu', event, of)"
            >
              <template v-if="item.file && $slots.about" #about>
                <slot name="about" :file="item.file" />
              </template>
            </tag-compare-row>
          </template>
        </v-virtual-scroll>
      </div>
      <v-btn
        v-if="folds"
        variant="text"
        size="small"
        rounded="pill"
        :append-icon="all ? 'mdi-chevron-up' : 'mdi-chevron-down'"
        :aria-expanded="all"
        class="tag-compare__more"
        @click="all = !all"
      >
        {{
          all
            ? $t('tagging.fewerSongs')
            : $t('tagging.fit.showMissing', { n: $n(missing.length) }, missing.length)
        }}
      </v-btn>
    </section>

    <section v-for="group in apart" :key="group.head">
      <h2 class="eyebrow-label tag-compare__head">{{ group.head }}</h2>
      <p
        v-if="staysAsItIs(group.files)"
        class="text-body-small text-medium-emphasis tag-compare__hint"
      >
        {{ group.hint }}
      </p>
      <div role="list" class="beacon-panel beacon-panel--flush">
        <v-virtual-scroll renderless :items="group.files" :item-height="ROW_ESTIMATE">
          <template #default="{ item: file, itemRef }">
            <tag-compare-row
              :ref="itemRef"
              :key="file.id"
              role="listitem"
              v-bind="aboutFile(file)"
              @take="take(file.id, $event)"
              @trash="$emit('trash', file)"
              @choose="openTracks"
              @menu="(event: MouseEvent, of: TagFile) => $emit('menu', event, of)"
            >
              <template v-if="$slots.about" #about>
                <slot name="about" :file="file" />
              </template>
            </tag-compare-row>
          </template>
        </v-virtual-scroll>
      </div>
    </section>

    <!-- One menu for every row, at the button it was opened from: a select
       - in each would be the release's tracks as many times over. -->
    <v-menu v-model="choosing" :target="anchor ?? undefined" location="bottom end" max-width="420">
      <v-card class="tag-compare__menu">
        <v-list density="compact" role="listbox" class="tag-compare__tracks">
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
        <!-- What waits in the import folder is unticked instead. -->
        <template v-if="chosenFile && !waiting">
          <v-divider />
          <v-list density="compact" class="tag-compare__others">
            <v-list-item
              prepend-icon="mdi-tag-off-outline"
              :title="$t('tagging.single.toClear')"
              :disabled="!isWritable(chosenFile, hardlinks)"
              @click="$emit('clear', chosenFile)"
            />
            <v-list-item
              prepend-icon="mdi-delete-outline"
              :title="$t('tagging.single.toTrash')"
              @click="$emit('trash', chosenFile)"
            />
          </v-list>
        </template>
      </v-card>
    </v-menu>
  </div>
</template>

<script lang="ts">
import { markRaw, type PropType } from 'vue'
import type {
  HeardSounds,
  ReleaseMatch,
  ReleaseTrack,
  SongThere,
  TagFile,
  TagValueChange,
} from '@/services/connect/tagging'
import { fileName, isWritable, type FileChange } from '@/services/library/tagEditing'
import { fitOf } from '@/services/library/tagFit'
import TagCompareRow from './TagCompareRow.vue'

const ROW_ESTIMATE = 57
/** More than these would bury the files there are. */
const MISSING_SHOWN = 15

interface Row {
  key: string
  file?: TagFile
  track: ReleaseTrack
}

/** The files beside the songs of an edition, in its order: which is which,
 * which are missing, and which are none of it. Nothing is decided here,
 * only shown and passed on. */
export default {
  name: 'TagCompare',
  components: { TagCompareRow },
  props: {
    files: { type: Array as PropType<TagFile[]>, required: true },
    match: { type: Object as PropType<ReleaseMatch>, required: true },
    changes: { type: Array as PropType<FileChange[]>, required: true },
    sounds: { type: Object as PropType<HeardSounds>, default: () => ({}) },
    hardlinks: { type: Boolean, default: false },
    /** The pairs are being worked out anew. */
    busy: { type: Boolean, default: false },
    /** The songs whose files have their new values by now. */
    written: { type: Array as PropType<string[]>, default: () => [] },
    /** Songs nothing is done to, by id. */
    leftOut: { type: Array as PropType<string[]>, default: () => [] },
    /** They wait in the import folder. */
    waiting: { type: Boolean, default: false },
  },
  emits: ['update:leftOut', 'pair', 'clear', 'trash', 'menu'],
  data() {
    return {
      ROW_ESTIMATE,
      /** The missing songs too, where they are many. */
      all: false,
      choosing: false,
      choosingFor: '',
      anchor: null as HTMLElement | null,
    }
  },
  computed: {
    changesOf(): Map<string, TagValueChange[]> {
      return new Map(this.changes.map(({ file, fields }) => [file.id, fields]))
    },
    fileOf(): Map<string, TagFile> {
      const taken = new Map<string, TagFile>()
      for (const file of this.files) {
        const track = this.match.pairs[file.id]?.track
        if (track) taken.set(track, file)
      }
      return taken
    },
    /** The file each track went to, by its name. */
    takenBy(): Map<string, string> {
      return new Map([...this.fileOf].map(([track, { path }]) => [track, fileName(path)]))
    },
    tracks(): ReleaseTrack[] {
      return [...this.match.tracks].sort((a, b) => a.disc - b.disc || a.position - b.position)
    },
    there(): Record<string, SongThere> {
      return this.match.there ?? {}
    },
    missing(): ReleaseTrack[] {
      return this.tracks.filter(({ id }) => !this.fileOf.has(id) && !this.there[id])
    },
    folds(): boolean {
      return this.missing.length > MISSING_SHOWN
    },
    rows(): Row[] {
      return this.tracks.flatMap((track) => {
        const file = this.fileOf.get(track.id)
        if (file) return [{ key: file.id, file, track }]
        return this.folds && !this.all && !this.there[track.id]
          ? []
          : [{ key: `track:${track.id}`, track }]
      })
    },
    outside(): TagFile[] {
      return this.files.filter(({ id }) => !this.match.pairs[id]?.track)
    },
    /** What has no track, and why: another file has it, or there is none. */
    apart(): { head: string; hint: string; files: TagFile[] }[] {
      const double = (file: TagFile) => fitOf(this.match, file.id) === 'double'
      return [
        {
          head: this.$t('tagging.fit.doubles'),
          hint: this.$t('tagging.fit.doublesHint'),
          files: this.outside.filter(double),
        },
        {
          head: this.$t('tagging.fit.outside'),
          hint: this.$t('tagging.fit.outsideHint'),
          files: this.outside.filter((file) => !double(file)),
        },
      ].filter(({ files }) => files.length)
    },
    chosenFile(): TagFile | undefined {
      return this.files.find(({ id }) => id === this.choosingFor)
    },
    discs(): number {
      return Math.max(1, ...this.match.tracks.map(({ disc }) => disc))
    },
    chosenTrack(): string | null {
      return this.match.pairs[this.choosingFor]?.track ?? null
    },
  },
  methods: {
    isWritable,
    /** Typed values are written all the same, and an import takes the files
     * in with the album. */
    staysAsItIs(files: TagFile[]): boolean {
      return !this.waiting && !files.some(({ id }) => this.changesOf.get(id)?.length)
    },
    aboutFile(file: TagFile) {
      const pair = this.match.pairs[file.id]
      return {
        file,
        fit: fitOf(this.match, file.id),
        sound: this.sounds[file.id],
        tagged: pair?.tagged,
        heard: pair?.heard,
        stray: pair?.stray,
        filed: pair?.sounds,
        givenTo: this.takenBy.get(pair?.given ?? '') ?? '',
        changes: this.changesOf.get(file.id),
        included: !this.leftOut.includes(file.id),
        locked: !isWritable(file, this.hardlinks),
        busy: this.busy,
        written: this.written.includes(file.id),
        waiting: this.waiting,
      }
    },
    take(file: string, on: boolean): void {
      const others = this.leftOut.filter((id) => id !== file)
      this.$emit('update:leftOut', on ? others : [...others, file])
    },
    openTracks(file: string, at: HTMLElement): void {
      this.choosingFor = file
      this.anchor = markRaw(at)
      this.choosing = true
    },
    choose(track: string | null): void {
      this.choosing = false
      if (track !== this.chosenTrack) this.$emit('pair', this.choosingFor, track)
    },
  },
}
</script>

<style scoped>
.tag-compare {
  display: flex;
  flex-direction: column;
  gap: 24px;
}

.tag-compare__columns {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) minmax(8.5rem, auto);
  gap: 14px;
  padding: 8px 16px;
  border-bottom: 1px solid var(--beacon-hairline);
}

/* Over the track's own text, which its button insets. */
.tag-compare__theirs {
  padding-inline-start: 10px;
}

.tag-compare__head {
  margin-bottom: 8px;
}

/* The tracks scroll, what else can be done stays in sight. */
.tag-compare__menu {
  display: flex;
  flex-direction: column;
  max-height: 440px;
}

.tag-compare__tracks {
  min-height: 0;
  overflow-y: auto;
}

.tag-compare__others {
  flex: none;
}

.tag-compare__hint {
  margin-bottom: 8px;
}

.tag-compare__more {
  margin-top: 6px;
}

@container (max-width: 700px) {
  .tag-compare__columns {
    display: none;
  }
}
</style>
