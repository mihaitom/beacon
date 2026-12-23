<template>
  <div class="import-there text-body-small">
    <p class="text-medium-emphasis import-there__text">
      {{ $t('importing.bench.there', { path: there.path }) }}
      <span class="import-there__sound">{{ sounds }}</span>
    </p>
    <p v-if="there.checking" class="text-medium-emphasis">
      {{ $t('importing.bench.listening') }}
    </p>
    <p v-else-if="there.damaged" class="text-warning">{{ $t('importing.bench.damaged') }}</p>
    <p v-else :class="better ? 'import-there__better' : 'text-medium-emphasis'">
      {{ $t(`importing.bench.quality.${there.quality}`) }}
    </p>
    <p v-if="there.unheard" class="text-medium-emphasis">
      {{ $t('importing.bench.unheard') }}
    </p>
    <p v-if="there.otherCut && !there.checking" class="text-warning">
      {{
        $t('importing.bench.otherCut', {
          here: formatDuration(file.duration),
          there: formatDuration(there.duration),
        })
      }}
    </p>
    <label
      v-if="there.id && file.locked !== 'unreadable' && !there.checking"
      class="import-there__replace"
    >
      <v-checkbox-btn
        :model-value="replace"
        color="primary"
        density="compact"
        class="import-there__tick"
        @update:model-value="$emit('update:replace', !!$event)"
      />
      {{ $t('importing.bench.replace') }}
    </label>
    <p v-if="included && !replace" class="text-medium-emphasis">
      {{ $t('importing.bench.both') }}
    </p>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { isUpgrade, type ImportFile, type ImportThere } from '@/services/connect/importing'
import { formatDuration } from '@/services/library/songFormat'

/** The song a library has already, beside the one that came in: which of
 * them sounds better, and whether the new one takes the old one's place. */
export default {
  name: 'ImportThere',
  props: {
    there: { type: Object as PropType<ImportThere>, required: true },
    file: { type: Object as PropType<ImportFile>, required: true },
    included: { type: Boolean, default: false },
    replace: { type: Boolean, default: false },
  },
  emits: { 'update:replace': (on: boolean) => typeof on === 'boolean' },
  computed: {
    better(): boolean {
      return isUpgrade(this.there)
    },
    /** "MP3 320 kbit/s → FLAC 910 kbit/s" */
    sounds(): string {
      return [this.there, this.file]
        .map(({ format, bitrate }) => (bitrate ? `${format} ${this.$n(bitrate)} kbit/s` : format))
        .join(' → ')
    },
  },
  methods: { formatDuration },
}
</script>

<style scoped>
.import-there {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 2px 14px;
}

.import-there__text {
  flex-basis: 100%;
  overflow-wrap: anywhere;
}

.import-there__sound {
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.import-there__better {
  color: rgb(var(--v-theme-primary));
}

.import-there__replace {
  display: flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
}

.import-there__tick {
  flex: none;
}
</style>
