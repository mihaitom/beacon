<template>
  <v-dialog :model-value="open" max-width="480" scrollable @update:model-value="answer(null)">
    <v-card class="beacon-dialog">
      <v-card-title class="tag-search__title">
        {{ $t('tagging.bulk.search', { n: $n(count) }, count) }}
      </v-card-title>
      <v-card-text class="tag-search__body">
        <template v-if="mayListen">
          <choice-tiles
            v-model="listen"
            :options="ways"
            :label="$t('tagging.bulk.listen.label')"
            stacked
          />
          <div v-if="listen && link?.state !== 'linked'" class="beacon-panel">
            <h3 class="eyebrow-label panel-title">AcoustID</h3>
            <tag-acoust-id :link="link" @update:link="link = $event" />
          </div>
        </template>
        <p v-for="line in warnings" :key="line" class="text-body-medium text-warning">{{ line }}</p>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="answer(null)">{{ $t('common.cancel') }}</v-btn>
        <v-btn variant="text" color="primary" :disabled="!ready" @click="answer(choice)">
          {{ $t(`tagging.bulk.${warnings.length ? 'replace.confirm' : 'start'}`) }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import ChoiceTiles, { type ChoiceTile } from '@/components/ChoiceTiles.vue'
import TagAcoustId from '@/components/tagging/TagAcoustId.vue'
import type { BulkListen } from '@/services/connect/tagBulk'
import { getAcoustId, type AcoustIdLink } from '@/services/connect/tagging'

const WAYS: readonly { value: BulkListen; key: string; icon: string }[] = [
  { value: '', key: 'none', icon: 'mdi-tag-text-outline' },
  { value: 'known', key: 'known', icon: 'mdi-waveform' },
  { value: 'all', key: 'all', icon: 'mdi-headphones' },
]

/** Asked before many albums are searched for: how closely to look, and
 * whether what the last search found may go. */
export default {
  name: 'TagSearchDialog',
  components: { ChoiceTiles, TagAcoustId },
  data() {
    return {
      open: false,
      count: 0,
      warnings: [] as string[],
      /** As it was chosen last, while the page is open. */
      listen: '' as BulkListen,
      link: null as AcoustIdLink | null,
      resolve: null as ((listen: BulkListen | null) => void) | null,
    }
  },
  computed: {
    /** Not where Beacon has no key of its own at AcoustID. */
    mayListen(): boolean {
      return !!this.link && this.link.state !== 'unavailable'
    },
    choice(): BulkListen {
      return this.mayListen ? this.listen : ''
    },
    ready(): boolean {
      return !this.choice || this.link?.state === 'linked'
    },
    ways(): ChoiceTile[] {
      return WAYS.map(({ value, key, icon }) => ({
        value,
        icon,
        name: this.$t(`tagging.bulk.listen.way.${key}`),
        hint: this.$t(`tagging.bulk.listen.hint.${key}`),
      }))
    },
  },
  beforeUnmount() {
    this.resolve?.(null)
  },
  methods: {
    /** What to listen to, null when it was called off. With nothing to
     * choose and nothing to lose it is not asked. */
    async ask(count: number, warnings: string[]): Promise<BulkListen | null> {
      try {
        this.link = await getAcoustId()
      } catch (error) {
        console.warn('[tagging] AcoustID not asked:', error)
      }
      if (!this.mayListen && !warnings.length) return ''
      this.resolve?.(null)
      this.count = count
      this.warnings = warnings
      this.open = true
      return new Promise((resolve) => (this.resolve = resolve))
    },
    answer(listen: BulkListen | null): void {
      this.open = false
      this.resolve?.(listen)
      this.resolve = null
    },
  },
}
</script>

<style scoped>
.tag-search__title {
  white-space: normal;
}

.tag-search__body {
  display: flex;
  flex-direction: column;
  gap: 16px;
}
</style>
