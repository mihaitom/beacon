<template>
  <div
    class="tag-compare-row"
    :class="{ 'tag-compare-row--out': file && !included }"
    @contextmenu="onMenu"
  >
    <div class="tag-compare-row__main">
      <div v-if="file" class="tag-compare-row__file">
        <v-checkbox-btn
          v-if="writes"
          :model-value="included"
          :disabled="file.locked === 'unreadable'"
          :aria-label="$t('tagging.fit.write', { title })"
          color="primary"
          density="compact"
          class="tag-compare-row__tick"
          @update:model-value="$emit('take', !!$event)"
        />
        <span v-else class="tag-compare-row__tick" />
        <listen-button
          :song-id="listeningId(file, waiting)"
          :name="title"
          :load="() => songsToHear([file!], waiting)"
          :disabled="file.locked === 'unreadable'"
        />
        <div class="tag-compare-row__names">
          <p class="text-body-medium tag-compare-row__cut" :title="title">{{ title }}</p>
          <p class="text-body-small text-medium-emphasis tag-compare-row__cut" :title="file.path">
            {{ name }}
          </p>
          <!-- On a song that fits, a sound AcoustID does not know is no doubt. -->
          <sound-says
            v-if="fit !== 'fits' || sound?.songs.length"
            :sound="sound"
            :verdict="verdict"
            :song="heard || filed?.[0]?.song"
            :stray="stray"
            :filed="filed"
          />
          <p v-if="there" class="text-body-small text-warning" :title="there.path">
            {{ $t('tagging.fit.thereToo', { file: fileName(there.path) }) }}
          </p>
        </div>
        <span class="text-body-small text-medium-emphasis tag-compare-row__time">
          {{ formatDuration(file.duration || null) }}
        </span>
      </div>
      <div v-else-if="there" class="tag-compare-row__file">
        <span class="tag-compare-row__tick" />
        <listen-button
          :song-id="there.id"
          :name="there.title"
          :load="() => songToHear(there!.id)"
        />
        <div class="tag-compare-row__names">
          <p class="text-body-medium tag-compare-row__cut" :title="there.title">
            {{ there.title }}
          </p>
          <p class="text-body-small text-medium-emphasis tag-compare-row__cut" :title="there.path">
            {{ fileName(there.path) }}
          </p>
        </div>
        <span class="text-body-small text-medium-emphasis tag-compare-row__time">
          {{ formatDuration(there.duration || null) }}
        </span>
      </div>
      <span v-else class="text-body-medium text-medium-emphasis tag-compare-row__missing">
        {{ $t('tagging.fit.say.missing') }}
      </span>

      <component
        :is="file ? 'button' : 'div'"
        v-bind="
          file
            ? {
                type: 'button',
                disabled: busy,
                'aria-haspopup': 'listbox',
                'aria-label': $t('tagging.pair.choose', { title }),
              }
            : {}
        "
        class="tag-compare-row__track"
        @click="file && $emit('choose', file.id, $event.currentTarget as HTMLElement)"
      >
        <template v-if="track">
          <span class="text-body-small text-medium-emphasis tag-compare-row__number">
            {{ number }}
          </span>
          <span class="text-body-medium tag-compare-row__title">{{ track.title }}</span>
          <span class="text-body-small text-medium-emphasis tag-compare-row__time">
            {{ formatDuration(track.length || null) }}
          </span>
        </template>
        <span v-else class="text-body-small text-medium-emphasis tag-compare-row__title">
          {{ givenTo ? $t('tagging.pair.given', { file: givenTo }) : $t('tagging.pair.none') }}
        </span>
        <v-icon
          v-if="file"
          icon="mdi-unfold-more-horizontal"
          size="16"
          class="tag-compare-row__hint"
        />
      </component>

      <div v-if="!file && there" class="tag-compare-row__end">
        <span class="text-body-small tag-compare-row__there">
          {{ $t('tagging.fit.say.there') }}
        </span>
      </div>
      <div v-if="file" class="tag-compare-row__end">
        <span v-if="said" class="text-body-small" :class="`tag-compare-row__say--${fit}`">
          {{ said }}
        </span>
        <v-btn
          v-if="fit === 'double' && !waiting"
          variant="text"
          size="small"
          rounded="pill"
          prepend-icon="mdi-delete-outline"
          @click="$emit('trash')"
        >
          {{ $t('tagging.single.toTrash') }}
        </v-btn>
        <v-icon
          v-if="written"
          icon="mdi-check-circle"
          size="20"
          color="success"
          :aria-label="$t('tagging.written')"
        />
        <button
          v-else-if="!locked && included && changes.length"
          type="button"
          class="text-body-small text-medium-emphasis tag-compare-row__toggle"
          :aria-expanded="open"
          :aria-label="`${$t('tagging.whatChanges')}: ${title}`"
          @click="open = !open"
        >
          {{ $t('tagging.fieldCount', { n: $n(changes.length) }, changes.length) }}
          <v-icon :icon="open ? 'mdi-chevron-up' : 'mdi-chevron-down'" size="16" />
        </button>
      </div>
    </div>
    <slot name="about" />
    <p v-if="file && locked" class="text-body-small text-error">
      {{ $t(`tagging.locked.${file.locked}`) }}
    </p>
    <tag-change-rows
      v-else-if="open && included && changes.length"
      :changes="changes"
      class="tag-compare-row__changes"
    />
  </div>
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
import { listeningId, songsToHear, songToHear } from '@/services/library/listening'
import { formatDuration } from '@/services/library/songFormat'
import { fileName, valueText } from '@/services/library/tagEditing'
import ListenButton from './ListenButton.vue'
import SoundSays from './SoundSays.vue'
import TagChangeRows from './TagChangeRows.vue'

