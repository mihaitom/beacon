<template>
  <div v-if="joined || akin.length" class="import-parts">
    <section v-if="joined" class="beacon-panel import-parts__panel">
      <div class="import-parts__text">
        <h2 class="text-title-small">
          {{ $t('importing.parts.folders', { n: $n(album.folders!.length) }) }}
        </h2>
        <ul class="import-parts__folders text-body-small text-medium-emphasis">
          <li v-for="(folder, i) in album.folders" :key="i">{{ shown(folder) }}</li>
        </ul>
      </div>
      <v-btn
        variant="text"
        rounded="pill"
        prepend-icon="mdi-call-split"
        :disabled="busy"
        @click="split"
      >
        {{ $t('importing.parts.split') }}
      </v-btn>
    </section>
    <section v-if="akin.length" class="beacon-panel import-parts__panel">
      <div class="import-parts__text">
        <h2 class="text-title-small">{{ belongs }}</h2>
        <p class="text-body-small text-medium-emphasis">{{ $t('importing.hints.together') }}</p>
      </div>
      <v-btn
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-compare"
        :disabled="busy"
        @click="compare"
      >
        {{ $t('importing.parts.compare') }}
      </v-btn>
    </section>
    <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
    <ask-dialog ref="ask" />
    <import-compare-dialog
      ref="compare"
      :busy="busy"
      :failure="failure"
      @join="$emit('join', $event)"
      @apart="$emit('apart', $event)"
    />
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import AskDialog from '@/components/AskDialog.vue'
import ImportCompareDialog from './ImportCompareDialog.vue'
import {
  describeAkin,
  isJoined,
  type ImportAkin,
  type ImportAlbum,
} from '@/services/connect/importing'

/** The folders an album was joined from, and the albums it may belong with. */
export default {
  name: 'ImportParts',
  components: { AskDialog, ImportCompareDialog },
  props: {
    album: { type: Object as PropType<ImportAlbum>, required: true },
    busy: { type: Boolean, default: false },
    /** Why the last attempt came to nothing. */
    failure: { type: String, default: '' },
  },
  emits: {
    join: (ids: string[]) => ids.length > 1,
    apart: (ids: string[]) => ids.length > 1,
    split: () => true,
  },
  computed: {
    joined(): boolean {
      return isJoined(this.album)
    },
    akin(): ImportAkin[] {
      return this.album.akin ?? []
    },
    belongs(): string {
      return describeAkin(this.akin, this.$t)
    },
  },
  methods: {
    compare(): void {
      void (this.$refs.compare as InstanceType<typeof ImportCompareDialog>).open(this.album.id)
    },
    /** Files at the top lie in no folder. */
    shown(folder: string): string {
      return folder || this.$t('importing.parts.top')
    },
    /** Asked first: Beacon does not suggest joining them again. */
    async split(): Promise<void> {
      const agreed = await (this.$refs.ask as InstanceType<typeof AskDialog>).ask({
        title: this.$t('importing.parts.splitTitle'),
        lines: [this.$t('importing.parts.splitText')],
        confirm: this.$t('importing.parts.split'),
        cancel: this.$t('common.cancel'),
      })
      if (agreed) this.$emit('split')
    },
  },
}
</script>

<style scoped>
.import-parts {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.import-parts__panel {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 16px;
}

.import-parts__text {
  flex: 1 1 240px;
  min-width: 0;
  overflow-wrap: anywhere;
}

.import-parts__folders {
  margin: 0;
  padding: 0;
  list-style: none;
}
</style>
