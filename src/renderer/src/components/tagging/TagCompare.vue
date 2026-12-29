<template>
  <div class="tag-compare">
    <entry-list :entries="entries">
      <template #list="{ current, open }">
        <div class="tag-compare__groups">
          <section v-for="group in groups" :key="group.key">
            <h2 class="eyebrow-label tag-compare__head">{{ group.head }}</h2>
            <p v-if="group.hint" class="text-body-small text-medium-emphasis tag-compare__hint">
              {{ group.hint }}
            </p>
            <div v-if="group.entries.length" role="list" class="beacon-panel beacon-panel--flush">
              <!-- A folder of loose songs is one album here, however many. -->
              <v-virtual-scroll
                renderless
                :items="group.entries"
                :item-height="ROW_ESTIMATE"
                :overscan="SPARE_ROWS"
              >
                <template #default="{ item, itemRef }">
                  <tag-compare-row
                    :ref="itemRef"
                    :key="item.id"
                    role="listitem"
                    v-bind="about(item)"
                    :artist="artistIn(item)"
                    :current="item.id === current"
                    @open="open(item.id)"
                    @take="take(item.id, $event)"
                    @menu="(event: MouseEvent, of: TagFile) => $emit('menu', event, of)"
                  >
                    <template v-if="item.file && $slots.mark" #mark>
                      <slot name="mark" :file="item.file" />
                    </template>
                  </tag-compare-row>
                </template>
              </v-virtual-scroll>
            </div>
            <v-btn
              v-if="group.folds"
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
        </div>
      </template>
      <template #detail="{ entry }">
        <tag-compare-detail
          v-bind="{ ...about(entry), ...more(entry) }"
          @pair="pair(entry, $event)"
          @clear="$emit('clear', entry.file)"
          @trash="$emit('trash', entry.file)"
          @menu="(event: MouseEvent, of: TagFile) => $emit('menu', event, of)"
        >
          <slot v-if="entry.file" name="about" :file="entry.file" />
        </tag-compare-detail>
      </template>
    </entry-list>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import EntryList from '@/components/tools/EntryList.vue'
import type {
  HeardSounds,
  ReleaseMatch,
  ReleaseTrack,
  SongThere,
  TagFile,
  TagValueChange,
  TrackFit,
} from '@/services/connect/tagging'
import {
  fileName,
  isWritable,
  ownArtist,
  valueText,
  type FileChange,
} from '@/services/library/tagEditing'
import { listeningId, songsToHear, songToHear } from '@/services/library/listening'
import { formatDuration } from '@/services/library/songFormat'
import { doubtOf, fitOf } from '@/services/library/tagFit'
import TagCompareDetail from './TagCompareDetail.vue'
import TagCompareRow from './TagCompareRow.vue'

const ROW_ESTIMATE = 69
/** Beyond the screen on both sides: what stands above the list comes and goes,
 * which v-virtual-scroll only notices when scrolled. */
const SPARE_ROWS = 5
/** More than these would bury the files there are. */
const MISSING_SHOWN = 15

const TONES: Partial<Record<TrackFit, string>> = {
  fits: 'success',
  length: 'warning',
  unsure: 'warning',
  other: 'error',
}

/** A file, a track of the edition, or both. */
interface Entry {
  /** The file's, which it keeps whichever track it gets. */
  id: string
  file?: TagFile
  track?: ReleaseTrack
}

interface Group {
  key: string
  head: string
  hint?: string
  /** The missing songs can be shown or hidden below it. */
  folds?: boolean
  entries: Entry[]
}

/** The files beside the songs of an edition, in its order: which is which,
 * which are missing, and which are none of it, with all about one of them
 * beside the list. Nothing is decided here, only shown and passed on. */
