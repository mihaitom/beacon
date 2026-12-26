<template>
  <div>
    <h3 class="eyebrow-label">{{ $t('tagging.single.keepWhich') }}</h3>
    <p class="text-body-medium text-medium-emphasis song-there__how">
      {{ $t('tagging.single.keepHow') }}
      <template v-if="!hasRight">{{ $t('tagging.single.noneRight') }}</template>
    </p>
    <ul class="song-there__files">
      <li v-for="one in there.files" :key="one.id" class="song-there__file">
        <listen-button :song-id="one.id" :name="nameOf(one)" :load="() => songToHear(one.id)" />
        <button
          type="button"
          class="song-there__pick"
          :class="{ 'song-there__pick--kept': isKept(one) }"
          :aria-pressed="isKept(one)"
          :disabled="disabled || isLocked(one)"
          @click="$emit('keep', one.id)"
        >
          <span class="song-there__names">
            <span class="text-body-medium song-there__name">{{ nameOf(one) }}</span>
            <!-- What this one says is above, struck through. -->
            <span v-if="one.id !== file.id" class="text-body-small">
              {{ [one.artist, one.title].filter(Boolean).join(' - ') }}
              <template v-if="one.album">· {{ one.album }}</template>
            </span>
            <span class="text-body-small text-medium-emphasis">{{ one.path }}</span>
            <span v-if="keeps && keeps !== 'all'" class="text-body-small song-there__becomes">
              <v-icon :icon="stays(one) ? 'mdi-check' : 'mdi-delete-outline'" size="16" />
              {{ $t(`tagging.single.${stays(one) ? 'stays' : 'goes'}`) }}
            </span>
          </span>
          <span class="song-there__quality">
            <span class="text-body-medium">{{ soundsLike(one) }}</span>
            <span
              class="text-body-small"
              :class="differ && !one.worse ? 'text-success' : 'text-medium-emphasis'"
            >
              {{ $t(`tagging.single.quality.${one.worse ? 'worse' : differ ? 'better' : 'same'}`) }}
            </span>
          </span>
        </button>
      </li>
    </ul>
    <p v-if="losing.length" class="text-body-small text-warning song-there__losing">
      {{ $t('tools.duplicates.losingReach', { names: losing.join(', ') }) }}
    </p>
    <v-btn
      variant="text"
      rounded="pill"
      size="small"
      :disabled="disabled || locked.includes(file.id)"
      :aria-pressed="keeps === 'all'"
      :prepend-icon="keeps === 'all' ? 'mdi-check' : undefined"
      @click="$emit('keep', 'all')"
    >
      {{ $t('tagging.single.keepAll') }}
    </v-btn>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { SongElsewhere, SongFile, TagFile } from '@/services/connect/tagging'
import { songToHear } from '@/services/library/listening'
import { withRightTags } from '@/services/library/songAssigning'
import ListenButton from './ListenButton.vue'

/** All files of a song with wrong tags: which are better, and a click on the
 * one to be kept. Or all of them are, and it gets an album of its own. */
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
    keep: (which: string) => !!which,
  },
  computed: {
    hasRight(): boolean {
      return !!withRightTags(this.there.files)
    },
    differ(): boolean {
      return this.there.files.some(({ worse }) => worse)
    },
    losing(): string[] {
      return this.there.files.find(({ id }) => id === this.keeps)?.losing ?? []
    },
  },
  methods: {
    songToHear,
    nameOf({ id, tags }: SongFile): string {
      return this.$t(`tagging.single.file.${id === this.file.id ? 'this' : tags}`)
    },
    soundsLike({ format, bitrate }: SongFile): string {
      return bitrate ? `${format} · ${this.$n(bitrate)} kbit/s` : format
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
.song-there__how {
  margin: 4px 0 10px;
}

.song-there__becomes {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-top: 4px;
}

.song-there__files {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin: 0 0 6px;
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
  align-items: center;
  gap: 12px;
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

.song-there__names {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
  overflow-wrap: anywhere;
}

.song-there__name {
  font-weight: 600;
}

.song-there__losing {
  margin-bottom: 6px;
}

.song-there__quality {
  display: flex;
  flex: none;
  flex-direction: column;
  align-items: flex-end;
  font-variant-numeric: tabular-nums;
}
</style>
