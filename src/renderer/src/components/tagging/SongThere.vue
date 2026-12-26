<template>
  <div>
    <h3 class="eyebrow-label song-there__question">
      {{ $t('tagging.single.keepWhich', { n: there.files.length }) }}
    </h3>
    <p v-if="!hasRight" class="text-body-medium text-medium-emphasis song-there__none">
      {{ $t('tagging.single.noneRight') }}
    </p>
    <ul class="song-there__files">
      <li v-for="one in there.files" :key="one.id" class="song-there__file">
        <listen-button
          :song-id="one.id"
          :name="names[one.id] ?? one.path"
          :load="() => songToHear(one.id)"
        />
        <button
          type="button"
          class="song-there__pick"
          :class="{ 'song-there__pick--kept': isKept(one) }"
          :aria-pressed="isKept(one)"
          :disabled="disabled || isLocked(one)"
          @click="$emit('keep', one.id)"
        >
          <span class="song-there__line">
            <span class="text-body-medium song-there__name" :title="one.path">
              {{ names[one.id] }}
            </span>
            <span class="text-body-medium song-there__right">
              {{ soundsLike(one) }}
              <template v-if="differ">
                ·
                <span :class="one.worse ? 'text-medium-emphasis' : 'text-success'">
                  {{ $t(`tagging.single.quality.${one.worse ? 'worse' : 'better'}`) }}
                </span>
              </template>
            </span>
          </span>
          <span class="song-there__line">
            <span class="text-body-small text-medium-emphasis song-there__tags">
              {{ tagsOf(one) }}
            </span>
            <span v-if="keeps" class="text-body-small song-there__right">
              <v-icon :icon="stays(one) ? 'mdi-check' : 'mdi-delete-outline'" size="16" />
              {{ $t(`tagging.single.${stays(one) ? 'stays' : 'goes'}`) }}
            </span>
          </span>
        </button>
      </li>
    </ul>
    <p v-if="losing.length" class="text-body-small text-warning song-there__losing">
      {{ $t('tools.duplicates.losingReach', { names: losing.join(', ') }) }}
    </p>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { SongElsewhere, SongFile, TagFile } from '@/services/connect/tagging'
import { songToHear } from '@/services/library/listening'
import { differInLength, withRightTags } from '@/services/library/songAssigning'
import { formatDuration } from '@/services/library/songFormat'
import ListenButton from './ListenButton.vue'

/** All files of a song with wrong tags: which are better, and a click on the
 * one to be kept. */
export default {
  name: 'SongThere',
  components: { ListenButton },
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    there: { type: Object as PropType<SongElsewhere>, required: true },
    /** The id of the one that is, `all`, or '' while nobody has said. */
    keeps: { type: String, default: '' },
    disabled: { type: Boolean, default: false },
    /** Those that stay whichever is kept: they were given an album. */
    spared: { type: Array as PropType<string[]>, default: () => [] },
    /** Those whose tags cannot be written. */
    locked: { type: Array as PropType<string[]>, default: () => [] },
  },
  emits: {
    keep: (id: string) => !!id,
  },
  computed: {
    hasRight(): boolean {
      return !!withRightTags(this.there.files)
    },
    differ(): boolean {
      return this.there.files.some(({ worse }) => worse)
    },
    /** File and folder, or the whole path where two would look the same. */
    names(): Record<string, string> {
      const { files } = this.there
      const short = ({ path }: SongFile) => path.split('/').slice(-2).join('/')
      const unique = new Set(files.map(short)).size === files.length
      return Object.fromEntries(files.map((one) => [one.id, unique ? short(one) : one.path]))
    },
    losing(): string[] {
      return this.there.files.find(({ id }) => id === this.keeps)?.losing ?? []
    },
  },
  methods: {
    songToHear,
    /** What is known of its tags, and what they say unless that is above. */
    tagsOf({ id, tags, artist, title, album }: SongFile): string {
      const mine = id === this.file.id
      const song = [artist, title].filter(Boolean).join(' - ')
      return [
        this.$t(`tagging.single.file.${mine ? 'wrong' : tags}`),
        mine || tags === 'right' ? '' : song,
        mine || !album ? '' : this.$t('tagging.single.onAlbum', { album }),
      ]
        .filter(Boolean)
        .join(' · ')
    },
    /** With its length only where that tells the files apart. */
    soundsLike({ format, bitrate, duration }: SongFile): string {
      return [
        differInLength(this.there.files) ? formatDuration(duration || null) : '',
        format,
        bitrate ? `${this.$n(bitrate)} kbit/s` : '',
      ]
        .filter(Boolean)
        .join(' · ')
    },
    isKept({ id }: SongFile): boolean {
      return this.keeps === 'all' || this.keeps === id
    },
    stays(one: SongFile): boolean {
      return this.isKept(one) || this.spared.includes(one.id)
    },
    /** One that has the right tags already can stay all the same. */
    isLocked({ id, tags }: SongFile): boolean {
      return tags !== 'right' && this.locked.includes(id)
    },
  },
}
</script>

<style scoped>
.song-there__question {
  margin-bottom: 8px;
}

.song-there__none {
  margin-bottom: 10px;
}

.song-there__files {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.song-there__file {
  display: flex;
  align-items: center;
  gap: 4px;
}

.song-there__pick {
  appearance: none;
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  padding: 10px 14px;
  border: 1px solid var(--beacon-hairline);
  border-radius: 8px;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition: background 0.15s ease;
}

.song-there__pick:hover:not(:disabled) {
  background: var(--beacon-hover);
}

.song-there__pick:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}

.song-there__pick--kept {
  border-color: rgba(var(--v-theme-primary), 0.45);
  background: rgba(var(--v-theme-primary), 0.1);
}

.song-there__line {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
}

.song-there__name,
.song-there__tags {
  min-width: 0;
  overflow-wrap: anywhere;
}

.song-there__name {
  font-weight: 600;
}

.song-there__right {
  flex: none;
  font-variant-numeric: tabular-nums;
}

.song-there__losing {
  margin-top: 6px;
}
</style>
