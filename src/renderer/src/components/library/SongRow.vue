<template>
  <div
    class="song-row"
    :class="{
      'song-row--current': isCurrentSong,
      'song-row--selected': selected,
      'song-row--reorderable': reorderable,
      'song-row--drag-over-before': dragOverPosition === 'before',
      'song-row--drag-over-after': dragOverPosition === 'after',
      'song-row--dragging': dragging,
    }"
    :draggable="reorderable"
    @click="selectionMode && $emit('toggle-select', song, index, $event)"
    @dblclick="$emit('play', song, index)"
    @contextmenu.prevent="openRowMenu($event)"
    @mouseenter="isHovered = true"
    @mouseleave="isHovered = false"
    @dragstart="onDragStart"
    @dragover="onDragOver"
    @dragleave="onDragLeave"
    @drop="onDrop"
    @dragend="onDragEnd"
  >
    <!-- One pass over the resolved column list (SongTable.vue hands the
       - same array to SongTableHeader.vue), so a row can only ever draw the
       - columns its heading row drew, at the same widths. The five branches
       - below are the cells that hold something other than words - see
       - services/library/songColumns.ts's `cell`. -->
    <template v-for="column in columns" :key="column.key">
      <div
        v-if="column.cell === 'index'"
        :data-column="column.key"
        class="song-col song-col--index text-medium-emphasis text-body-small"
        :style="{ flex: column.flex, minWidth: column.minWidth }"
      >
        <v-checkbox-btn
          v-if="selectionMode || isHovered"
          :model-value="selected"
          density="compact"
          class="song-select-checkbox"
          @click.stop="$emit('toggle-select', song, index, $event)"
        />
        <template v-else-if="isCurrentSong">
          <v-icon icon="mdi-volume-high" size="14" color="primary" />
        </template>
        <template v-else>{{ displayNumber ?? (index != null ? index + 1 : '') }}</template>
      </div>

      <!-- Single click plays (or, mid-selection, toggles select like the
         - rest of the row) — previously non-interactive, just a static
         - thumbnail, unlike dblclick-anywhere-on-the-row which already
         - played. -->
      <cover-art
        v-else-if="column.cell === 'cover'"
        :cover-art-id="song.coverArtId"
        :size="40"
        :data-column="column.key"
        class="song-col song-col--cover"
        :style="{ flex: column.flex, minWidth: column.minWidth }"
        @click.stop="onCoverClick"
      />

      <div
        v-else-if="column.cell === 'title'"
        :data-column="column.key"
        class="song-col song-col--text"
        :style="{ flex: column.flex, minWidth: column.minWidth }"
      >
        <div class="text-body-medium" :class="{ 'text-primary': isCurrentSong }">
          {{ song.title }}
        </div>
        <artist-credit
          :credit="song.artist"
          :artist-id="song.artistId"
          :credits="song.credits"
          class="song-artist-link text-body-small text-medium-emphasis"
        />
      </div>

      <div
        v-else-if="column.cell === 'album'"
        :data-column="column.key"
        class="song-col song-col--text"
        :style="{ flex: column.flex, minWidth: column.minWidth }"
      >
        <router-link
          :to="`/albums/${song.albumId}`"
          class="song-album-link text-body-small text-medium-emphasis"
          @click.stop
        >
          {{ song.album }}
        </router-link>
      </div>

      <!-- Stars only on a row that has them or is hovered: an unrated
         - library would otherwise show five hollow stars on every line, and
         - the column is meant to be quiet until it is used. The column is
         - only resolved at all where the server has a 1-5 scale, so nothing
         - here asks about that a second time. -->
      <div
        v-else-if="column.cell === 'rating'"
        :data-column="column.key"
        class="song-col song-col--rating"
        :style="{ flex: column.flex, minWidth: column.minWidth }"
      >
        <transition name="rating-fade">
          <v-rating
            v-if="rated && (song.rating > 0 || isHovered)"
            :model-value="song.rating"
            length="5"
            size="small"
            density="compact"
            active-color="primary"
            hover
            clearable
            class="song-rating"
            @click.stop
            @update:model-value="$emit('set-rating', { song, rating: $event })"
          />
        </transition>
      </div>

      <div
        v-else-if="column.cell === 'actions'"
        :data-column="column.key"
        class="song-col song-col--actions"
        :style="{ flex: column.flex, minWidth: column.minWidth }"
      >
        <v-btn
          v-if="authStore.capabilities.favorites"
          :icon="song.starred ? 'mdi-heart' : 'mdi-heart-outline'"
          :color="song.starred ? 'primary' : undefined"
          variant="text"
          density="comfortable"
          size="small"
          :title="$t(song.starred ? 'library.unstar' : 'library.star')"
          :aria-label="$t(song.starred ? 'library.unstar' : 'library.star')"
          @click.stop="$emit('toggle-star', song)"
        />
        <!-- A song of a linked server that hands out its files, into
         - Beacon's own library (stores/takeIn.ts). -->
        <v-btn
          v-if="takeInFrom"
          icon="mdi-import"
          variant="text"
          density="comfortable"
          size="small"
          :loading="takeInRunning"
          :title="$t('library.takeIn.hint')"
          :aria-label="$t('library.takeIn.hint')"
          @click.stop="download"
        />
        <v-btn
          icon="mdi-dots-vertical"
          variant="text"
          density="comfortable"
          size="small"
          :title="$t('common.moreActions')"
          :aria-label="$t('common.moreActions')"
          @click.stop="openRowMenu($event)"
        />
      </div>

      <div
        v-else
        :data-column="column.key"
        class="song-col song-col--text text-body-small text-medium-emphasis"
        :class="{ 'song-col--end': column.align === 'end' }"
        :style="{ flex: column.flex, minWidth: column.minWidth }"
      >
        {{ cellText(column) }}
      </div>
    </template>

    <!-- The shared tile/row menu — see TileContextMenu.vue for the
     - positioning, the one-open-at-a-time rule and the scroll lock all of
     - them share. Everything below is this row's own actions. -->
    <tile-context-menu v-if="menuMounted" ref="menu">
      <!-- Only when this row is itself part of a multi-selection (not
         - just "some selection exists elsewhere") — matches
         - SongTable.vue's selectedOrSingle(), the same condition under
         - which Play Next/Add to Queue/Add to Playlist below actually act
         - on the whole selection instead of just this one song. Makes that
         - otherwise-invisible scope switch visible before anything's
         - clicked. -->
      <v-list-subheader v-if="showSelectionSubheader">
        {{ $n(selectedCount) }}
        {{ selectedCount === 1 ? $t('library.song1') : $t('library.songsN') }}
        {{ $t('library.selected') }}
      </v-list-subheader>
      <!-- What comes out of the speakers, in the order it gets there:
         - now, next, at the end — then Song Radio, which is the one entry
         - that conjures a queue rather than adding to the one there is.
         - See docs/styleguide.md's context-menu section for the four
         - sections every menu in the app is cut into.
         -
         - Play has a real "whole selection" reading too — see
         - SongTable.vue's playSong(), which replaces the queue with the
         - selection and starts the first one instead of starting the full
         - list from this song's position, same as Play Next/Add to
         - Queue/Add to Playlist below (selectedOrSingle). Song Radio
         - doesn't: it always seeds a fresh queue off just this one track,
         - so it hides once this row is part of an actual multi-selection
         - instead of offering an action that silently ignores everything
         - else selected. -->
      <context-menu-section :label="$t('library.menuPlayback')" />
      <v-list-item @click="$emit('play', song, index)">
        <template #prepend><v-icon icon="mdi-play" size="small" /></template>
        <v-list-item-title>{{ $t('library.play') }}</v-list-item-title>
      </v-list-item>
      <v-list-item @click="$emit('play-next', song, index)">
        <template #prepend><v-icon icon="mdi-skip-next-outline" size="small" /></template>
        <v-list-item-title>{{ $t('library.playNext') }}</v-list-item-title>
      </v-list-item>
      <mix-in-submenu @mix-in="$emit('mix-in', song, index, $event)" />
      <v-list-item @click="$emit('add-to-queue', song, index)">
        <template #prepend><v-icon icon="mdi-playlist-plus" size="small" /></template>
        <v-list-item-title>{{ $t('common.addToQueue') }}</v-list-item-title>
      </v-list-item>
      <v-list-item
        v-if="authStore.capabilities.songRadio && !showSelectionSubheader"
        @click="$emit('song-radio', song)"
      >
        <template #prepend><v-icon icon="mdi-radio-tower" size="small" /></template>
        <v-list-item-title>{{ $t('library.songRadio') }}</v-list-item-title>
      </v-list-item>
      <v-list-item
        v-if="audiomuse.available && !showSelectionSubheader"
        @click="startDiscoveryRadio"
      >
        <template #prepend><v-icon icon="mdi-compass-outline" size="small" /></template>
        <v-list-item-title>{{ $t('library.discoveryRadio') }}</v-list-item-title>
      </v-list-item>
      <v-list-item v-if="!showSelectionSubheader && canPathTo(song as Song)" @click="pathTo">
        <template #prepend><v-icon icon="mdi-map-marker-path" size="small" /></template>
        <v-list-item-title>{{ $t('library.pathTo') }}</v-list-item-title>
      </v-list-item>

      <!-- What is still true tomorrow. The queue section above is undone
         - by playing something else; this writes to a playlist. -->
      <context-menu-section :label="$t('library.menuLibrary')" />
      <!-- One song's own stars, so gone in a multi-selection like Song
         - Radio above, rather than rating only the row under the pointer. -->
      <rating-item v-if="!showSelectionSubheader" :item="song as Song" />
      <add-to-playlist-submenu
        :server="playlistServer"
        @create="$emit('create-playlist', { song, index })"
        @select="$emit('add-to-playlist', { song, playlistId: $event, index })"
      />
      <!-- Only on a playlist's own page, where "the playlist" is
         - unambiguous. Selection-scoped like the entries above it (and
         - unlike Song Radio, which hides instead): removing the rows you
         - picked is exactly what a multi-selection means here. -->
      <v-list-item v-if="removable" @click="$emit('remove', { song, index })">
        <template #prepend><v-icon icon="mdi-playlist-minus" size="small" /></template>
        <v-list-item-title>{{ $t('library.removeFromPlaylist') }}</v-list-item-title>
      </v-list-item>
      <!-- The file itself, into the library's trash: an administrator of
         - Beacon's own library only. Selection-scoped like the entries
         - above (DeleteSongsDialog.vue asks first). -->
      <v-list-item v-if="deletable" @click="$emit('delete', song, index)">
        <template #prepend><v-icon icon="mdi-delete-outline" size="small" /></template>
        <v-list-item-title>{{ $t('library.delete.menu') }}</v-list-item-title>
      </v-list-item>
      <!-- The original files onto this device, the selection's as a ZIP. -->
      <v-list-item v-if="savable" @click="$emit('save', song, index)">
        <template #prepend><v-icon icon="mdi-download" size="small" /></template>
        <v-list-item-title>{{ $t('library.saveToDevice.menu') }}</v-list-item-title>
      </v-list-item>
      <!-- The row's own columns already link to both, but the album column
         - can be switched off (or vetoed by the page, as on an album's own
         - tracklist) and the player-bar-sized rows show neither — so this is
         - the one way to reach them that is always there. -->
      <context-menu-section :label="$t('library.menuNavigation')" />
      <v-list-item v-if="song.albumId" :to="`/albums/${song.albumId}`">
        <template #prepend><v-icon icon="mdi-album" size="small" /></template>
        <v-list-item-title>{{ $t('library.goToAlbum') }}</v-list-item-title>
      </v-list-item>
      <go-to-artist-items
        :credit="song.artist"
        :artist-id="song.artistId"
        :credits="song.credits"
      />

      <!-- Last, and in a section of their own: these two are the only
         - entries that open a dialog rather than acting on the queue or
         - taking the app somewhere. Mixed in above, Show image and Info
         - read as part of the playback group they sat in.
         -
         - Neither is selection-scoped — one shows a single picture, the
         - other a sheet of one song's fields, so both stay about the row
         - that was right-clicked however many others happen to be
         - selected. That is the same reasoning behind Song Radio above,
         - which hides itself instead. Show image goes altogether when the
         - song carries no cover. -->
      <context-menu-section :label="$t('library.menuDetails')" />
      <v-list-item v-if="song.coverArtId" @click="showArtwork">
        <template #prepend><v-icon icon="mdi-image-outline" size="small" /></template>
        <v-list-item-title>{{ $t('library.showArtwork') }}</v-list-item-title>
      </v-list-item>
      <v-list-item @click="showInfo">
        <template #prepend><v-icon icon="mdi-information-outline" size="small" /></template>
        <v-list-item-title>{{ $t('library.songInfo') }}</v-list-item-title>
      </v-list-item>
    </tile-context-menu>
  </div>
