<template>
  <slot v-if="!current" name="empty" />
  <list-and-detail v-else :opened="opened" :current="within || current.id" @close="back">
    <template #list><slot name="list" :current="current.id" :open="open" /></template>
    <template #detail><slot name="detail" :entry="current" /></template>
  </list-and-detail>
</template>

<script lang="ts">
import type { PropType, SlotsType } from 'vue'
import ListAndDetail from './ListAndDetail.vue'

// Whoever fills the slots knows what kind of entry it handed over; a
// component of the Options API cannot say "the same one".
// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Entry = any

/** Entries with the details of one beside them. That is the first, or the one
 * clicked last; once it has left the list, the one that took its place. */
export default {
  name: 'EntryList',
  components: { ListAndDetail },
  props: {
    entries: { type: Array as PropType<Entry[]>, required: true },
    /** A part of the entry whose details stand in place of the entry's own. */
    within: { type: String, default: '' },
  },
  emits: {
    /** Out of the part again, to the entry it belongs to or to another. */
    leave: () => true,
  },
  slots: Object as SlotsType<{
    empty: object
    list: { current: string; open: (id: string) => void }
    detail: { entry: Entry }
  }>,
  data() {
    return {
      /** The entry clicked last, and where it stood in the list. */
      row: '',
      at: 0,
      /** Its detail was asked for, in a window too narrow for both. */
      opened: false,
    }
  },
  computed: {
    current(): Entry | undefined {
      const { entries } = this
      return (
        entries.find(({ id }) => id === this.row) ?? entries[Math.min(this.at, entries.length - 1)]
      )
    },
  },
  watch: {
    entries(entries: Entry[]) {
      const at = entries.findIndex(({ id }) => id === this.row)
      if (at >= 0) this.at = at
      else this.opened = false
    },
    'current.id'() {
      if (this.within) this.$emit('leave')
    },
  },
  methods: {
    open(id: string): void {
      if (this.within) this.$emit('leave')
      this.row = id
      this.at = this.entries.findIndex((entry) => entry.id === id)
      this.opened = true
    },
    back(): void {
      if (this.within) this.$emit('leave')
      else this.opened = false
    },
  },
}
</script>