export default {
  name: 'TagCompare',
  components: { EntryList, TagCompareDetail, TagCompareRow },
  props: {
    files: { type: Array as PropType<TagFile[]>, required: true },
    match: { type: Object as PropType<ReleaseMatch>, required: true },
    changes: { type: Array as PropType<FileChange[]>, required: true },
    sounds: { type: Object as PropType<HeardSounds>, default: () => ({}) },
    /** Songs whose track was chosen by hand: nothing is doubted there. */
    chosen: { type: Array as PropType<string[]>, default: () => [] },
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
      SPARE_ROWS,
      /** The missing songs too, where they are many. */
      all: false,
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
    /** The edition's songs disc by disc, then what has no track, and why:
     * another file has it, or there is none. */
    groups(): Group[] {
      const shown = this.tracks.flatMap((track): Entry[] => {
        const file = this.fileOf.get(track.id)
        if (file) return [{ id: file.id, file, track }]
        return this.folds && !this.all && !this.there[track.id]
          ? []
          : [{ id: `track:${track.id}`, track }]
      })
      // Of all of them: where none is there, the missing ones can be shown.
      const discs = [...new Set(this.tracks.map(({ disc }) => disc))]
        .map((disc) => ({
          key: `disc ${disc}`,
          head:
            this.discs > 1 ? this.$t('library.disc', { number: disc }) : this.$t('tagging.songs'),
          entries: shown.filter(({ track }) => track!.disc === disc),
        }))
        .filter(({ entries }, at) => entries.length || (!shown.length && !at))
        .map((group, at, { length }) => ({ ...group, folds: this.folds && at === length - 1 }))
      const outside = this.files.filter(({ id }) => !this.match.pairs[id]?.track)
      const isDouble = (file: TagFile) => fitOf(this.match, file.id) === 'double'
      const apart = [
        { key: 'doubles', files: outside.filter(isDouble) },
        { key: 'outside', files: outside.filter((file) => !isDouble(file)) },
      ].map(({ key, files }) => ({
        key,
        head: this.$t(`tagging.fit.${key}`),
        hint: this.staysAsItIs(files) ? this.$t(`tagging.fit.${key}Hint`) : '',
        entries: files.map((file) => ({ id: file.id, file })),
      }))
      return [...discs, ...apart.filter(({ entries }) => entries.length)]
    },
    entries(): Entry[] {
      return this.groups.flatMap(({ entries }) => entries)
    },
    discs(): number {
      return Math.max(1, ...this.match.tracks.map(({ disc }) => disc))
    },
  },
  methods: {
    /** Typed values are written all the same, and an import takes the files
     * in with the album. */
    staysAsItIs(files: TagFile[]): boolean {
      return !this.waiting && !files.some(({ id }) => this.changesOf.get(id)?.length)
    },
    /** What the row and the detail say alike. */
    about({ file, track }: Entry) {
      const there = track && this.there[track.id]
      const number = track?.number || String(track?.position ?? '')
      const shared = {
        track,
        there,
        number: this.discs > 1 ? `${track?.disc}-${number}` : number,
        waiting: this.waiting,
      }
      if (file) {
        const pair = this.match.pairs[file.id]
        const fit = fitOf(this.match, file.id)
        const doubt = this.chosen.includes(file.id) ? '' : doubtOf(this.match, file.id)
        return {
          ...shared,
          file,
          name: valueText(file.fields.title) || fileName(file.path),
          artist: valueText(file.fields.artist),
          path: file.path,
          duration: file.duration,
          hears: listeningId(file, this.waiting),
          load: () => songsToHear([file], this.waiting),
          givenTo: this.takenBy.get(pair?.given ?? '') ?? '',
          said: doubt ? this.$t(`tagging.fit.say.${doubt}`) : this.say(fit, file, track),
          // The number alone is mostly another edition's.
          tone: doubt && doubt !== 'number' ? 'warning' : TONES[fit],
          ticks: this.waiting || !!track || !!this.changesOf.get(file.id)?.length,
          included: !this.leftOut.includes(file.id),
          locked: !isWritable(file, this.hardlinks),
          written: this.written.includes(file.id),
        }
      }
      if (there)
        return {
          ...shared,
          name: there.title,
          path: there.path,
          duration: there.duration,
          hears: there.id,
          load: () => songToHear(there.id),
          said: this.$t('tagging.fit.say.there'),
          tone: 'primary',
        }
      return {
        ...shared,
        name: track?.title ?? '',
        artist: track?.artist,
        duration: track?.length,
        said: this.$t('tagging.fit.say.missing'),
      }
    },
    /** In the list only one that is not the edition's. */
    artistIn({ file, track }: Entry): string {
      const { artist } = this.match.release
      if (file) return ownArtist(file, artist)
      return track && track.artist !== artist ? track.artist : ''
    },
    /** What only the detail says. */
    more({ file }: Entry) {
      if (!file) return {}
      const pair = this.match.pairs[file.id]
      return {
        fit: fitOf(this.match, file.id),
        sound: this.sounds[file.id],
        tagged: pair?.tagged,
        heard: pair?.heard,
        stray: pair?.stray,
        filed: pair?.sounds,
        changes: this.changesOf.get(file.id),
        busy: this.busy,
        tracks: this.match.tracks,
        takenBy: this.takenBy,
      }
    },
    say(fit: TrackFit, file: TagFile, track?: ReleaseTrack): string {
      if (fit === 'none') return ''
      if (fit !== 'length' || !track) return this.$t(`tagging.fit.say.${fit}`)
      const off = file.duration - track.length
      return this.$t(`tagging.fit.say.${off < 0 ? 'shorter' : 'longer'}`, {
        time: formatDuration(Math.abs(off)),
      })
    },
    take(file: string, on: boolean): void {
      const others = this.leftOut.filter((id) => id !== file)
      this.$emit('update:leftOut', on ? others : [...others, file])
    },
    pair({ file, track }: Entry, to: string | null): void {
      if (to !== (track?.id ?? null)) this.$emit('pair', file!.id, to)
    },
  },
}
</script>

<style scoped>
.tag-compare__groups {
  display: flex;
  flex-direction: column;
  gap: 24px;
}

.tag-compare__head,
.tag-compare__hint {
  margin-bottom: 8px;
}

.tag-compare__more {
  margin-top: 6px;
}
</style>