</template>

<script lang="ts">
import ArtistCredit from './ArtistCredit.vue'
import CoverArt from './CoverArt.vue'
import GoToArtistItems from './GoToArtistItems.vue'
import TileContextMenu from './TileContextMenu.vue'
import ContextMenuSection from './ContextMenuSection.vue'
import AddToPlaylistSubmenu from './AddToPlaylistSubmenu.vue'
import MixInSubmenu from './MixInSubmenu.vue'
import RatingItem from './RatingItem.vue'
import { lazyMenuMixin } from './lazyMenu'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { serverOf } from '@/services/serverIds'
import { useLibraryStore } from '@/stores/library'
import { usePlaybackStore } from '@/stores/playback'
import { useAuthStore } from '@/stores/auth'
import { canSaveToDevice } from '@/services/library/saveToDevice'
import { useTakeInStore } from '@/stores/takeIn'
import { canDeleteFromOwnLibrary } from '@/services/library/songDeletion'
import { useAudioMuseStore } from '@/stores/audiomuse'
import { canPathTo, playDiscoveryRadio, playPathTo } from '@/services/playback/sonicActions'
import type { PropType } from 'vue'
import type { SongColumn } from '@/services/library/songColumns'
import type { Song } from '@/types/library'

export default {
  name: 'SongRow',
  components: {
    ArtistCredit,
    CoverArt,
    GoToArtistItems,
    TileContextMenu,
    ContextMenuSection,
    AddToPlaylistSubmenu,
    MixInSubmenu,
    RatingItem,
  },
  mixins: [lazyMenuMixin],
  props: {
    song: {
      type: Object,
      required: true,
    },
    // Absolute position in the (sorted) list this row belongs to — used
    // for queueing on play, and as the display fallback when
    // displayNumber isn't given.
    index: {
      type: Number,
      default: null,
    },
    // Overrides the shown number with the song's real per-disc song
    // number (see SongTable.vue's groupByDisc) — kept separate from
    // `index` since that one must stay the absolute position for
    // queueing regardless of how the number is displayed.
    displayNumber: {
      type: Number,
      default: null,
    },
    /** The resolved columns, in draw order - the same array
     * SongTableHeader.vue is given, straight from
     * services/library/songColumns.ts. A row never decides for itself which
     * columns exist, which is what keeps it aligned with its heading. */
    columns: {
      type: Array as PropType<SongColumn[]>,
      required: true,
    },
    // True once at least one row in the list is selected — see
    // SongTable.vue's selectionMode getter. Reveals every row's checkbox
    // (not just the hovered one) so the rest of a multi-song selection can
    // be built up without needing to hover each row individually, and
    // turns a plain click anywhere on a row into a toggle instead of a
    // no-op.
    selectionMode: {
      type: Boolean,
      default: false,
    },
    selected: {
      type: Boolean,
      default: false,
    },
    // Playlist detail's own opt-in (see SongTable.vue's identical prop) —
    // the whole row is the drag handle rather than a separate grip, since
    // every column here has to keep lining up with SongTableHeader.vue and
    // an extra one would push all of them out of alignment.
    reorderable: {
      type: Boolean,
      default: false,
    },
    // Playlist detail's own opt-in as well — adds "Remove from playlist"
    // to the menu. Separate from reorderable because the two don't hold at
    // the same times: a column sort takes the drag away (SongTable.vue's
    // canReorder) but not the ability to remove a row.
    removable: {
      type: Boolean,
      default: false,
    },
    // Which side of this row a drop would land on — same two-position
    // indicator QueueRow.vue uses, and for the same reason: one
    // undifferentiated "drag-over" highlight can't say which side of the
    // boundary the dragged song is about to land on.
    dragOverPosition: {
      type: String as () => 'before' | 'after' | null,
      default: null,
    },
    dragging: {
      type: Boolean,
      default: false,
    },
    // Total number of selected rows in the list (SongTable.vue's
    // selectedRowKeys.size) — only actually used to label the context
    // menu's subheader when this row is itself part of that selection (see
    // showSelectionSubheader), so the menu makes it obvious a bulk action
    // is about to apply to the whole selection, not just the row that was
    // right-clicked.
    // The server the selected rows are on, null for several.
    selectionServer: {
      type: String as PropType<string | null>,
      default: '',
    },
    selectedCount: {
      type: Number,
      default: 0,
    },
    /** Whether the selection this row is in may be deleted as a whole. */
    selectionDeletable: { type: Boolean, default: false },
    /** Whether all of it can be saved to this device. */
    selectionSavable: { type: Boolean, default: false },
  },
  emits: [
    'play',
    'play-next',
    'mix-in',
    'song-radio',
    'toggle-star',
    'set-rating',
    'add-to-queue',
    'add-to-playlist',
    'create-playlist',
    'remove',
    'delete',
    'save',
    'toggle-select',
    'dragstart',
    'dragover',
    'dragleave',
    'drop',
    'dragend',
  ],
  data() {
    return {
      isHovered: false,
    }
  },
  computed: {
    /** The linked server this song can be downloaded from, '' for none. */
    takeInFrom(): string {
      return useTakeInStore().serverFor([this.song.id])
    },
    takeInRunning(): boolean {
      return useTakeInStore().downloadingAny([this.song.id])
    },
    libraryStore() {
      return useLibraryStore()
    },
    playbackStore() {
      return usePlaybackStore()
    },
    authStore() {
      return useAuthStore()
    },
    /** Within a selection the menu acts on all of it, which the table
     * judges; alone, on this song. */
    deletable(): boolean {
      return this.showSelectionSubheader
        ? this.selectionDeletable
        : canDeleteFromOwnLibrary([this.song.id])
    },
    savable(): boolean {
      return this.showSelectionSubheader ? this.selectionSavable : canSaveToDevice([this.song.id])
    },
    audiomuse() {
      return useAudioMuseStore()
    },
    isCurrentSong() {
      return this.playbackStore.currentSong?.id === this.song.id
    },
    // See the v-list-subheader's own template comment — only once this row
    // is part of an actual multi-selection, not for a lone selected row
    // (where the subheader would just be redundant noise on top of normal
    // single-row behavior).
    showSelectionSubheader(): boolean {
      return this.selectionMode && this.selected && this.selectedCount > 1
    },
    /** The server whose playlists can take what the menu is about. */
    playlistServer(): string | null {
      return this.showSelectionSubheader ? this.selectionServer : serverOf(this.song.id)
    },
    rated(): boolean {
      return useLinkedServersStore().capabilitiesOf(this.song.id).personalRating
    },
  },
  methods: {
    download(): void {
      void useTakeInStore().download({
        server: this.takeInFrom,
        songs: [this.song.id],
        name: this.song.title,
      })
    },
    canPathTo,
    pathTo() {
      void playPathTo(this.song as Song)
    },
    startDiscoveryRadio() {
      void playDiscoveryRadio(this.song as Song)
    },
    /** What a plain text cell says. The column itself knows - this only
     * hands it the song and the locale it should be written in (a date
     * column reads differently in de than in en). */
    cellText(column: SongColumn): string {
      return column.text ? column.text(this.song as Song, this.$i18n.locale) : ''
    },
    /** Shows this song's cover full size, through the app-wide viewer
     * (ArtworkLightbox.vue in App.vue) rather than as an event this row's
     * parents would have to carry — SongTable.vue sits under a dozen
     * different views, none of which have anything to do with a picture. */
    showArtwork(): void {
      this.$emitter.emit('showArtwork', {
        coverArtId: this.song.coverArtId,
        title: this.song.title,
        subtitle: this.song.album || this.song.artist,
      })
    },
    /** Opens the track's own metadata sheet, through the app-wide dialog
     * (SongInfoDialog.vue in App.vue) rather than as an event this row's
     * parents would have to carry - same arrangement as showArtwork above,
     * and for the same reason. */
    showInfo(): void {
      this.$emitter.emit('showSongInfo', this.song as Song)
    },
    // Every one of these is a no-op unless this row was actually made
    // reorderable — the listeners are bound unconditionally (a template
    // can't add them conditionally without duplicating the whole element),
    // so the guard lives here instead. Without it, dragover's
    // preventDefault() would mark every song row in the app as a drop
    // target for anything at all, files included.
    onDragStart(event: DragEvent) {
      if (!this.reorderable) return
      // Firefox refuses to start a drag at all without data on it.
      event.dataTransfer?.setData('text/plain', String(this.index))
      if (event.dataTransfer) event.dataTransfer.effectAllowed = 'move'
      this.$emit('dragstart', this.index)
    },
    onDragOver(event: DragEvent) {
      if (!this.reorderable) return
      // The default action is "reject the drop" — a dragover that isn't
      // prevented means no drop event ever fires here.
      event.preventDefault()
      this.$emit('dragover', { index: this.index, event })
    },
    onDragLeave(event: DragEvent) {
      if (!this.reorderable) return
      // Also fired on the way from one cell to the next.
      const row = event.currentTarget as HTMLElement
      if (event.relatedTarget instanceof Node && row.contains(event.relatedTarget)) return
      this.$emit('dragleave', this.index)
    },
    onDrop(event: DragEvent) {
      if (!this.reorderable) return
      event.preventDefault()
      this.$emit('drop', { index: this.index, event })
    },
    onDragEnd() {
      if (!this.reorderable) return
      this.$emit('dragend')
    },
    onCoverClick() {
      if (this.selectionMode) this.$emit('toggle-select', this.song, this.index)
      else this.$emit('play', this.song, this.index)
    },
    openRowMenu(event: MouseEvent) {
      void this.openMenu(event)
      void this.audiomuse.ensure()
      // Fetched eagerly (not on-demand when the submenu opens) so the
      // playlist list is already there by the time it's hovered — playlist
      // counts are small enough that this is cheap, and it only ever
      // happens once per session.
      if (this.libraryStore.playlists.length === 0) {
        void this.libraryStore.fetchPlaylists()
      }
    },
  },
}
</script>

