<template>
  <tag-file-detail
    :name="name"
    :artist="artist"
    :hears="hears"
    :load="load"
    :unreadable="file?.locked === 'unreadable'"
    :refusal="file && locked ? $t(`tagging.locked.${file.locked}`) : ''"
    :written="written"
    :changes="included ? changes : []"
    @contextmenu="onMenu"
  >
    <template #says>
      <p v-if="said" class="text-body-medium" :class="`text-${tone}`">{{ said }}</p>
    </template>

    <div class="tag-compare-detail__sides">
      <section v-if="path">
        <h3 class="eyebrow-label tag-compare-detail__head">
          {{ $t('tagging.fit.columns.yours') }}
        </h3>
        <p class="text-body-medium">{{ name }}</p>
        <p class="text-body-small text-medium-emphasis">{{ path }}</p>
        <p class="text-body-small text-medium-emphasis">
          {{ formatDuration(duration || null) }}
        </p>
      </section>
      <section>
        <h3 class="eyebrow-label tag-compare-detail__head">
          {{ $t('tagging.fit.columns.theirs') }}
        </h3>
        <template v-if="track">
          <p class="text-body-medium">{{ number }} · {{ track.title }}</p>
          <p v-if="track.artist" class="text-body-small text-medium-emphasis">
            {{ track.artist }}
          </p>
          <p class="text-body-small text-medium-emphasis">
            {{ formatDuration(track.length || null) }}
          </p>
        </template>
        <p v-else class="text-body-medium text-medium-emphasis">
          {{ givenTo ? $t('tagging.pair.given', { file: givenTo }) : $t('tagging.pair.none') }}
        </p>
        <v-menu v-if="file" location="bottom start" max-width="420">
          <template #activator="{ props: menu }">
            <v-btn
              v-bind="menu"
              variant="tonal"
              rounded="pill"
              size="small"
              prepend-icon="mdi-swap-horizontal"
              :aria-label="`${chooses}: ${name}`"
              :disabled="busy"
              class="tag-compare-detail__choose"
            >
              {{ chooses }}
            </v-btn>
          </template>
          <v-list density="compact" role="listbox">
            <v-list-item :active="!track" @click="$emit('pair', null)">
              <v-list-item-title>{{ $t('tagging.pair.none') }}</v-list-item-title>
            </v-list-item>
            <v-list-item
              v-for="one in tracks"
              :key="one.id"
              :active="one.id === track?.id"
              @click="$emit('pair', one.id)"
            >
              <v-list-item-title>
                {{ one.disc }}-{{ one.number || one.position }} · {{ one.title }}
              </v-list-item-title>
              <v-list-item-subtitle v-if="takenBy.has(one.id) && one.id !== track?.id">
                {{ $t('tagging.pair.taken', { file: takenBy.get(one.id) }) }}
              </v-list-item-subtitle>
            </v-list-item>
          </v-list>
        </v-menu>
      </section>
    </div>

    <p v-if="file && there" class="text-body-medium text-warning" :title="there.path">
      {{ $t('tagging.fit.thereToo', { file: fileName(there.path) }) }}
    </p>
    <!-- On a song that fits, a sound AcoustID does not know is no doubt. -->
    <sound-says
      v-if="file && (fit !== 'fits' || sound?.songs.length)"
      :sound="sound"
      :verdict="verdict"
      :song="heard || filed?.[0]?.song"
      :stray="stray"
      :filed="filed"
    />
    <slot />

    <!-- What waits in the import folder is unticked instead. -->
    <template v-if="file && !waiting" #actions>
      <div class="tag-compare-detail__actions">
        <v-btn
          variant="text"
          size="small"
          rounded="pill"
          prepend-icon="mdi-tag-off-outline"
          :disabled="locked"
          @click="$emit('clear')"
        >
          {{ $t('tagging.single.toClear') }}
        </v-btn>
        <v-btn
          variant="text"
          size="small"
          rounded="pill"
          prepend-icon="mdi-delete-outline"
          @click="$emit('trash')"
        >
          {{ $t('tagging.single.toTrash') }}
        </v-btn>
      </div>
    </template>
  </tag-file-detail>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type {
  FiledSong,
  HeardSound,
  ReleaseTrack,
  SongThere,
  SoundVerdict,
  TagFile,
  TagValueChange,
  TrackFit,
} from '@/services/connect/tagging'
import { formatDuration } from '@/services/library/songFormat'
import { fileName } from '@/services/library/tagEditing'
import type { Song } from '@/types/library'
import SoundSays from './SoundSays.vue'
import TagFileDetail from './TagFileDetail.vue'

