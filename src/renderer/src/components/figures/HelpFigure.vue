<template>
  <div v-if="content" class="help-figure beacon-panel">
    <friends-figure v-if="'friends' in content" :friends="content.friends" />
    <setup-figure
      v-else
      :left-head="content.leftHead"
      :right-head="content.rightHead"
      :left="content.left"
      :right="content.right"
      :center="content.center"
    />
    <stays-where v-if="content.stays" :columns="content.stays" />
    <p v-if="content.caption" class="help-figure__caption text-body-small text-medium-emphasis">
      {{ content.caption }}
    </p>
  </div>
</template>

<script lang="ts">
import FriendsFigure from './FriendsFigure.vue'
import SetupFigure from './SetupFigure.vue'
import StaysWhere from './StaysWhere.vue'
import { HELP_FIGURES, type HelpFigureContent } from './helpFigures'

/** One of the help's fixed pictures, mounted by HelpDialog.vue where a page
 * marks it. */
export default {
  name: 'HelpFigure',
  components: { FriendsFigure, SetupFigure, StaysWhere },
  props: {
    name: { type: String, required: true },
  },
  computed: {
    content(): HelpFigureContent | null {
      return HELP_FIGURES[this.name] ?? null
    },
  },
}
</script>

<style scoped>
.help-figure {
  margin: 12px 0 20px;
}

.help-figure__caption {
  margin: 10px 2px 0;
}
</style>
