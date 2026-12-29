<template>
  <p v-if="failed" class="text-body-small text-error" role="alert">
    {{ $t('importing.librariesFailed') }}
  </p>
  <v-select
    v-else-if="libraries.length > 1"
    :model-value="chosen"
    :items="libraries"
    item-title="name"
    item-value="id"
    :label="$t('importing.into')"
    :disabled="disabled"
    variant="solo-filled"
    density="compact"
    flat
    hide-details
    @update:model-value="choose"
  />
</template>

<script lang="ts">
import type { OwnLibrary } from '@/services/connect/ownLibrary'
import { useImportingStore } from '@/stores/importing'

/** Which library albums are added to. With one there is nothing to ask. */
export default {
  name: 'ImportLibrarySelect',
  props: {
    disabled: { type: Boolean, default: false },
  },
  computed: {
    libraries(): OwnLibrary[] {
      return useImportingStore().libraries
    },
    chosen(): number {
      return useImportingStore().libraryId
    },
    failed(): boolean {
      return useImportingStore().librariesFailed
    },
  },
  methods: {
    choose(id: number): void {
      useImportingStore().chooseLibrary(id)
    },
  },
}
</script>