/** A file against the track it was taken for: both sides, what it sounds
 * like, what would be written, and what else can be done with it. A track
 * without a file has only the edition's side. */
export default {
  name: 'TagCompareDetail',
  components: { SoundSays, TagFileDetail },
  props: {
    name: { type: String, required: true },
    artist: { type: String, default: '' },
    path: { type: String, default: '' },
    /** In seconds, 0 where nobody knows. */
    duration: { type: Number, default: 0 },
    /** What is played, without `load` nothing is. */
    hears: { type: String, default: '' },
    load: { type: Function as PropType<(() => Promise<Song[]>) | null>, default: null },
    file: { type: Object as PropType<TagFile>, default: undefined },
    track: { type: Object as PropType<ReleaseTrack>, default: undefined },
    /** The library has the track already, in the album this becomes. */
    there: { type: Object as PropType<SongThere>, default: undefined },
    number: { type: String, default: '' },
    /** The edition's, to pick another one from. */
    tracks: { type: Array as PropType<ReleaseTrack[]>, default: () => [] },
    /** Which file has which of them, by its name. */
    takenBy: { type: Map as PropType<Map<string, string>>, default: () => new Map() },
    givenTo: { type: String, default: '' },
    fit: { type: String as PropType<TrackFit>, default: 'none' },
    said: { type: String, default: '' },
    tone: { type: String, default: 'medium-emphasis' },
    sound: { type: Object as PropType<HeardSound>, default: undefined },
    /** The sound against the file's own tags. */
    tagged: { type: String as PropType<SoundVerdict>, default: undefined },
    /** The track's name by its sound, where that is heard. */
    heard: { type: String, default: '' },
    /** That is likely a mistake of AcoustID's. */
    stray: { type: Boolean, default: false },
    /** All the songs the sound is filed as, where they are several. */
    filed: { type: Array as PropType<FiledSong[]>, default: undefined },
    changes: { type: Array as PropType<TagValueChange[]>, default: () => [] },
    included: { type: Boolean, default: true },
    locked: { type: Boolean, default: false },
    /** The pairs are being worked out anew. */
    busy: { type: Boolean, default: false },
    written: { type: Boolean, default: false },
    waiting: { type: Boolean, default: false },
  },
  emits: {
    /** Another track for it, or none. */
    pair: (track: string | null) => track === null || !!track,
    clear: () => true,
    trash: () => true,
    menu: (event: MouseEvent, file: TagFile) => !!event && !!file,
  },
  computed: {
    chooses(): string {
      return this.$t(`tagging.pair.${this.track ? 'other' : 'assign'}`)
    },
    /** Against the track; a file without one has none it could be. */
    verdict(): SoundVerdict | undefined {
      if (this.fit === 'double') return this.tagged
      if (!this.sound?.sure || this.fit === 'unsure') return undefined
      return this.fit === 'other' || this.fit === 'none' ? 'other' : 'same'
    },
  },
  methods: {
    fileName,
    formatDuration,
    onMenu(event: MouseEvent): void {
      if (!this.file) return
      event.preventDefault()
      this.$emit('menu', event, this.file)
    },
  },
}
</script>

<style scoped>
/* Beside each other where both have room. */
.tag-compare-detail__sides {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(220px, 100%), 1fr));
  gap: 18px 24px;
  overflow-wrap: anywhere;
}

.tag-compare-detail__head {
  margin-bottom: 6px;
}

.tag-compare-detail__choose {
  margin-top: 8px;
}

.tag-compare-detail__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 8px;
  margin-inline-start: -8px;
}
</style>
