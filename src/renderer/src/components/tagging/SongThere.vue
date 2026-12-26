<template>
  <div class="song-there">
    <p class="text-body-medium song-there__title">
      {{ $t(`tagging.single.${there.quality > 0 ? 'elsewhereWorse' : 'elsewhere'}`) }}
    </p>
    <ul class="song-there__files">
      <li v-for="one in files" :key="one.id" class="song-there__file">
        <listen-button :song-id="one.id" :name="one.name" :load="() => songToHear(one.id)" />
        <div class="song-there__names">
          <p class="text-body-medium">{{ one.name }}</p>
          <p class="text-body-small text-medium-emphasis">{{ one.path }}</p>
        </div>
        <span class="text-body-medium song-there__quality">{{ one.sounds }}</span>
        <span class="song-there__verdict">
          <v-chip size="small" variant="tonal" :color="one.better ? 'success' : undefined">
            {{
              $t(
                `tagging.single.quality.${one.better ? 'better' : there.quality ? 'worse' : 'same'}`,
              )
            }}
          </v-chip>
        </span>
      </li>
    </ul>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { FileQuality, SongElsewhere, TagFile } from '@/services/connect/tagging'
import { songToHear } from '@/services/library/listening'
import ListenButton from './ListenButton.vue'

interface Shown {
  id: string
  name: string
  path: string
  sounds: string
  better: boolean
}

/** A song with wrong tags beside the file that has the right ones: which of
 * the two is worth keeping. */
export default {
  name: 'SongThere',
  components: { ListenButton },
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    there: { type: Object as PropType<SongElsewhere>, required: true },
  },
  computed: {
    files(): Shown[] {
      const { file, there } = this
      const sounds = ({ format, bitrate }: FileQuality): string =>
        bitrate ? `${format} · ${this.$n(bitrate)} kbit/s` : format
      return [
        {
          id: file.id,
          name: this.$t('tagging.single.thisFile'),
          path: file.path,
          sounds: sounds(there.mine),
          better: there.quality > 0,
        },
        {
          id: there.id,
          name: this.$t('tagging.single.otherFile'),
          path: there.path,
          sounds: sounds(there),
          better: there.quality < 0,
        },
      ]
    },
  },
  methods: { songToHear },
}
</script>

<style scoped>
.song-there {
  padding: 12px 14px 8px;
  border-radius: 8px;
  background: rgba(var(--v-theme-warning), 0.12);
}

.song-there__title {
  font-weight: 600;
}

.song-there__files {
  margin: 6px 0 0 -8px;
  padding: 0;
  list-style: none;
}

.song-there__file {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 12px;
  padding: 4px 0;
}

.song-there__names {
  flex: 1 1 240px;
  min-width: 0;
  overflow-wrap: anywhere;
}

.song-there__quality {
  font-variant-numeric: tabular-nums;
}

/* As wide for both, or the qualities would not line up. */
.song-there__verdict {
  flex: none;
  min-width: 104px;
}
</style>