<style scoped>
.song-row {
  display: flex;
  align-items: center;
  padding: 4px 8px;
  cursor: default;
  border-radius: 4px;
  gap: 12px;
  /* Otherwise a double-click to play (see @dblclick above) also selects
   * the title/artist text underneath it, like any other double-click on
   * plain text would. */
  user-select: none;
  /* Rows off screen are not drawn. With 400 of them, moving the drop marker
   * took 40ms a frame, and the marker ran seconds behind the pointer. The
   * size is the content's, without the padding. */
  content-visibility: auto;
  contain-intrinsic-size: auto 40px;
}

.song-row:hover {
  background: var(--beacon-hover);
}

/* Only in a list that can actually be reordered (playlist detail) — the
 * grab cursor is the only thing announcing that a row can be picked up at
 * all, since there's no room for a separate handle column. */
.song-row--reorderable {
  cursor: grab;
  transition: opacity 0.15s ease;
}

/* An inset shadow rather than a border, unlike QueueRow.vue's own drop
 * indicator: a border would add its 2px to the row's height, and
 * v-virtual-scroll positions rows off a fixed item-height (see
 * SongTable.vue), so a long playlist would drift by 2px per row. */
.song-row--drag-over-before {
  box-shadow: inset 0 2px 0 0 rgb(var(--v-theme-primary));
}

