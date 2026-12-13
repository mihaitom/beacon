<template>
  <v-container fluid class="tools-view">
    <h1 class="page-title tools-view__title">{{ $t('tools.title') }}</h1>
    <template v-if="allowed">
      <measure-section />
      <duplicates-section />
    </template>
    <empty-state
      v-else
      icon="mdi-tools"
      :title="$t('tools.notAllowed')"
      :text="$t('tools.notAllowedText')"
    />
  </v-container>
</template>

<script lang="ts">
import EmptyState from '@/components/EmptyState.vue'
import DuplicatesSection from '@/components/tools/DuplicatesSection.vue'
import MeasureSection from '@/components/tools/MeasureSection.vue'
import { useAuthStore } from '@/stores/auth'

/** What an administrator of Beacon's own library does to the music itself:
 * measuring, and finding duplicates (docs/plans/own-library.md). */
export default {
  name: 'ToolsView',
  components: { DuplicatesSection, EmptyState, MeasureSection },
  computed: {
    allowed(): boolean {
      const auth = useAuthStore()
      return auth.isOwnLibrary && auth.isAdmin === true
    },
  },
}
</script>

<style scoped>
.tools-view {
  max-width: 1100px;
}

.tools-view__title {
  margin-bottom: 24px;
}
</style>
