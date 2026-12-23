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
    <section v-if="akin.length" class="beacon-panel">
      <h2 class="text-title-small">{{ $t('importing.parts.akin') }}</h2>
      <ul class="import-parts__akin">
        <li v-for="other in akin" :key="other.id" class="import-parts__panel">
          <div class="import-parts__text">
            <p class="text-body-medium">{{ nameOf(other) }}</p>
            <p class="text-body-small text-medium-emphasis">{{ shown(other.folder) }}</p>
          </div>
          <v-btn
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-call-merge"
            :aria-label="`${$t('importing.parts.join')}: ${nameOf(other)}`"
            :disabled="busy"
            @click="$emit('join', other.id)"
          >
            {{ $t('importing.parts.join') }}
          </v-btn>
        </li>
      </ul>
    </section>
    <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
    <ask-dialog ref="ask" />
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import AskDialog from '@/components/AskDialog.vue'
import { isJoined, type ImportAkin, type ImportAlbum } from '@/services/connect/importing'

/** The folders an album was joined from, and the albums it may belong with. */
export default {
  name: 'ImportParts',
  components: { AskDialog },
  props: {
    album: { type: Object as PropType<ImportAlbum>, required: true },
    busy: { type: Boolean, default: false },
    /** Why the last attempt came to nothing. */
    failure: { type: String, default: '' },
  },
  emits: { join: (id: string) => !!id, split: () => true },
  computed: {
    joined(): boolean {
      return isJoined(this.album)
    },
    akin(): ImportAkin[] {
      return this.album.akin ?? []
    },
  },
  methods: {
    /** Files at the top lie in no folder. */
    shown(folder: string): string {
      return folder || this.$t('importing.parts.top')
    },
    nameOf({ name }: ImportAkin): string {
      return name || this.$t('tagging.unnamed')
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

.import-parts__folders,
.import-parts__akin {
  margin: 0;
  padding: 0;
  list-style: none;
}

.import-parts__akin > li {
  margin-top: 12px;
}

.import-parts__akin > li + li {
  padding-top: 12px;
  border-top: 1px solid var(--beacon-hairline);
}
</style>
