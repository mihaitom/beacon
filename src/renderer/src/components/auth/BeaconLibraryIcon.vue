<template>
  <!-- Beacon's own library, beside the Navidrome, Jellyfin and Plex marks.
     - Sized by the font, as the logos are by their box. -->
  <v-icon icon="mdi-lighthouse-on" color="primary" class="beacon-library-icon" />
</template>

<script lang="ts">
export default { name: 'BeaconLibraryIcon' }
</script>

<style scoped>
.beacon-library-icon {
  font-size: inherit;
}
</style>
