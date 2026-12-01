<template>
  <!-- A single flat icon rather than LibrarySortSelect's pill: on the artist
     - page it sits on the Fanart backdrop, where a filled field would stand
     - out. The icon itself says which order is on. -->
  <v-menu location="bottom end">
    <template #activator="{ props: menuProps }">
      <v-btn
        v-bind="menuProps"
        :icon="icon"
        variant="text"
        size="small"
        density="comfortable"
        :title="label"
        :aria-label="label"
      />
    </template>
    <v-list density="compact">
      <v-list-item
        v-for="key in keys"
        :key="key"
        :title="$t(`library.albumSort.${key}`)"
        :active="key === modelValue.key"
        @click="pick(key)"
      >
        <template v-if="key === modelValue.key" #append>
          <v-icon
            :icon="modelValue.direction === 'desc' ? 'mdi-arrow-down' : 'mdi-arrow-up'"
            :title="$t(`library.songSort.${modelValue.direction}`)"
            size="small"
          />
        </template>
      </v-list-item>
    </v-list>
  </v-menu>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { defaultAlbumDirection, type AlbumSort, type AlbumSortKey } from '@/services/albumSort'

/** MDI's sort family by what an order compares. */
const ICON_FAMILY: Record<AlbumSortKey, string> = {
  name: 'alphabetical',
  artist: 'alphabetical',
  year: 'calendar',
  added: 'clock',
  rating: 'numeric',
  songCount: 'numeric',
  duration: 'numeric',
}

/** Picking the order that is already on turns it round, so the menu needs
 * no separate direction control. */
export default {
  name: 'AlbumSortMenu',
  props: {
    modelValue: { type: Object as PropType<AlbumSort>, required: true },
    keys: { type: Array as PropType<AlbumSortKey[]>, required: true },
  },
  emits: ['update:modelValue'],
  computed: {
    icon(): string {
      const direction = this.modelValue.direction === 'desc' ? 'descending' : 'ascending'
      return `mdi-sort-${ICON_FAMILY[this.modelValue.key]}-${direction}`
    },
    label(): string {
      return `${this.$t('library.sortBy')}: ${this.$t(`library.albumSort.${this.modelValue.key}`)}`
    },
  },
  methods: {
    pick(key: AlbumSortKey) {
      const sort: AlbumSort =
        key === this.modelValue.key
          ? { key, direction: this.modelValue.direction === 'asc' ? 'desc' : 'asc' }
          : { key, direction: defaultAlbumDirection(key) }
      this.$emit('update:modelValue', sort)
    },
  },
}
</script>
