<template>
  <tile-context-menu ref="menu">
    <template v-if="item?.load">
      <context-menu-section :label="$t('library.menuPlayback')" />
      <v-list-item :disabled="heardByGuests" @click="listen">
        <template #prepend><v-icon icon="mdi-headphones" size="small" /></template>
        <v-list-item-title>{{ $t('library.preview') }}</v-list-item-title>
      </v-list-item>
    </template>
    <context-menu-section :label="$t('library.menuLibrary')" />
    <v-list-item @click="copyPath">
      <template #prepend><v-icon icon="mdi-content-copy" size="small" /></template>
      <v-list-item-title>{{ $t('importing.copyPath') }}</v-list-item-title>
    </v-list-item>
    <template v-if="item?.to">
      <context-menu-section :label="$t('library.menuNavigation')" />
      <v-list-item :to="item.to">
        <template #prepend><v-icon icon="mdi-album" size="small" /></template>
        <v-list-item-title>{{ $t('library.goToAlbum') }}</v-list-item-title>
      </v-list-item>
    </template>
  </tile-context-menu>
</template>

<script lang="ts">
import type { RouteLocationRaw } from 'vue-router'
import ContextMenuSection from '@/components/library/ContextMenuSection.vue'
import TileContextMenu from '@/components/library/TileContextMenu.vue'
import { emitter } from '@/emitter'
import { copyToClipboard } from '@/services/clipboard'
import { previewHeardByGuests } from '@/services/playback/previewAvailability'
import { loadForPreview } from '@/services/playback/previewLoading'
import { usePlaybackStore } from '@/stores/playback'
import type { Song } from '@/types/library'

export interface WaitingItem {
  name: string
  /** Below the import folder. */
  path: string
  /** Its songs; without it there is nothing to listen to yet. */
  load?: () => Promise<Song[]>
  to?: RouteLocationRaw
}

/** The right-click menu of a song or an album that waits in the import
 * folder. The library's own (LibraryItemMenu.vue) is about things only its
 * songs have: ratings, playlists, a place in the queue. */
export default {
  name: 'ImportItemMenu',
  components: { ContextMenuSection, TileContextMenu },
  data() {
    return { item: null as WaitingItem | null }
  },
  computed: {
    heardByGuests(): boolean {
      return previewHeardByGuests()
    },
  },
  methods: {
    open(event: MouseEvent, item: WaitingItem): void {
      this.item = item
      ;(this.$refs.menu as InstanceType<typeof TileContextMenu>).open(event)
    },
    async listen(): Promise<void> {
      const { item } = this
      if (!item?.load) return
      try {
        const songs = await loadForPreview(item.load)
        if (songs) await usePlaybackStore().startPreview(songs)
      } catch (error) {
        console.error('[importing] The songs to listen to could not be loaded:', error)
        emitter.emit('toast', {
          level: 'error',
          title: item.name,
          message: this.$t('library.songsUnavailable'),
        })
      }
    },
    async copyPath(): Promise<void> {
      const { path = '' } = this.item ?? {}
      if (!(await copyToClipboard(path))) return
      emitter.emit('toast', {
        level: 'success',
        title: this.$t('importing.copyPath'),
        message: path,
      })
    },
  },
}
</script>
