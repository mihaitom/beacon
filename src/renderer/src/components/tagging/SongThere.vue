<template>
  <div>
    <h3 class="eyebrow-label song-there__question">
      {{ $t('tagging.single.keepWhich', { n: there.files.length }) }}
    </h3>
    <p v-if="!hasRight" class="text-body-medium text-medium-emphasis song-there__none">
      {{ $t('tagging.single.noneRight') }}
    </p>
    <div class="beacon-panel beacon-panel--flush">
      <list-row
        v-for="one in there.files"
        :key="one.id"
        :name="names[one.id] ?? one.path"
        :title="one.path"
        :line="tagsOf(one)"
        :state="soundsLike(one)"
        :tone="differ && !one.worse ? 'success' : ''"
        whole
        :hears="one.id"
        :load="() => songToHear(one.id)"
        pickable
        :picked="isKept(one)"
        :locked="disabled || isLocked(one)"
        @pick="$emit('keep', one.id)"
      >
        <template v-if="keeps" #end>
          <span class="text-body-small">
            <v-icon :icon="stays(one) ? 'mdi-check' : 'mdi-delete-outline'" size="16" />
            {{ $t(`tagging.single.${stays(one) ? 'stays' : 'goes'}`) }}
          </span>
        </template>
      </list-row>
    </div>
    <p v-if="losing.length" class="text-body-small text-warning song-there__losing">
      {{ $t('tools.duplicates.losingReach', { names: losing.join(', ') }) }}
    </p>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import ListRow from '@/components/tools/ListRow.vue'
import type { SongElsewhere, SongFile, TagFile } from '@/services/connect/tagging'
import { songToHear } from '@/services/library/listening'
import { differInLength, withRightTags } from '@/services/library/songAssigning'
import { formatDuration } from '@/services/library/songFormat'

/** All files of a song with wrong tags: which are better, and a click on the
 * one to be kept. */
export default {
  name: 'SongThere',
  components: { ListRow },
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
    severalLibraries(): boolean {
      return new Set(this.there.files.map(({ library }) => library)).size > 1
    },
    losing(): string[] {
      return this.there.files.find(({ id }) => id === this.keeps)?.losing ?? []
    },
  },
  methods: {
    songToHear,
    /** What is known of its tags, and what they say unless that is above. */
    tagsOf({ id, tags, artist, title, album, library }: SongFile): string {
      const mine = id === this.file.id
      const song = [artist, title].filter(Boolean).join(' - ')
      return [
        this.$t(`tagging.single.file.${mine ? 'wrong' : tags}`),
        mine || tags === 'right' ? '' : song,
        mine || !album ? '' : this.$t('tagging.single.onAlbum', { album }),
        this.severalLibraries ? library : '',
      ]
        .filter(Boolean)
        .join(' · ')
    },
    /** With its length only where that tells the files apart, and which is the
     * better one where they differ. */
    soundsLike({ format, bitrate, duration, worse }: SongFile): string {
      return [
        differInLength(this.there.files) ? formatDuration(duration || null) : '',
        format,
        bitrate ? `${this.$n(bitrate)} kbit/s` : '',
        this.differ ? this.$t(`tagging.single.quality.${worse ? 'worse' : 'better'}`) : '',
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

.song-there__losing {
  margin-top: 6px;
}
</style>
