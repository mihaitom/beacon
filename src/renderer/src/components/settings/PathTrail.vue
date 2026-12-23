<template>
  <span class="path-trail">
    <template v-for="(part, index) in folders" :key="index">
      <span class="path-trail__folder">{{ part }}</span>
      <v-icon icon="mdi-chevron-right" size="14" class="path-trail__step" aria-label="/" />
    </template>
    <span class="path-trail__file">{{ file }}</span>
  </span>
</template>

<script lang="ts">
/** A file's path as folders leading to it, easier to read than slashes. */
export default {
  name: 'PathTrail',
  props: { path: { type: String, required: true } },
  computed: {
    folders(): string[] {
      return this.path.split('/').slice(0, -1)
    },
    file(): string {
      return this.path.slice(this.path.lastIndexOf('/') + 1)
    },
  },
}
</script>

<style scoped>
.path-trail {
  overflow-wrap: anywhere;
}

.path-trail__folder {
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.path-trail__step {
  margin-inline: 2px;
  opacity: 0.5;
}
</style>
