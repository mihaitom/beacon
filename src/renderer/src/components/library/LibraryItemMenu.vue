<template>
  <song-context-menu v-if="song" ref="songMenu" :song="song" />
  <album-context-menu v-if="album" ref="albumMenu" :album="album" go-to-album />
</template>

<script lang="ts">
import { useLibraryStore } from '@/stores/library'
import type { Album, Song } from '@/types/library'
import AlbumContextMenu from './AlbumContextMenu.vue'
import SongContextMenu from './SongContextMenu.vue'

/** The menus songs and albums have everywhere, for lists that only know
 * their ids: loaded on the right-click. One of these serves a whole list. */
export default {
  name: 'LibraryItemMenu',
  components: { AlbumContextMenu, SongContextMenu },
  data() {
    return { song: null as Song | null, album: null as Album | null, asked: 0 }
  },
  methods: {
    openSong(event: MouseEvent, id: string): Promise<void> {
      return this.show('songMenu', event, async () => {
        const song = await useLibraryStore().client().getSong(id)
        return () => (this.song = song)
      })
    },
    openAlbum(event: MouseEvent, id: string): Promise<void> {
      return this.show('albumMenu', event, async () => {
        const album = await useLibraryStore().fetchAlbum(id)
        return () => (this.album = album)
      })
    },
    /** Only for the last click: an answer that took longer is for a menu
     * nobody waits for any more. */
    async show(
      ref: 'songMenu' | 'albumMenu',
      event: MouseEvent,
      load: () => Promise<() => unknown>,
    ): Promise<void> {
      const asked = ++this.asked
      try {
        const take = await load()
        if (asked !== this.asked) return
        take()
      } catch (error) {
        console.error('[library-item-menu] Failed to load what was clicked:', error)
        return
      }
      await this.$nextTick()
      const menu = this.$refs[ref] as { open: (event: MouseEvent) => void } | undefined
      menu?.open(event)
    },
  },
}
</script>
