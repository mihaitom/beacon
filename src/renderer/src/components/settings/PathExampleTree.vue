<template>
  <ul class="path-example-tree">
    <li v-for="node in nodes" :key="node.key">
      <span
        class="path-example-tree__row"
        :class="{ 'path-example-tree__row--file': !node.paths.length }"
      >
        <v-icon
          :icon="node.paths.length ? 'mdi-folder' : 'mdi-music-note'"
          size="18"
          class="path-example-tree__icon"
        />
        <span class="path-example-tree__name">{{ node.name }}</span>
      </span>
      <path-example-tree v-if="node.paths.length" :paths="node.paths" />
    </li>
  </ul>
</template>

<script lang="ts">
import type { PropType } from 'vue'

interface PathNode {
  /** A folder and a file can share a name. */
  key: string
  name: string
  /** What is in it, from here on. Empty for a file. */
  paths: string[]
}

/** Example files as the folders they lie in, the way a file manager shows
 * them (what a renaming changes is tagging/PathTrees.vue).
 * Folders several of them share are there once. */
export default {
  name: 'PathExampleTree',
  props: { paths: { type: Array as PropType<string[]>, required: true } },
  computed: {
    nodes(): PathNode[] {
      const nodes = new Map<string, PathNode>()
      for (const path of this.paths) {
        const end = path.indexOf('/')
        const name = end < 0 ? path : path.slice(0, end)
        const key = end < 0 ? name : `${name}/`
        const node = nodes.get(key) ?? { key, name, paths: [] }
        if (end >= 0) node.paths.push(path.slice(end + 1))
        nodes.set(key, node)
      }
      return [...nodes.values()]
    },
  },
}
</script>

<style scoped>
.path-example-tree {
  margin: 0;
  padding: 0;
  list-style: none;
}

/* The line down from the middle of the folder's icon. */
.path-example-tree .path-example-tree {
  margin-inline-start: 8px;
  padding-inline-start: 16px;
  border-inline-start: 1px solid rgba(var(--v-theme-on-surface), 0.14);
}

/* Only what another pattern names differently is new, and comes in. */
.path-example-tree__row {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding-block: 4px;
  font-size: 0.8125rem;
  line-height: 18px;
  color: rgba(var(--v-theme-on-surface), 0.75);
  animation: path-example-tree-in 0.25s ease-out;
}

.path-example-tree__row--file {
  color: rgb(var(--v-theme-on-surface));
}

.path-example-tree__icon {
  flex: none;
  color: rgb(var(--v-theme-primary));
}

.path-example-tree__row--file .path-example-tree__icon {
  color: rgba(var(--v-theme-on-surface), 0.5);
}

.path-example-tree__name {
  min-width: 0;
  overflow-wrap: anywhere;
}

@keyframes path-example-tree-in {
  from {
    opacity: 0;
    transform: translateX(-6px);
  }
}

@media (prefers-reduced-motion: reduce) {
  .path-example-tree__row {
    animation: none;
  }
}
</style>
