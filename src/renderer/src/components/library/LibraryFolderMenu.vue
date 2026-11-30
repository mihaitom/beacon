<template>
  <!-- Stays open while libraries are ticked, like the column picker. -->
  <tile-context-menu ref="menu" :close-on-content-click="false">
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
    <v-list-item
      v-for="folder in folders.folders"
      :key="folder.id"
      :title="folder.name"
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
  </tile-context-menu>
</template>

<script lang="ts">
/**
 * Which of the server's libraries the app shows (stores/libraryFolders.ts).
 * Opened from the sidebar and from the phone's library page; only there at
 * all when the server has more than one library.
 *
 * "All libraries" is its own entry rather than every box ticked: with all
 * of them shown, ticking one library means "just this one", which is what
 * somebody reaching for the menu almost always wants.
 */
import TileContextMenu from './TileContextMenu.vue'
import ContextMenuSection from './ContextMenuSection.vue'
import { useLibraryFoldersStore } from '@/stores/libraryFolders'

export default {
  name: 'LibraryFolderMenu',
  components: { TileContextMenu, ContextMenuSection },
  computed: {
    folders() {
      return useLibraryFoldersStore()
    },
    allShown(): boolean {
      return this.folders.active.length === 0
    },
  },
  methods: {
    toggle(id: string): void {
      const active = this.folders.active
      this.folders.select(
        active.includes(id) ? active.filter((other) => other !== id) : [...active, id],
      )
    },
    /** From a click, where the pointer is; from the keyboard, beside the
     * button that was activated. */
    open(event: MouseEvent | KeyboardEvent): void {
      let at: { clientX: number; clientY: number } = event as MouseEvent
      if (!(event instanceof MouseEvent) || (!at.clientX && !at.clientY)) {
        const rect = (event.currentTarget as Element | null)?.getBoundingClientRect()
        at = { clientX: rect?.right ?? 0, clientY: rect?.top ?? 0 }
      }
      ;(this.$refs.menu as { open: (event: MouseEvent) => void }).open(at as MouseEvent)
    },
  },
}
</script>

<style scoped>
/* As in SongColumnMenu: a standalone checkbox's hit area would push the
 * label away from the other entries. */
.folder-check {
  margin-left: -8px;
}

.folder-divider {
  margin: 4px 0;
}
</style>
