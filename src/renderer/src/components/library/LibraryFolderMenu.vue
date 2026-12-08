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
      <slot name="activator" :props="menuProps" />
    </template>
    <v-list density="compact" class="library-folder-menu">
      <context-menu-section :label="$t('library.libraries')" />
      <v-list-item :title="$t('library.allLibraries')" @click="folders.select([])">
        <template #prepend>
          <v-checkbox-btn
            :model-value="allShown"
            density="compact"
            class="folder-check"
            @click.stop="folders.select([])"
          />
        </template>
      </v-list-item>
      <v-divider class="folder-divider" />
      <template v-for="(group, index) in folders.groups" :key="group.server">
        <!-- A server with a single library is that one entry, by its name. -->
        <context-menu-section
          v-if="folders.groups.length > 1 && group.folders.length > 1"
          :label="group.name"
        />
        <!-- Ends the list of the server above, which it is not part of. -->
        <v-divider
          v-else-if="(folders.groups[index - 1]?.folders.length ?? 0) > 1"
          class="folder-divider"
        />
        <v-list-item
          v-for="folder in group.folders"
          :key="folder.id"
          :title="folder.name"
          :subtitle="troubleWith(group.server)"
          @click="toggle(folder.id)"
        >
          <template #prepend>
            <v-checkbox-btn
              :model-value="folders.active.includes(folder.id)"
              density="compact"
              class="folder-check"
              @click.stop="toggle(folder.id)"
            />
          </template>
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
import type { PropType } from 'vue'
import ContextMenuSection from './ContextMenuSection.vue'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { useLibraryFoldersStore } from '@/stores/libraryFolders'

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
  },
  methods: {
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
  min-width: 220px;
}

/* As in SongColumnMenu: a standalone checkbox's hit area would push the
 * label away from the other entries. */
.folder-check {
  margin-left: -8px;
}

.folder-divider {
  margin: 4px 0;
}
</style>
