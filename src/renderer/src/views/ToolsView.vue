<template>
  <div v-if="allowed" class="tools-page">
    <div class="tools-view">
      <div class="tools-view__menus">
        <h1 class="page-title tools-view__title">{{ $t('tools.title') }}</h1>
        <measure-section class="tools-view__measure" />
        <duplicates-section output-to="#tools-output-duplicates" class="tools-view__duplicates" />
        <missing-section class="tools-view__missing" />
      </div>
      <div class="tools-view__output">
        <div id="tools-output-duplicates" class="tools-view__duplicates-output" />
      </div>
    </div>
  </div>
  <v-container v-else fluid>
    <h1 class="page-title tools-view__title">{{ $t('tools.title') }}</h1>
    <empty-state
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
import MissingSection from '@/components/tools/MissingSection.vue'
import { useAuthStore } from '@/stores/auth'

/** What an administrator of Beacon's own library does to the music itself:
 * measuring, finding duplicates and forgetting songs whose files are gone
 * (docs/plans/own-library.md). The tools
 * sit on the left, measuring with how far the libraries are; the
 * duplicates found, a long list, on the right. The two columns scroll on
 * their own. */
export default {
  name: 'ToolsView',
  components: { DuplicatesSection, EmptyState, MeasureSection, MissingSection },
  computed: {
    allowed(): boolean {
      const auth = useAuthStore()
      return auth.isOwnLibrary && auth.isAdmin === true
    },
  },
}
</script>

<style scoped>
/* Measured on the page, not the window: the sidebar and the queue take
 * their share first (see Settings tabs in docs/styleguide.md). */
.tools-page {
  container-type: inline-size;
}

.tools-view {
  display: grid;
  /* Wider with the page, so a wide screen gives the tools room too
   * rather than all of it to the list of duplicates. */
  grid-template-columns: minmax(360px, clamp(520px, 28cqi, 680px)) minmax(0, 1fr);
  height: calc(100dvh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px));
}

.tools-view__menus,
.tools-view__output {
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 16px 24px 32px;
}

.tools-view__menus {
  border-right: 1px solid var(--beacon-hairline);
}

.tools-view__title {
  margin-bottom: 24px;
}

.tools-view__duplicates,
.tools-view__missing {
  margin-top: 40px;
}

/* Too narrow for two columns: one, each tool's output under its own
 * controls rather than both outputs after both menus. */
@container (max-width: 879px) {
  .tools-view {
    display: flex;
    flex-direction: column;
    height: auto;
    padding: 16px 16px 32px;
  }

  .tools-view__menus,
  .tools-view__output {
    display: contents;
  }

  .tools-view__title {
    order: 0;
  }

  .tools-view__measure {
    order: 1;
  }

  .tools-view__duplicates {
    order: 2;
  }

  .tools-view__duplicates-output {
    order: 3;
  }

  .tools-view__duplicates-output:not(:empty) {
    margin-top: 16px;
  }
}
</style>