.song-row--drag-over-after {
  box-shadow: inset 0 -2px 0 0 rgb(var(--v-theme-primary));
}

.song-row--dragging {
  opacity: 0.4;
}

.song-row--current {
  background: rgba(var(--v-theme-primary), 0.08);
}

.song-row--current:hover {
  background: rgba(var(--v-theme-primary), 0.12);
}

.song-row--selected {
  background: rgba(var(--v-theme-primary), 0.14);
}

.song-row--selected:hover {
  background: rgba(var(--v-theme-primary), 0.18);
}

/* Column widths are not here: they come from
 * services/library/songColumns.ts, bound inline on each cell, and
 * SongTableHeader.vue binds the same values - see that file's docstring.
 * What is left here is how a cell *behaves*, which differs between the two
 * (a heading is one word, a row cell holds two lines, a link, or artwork). */
/* Both the width and the floor under it are bound inline from the column
 * registry; this is only the fallback for a cell rendered without one. */
.song-col {
  min-width: 0;
}

/* Every column in a row is one line — the row has a fixed height, so a
 * long title would push the rest of the table out of alignment. */
.song-col--text,
.song-col--text > * {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Every right-aligned column is a figure - a year, a count, a size, a
 * running time, a date. Proportional digits make each of them a slightly
 * different width, so the column wobbles as it is scrolled; tabular ones
 * line up under each other, which is the whole point of aligning them
 * right. */
.song-col--end {
  text-align: right;
  font-variant-numeric: tabular-nums;
}

.song-select-checkbox {
  /* Overrides v-checkbox-btn's default hit-area padding, which is sized
   * for a standalone checkbox, not a 44px-wide index column — without
   * this it visually pushes into the next column. */
  margin: 0 -8px;
}

/* Right-aligned like the figure columns above, and for the same reason -
 * this one just gets there without a heading. */
.song-col--index {
  text-align: right;
  font-variant-numeric: tabular-nums;
}

/* The width is bound from the registry like every other column's, so the
 * heading above it cannot end up over the title instead - the artwork's own
 * `size` fills that box rather than deciding it. */
.song-col--cover {
  cursor: pointer;
}

/* Same fit-content reasoning as .song-artist-link — the cell itself stays
 * full-column-width (it is the flex item that has to line up with its
 * heading), but the actual link inside it is sized to the album name text,
 * not the whole column, so a double-click landing in the empty space next
 * to a short album name doesn't misfire as "go to album page". */
.song-album-link {
  display: block;
  text-decoration: none;
  width: fit-content;
  max-width: 100%;
}

.song-album-link:hover {
  color: rgb(var(--v-theme-primary));
}

.song-artist-link {
  /* The ellipsis rule above needs a block-level box with a bounded width
   * to work against — an <a>'s default `inline` display doesn't respect
   * that. width:
   * fit-content keeps the actual click/hit area sized to the artist name
   * itself instead of stretching block-level across the rest of the
   * row (which made a double-click-to-play landing anywhere in that
   * empty space misfire as "go to artist page" instead — see
   * AlbumCard.vue's own .album-card-artist for the same fix). */
  display: block;
  text-decoration: none;
  width: fit-content;
  max-width: 100%;
}

.song-col--actions,
.song-col--rating {
  display: flex;
  align-items: center;
  justify-content: flex-end;
}

.song-rating :deep(.v-icon) {
  font-size: 16px;
}

.rating-fade-enter-active,
.rating-fade-leave-active {
  transition: opacity 0.15s ease;
}

.rating-fade-enter-from,
.rating-fade-leave-to {
  opacity: 0;
}
</style>
