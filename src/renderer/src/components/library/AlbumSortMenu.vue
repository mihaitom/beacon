<template>
  <!-- Two flat icons rather than LibrarySortSelect's pill: on the artist
     - page they sit on the Fanart backdrop, where a filled field would stand
     - out. The first picks the order and shows which kind it is, the arrow
     - beside it turns it round. -->
  <span class="album-sort">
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
        />
      </v-list>
    </v-menu>
    <v-btn
      :icon="modelValue.direction === 'desc' ? 'mdi-arrow-down' : 'mdi-arrow-up'"
      variant="text"
      size="small"
      density="comfortable"
      :title="$t(`library.songSort.${modelValue.direction}`)"
      :aria-label="$t(`library.songSort.${modelValue.direction}`)"
      @click="turnRound"
    />
  </span>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { defaultAlbumDirection, type AlbumSort, type AlbumSortKey } from '@/services/albumSort'

/** What an order compares, without a direction: the arrow beside it says
 * that. */
const ICON: Record<AlbumSortKey, string> = {
  name: 'mdi-sort-alphabetical-variant',
  artist: 'mdi-sort-alphabetical-variant',
  year: 'mdi-calendar-blank-outline',
  added: 'mdi-clock-outline',
  rating: 'mdi-sort-numeric-variant',
  songCount: 'mdi-sort-numeric-variant',
  duration: 'mdi-sort-numeric-variant',
}

/** The order of an artist's albums: a menu for which one, and an arrow
 * beside it for which way round. */
export default {
  name: 'AlbumSortMenu',
  props: {
    modelValue: { type: Object as PropType<AlbumSort>, required: true },
    keys: { type: Array as PropType<AlbumSortKey[]>, required: true },
  },
  emits: ['update:modelValue'],
  computed: {
    icon(): string {
      return ICON[this.modelValue.key]
    },
    label(): string {
      return `${this.$t('library.sortBy')}: ${this.$t(`library.albumSort.${this.modelValue.key}`)}`
    },
  },
  methods: {
    pick(key: AlbumSortKey) {
      if (key === this.modelValue.key) return
      this.$emit('update:modelValue', { key, direction: defaultAlbumDirection(key) })
    },
    turnRound() {
      const direction = this.modelValue.direction === 'asc' ? 'desc' : 'asc'
      this.$emit('update:modelValue', { key: this.modelValue.key, direction })
    },
  },
}
</script>

<style scoped>
.album-sort {
  display: inline-flex;
  align-items: center;
}
</style>
