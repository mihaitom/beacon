<template>
  <!-- Nothing where Beacon has no key of its own at AcoustID. -->
  <div v-if="link && link.state !== 'unavailable'" class="bulk-listen">
    <div class="bulk-listen__row">
      <v-switch
        :model-value="on"
        :label="$t('tagging.bulk.listen.label')"
        color="primary"
        density="compact"
        hide-details
        class="bulk-listen__switch"
        @update:model-value="choose($event ? 'known' : '')"
      />
      <segmented-control
        v-if="on"
        :model-value="modelValue"
        :options="ways"
        :label="$t('tagging.bulk.listen.label')"
        dense
        @update:model-value="choose($event === 'all' ? 'all' : 'known')"
      />
    </div>
    <template v-if="on">
      <p class="text-body-small text-medium-emphasis">
        {{ $t(`tagging.bulk.listen.hint.${modelValue}`) }}
      </p>
      <div v-if="link.state !== 'linked'" class="beacon-panel bulk-listen__link">
        <h3 class="eyebrow-label panel-title">AcoustID</h3>
        <tag-acoust-id :link="link" @update:link="link = $event" />
      </div>
    </template>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import SegmentedControl from '@/components/SegmentedControl.vue'
import TagAcoustId from '@/components/tagging/TagAcoustId.vue'
import type { BulkListen } from '@/services/connect/tagBulk'
import { getAcoustId, type AcoustIdLink } from '@/services/connect/tagging'

/** Whether the search for many albums compares the songs' sound with their
 * tags too, and what it goes by. `ready` says whether it can start so. */
export default {
  name: 'TagBulkListen',
  components: { SegmentedControl, TagAcoustId },
  props: {
    modelValue: { type: String as PropType<BulkListen>, required: true },
  },
  emits: {
    'update:modelValue': (listen: BulkListen) => typeof listen === 'string',
    ready: (ready: boolean) => typeof ready === 'boolean',
  },
  data() {
    return { link: null as AcoustIdLink | null }
  },
  computed: {
    on(): boolean {
      return this.modelValue !== ''
    },
    ready(): boolean {
      return !this.on || this.link?.state === 'linked'
    },
    ways() {
      return (['known', 'all'] as const).map((value) => ({
        value,
        title: this.$t(`tagging.bulk.listen.way.${value}`),
      }))
    },
  },
  watch: {
    ready: {
      immediate: true,
      handler(ready: boolean) {
        this.$emit('ready', ready)
      },
    },
  },
  async created() {
    try {
      this.link = await getAcoustId()
    } catch (error) {
      console.warn('[tagging] AcoustID not asked:', error)
    }
  },
  methods: {
    choose(listen: BulkListen): void {
      this.$emit('update:modelValue', listen)
    },
  },
}
</script>

<style scoped>
.bulk-listen {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.bulk-listen__row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 20px;
}

.bulk-listen__switch {
  flex: none;
}

.bulk-listen__link {
  max-width: 560px;
}
</style>
