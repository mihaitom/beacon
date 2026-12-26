<template>
  <div>
    <h3 class="eyebrow-label">{{ $t('tagging.single.keepWhich') }}</h3>
    <p class="text-body-medium text-medium-emphasis song-there__how">
      {{ $t('tagging.single.keepHow') }}
    </p>
    <ul class="song-there__files">
      <li v-for="one in files" :key="one.id" class="song-there__file">
        <listen-button :song-id="one.id" :name="one.name" :load="() => songToHear(one.id)" />
        <button
          type="button"
          class="song-there__pick"
          :class="{ 'song-there__pick--kept': stays(one.which) }"
          :aria-pressed="stays(one.which)"
          :disabled="disabled || (one.which === 'this' && locked)"
          @click="$emit('keep', one.which)"
        >
          <span class="song-there__names">
            <span class="text-body-medium song-there__name">{{ one.name }}</span>
            <span class="text-body-small text-medium-emphasis">{{ one.path }}</span>
            <span v-if="becomes(one.which)" class="text-body-small song-there__becomes">
              <v-icon :icon="stays(one.which) ? 'mdi-check' : 'mdi-delete-outline'" size="16" />
              {{ becomes(one.which) }}
            </span>
          </span>
          <span class="song-there__quality">
            <span class="text-body-medium">{{ one.sounds }}</span>
            <span
              class="text-body-small"
              :class="one.better ? 'text-success' : 'text-medium-emphasis'"
            >
              {{
                $t(
                  `tagging.single.quality.${one.better ? 'better' : there.quality ? 'worse' : 'same'}`,
                )
              }}
            </span>
          </span>
        </button>
      </li>
    </ul>
    <v-btn
      variant="text"
      rounded="pill"
      size="small"
      :disabled="disabled || locked"
      :aria-pressed="keeps === 'both'"
      :prepend-icon="keeps === 'both' ? 'mdi-check' : undefined"
      @click="$emit('keep', 'both')"
    >
      {{ $t('tagging.single.keepBoth') }}
    </v-btn>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { FileQuality, SongElsewhere, TagFile } from '@/services/connect/tagging'
import { songToHear } from '@/services/library/listening'
import ListenButton from './ListenButton.vue'

export type Kept = 'this' | 'other' | 'both'

interface Shown {
  which: 'this' | 'other'
  id: string
  name: string
  path: string
  sounds: string
  better: boolean
}

/** A song with wrong tags beside the file that has the right ones: which of
 * the two is better, and a click on the one to be kept. Or both are, and it
 * gets an album of its own. */
export default {
  name: 'SongThere',
  components: { ListenButton },
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    there: { type: Object as PropType<SongElsewhere>, required: true },
    /** '' while neither is chosen. */
    keeps: { type: String as PropType<Kept | ''>, default: '' },
    disabled: { type: Boolean, default: false },
    /** Its tags cannot be written, so it can only go. */
    locked: { type: Boolean, default: false },
  },
  emits: {
    keep: (which: Kept) => ['this', 'other', 'both'].includes(which),
  },
  computed: {
    files(): Shown[] {
      const { file, there } = this
      const sounds = ({ format, bitrate }: FileQuality): string =>
        bitrate ? `${format} · ${this.$n(bitrate)} kbit/s` : format
      return [
        {
          which: 'this',
          id: file.id,
          name: this.$t('tagging.single.thisFile'),
          path: file.path,
          sounds: sounds(there.mine),
          better: there.quality > 0,
        },
        {
          which: 'other',
          id: there.id,
          name: this.$t('tagging.single.otherFile'),
          path: there.path,
          sounds: sounds(there),
          better: there.quality < 0,
        },
      ]
    },
  },
  methods: {
    songToHear,
    stays(which: Kept): boolean {
      return this.keeps === 'both' || this.keeps === which
    },
    becomes(which: Kept): string {
      if (!this.keeps || this.keeps === 'both') return ''
      return this.$t(`tagging.single.${this.keeps === which ? 'stays' : 'goes'}`)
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

.song-there__quality {
  display: flex;
  flex: none;
  flex-direction: column;
  align-items: flex-end;
  font-variant-numeric: tabular-nums;
}
</style>
