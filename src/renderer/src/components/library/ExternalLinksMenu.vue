<template>
  <v-menu location="bottom start">
    <template #activator="{ props: menuProps }">
      <v-btn
        v-if="compact"
        v-bind="menuProps"
        icon="mdi-open-in-new"
        variant="text"
        size="x-small"
        :title="$t('library.openIn')"
        :aria-label="$t('library.openIn')"
      />
      <v-btn
        v-else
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
 * icons that grows with every service the artist is on. A pill on the
 * artist page, an icon behind the name on a card (`compact`). */
export default {
  name: 'ExternalLinksMenu',
  props: {
    links: {
      type: Array as PropType<(ExternalLinkMeta & { key: ExternalLinkKey; url: string })[]>,
      required: true,
    },
    compact: { type: Boolean, default: false },
  },
  computed: {
    /** The menu takes the theme's surface, where TIDAL's and Discogs'
     * black glyphs (`invert`) have to turn white on a dark one. */
    dark(): boolean {
      return this.$vuetify.theme.current.dark
    },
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
