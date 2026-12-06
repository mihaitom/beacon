<template>
  <v-menu location="bottom start">
    <template #activator="{ props: menuProps }">
      <v-btn
        v-bind="menuProps"
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-open-in-new"
        append-icon="mdi-menu-down"
      >
        {{ $t('library.openIn') }}
      </v-btn>
    </template>
    <v-list density="compact">
      <v-list-item
        v-for="link in links"
        :key="link.key"
        :href="link.url"
        target="_blank"
        rel="noopener"
        :title="link.name"
      >
        <template #prepend>
          <img
            :src="link.icon"
            alt=""
            class="external-links-menu__icon"
            :class="{ 'external-links-menu__icon--invert': link.invert && dark }"
          />
        </template>
      </v-list-item>
    </v-list>
  </v-menu>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { ExternalLinkMeta, ExternalLinkKey } from './externalArtistLinks'

/** An artist's pages on other services, one menu instead of a row of
 * icons that grows with every service the artist is on. */
export default {
  name: 'ExternalLinksMenu',
  props: {
    links: {
      type: Array as PropType<(ExternalLinkMeta & { key: ExternalLinkKey; url: string })[]>,
      required: true,
    },
    /** A dark menu, where the black glyphs (`invert`) are turned white. */
    dark: { type: Boolean, default: false },
  },
}
</script>

<style scoped>
.external-links-menu__icon {
  width: 20px;
  height: 20px;
  margin-inline-end: 16px;
  object-fit: contain;
}

.external-links-menu__icon--invert {
  filter: invert(1);
}
</style>