const NO_CHANGES: TagValueChange[] = []

/** A file beside the track it was taken for, and whether it is that song;
 * or a track there is no file for, or one the library's album has. */
export default {
  name: 'TagCompareRow',
  components: { ListenButton, SoundSays, TagChangeRows },
  props: {
    file: { type: Object as PropType<TagFile>, default: undefined },
    track: { type: Object as PropType<ReleaseTrack>, default: undefined },
    /** The library has the track already, in the album this becomes. */
    there: { type: Object as PropType<SongThere>, default: undefined },
    fit: { type: String as PropType<TrackFit>, default: 'none' },
    sound: { type: Object as PropType<HeardSound>, default: undefined },
    /** The sound against the file's own tags. */
    tagged: { type: String as PropType<SoundVerdict>, default: undefined },
    /** The track's name by its sound, where that is heard. */
    heard: { type: String, default: '' },
    /** That is likely a mistake of AcoustID's. */
    stray: { type: Boolean, default: false },
    /** All the songs the sound is filed as, where they are several. */
    filed: { type: Array as PropType<FiledSong[]>, default: undefined },
    /** The file that has the track this one would be. */
    givenTo: { type: String, default: '' },
    /** How many the release has: with one, its number says nothing. */
    discs: { type: Number, default: 1 },
    changes: { type: Array as PropType<TagValueChange[]>, default: () => NO_CHANGES },
    /** It is written. */
    included: { type: Boolean, default: true },
    locked: { type: Boolean, default: false },
    busy: { type: Boolean, default: false },
    /** Its new values are in the file. */
    written: { type: Boolean, default: false },
    /** It waits in the import folder. */
    waiting: { type: Boolean, default: false },
  },
  emits: ['choose', 'take', 'trash', 'menu'],
  data() {
    return { open: false }
  },
  computed: {
    name(): string {
      return this.file ? fileName(this.file.path) : ''
    },
    title(): string {
      return valueText(this.file?.fields.title) || this.name
    },
    number(): string {
      const { track } = this
      if (!track) return ''
      const number = track.number || String(track.position)
      return this.discs > 1 ? `${track.disc}-${number}` : number
    },
    said(): string {
      const { file, track, fit } = this
      if (fit === 'none') return ''
      if (fit !== 'length' || !file || !track) return this.$t(`tagging.fit.say.${fit}`)
      const off = file.duration - track.length
      return this.$t(`tagging.fit.say.${off < 0 ? 'shorter' : 'longer'}`, {
        time: formatDuration(Math.abs(off)),
      })
    },
    /** There is something a tick would decide. */
    writes(): boolean {
      return this.waiting || !!this.track || this.changes.length > 0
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
    listeningId,
    songsToHear,
    songToHear,
    onMenu(event: MouseEvent): void {
      if (!this.file) return
      event.preventDefault()
      this.$emit('menu', event, this.file)
    },
  },
}
</script>

<style scoped>
.tag-compare-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 6px 16px;
  border-bottom: 1px solid var(--beacon-hairline);
}

.tag-compare-row__main {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) minmax(8.5rem, auto);
  align-items: center;
  gap: 14px;
  min-height: 44px;
}

/* Its tick and what was heard stay as clear as the others. */
.tag-compare-row--out .tag-compare-row__track,
.tag-compare-row--out .tag-compare-row__names > :not(.sound-says) {
  opacity: 0.55;
}

.tag-compare-row__file {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.tag-compare-row__tick {
  flex: none;
}

/* Where the box would be. */
span.tag-compare-row__tick {
  width: 28px;
}

.tag-compare-row__names {
  flex: 1;
  min-width: 0;
}

.tag-compare-row__cut {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag-compare-row__time {
  flex: none;
  font-variant-numeric: tabular-nums;
}

.tag-compare-row__missing {
  padding-inline-start: 8px;
  font-style: italic;
}

.tag-compare-row__track {
  appearance: none;
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  padding: 6px 10px;
  border: 0;
  border-radius: 8px;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
}

/* As far in as the button's icon keeps the others. */
div.tag-compare-row__track {
  padding-inline-end: 36px;
}

button.tag-compare-row__track {
  cursor: pointer;
  transition: background 0.15s ease;
}

button.tag-compare-row__track:hover:not(:disabled) {
  background: var(--beacon-hover);
}

.tag-compare-row__track:focus-visible,
.tag-compare-row__toggle:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}

.tag-compare-row__number {
  flex: none;
  min-width: 1.8em;
  font-variant-numeric: tabular-nums;
}

.tag-compare-row__title {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}

/* Says that the song can be another one; loud only when pointed at. */
.tag-compare-row__hint {
  opacity: 0.35;
}

button.tag-compare-row__track:hover .tag-compare-row__hint {
  opacity: 1;
}

.tag-compare-row__end {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 2px;
  text-align: end;
}

.tag-compare-row__there {
  color: rgb(var(--v-theme-primary));
}

.tag-compare-row__say--fits {
  color: rgb(var(--v-theme-success));
}

.tag-compare-row__say--length,
.tag-compare-row__say--unsure {
  color: rgb(var(--v-theme-warning));
}

.tag-compare-row__say--other {
  color: rgb(var(--v-theme-error));
}

.tag-compare-row__toggle {
  appearance: none;
  padding: 2px 0;
  border: 0;
  border-radius: 4px;
  background: none;
  font: inherit;
  font-size: 0.75rem;
  white-space: nowrap;
  cursor: pointer;
}

.tag-compare-row__changes {
  padding: 4px 0 10px;
}

@container (max-width: 700px) {
  .tag-compare-row__main {
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 4px 14px;
  }

  .tag-compare-row__file,
  .tag-compare-row__missing {
    grid-column: 1 / -1;
  }
}
</style>
