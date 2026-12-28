<template>
  <span class="name-and-artist">
    <span class="name-and-artist__name">{{ name }}</span>
    <span v-if="artist" class="name-and-artist__artist">{{ ` · ${artist}` }}</span>
  </span>
</template>

<script lang="ts">
/** A song or an album and whose it is, in one line and as big as each other. */
export default {
  name: 'NameAndArtist',
  props: {
    name: { type: String, required: true },
    artist: { type: String, default: '' },
  },
}
</script>

<style scoped>
.name-and-artist {
  overflow-wrap: anywhere;
}

/* Or its space would go where the two are boxes of their own. */
.name-and-artist__artist {
  white-space: pre-wrap;
}

.name-and-artist__name {
  font-weight: 600;
}
</style>
