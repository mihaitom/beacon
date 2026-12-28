<template>
  <dl class="tag-changes">
    <template v-for="change in changes" :key="change.name">
      <dt class="text-body-small text-medium-emphasis tag-changes__label">
        {{ labelOf(change.name) }}
      </dt>
      <dd class="text-body-small tag-changes__values">
        <tag-change :change="change" />
      </dd>
    </template>
    <template v-if="cover">
      <dt class="text-body-small text-medium-emphasis tag-changes__label">
        {{ $t('tagging.cover.title') }}
      </dt>
      <dd class="text-body-small tag-changes__values">{{ $t('tagging.cover.replaced') }}</dd>
    </template>
  </dl>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { TagValueChange } from '@/services/connect/tagging'
import TagChange from './TagChange.vue'

/** What changes in one file, field by field. */
export default {
  name: 'TagChangeRows',
  components: { TagChange },
  props: {
    changes: { type: Array as PropType<TagValueChange[]>, required: true },
    cover: { type: Boolean, default: false },
  },
  methods: {
    /** The history may name a tag the editor has no field for. */
    labelOf(name: string): string {
      const key = `tagging.fields.${name}`
      return this.$te(key, 'en') ? this.$t(key) : name
    },
  },
}
</script>

<style scoped>
.tag-changes {
  display: grid;
  grid-template-columns: fit-content(11rem) minmax(0, 1fr);
  gap: 4px 16px;
  margin: 0;
}

/* A long name wraps rather than take the room of the values. */
.tag-changes__label {
  min-width: 7rem;
}

.tag-changes__values {
  margin: 0;
  min-width: 0;
}

@media (max-width: 480px) {
  .tag-changes {
    grid-template-columns: minmax(0, 1fr);
    row-gap: 0;
  }
}
</style>
