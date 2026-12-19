<template>
  <!-- A picker that drops from its own button, not a context menu at the
     - pointer: what opens it is a control in its own right, the sidebar's
     - field or the phone's pill. Stays open while libraries are ticked. -->
  <v-menu
    :close-on-content-click="false"
    :location="location"
    offset="6"
    @update:model-value="checkServers"
  >
    <template #activator="{ props: menuProps }">
      <slot name="activator" :props="menuProps" :icon="icon" />
    </template>
    <v-list
      density="compact"
      role="menu"
      :aria-label="$t('library.libraries')"
      class="library-folder-menu"
    >
      <context-menu-section :label="$t('library.libraries')" />
      <v-list-item
        :title="$t('library.allLibraries')"
        role="menuitemcheckbox"
        :aria-checked="allShown"
        class="folder-row"
        @click="folders.select([])"
      >
        <template #prepend>
          <span class="server-logo">
            <component :is="logoOf('')" v-if="folders.groups.length === 1" />
            <v-icon v-else icon="mdi-bookshelf" size="20" />
          </span>
        </template>
        <template #append><v-icon v-bind="tick(allShown)" /></template>
      </v-list-item>
      <v-divider v-if="!hasHeading(folders.groups[0])" class="folder-divider" />
      <template v-for="(group, index) in folders.groups" :key="group.server">
        <context-menu-section v-if="hasHeading(group)" :label="group.name">
          <template #prepend>
            <span class="server-logo" :class="{ 'server-logo--off': !isShown(group) }">
              <component :is="logoOf(group.server)" />
            </span>
          </template>
        </context-menu-section>
        <!-- Ends the list of the server above, which it is not part of. -->
        <v-divider v-else-if="hasHeading(folders.groups[index - 1])" class="folder-divider" />
        <v-list-item
          v-for="folder in group.folders"
          :key="folder.id"
          :title="folder.name"
          :subtitle="troubleWith(group.server)"
          role="menuitemcheckbox"
          :aria-checked="isTicked(folder.id)"
          class="folder-row"
          @click="toggle(folder.id)"
        >
          <template #prepend>
            <!-- A server with a single library is that one entry, by its
               - name and logo. Elsewhere the empty space keeps the names in
               - line with the heading's. -->
            <span class="server-logo" :class="{ 'server-logo--off': !isShown(group) }">
              <component
                :is="logoOf(group.server)"
                v-if="folders.groups.length > 1 && !hasHeading(group)"
              />
            </span>
          </template>
          <template #append><v-icon v-bind="tick(isTicked(folder.id))" /></template>
        </v-list-item>
      </template>
    </v-list>
  </v-menu>
</template>

<script lang="ts">
/**
 * Which of the servers' libraries the app shows (stores/libraryFolders.ts).
 * Opened from the sidebar and from the phone's library page, whose button
 * comes in through the `activator` slot; only there at all when the server
 * has more than one library or another server is linked.
 *
 * "All libraries" is its own entry rather than every box ticked: with all
 * of them shown, ticking one library means "just this one", which is what
 * somebody reaching for the menu almost always wants.
 */
import type { Component, PropType } from 'vue'
import ContextMenuSection from './ContextMenuSection.vue'
import { useAuthStore } from '@/stores/auth'
import { serverIcon } from '@/components/auth/serverIcon'
import BeaconLibraryIcon from '@/components/auth/BeaconLibraryIcon.vue'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { useLibraryFoldersStore, type FolderGroup } from '@/stores/libraryFolders'

type MenuLocation = 'bottom start' | 'bottom end' | 'end'

export default {
  name: 'LibraryFolderMenu',
  components: { ContextMenuSection },
  props: {
    location: { type: String as PropType<MenuLocation>, default: 'bottom start' },
  },
  computed: {
    folders() {
      return useLibraryFoldersStore()
    },
    allShown(): boolean {
      return this.folders.active.length === 0
    },
    /** For the button: the logo of the one server that is shown, out of
     * several. Not Beacon's: in the sidebar it would stand right below the
     * app's own mark, the same lighthouse twice. */
    icon(): string | Component {
      const { groups, sources } = this.folders
      const only = sources.length === 1 ? sources[0] : undefined
      if (!only || groups.length < 2) return 'mdi-bookshelf'
      const logo = this.logoOf(only.server)
      return logo === BeaconLibraryIcon ? 'mdi-folder-music' : logo
    },
  },
  methods: {
    logoOf(server: string): Component {
      if (!server && useAuthStore().isOwnLibrary) return BeaconLibraryIcon
      const linked = useLinkedServersStore()
      return serverIcon(linked.typeOf(server), linked.byKey.get(server)?.software)
    },
    /** A server among several that has libraries to list under its name. */
    hasHeading(group: FolderGroup | undefined): boolean {
      return this.folders.groups.length > 1 && (group?.folders.length ?? 0) > 1
    },
    isShown(group: FolderGroup): boolean {
      return this.allShown || group.folders.some((folder) => this.isTicked(folder.id))
    },
    isTicked(id: string): boolean {
      return this.folders.active.includes(id)
    },
    /** Only drawn: the row is what is clicked, and says its state itself. */
    tick(ticked: boolean): { icon: string; color?: string; size: number } {
      return {
        icon: ticked ? '$checkboxOn' : '$checkboxOff',
        color: ticked ? 'primary' : undefined,
        size: 20,
      }
    },
    /** Why a linked server's music may not play right now. */
    troubleWith(server: string): string | undefined {
      const state = useLinkedServersStore().byKey.get(server)?.state
      if (!state || state === 'ok') return undefined
      return this.$t(`settings.linkedState.${state}`)
    },
    /** A server may have gone, or come back, since it was last asked. */
    checkServers(open: boolean): void {
      const servers = useLinkedServersStore()
      if (open && servers.servers.length) void servers.load(true)
    },
    toggle(id: string): void {
      const active = this.folders.active
      this.folders.select(
        active.includes(id) ? active.filter((other) => other !== id) : [...active, id],
      )
    },
  },
}
</script>

<style scoped>
.library-folder-menu {
  min-width: 240px;
  max-width: min(360px, calc(100vw - 24px));
}

.server-logo {
  display: grid;
  place-items: center;
  flex: none;
  width: 20px;
  height: 20px;
  font-size: 20px;
  transition:
    filter 0.2s ease,
    opacity 0.2s ease;
}

.server-logo--off {
  filter: grayscale(1);
  opacity: 0.45;
}

/* The heading's own gap (.panel-title), so every name starts in one line. */
.folder-row :deep(.v-list-item__prepend > .v-list-item__spacer) {
  width: 10px;
}

/* Vuetify dims every icon in a row, which turns a tick's accent muddy. */
.folder-row :deep(.v-list-item__append > .v-icon.text-primary) {
  opacity: 1;
}

.folder-divider {
  margin: 4px 0;
}
</style>
