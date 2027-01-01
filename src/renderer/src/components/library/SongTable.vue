<template>
  <div class="song-table" :class="{ 'song-table--with-alphabet-bar': showAlphabetBar }">
    <song-table-header
      v-if="!grid"
      :class="{ 'song-table-header--sticky': stickyHeader }"
      :columns="fittedColumns"
      :configurable="!columns"
      :sort-key="sortKey"
      :sort-direction="sortDirection"
      :sortable="sort === undefined"
      :selected-count="selectedRowKeys.size"
      :total-count="sortedSongs.length"
      @sort="onSort"
      @toggle-select-all="toggleSelectAll"
    />
    <template v-if="loading">
      <div v-for="n in skeletonRowCount" :key="n" class="song-row song-row--skeleton">
        <!-- The same resolved columns the real rows will use, so the
         - placeholder has the shape of the table it stands in for.
         - Heights straight off the real row's typography (SongRow.vue):
         - the title is text-body-medium at 20px, and everything else in
         - the row - the artist under it and every other column - is
         - text-body-small at 16px. Getting the second title line wrong
         - made every skeleton row 4px taller than the row replacing it. -->
        <template v-for="column in fittedColumns" :key="column.key">
          <v-skeleton-loader
            v-if="column.cell === 'cover'"
            type="image"
            width="40"
            height="40"
            class="rounded skeleton-cell"
            :style="{ flex: column.flex }"
          />
          <div
            v-else-if="column.cell === 'title'"
            class="skeleton-cell"
            :style="{ flex: column.flex }"
          >
            <v-skeleton-loader type="text" :width="column.skeletonWidth" height="20" />
            <v-skeleton-loader type="text" width="38%" height="16" />
          </div>
          <div
            v-else-if="column.cell === 'text'"
            class="skeleton-cell"
            :class="{ 'skeleton-cell--end': column.align === 'end' }"
            :style="{ flex: column.flex }"
          >
            <v-skeleton-loader type="text" :width="column.skeletonWidth" height="16" />
          </div>
          <div v-else class="skeleton-cell" :style="{ flex: column.flex }" />
        </template>
      </div>
    </template>
    <template v-else-if="showDiscGroups">
      <template v-for="group in discGroups" :key="group.discNumber">
        <div class="disc-header text-body-small text-medium-emphasis">
          {{ $t('library.disc', { number: group.discNumber }) }}
        </div>
        <template v-for="row in group.rows" :key="rowKey(row)">
          <missing-song-row
            v-if="row.kind === 'missing'"
            :track="row.track"
            :columns="fittedColumns"
          />
          <song-row
            v-else
            :song="row.song"
            :index="row.index"
            :display-number="editionNumber(row.song) ?? row.song.trackNumber ?? row.index + 1"
            :columns="fittedColumns"
            :selection-mode="selectionMode"
            :selection-server="selectionServer"
            :reorderable="canReorder"
            :removable="removable"
            :drag-over-position="dragOverPosition(row.index)"
            :dragging="dragIndex === row.index"
            :selected="selectedRowKeys.has(row.index)"
            :selected-count="selectedRowKeys.size"
            :selection-deletable="selectionDeletable"
            :selection-savable="selectionSavable"
            @play="playSong"
            @play-next="playNextSong"
            @mix-in="mixInSong"
            @song-radio="startSongRadio"
            @toggle-star="toggleStar"
            @set-rating="setRating"
            @add-to-queue="addToQueue"
            @add-to-playlist="addToPlaylist"
            @create-playlist="openCreatePlaylistDialog"
            @remove="onRemoveRequested"
            @delete="askToDelete"
            @save="saveFiles"
            @toggle-select="toggleSelect"
            @dragstart="onRowDragStart"
            @dragover="onRowDragOver"
            @dragleave="onRowDragLeave"
            @drop="onRowDrop"
            @dragend="onRowDragEnd"
          />
        </template>
      </template>
    </template>
    <!-- Past SONG_VIRTUALIZE_THRESHOLD (any list here — every SongTable
     - consumer renders the load-more-on-scroll way now, see visibleSongs'
     - own comment), switches from incrementally-growing plain rows to
     - v-virtual-scroll instead of mounting the entire list at once — same
     - reasoning as QueueDrawer.vue's QUEUE_VIRTUALIZE_THRESHOLD: that's the
     - mount-everything pattern which froze/crashed the renderer there once
     - a list ran into the tens of thousands. renderless — none of these
     - views box the table into a fixed-height scroll area of its own, the
     - whole page scrolls, so this rides that scroll parent
     - (document.documentElement) instead. -->
    <!-- The grid form (SongsView's grid/list toggle): SongCard tiles, the
     - same sections as the list. Past the virtualize threshold the tiles
     - are chunked into rows that never span two sections, the way
     - AlbumsView.vue does it, so each row's heading sits at its top. -->
    <template v-else-if="grid">
      <v-virtual-scroll
        v-if="virtualizeSongs"
        ref="virtualScroll"
        renderless
        :items="gridRows"
        :item-height="gridRowHeight"
        :item-key="gridRowKey"
      >
        <template #default="{ item: row, index, itemRef }">
          <div
            :ref="itemRef"
            class="song-grid"
            :style="{ paddingTop: index === 0 ? '0px' : `${gridGap}px` }"
          >
            <div v-if="startsSection(row.startIndex)" class="letter-divider">
              <span class="letter-divider__label">{{
                sectionLabel(sectionAt(row.startIndex))
              }}</span>
            </div>
            <song-card
              v-for="(song, column) in row.items"
              :key="`${song.id}-${row.startIndex + column}`"
              :data-song-index="row.startIndex + column"
              :song="song"
            />
          </div>
        </template>
      </v-virtual-scroll>
      <div v-else class="song-grid">
        <template v-for="(song, index) in visibleSongs" :key="`${song.id}-${index}`">
          <div v-if="startsSection(index)" class="letter-divider">
            <span class="letter-divider__label">{{ sectionLabel(sectionAt(index)) }}</span>
          </div>
          <song-card :data-song-index="index" :song="song" />
        </template>
      </div>
    </template>
    <v-virtual-scroll
      v-else-if="virtualizeSongs"
      ref="virtualScroll"
      renderless
      :items="virtualItems"
      :item-height="virtualItemHeight"
    >
      <template #default="{ item }">
        <div
          v-if="item.kind === 'section'"
          :key="`section-${item.section}`"
          class="song-section letter-divider"
        >
          <span class="letter-divider__label">{{ sectionLabel(item.section) }}</span>
        </div>
        <song-row
          v-else
          :key="`${item.song.id}-${item.index}`"
          :data-song-index="item.index"
          :song="item.song"
          :index="item.index"
          :columns="fittedColumns"
          :selection-mode="selectionMode"
          :selection-server="selectionServer"
          :reorderable="canReorder"
          :removable="removable"
          :drag-over-position="dragOverPosition(item.index)"
          :dragging="dragIndex === item.index"
          :selected="selectedRowKeys.has(item.index)"
          :selected-count="selectedRowKeys.size"
          :selection-deletable="selectionDeletable"
          :selection-savable="selectionSavable"
          @play="playSong"
          @play-next="playNextSong"
          @mix-in="mixInSong"
          @song-radio="startSongRadio"
          @toggle-star="toggleStar"
          @set-rating="setRating"
          @add-to-queue="addToQueue"
          @add-to-playlist="addToPlaylist"
          @create-playlist="openCreatePlaylistDialog"
          @remove="onRemoveRequested"
          @delete="askToDelete"
          @save="saveFiles"
          @toggle-select="toggleSelect"
          @dragstart="onRowDragStart"
          @dragover="onRowDragOver"
          @dragleave="onRowDragLeave"
          @drop="onRowDrop"
          @dragend="onRowDragEnd"
        />
      </template>
    </v-virtual-scroll>
    <template v-else>
      <template v-for="row in rows" :key="rowKey(row)">
        <missing-song-row
          v-if="row.kind === 'missing'"
          :track="row.track"
          :columns="fittedColumns"
        />
        <template v-else>
          <div v-if="startsSection(row.index)" class="song-section letter-divider">
            <span class="letter-divider__label">{{ sectionLabel(sectionAt(row.index)) }}</span>
          </div>
          <song-row
            :data-song-index="row.index"
            :song="row.song"
            :index="row.index"
            :display-number="editionNumber(row.song)"
            :columns="fittedColumns"
            :selection-mode="selectionMode"
            :selection-server="selectionServer"
            :reorderable="canReorder"
            :removable="removable"
            :drag-over-position="dragOverPosition(row.index)"
            :dragging="dragIndex === row.index"
            :selected="selectedRowKeys.has(row.index)"
            :selected-count="selectedRowKeys.size"
            :selection-deletable="selectionDeletable"
            :selection-savable="selectionSavable"
            @play="playSong"
            @play-next="playNextSong"
            @mix-in="mixInSong"
            @song-radio="startSongRadio"
            @toggle-star="toggleStar"
            @set-rating="setRating"
            @add-to-queue="addToQueue"
            @add-to-playlist="addToPlaylist"
            @create-playlist="openCreatePlaylistDialog"
            @remove="onRemoveRequested"
            @delete="askToDelete"
            @save="saveFiles"
            @toggle-select="toggleSelect"
            @dragstart="onRowDragStart"
            @dragover="onRowDragOver"
            @dragleave="onRowDragLeave"
            @drop="onRowDrop"
            @dragend="onRowDragEnd"
          />
        </template>
      </template>
    </template>
    <!-- As tall as the rows still to come, so the page has its full height
     - from the start: coming back to a list scrolls to where it was left
     - before the first paint. Keyed, as the observer reports a change only,
     - and one step may not be enough to push this out of sight. -->
    <infinite-scroll-trigger
      v-if="!loading && !virtualizeSongs && shownCount < sortedSongs.length"
      ref="moreTrigger"
      :key="shownCount"
      class="song-table__more"
      :style="{ height: `${hiddenHeight}px` }"
      :margin="REVEAL_MARGIN"
      @trigger="loadMoreVisible"
    />

    <alphabet-index-bar
      v-if="showAlphabetBar"
      :sections="barSections ?? undefined"
      :label="barLabel"
      :available="availableLetters"
      :active="activeLetter"
      @select="jumpToLetter"
    />

    <!-- Reached from a row's own "..." menu -> "Add to playlist" ->
     - "Create new playlist" (SongRow.vue) — pre-seeds the new playlist
     - with whatever song(s) triggered it instead of creating an empty
     - one, which some backends can't even do at all (Plex's playlist
     - endpoint requires at least one starting item; see
     - media/plex_bridge.py's create_playlist()). -->
    <create-playlist-dialog ref="createPlaylistDialog" />
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { usePlaybackStore } from '@/stores/playback'
import { commonServer, serverOf } from '@/services/serverIds'
import { useLibraryStore } from '@/stores/library'
import { firstIndexByLetter, letterForName } from '@/services/alphabetIndex'
import { rawList } from '@/services/library/rawPass'
import { dragEventHalf, reorderTarget } from '@/services/rowReorder'
import { observeActiveLetter, type ActiveLetterHandle } from '@/services/activeLetter'
import SongRow from './SongRow.vue'
import MissingSongRow from './MissingSongRow.vue'
import SongTableHeader from './SongTableHeader.vue'
import CreatePlaylistDialog from './CreatePlaylistDialog.vue'
import { LIST_DIVIDER_HEIGHT, cardRowHeight } from './virtualRowHeight'
import AlphabetIndexBar from './AlphabetIndexBar.vue'
import SongCard from './SongCard.vue'
import InfiniteScrollTrigger from '@/components/InfiniteScrollTrigger.vue'
import { useSongColumnsStore } from '@/stores/songColumns'
import { canSaveToDevice, saveToDevice } from '@/services/library/saveToDevice'
import { useTakeInStore } from '@/stores/takeIn'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { useAuthStore } from '@/stores/auth'
import {
  fitSongColumns,
  resolveSongColumns,
  type SongColumn,
  type SongColumnKey,
} from '@/services/library/songColumns'
import {
  isRangeSectioned,
  sectionFn,
  sectionsFor,
  sortSongs,
  UNKNOWN_YEAR_SECTION,
  type SongSort,
  type SongSortKey,
} from '@/services/library/songBrowse'
import {
  filterOptionLabel,
  filterOptionShortLabel,
  type FilterField,
} from '@/services/library/libraryFilter'
import { ratingSectionLabel } from '@/services/ratingSort'
import type { EditionComparison } from '@/services/library/missingTracks'
import { previewSong } from '@/services/playback/preview'
import type { DeezerAlbumTrack } from '@/services/connect/deezer'
import type { MixInKind } from '@/stores/transitions'
import type { Song } from '@/types/library'
import { canDeleteFromOwnLibrary } from '@/services/library/songDeletion'

// Anything with a sortValue in the column registry, which is every column
// except the cover, and the artist (see songBrowse.ts).
type SortKey = SongSortKey

type VirtualItem = { kind: 'section'; section: string } | { kind: 'row'; song: Song; index: number }

/** A row on screen: a song, or one of the album's songs the library does
 * not hold (`edition`). */
type TableRow =
  { kind: 'song'; song: Song; index: number } | { kind: 'missing'; track: DeezerAlbumTrack }

// A full page of rows at once is what made a page slow to open on an older
// tablet. 30 fill a tall one; the rest follows after the first paint.
const ROWS_PER_STEP = 30
// What tiles start with, and an album: a disc heading or a missing song that
// only shows up later would push the rows being read down.
const PAGE_SIZE = 100
// Two screens or so, for a flick not to outrun the next step.
const REVEAL_MARGIN = 1500

/** Whether all songs of the shorter list are in the longer one. Long lists
 * are virtualized, where how much was revealed does not matter. */
function isSameListEdited(a: Song[], b: Song[]): boolean {
  const [shorter, longer] = a.length <= b.length ? [a, b] : [b, a]
  if (!shorter.length || longer.length > SONG_VIRTUALIZE_THRESHOLD) return false
  const ids = new Set(longer.map((song) => song.id))
  return shorter.every((song) => ids.has(song.id))
}
// See the v-virtual-scroll template comment (above the v-else-if="virtualizeSongs"
// branch) for why this exists and why it mirrors QueueDrawer.vue's own
// QUEUE_VIRTUALIZE_THRESHOLD.
const SONG_VIRTUALIZE_THRESHOLD = 500
// See showAlphabetBar's own comment — matches AlbumsView/ArtistsView's
// PAGE_SIZE (60), a reasonable "more screens than you'd want to scroll by
// hand" cutoff for 48px-tall rows too.
const ALPHABET_BAR_MIN_SONGS = 60
// SongCard.vue's tile width and the gap between tiles - the same pair as
// AlbumsView.vue's ALBUM_ITEM_WIDTH/ALBUM_GAP, as the tiles are the same size.
const GRID_ITEM_WIDTH = 160
const GRID_GAP = 20
// SongRow.vue's height: a 40px cover and 4px on either side.
const ROW_HEIGHT = 48

/** One v-virtual-scroll item in the grid: a row of tiles that never spans
 * two sections. */
interface SongGridRow {
  items: Song[]
  startIndex: number
}

export default {
  name: 'SongTable',
  components: {
    SongCard,
    SongRow,
    MissingSongRow,
    SongTableHeader,
    AlphabetIndexBar,
    CreatePlaylistDialog,
    InfiniteScrollTrigger,
  },
  props: {
    // Pass the complete list this view has (not a pre-sliced page) —
    // sorting and render-slicing (visibleSongs/virtualizeSongs) both happen
    // inside this component, in that order, so a column sort always spans
    // everything given here, and scrolling only ever grows/virtualizes how
    // much of the (already sorted) result is rendered.
    songs: {
      type: Array as () => Song[],
      required: true,
    },
    // Which columns this page has no use for - not a preference, a veto:
    // an album's own tracklist says nothing with an "Album" column of one
    // repeated value, and every row of a genre page has the same genre. A
    // column vetoed here stays in the user's selection and comes back on
    // every other page.
    excludeColumns: { type: Array as PropType<SongColumnKey[]>, default: () => [] },
    // A fixed column set for a table that isn't a browsable list at all -
    // Home's top-songs chart, which is a shelf among other shelves and
    // keeps its own compact shape. Given this, the user's own selection is
    // ignored here and the column menu doesn't offer itself.
    columns: { type: Array as PropType<SongColumnKey[] | null>, default: null },
    // Overridable for views that hand over an already-meaningfully-ordered
    // list — null means "leave it in the order the list was given in" (no
    // column highlighted as active), used by album detail so
    // song-number order is what actually plays, not an
    // alphabetical-by-title reshuffle. ArtistDetailView's/HomeView's "most
    // played" shelves instead pass 'playCount' (server-sorted desc).
    // Everywhere else without an override defaults to title, so a plain
    // library browse isn't just "whatever order the API happened to
    // return".
    defaultSortKey: { type: String as PropType<SortKey | null>, default: 'title' },
    defaultSortDirection: { type: String as () => 'asc' | 'desc', default: 'asc' },
    // For a view that offers the order outside the table too (SongsView's
    // sort menu): given this, the table shows that order instead of its
    // defaults, and a click on a heading is reported as `update:sort`.
    // Null is the list's own order.
    sort: { type: Object as PropType<SongSort | null>, default: undefined },
    // Draws a heading above each letter, decade or star count the order
    // runs through, the way the album and artist lists do, and gives the
    // index bar the same sections.
    sectioned: { type: Boolean, default: false },
    // Tiles instead of rows - for a page that offers both (SongsView).
    grid: { type: Boolean, default: false },
    // Whether clicking a song queues the rest of this list too (true,
    // default) or just that one song (false).
    //
    // The question is not how long the list is, it is whether it is a
    // *sequence somebody meant*. An album and an artist's tracks are, and
    // play through, same as in any other music player. A list that is
    // merely "everything matching this" is not: the whole library
    // (SongsView), a genre (GenreDetailView), a playlist opened for editing
    // (PlaylistDetailView), search results, and Home's most-played chart
    // all pass false, and clicking a row there plays that row. Building a
    // queue on purpose is what the row menu's Play next / Add to queue /
    // Song Radio are for — and where a whole list is worth starting at
    // once, the view says so with a play button of its own, the way Home's
    // top-songs heading does.
    queueWholeList: { type: Boolean, default: true },
    // Renders placeholder rows matching SongRow's column layout instead of
    // the real (still-loading) songs — avoids the height jump of swapping
    // a spinner for a full table once data arrives.
    loading: { type: Boolean, default: false },
    // Pins the column-label row so it stays visible while scrolling through
    // a long list, right below whatever the page's own sticky title/filter
    // block is (its height is passed in via the --sticky-header-offset CSS
    // var, set on this component's root — see SongsView.vue). Off by
    // default since it only makes sense for pages that actually have a
    // sticky block above the list (currently just SongsView).
    stickyHeader: { type: Boolean, default: false },
    // Album detail's own opt-in — groups rows under a "Disc N" header per
    // distinct discNumber instead of one flat sequence. Only actually
    // takes effect while sorted in natural order (see showDiscGroups) and
    // when the songs given actually span more than one disc — a
    // single-disc album (the common case) doesn't grow a redundant "Disc
    // 1" heading. Not the default for every SongTable consumer since
    // grouping by disc only means anything for a single album's own
    // songs — a playlist/search/queue list can mix songs from many
    // different albums, where "disc number" isn't a meaningful grouping.
    groupByDisc: { type: Boolean, default: false },
    // Album detail's songs the library does not hold, drawn dimmed among
    // the others - at their place on the album in the list's own order,
    // sorted in with the rest under a column sort - and the album's own
    // numbering for the ones it does.
    edition: { type: Object as PropType<EditionComparison | null>, default: null },
    // Playlist detail's own opt-in — rows become draggable and a drop
    // emits `reorder`. Only ever honoured while the list is in its natural
    // order (see canReorder): with a column sort active, a row's position
    // on screen has nothing to do with its position in the playlist, so
    // dropping it "between two rows" couldn't mean anything.
    reorderable: { type: Boolean, default: false },
    // Playlist detail's other opt-in — rows offer "Remove from playlist"
    // and a pick emits `remove`. Unlike reorderable this survives a column
    // sort: which rows you mean is still unambiguous when they are only
    // displayed in a different order (see onRemoveRequested, which maps
    // them back to positions in the list it was given).
    removable: { type: Boolean, default: false },
  },
  emits: ['reorder', 'remove', 'update:sort'],
  data() {
    return {
      goneSongs: new Set<string>(),
      goneAlbums: new Set<string>(),
      gridGap: GRID_GAP,
      // The table's own width, for fittedColumns; 0 until mounted.
      tableWidth: 0,
      resizeObserver: null as ResizeObserver | null,
      sortKey: (this.sort === undefined
        ? this.defaultSortKey
        : (this.sort?.key ?? null)) as SortKey | null,
      sortDirection: (this.sort?.direction ?? this.defaultSortDirection) as 'asc' | 'desc',
      REVEAL_MARGIN,
      visibleCount: ROWS_PER_STEP,
      // Set by onSort() the moment the user picks a column themselves —
      // from then on the defaultSortKey watcher below must leave sortKey
      // alone. Without this, sorting a still-loading SongsView by
      // anything other than the eventual default (e.g. clicking "Album"
      // while fetchAllSongs() is still streaming in pages) got silently
      // discarded the instant loading finished and defaultSortKey flipped
      // from null to 'title' — the view snapped back to title-sort with
      // no visible cause, looking like "sorting only ever covered
      // whatever had loaded so far".
      userChangedSort: false,
      // Guards toggleStar() against a rapid double-click flipping the same
      // song twice concurrently, which (since both calls read `starred`
      // before either resolves) can leave the local state one flip behind
      // what the server actually recorded.
      starringSongIds: new Set<string>(),
      // Row positions (index within sortedSongs), not song ids — a song
      // can appear more than once in the same list (e.g. a playlist with a
      // song added twice), and an id-keyed Set would make toggling one
      // occurrence's checkbox also mark every other row sharing that id as
      // selected. See selectedSongs for resolving these back to real
      // Song objects when a bulk action needs them.
      selectedRowKeys: new Set<number>(),
      // Where a shift-click measures its range from: the last row picked
      // by hand. Null until something is selected, and cleared with the
      // selection, so a range can never span a list the rows have since
      // moved around in.
      selectionAnchor: null as number | null,

      // Drag state for a reorderable list — same three fields (and the
      // same before/after boundary handling) as QueueDrawer.vue's own
      // drag-to-reorder, since the interaction is identical.
      dragIndex: null as number | null,
      dragOverIndex: null as number | null,
      dragOverHalf: null as 'before' | 'after' | null,

      // Which letter's section is on screen, for AlphabetIndexBar's "you
      // are here" highlight — see observeActiveLetter.
      activeLetter: null as string | null,
      activeLetterObserver: null as ActiveLetterHandle | null,
    }
  },
  computed: {
    songColumnsStore() {
      return useSongColumnsStore()
    },
    /** The columns this table actually draws, in registry order - handed
     * whole to the header and to every row, so the two cannot disagree
     * about which columns exist or how wide they are. */
    resolvedColumns(): SongColumn[] {
      const auth = useAuthStore()
      return resolveSongColumns(
        this.columns ?? this.songColumnsStore.columns,
        this.excludeColumns,
        // A column this server's song lists cannot fill is left out rather
        // than drawn as a column of dashes - see songColumnAvailable().
        useLinkedServersStore().serverTypes,
        // And the trailing cell is only as wide as what this server puts in
        // it - see actionsColumnFor().
        { ...auth.capabilities, download: this.downloadable },
      )
    },
    /** Whether a row of this table has a download button. */
    downloadable(): boolean {
      const takeIn = useTakeInStore()
      // One song of each server answers for all of its songs.
      const ofServer = new Map<string, string>()
      for (const { id } of rawList(this.listedSongs)) ofServer.set(serverOf(id), id)
      return [...ofServer.values()].some((id) => takeIn.serverFor([id]))
    },
    /** resolvedColumns, less whatever does not fit the table's measured
     * width - see fitSongColumns(). */
    fittedColumns(): SongColumn[] {
      return fitSongColumns(this.resolvedColumns, this.tableWidth)
    },
    skeletonRowCount(): number {
      return Math.min(this.listedSongs.length || 8, 8)
    },
    playbackStore() {
      return usePlaybackStore()
    },
    libraryStore() {
      return useLibraryStore()
    },
    // Selecting even one row switches every row into "selection mode" (see
    // SongRow.vue's own selectionMode prop) — showing every checkbox, not
    // just the currently-hovered row's, so the rest of a multi-song
    // selection can be built up without hunting for each row individually.
    selectionMode(): boolean {
      return this.selectedRowKeys.size > 0
    },
    /** The server the selected songs are on, null for several: only one
     * server's songs fit in a playlist. */
    selectionServer(): string | null {
      return commonServer(this.selectedSongs.map((song) => song.id))
    },
    // Resolved in list order (not selection order) so "Add to Queue"
    // queues songs the same way clicking through the list would.
    selectedSongs(): Song[] {
      const selected = this.selectedRowKeys
      return selected.size ? this.sortedSongs.filter((_song, index) => selected.has(index)) : []
    },
    // A column sort reorders what's on screen without touching the
    // playlist itself, so dragging a row while one is active would be
    // rearranging a view, not the list — the drag is simply unavailable
    // until the sort is cleared again (which, in a reorderable list, is
    // what a third click on the same column does — see onSort()).
    canReorder(): boolean {
      return this.reorderable && !this.sortKey
    },
    sortedSongs(): Song[] {
      if (!this.sortKey) return this.listedSongs
      return sortSongs(this.listedSongs, { key: this.sortKey, direction: this.sortDirection })
    },
    /** The songs, less those deleted from here: gone at once, rather than
     * when the page next loads them (DeleteSongsDialog.vue). */
    listedSongs(): Song[] {
      if (!this.goneSongs.size && !this.goneAlbums.size) return this.songs
      return this.songs.filter(
        (song) =>
          !this.goneSongs.has(song.id) && !(song.albumId && this.goneAlbums.has(song.albumId)),
      )
    },
    /** Whether the whole selection may be deleted: its menu acts on all of
     * it, which a song of a linked server among them rules out. */
    selectionDeletable(): boolean {
      return canDeleteFromOwnLibrary(this.selectedSongs.map((song) => song.id))
    },
    selectionSavable(): boolean {
      return canSaveToDevice(this.selectedSongs.map((song) => song.id))
    },
    /** The filter field whose ranges this order's sections are, if any. */
    rangeField(): FilterField | null {
      const key = this.sortKey
      return key && isRangeSectioned(key) ? (key as FilterField) : null
    },
    activeSort(): SongSort | null {
      return this.sortKey ? { key: this.sortKey, direction: this.sortDirection } : null
    },
    /** Each row's section, position for position with sortedSongs - empty
     * for a table without sections or an order that has none. */
    rowSections(): string[] {
      const section = this.sectioned && this.sortKey ? sectionFn(this.sortKey) : null
      // Raw: a section follows from what the list is sorted by, and a change
      // to that is a new sortedSongs.
      return section ? rawList(this.sortedSongs).map(section) : []
    },
    barSections(): string[] | null {
      if (!this.sectioned || !this.activeSort) return null
      return sectionsFor(this.sortedSongs, this.activeSort)
    },
    gridColumns(): number {
      if (this.tableWidth <= 0) return 1
      return Math.max(1, Math.floor((this.tableWidth + GRID_GAP) / (GRID_ITEM_WIDTH + GRID_GAP)))
    },
    gridRows(): SongGridRow[] {
      if (!this.grid || !this.virtualizeSongs) return []
      const rows: SongGridRow[] = []
      let start = 0
      while (start < this.sortedSongs.length) {
        let end = start + 1
        while (
          end < this.sortedSongs.length &&
          end - start < this.gridColumns &&
          !this.startsSection(end)
        ) {
          end++
        }
        rows.push({ items: this.sortedSongs.slice(start, end), startIndex: start })
        start = end
      }
      return rows
    },
    /** What v-virtual-scroll walks: the rows, with a heading item before
     * each section's first one. */
    virtualItems(): VirtualItem[] {
      const items: VirtualItem[] = []
      const sections = this.rowSections
      this.sortedSongs.forEach((song, index) => {
        const section = sections[index]
        if (section && section !== sections[index - 1]) items.push({ kind: 'section', section })
        items.push({ kind: 'row', song, index })
      })
      return items
    },
    // Every SongTable list now renders the same "grow on scroll" way (see
    // visibleSongs) instead of the old per-caller pagination/disablePagination
    // split, so this can fire for any of them — a big genre, a huge starred/
    // search result set, a long playlist, not just SongsView's full catalog.
    virtualizeSongs(): boolean {
      return this.sortedSongs.length > SONG_VIRTUALIZE_THRESHOLD
    },
    // No more page-number nav or a disablePagination escape hatch — every
    // caller gets the same incrementally-growing slice, with
    // infinite-scroll-trigger (below) revealing more as it's scrolled to.
    // Past SONG_VIRTUALIZE_THRESHOLD, virtualizeSongs takes over rendering
    // instead of this.
    visibleSongs(): Song[] {
      return this.sortedSongs.slice(0, this.shownCount)
    },
    revealStep(): number {
      return this.grid || this.groupByDisc ? PAGE_SIZE : ROWS_PER_STEP
    },
    shownCount(): number {
      return Math.max(this.visibleCount, this.revealStep)
    },
    /** What the songs not drawn yet will take up, headings included. */
    hiddenHeight(): number {
      const hidden = this.sortedSongs.length - this.shownCount
      if (hidden <= 0 || this.virtualizeSongs) return 0
      if (this.grid) {
        const rows = Math.ceil(hidden / this.gridColumns)
        return rows * cardRowHeight({ first: false, divider: false, gap: GRID_GAP })
      }
      let headings = 0
      for (let index = this.shownCount; index < this.sortedSongs.length; index++) {
        if (this.startsSection(index)) headings++
      }
      return hidden * ROW_HEIGHT + headings * LIST_DIVIDER_HEIGHT
    },
    // Grouping only makes visual sense in the songs' own natural order —
    // sorting by title/duration/etc. would otherwise scatter one disc's
    // rows across several disconnected "Disc N" sections.
    showDiscGroups(): boolean {
      return this.groupByDisc && !this.sortKey && this.discGroups.length > 1
    },
    /** What the list draws (outside the grid and the virtualized list):
     * the visible songs, and the edition's missing ones among them once
     * every song is on screen. */
    rows(): TableRow[] {
      const songs: TableRow[] = this.visibleSongs.map((song, index) => ({
        kind: 'song',
        song,
        index,
      }))
      const allVisible = this.visibleSongs.length === this.sortedSongs.length
      const missing = this.grid || this.virtualizeSongs ? [] : (this.edition?.missing ?? [])
      if (!missing.length) return songs
      if (!this.sortKey) {
        const rows: TableRow[] = []
        const missingAt = (position: number) =>
          missing
            .filter((m) => m.position === position)
            .forEach(({ track }) => rows.push({ kind: 'missing', track }))
        songs.forEach((row, index) => {
          missingAt(index)
          rows.push(row)
        })
        if (allVisible) missingAt(this.sortedSongs.length)
        return rows
      }
      if (!allVisible) return songs
      // Sorted as songs, by the same rules: the songs held with the
      // edition's numbering, the missing ones as what Deezer knows of them.
      const rowFor = new Map<Song, TableRow>()
      for (const row of songs) {
        if (row.kind !== 'song') continue
        const trackNumber = this.editionNumber(row.song)
        rowFor.set(trackNumber ? { ...row.song, trackNumber } : row.song, row)
      }
      for (const { track } of missing) {
        const song = {
          ...previewSong(track.previewId, track),
          duration: track.duration,
          trackNumber: track.trackNumber || null,
          discNumber: track.discNumber,
        }
        rowFor.set(song, { kind: 'missing', track })
      }
      const sort = { key: this.sortKey, direction: this.sortDirection }
      return sortSongs([...rowFor.keys()], sort).map((song) => rowFor.get(song)!)
    },
    discGroups(): { discNumber: number; rows: TableRow[] }[] {
      const groups = new Map<number, TableRow[]>()
      for (const row of this.rows) {
        const disc = row.kind === 'missing' ? row.track.discNumber : (row.song.discNumber ?? 1)
        groups.set(disc, [...(groups.get(disc) ?? []), row])
      }
      return [...groups.entries()]
        .sort(([a], [b]) => a - b)
        .map(([discNumber, rows]) => ({ discNumber, rows }))
    },
    letterFirstIndex(): Map<string, number> {
      if (this.rowSections.length) {
        return firstIndexByLetter(this.rowSections, (section) => section)
      }
      return firstIndexByLetter(rawList(this.sortedSongs), (song) => letterForName(song.title))
    },
    availableLetters(): Set<string> {
      return new Set(this.letterFirstIndex.keys())
    },
    // Alphabet jump only makes sense while the list is actually sorted
    // alphabetically by title — not natural/disc order (album, playlist
    // detail), not playCount (Home/Artist detail's "top songs" shelves) —
    // and only once scrolling by hand would actually be a chore. A small
    // shelf or a single album's tracklist never needs it, even if it
    // happens to be title-sorted; ALPHABET_BAR_MIN_SONGS is that cutoff.
    showAlphabetBar(): boolean {
      if (this.sortedSongs.length < ALPHABET_BAR_MIN_SONGS) return false
      if (this.sectioned) return Boolean(this.barSections?.length)
      return this.sortKey === 'title'
    },
  },
  watch: {
    // A new song list (different filter, different album, ...) or a new
    // sort both invalidate which page was open / how much was revealed —
    // and, since selectedRowKeys is keyed by position within sortedSongs
    // (see its own comment), also invalidate any existing selection: the
    // same indices would now silently point at different songs.
    songs(songs: Song[], before: Song[]) {
      // A song moved, removed or put back is still the same list: fewer rows
      // would make the page shorter and throw the reader back to the top.
      if (!isSameListEdited(songs, before)) this.visibleCount = ROWS_PER_STEP
      this.clearSelection()
      this.$nextTick(() => this.activeLetterObserver?.update())
    },
    sortKey() {
      // Not fewer: the rows on screen would be blank until the next step.
      this.visibleCount = Math.min(this.visibleCount, PAGE_SIZE)
      this.clearSelection()
      this.$nextTick(() => this.activeLetterObserver?.update())
    },
    sortDirection() {
      this.clearSelection()
    },
    // Lets a caller change the *effective* default after mount — used by
    // SongsView to keep the list in stable arrival order (sortKey null,
    // new songs only ever append) while its background-paginated fetch is
    // still streaming in more of the catalog, then switch to the real
    // alphabetical default in one clean transition once that's done,
    // instead of re-sorting (and visibly reshuffling already-visible rows)
    // on every single page that arrives in between.
    sort(value: SongSort | null | undefined) {
      if (value === undefined) return
      this.sortKey = value?.key ?? null
      this.sortDirection = value?.direction ?? 'asc'
    },
    defaultSortKey(value: SortKey | null) {
      // See userChangedSort's own comment — a prop-driven default change
      // (loading finishing, a route swapping which list is shown) only
      // applies while the user hasn't taken the wheel themselves.
      if (this.userChangedSort || this.sort !== undefined) return
      this.sortKey = value
    },
  },
  mounted() {
    window.addEventListener('keydown', this.onKeydown)
    this.$emitter.on('songsDeleted', this.onSongsDeleted)
    // Measured here too, not only by the observer: its first report comes
    // after the first paint, and a page that was too wide for even that one
    // frame gets zoomed out or cut off by a tablet's browser for good.
    this.tableWidth = (this.$el as HTMLElement).clientWidth
    this.resizeObserver = new ResizeObserver(([entry]) => {
      if (entry) this.tableWidth = entry.contentRect.width
    })
    this.resizeObserver.observe(this.$el as HTMLElement)
    this.activeLetterObserver = observeActiveLetter({
      itemSelector: '[data-song-index]',
      readIndex: (item) => {
        const value = item.getAttribute('data-song-index')
        return value === null ? null : Number(value)
      },
      letterFirstIndex: () => this.letterFirstIndex,
      onChange: (letter) => {
        this.activeLetter = letter
      },
    })
  },
  beforeUnmount() {
    window.removeEventListener('keydown', this.onKeydown)
    this.$emitter.off('songsDeleted', this.onSongsDeleted)
    this.resizeObserver?.disconnect()
    this.activeLetterObserver?.stop()
  },
  methods: {
    // The two keys a running multi-selection answers to: Escape drops it
    // and Ctrl/Cmd+A grows it to the whole list. Both have an on-screen
    // counterpart in the heading row's select-all checkbox, which is what
    // says so to anyone who wouldn't try either.
    // Both are skipped while the create-playlist dialog is open, so Escape
    // closes that (Vuetify's own default dialog behavior) instead of
    // silently clearing the selection underneath it, and typing a playlist
    // name keeps its own select-all.
    onKeydown(event: KeyboardEvent) {
      // The dialog owns its own open state now (see CreatePlaylistDialog),
      // so this asks it rather than tracking a flag of its own.
      const dialog = this.$refs.createPlaylistDialog as { visible: boolean } | undefined
      if (!this.selectionMode || dialog?.visible) return
      if (event.key === 'Escape') {
        this.clearSelection()
        return
      }
      // Only once a selection is already running: this is a window-level
      // listener, and a page can hold more than one table. Hijacking the
      // browser's own select-everything before the reader has shown any
      // interest in selecting rows would be taking a key that isn't ours.
      if (event.key.toLowerCase() === 'a' && (event.ctrlKey || event.metaKey)) {
        event.preventDefault()
        this.selectAll()
      }
    },
    /** The song's number on the album's edition, while one is shown. */
    editionNumber(song: Song): number | undefined {
      return this.edition?.trackNumbers[song.id]
    },
    missingKey(track: DeezerAlbumTrack): string {
      return `missing-${track.discNumber}-${track.trackNumber}-${track.title}`
    },
    rowKey(row: TableRow): string {
      return row.kind === 'missing' ? this.missingKey(row.track) : `${row.song.id}-${row.index}`
    },
    loadMoreVisible() {
      this.visibleCount = this.shownCount + Math.max(this.revealStep, this.rowsMissingOnScreen())
    },
    /** How many rows it takes to fill the screen at once, for a list that
     * is opened or jumped far down. */
    rowsMissingOnScreen(): number {
      const trigger = this.$refs.moreTrigger as { $el: HTMLElement } | undefined
      if (!trigger || this.grid) return 0
      const gap = window.innerHeight - trigger.$el.getBoundingClientRect().top
      return Math.ceil(gap / ROW_HEIGHT)
    },
    jumpToLetter(letter: string) {
      const index = this.letterFirstIndex.get(letter)
      if (index === undefined) return
      // Immediate feedback while the jump is still animating; the scroll
      // listener then takes over.
      this.activeLetter = letter
      if (this.virtualizeSongs && this.grid) {
        const row = this.gridRows.findIndex(
          (candidate) =>
            index >= candidate.startIndex && index < candidate.startIndex + candidate.items.length,
        )
        const virtualScroll = this.$refs.virtualScroll as
          { scrollToIndex: (i: number) => void } | undefined
        if (row >= 0) virtualScroll?.scrollToIndex(row)
        return
      }
      if (this.virtualizeSongs) {
        const virtualScroll = this.$refs.virtualScroll as
          { scrollToIndex: (i: number) => void } | undefined
        // Onto the section's heading where there is one, not the row under it.
        const itemIndex = this.virtualItems.findIndex((item) =>
          item.kind === 'section' ? item.section === letter : item.index === index,
        )
        virtualScroll?.scrollToIndex(itemIndex)
        return
      }
      // Plain-list path: make sure the target row is actually rendered
      // before trying to scroll to it — jumping to a letter past
      // visibleCount's current slice would otherwise reach for a row that
      // doesn't exist in the DOM yet.
      // A step further than the row itself, for it to have rows below it.
      if (index + ROWS_PER_STEP >= this.shownCount) {
        this.visibleCount = index + 1 + ROWS_PER_STEP
      }
      this.$nextTick(() => {
        document.querySelector(`[data-song-index="${index}"]`)?.scrollIntoView({ block: 'center' })
      })
    },
    /** Where the row starts and whether a divider heads it, which is all its
     * height depends on: v-virtual-scroll then knows a row it has measured
     * again after the rows have been put together anew. */
    gridRowKey({ startIndex }: Partial<SongGridRow>): string {
      return `${startIndex}${this.startsSection(startIndex!) ? '-divider' : ''}`
    },
    gridRowHeight(row: SongGridRow, index: number): number {
      return cardRowHeight({
        first: index === 0,
        divider: this.startsSection(row.startIndex),
        gap: GRID_GAP,
      })
    },
    /** Not measured, unlike the grid's rows: these two are fixed. */
    virtualItemHeight(item: VirtualItem): number {
      return item.kind === 'section' ? LIST_DIVIDER_HEIGHT : ROW_HEIGHT
    },
    sectionAt(index: number): string {
      return this.rowSections[index] ?? ''
    },
    startsSection(index: number): boolean {
      const section = this.rowSections[index]
      return Boolean(section) && (index === 0 || section !== this.rowSections[index - 1])
    },
    sectionLabel(section: string): string {
      if (this.sortKey === 'rating') return ratingSectionLabel(section, this.$t)
      if (this.rangeField) return filterOptionLabel(this.rangeField, section, this.$t)
      if (this.sortKey !== 'year') return section
      if (section === UNKNOWN_YEAR_SECTION) return this.$t('library.unknownYear')
      return this.$t('library.decade', { decade: section })
    },
    barLabel(section: string): string {
      return this.rangeField ? filterOptionShortLabel(this.rangeField, section, this.$t) : section
    },
    // The drag/drop half below mirrors QueueDrawer.vue's, including the
    // original-index vs. post-removal-index conversion — see its own
    // comments for why the two differ.
    dragOverPosition(index: number): 'before' | 'after' | null {
      return this.dragOverIndex === index ? this.dragOverHalf : null
    },
    onRowDragStart(index: number) {
      this.dragIndex = index
    },
    onRowDragOver({ index, event }: { index: number; event: DragEvent }) {
      if (index === this.dragIndex) {
        // No indicator on the row being dragged itself — dropping a song
        // onto its own position changes nothing.
        this.dragOverIndex = null
        this.dragOverHalf = null
        return
      }
      this.dragOverIndex = index
      this.dragOverHalf = dragEventHalf(event)
    },
    onRowDragLeave(index: number) {
      if (this.dragOverIndex === index) {
        this.dragOverIndex = null
        this.dragOverHalf = null
      }
    },
    onRowDrop({ index, event }: { index: number; event: DragEvent }) {
      const from = this.dragIndex
      this.clearDragState()
      if (from === null) return
      const to = reorderTarget(from, index, dragEventHalf(event))
      if (to === from) return
      // The owning view persists this and owns the songs array — with a
      // column sort impossible here (see canReorder), both indices are
      // positions in the list it passed in.
      this.$emit('reorder', { from, to })
    },
    onRowDragEnd() {
      this.clearDragState()
    },
    clearDragState() {
      this.dragIndex = null
      this.dragOverIndex = null
      this.dragOverHalf = null
    },
    onSort(key: SortKey) {
      this.userChangedSort = true
      if (this.sortKey === key) {
        // A third click drops back to the list's own order - the order the
        // caller passed in. That is a playlist's running order, an album's
        // track order, the catalog order, and - the case this exists for - a
        // ranked search result's match order, which there was otherwise no
        // way back to once a column had been clicked.
        if (this.sortDirection === 'desc') this.sortKey = null
        else this.sortDirection = this.sortDirection === 'asc' ? 'desc' : 'asc'
      } else {
        this.sortKey = key
        this.sortDirection = 'asc'
      }
      this.$emit(
        'update:sort',
        this.sortKey ? { key: this.sortKey, direction: this.sortDirection } : null,
      )
    },
    playSong(song: Song, index: number | null) {
      // Multi-selection: replace the queue with just the selected songs (in
      // list order, same as selectedSongs) and start the first one, instead
      // of either of the branches below - same "act on the whole selection"
      // convention as playNextSong/addToQueue/addToPlaylist
      // (selectedOrSingle), and takes priority over queueWholeList since a
      // deliberate multi-song pick isn't "just browsing" either way.
      // pinFirst: false - this is "play the whole selection", not one
      // specific song the user picked as the start (same reasoning as
      // PlaylistDetailView.vue's playAll()).
      if (this.selectionMode && index != null && this.selectedRowKeys.has(index)) {
        // peek: replaces the queue with more than one song whenever more
        // than one is actually selected — see peekQueueDrawer()'s own
        // comment for the rule.
        void this.playbackStore.playSongList(
          this.selectedSongs,
          0,
          false,
          this.selectedSongs.length > 1,
        )
        return
      }
      if (!this.queueWholeList) {
        // A list of matches or a ranking rather than a sequence (library
        // browse, a genre, search results, Home's most-played) — only the
        // clicked song goes into the queue. Use the row menu's "Play next"
        // to queue more, or "Song Radio" to build a queue out of similar
        // songs.
        void this.playbackStore.playSongList([song], 0)
        return
      }
      // A sequence somebody meant (album/artist/playlist/favorites/home shelves) —
      // clicking a song plays it and continues through the rest, same as
      // any other music player. Uses the row's own absolute index (passed
      // through from SongRow) rather than re-deriving it by id — a
      // findIndex-by-id would always resolve to the *first* occurrence,
      // playing the wrong position when the same song appears twice in
      // one list (e.g. concatenated from two playlists).
      const position = index ?? this.sortedSongs.findIndex((t) => t.id === song.id)
      // peek: replaces the queue with the whole list, even though only the
      // clicked position starts playing immediately — see
      // peekQueueDrawer()'s own comment for the rule.
      void this.playbackStore.playSongList(
        this.sortedSongs,
        Math.max(0, position),
        true,
        this.sortedSongs.length > 1,
      )
    },
    playNextSong(song: Song, index?: number) {
      this.playbackStore.queueNext(this.selectedOrSingle(song, index))
    },
    mixInSong(song: Song, index: number | undefined, kind: MixInKind) {
      void this.playbackStore.mixIn(this.selectedOrSingle(song, index), kind)
    },
    async startSongRadio(song: Song) {
      try {
        await this.playbackStore.startSongRadio(song)
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('library.songRadio'),
          message: this.$t('library.songRadioError'),
        })
        console.error('[song-radio]', error)
      }
    },
    async toggleStar(song: Song) {
      if (this.starringSongIds.has(song.id)) return
      this.starringSongIds.add(song.id)
      try {
        await this.libraryStore.toggleFavorite('song', song)
      } finally {
        this.starringSongIds.delete(song.id)
      }
    },
    async setRating({ song, rating }: { song: Song; rating: number }) {
      await this.libraryStore.rate(song, rating)
    },
    addToQueue(song: Song, index?: number) {
      this.playbackStore.addToQueue(this.selectedOrSingle(song, index))
    },
    async addToPlaylist({
      song,
      playlistId,
      index,
    }: {
      song: Song
      playlistId: string
      index?: number
    }) {
      const songs = this.selectedOrSingle(song, index)
      await this.libraryStore.addToPlaylist(
        playlistId,
        songs.map((t) => t.id),
      )
    },
    openCreatePlaylistDialog({ song, index }: { song: Song; index?: number }) {
      const songs = this.selectedOrSingle(song, index)
      const dialog = this.$refs.createPlaylistDialog as
        { open: (songIds: string[]) => void } | undefined
      dialog?.open(songs.map((track) => track.id))
    },
    /** Turns the rows the menu was used on into positions within `songs`
     * as it was handed in. For a playlist narrowed by a search those are
     * not yet the server's: its page maps them on by the songs emitted
     * here (PlaylistDetailView's onRemove).
     *
     * Not the row indices this table works in: those count positions in
     * sortedSongs, and under a column sort that is a reordered copy — the
     * backend resolves the positions it is sent against a fresh listing in
     * playlist order (see the bridges' _remove_from_playlist), so a
     * view-order index would silently delete a different track. indexOf on
     * the object, not a lookup by song id: mapPlaylist() builds one object
     * per entry, so a playlist holding the same song twice still resolves
     * to the copy that was actually clicked.
     *
     * Descending so that a server applying the positions one after another
     * can't have earlier removals shift the later ones.
     *
     * A row that no longer resolves drops out of both halves together, so
     * the count in the resulting message can't claim more than was
     * actually sent. */
    onRemoveRequested({ song, index }: { song: Song; index?: number }) {
      const resolved = this.selectedOrSingle(song, index)
        .map((track) => ({ track, position: this.songs.indexOf(track) }))
        .filter((row) => row.position >= 0)
      if (!resolved.length) return
      this.$emit('remove', {
        indexes: resolved.map((row) => row.position).sort((a, b) => b - a),
        songs: resolved.map((row) => row.track),
      })
    },
    onSongsDeleted(gone: { songs: string[]; albums: string[] }) {
      this.goneSongs = new Set([...this.goneSongs, ...gone.songs])
      this.goneAlbums = new Set([...this.goneAlbums, ...gone.albums])
      // Positions shift with the rows taken out.
      this.clearSelection()
    },
    /** Asks DeleteSongsDialog.vue (in App.vue) to delete the selection, or
     * the one song; a single song is named, a selection counted. */
    askToDelete(song: Song, index?: number) {
      const songs = this.selectedOrSingle(song, index)
      this.$emitter.emit('deleteSongs', {
        songs: songs.map((track) => track.id),
        name: songs.length === 1 ? songs[0]!.title : undefined,
      })
    },
    saveFiles(song: Song, index?: number) {
      const songs = this.selectedOrSingle(song, index)
      void saveToDevice({
        songs: songs.map((track) => track.id),
        name: songs.length === 1 ? songs[0]!.title : 'Beacon',
      })
    },
    // A row's own actions (play-next/add-to-queue/add-to-playlist, all via
    // SongRow.vue's "..." menu) apply to the *whole* current selection
    // once the row they were triggered from is part of one — the same
    // "act on the selection, not just what you clicked" convention as a
    // file manager's right-click menu. Acting on a row that isn't
    // selected (or when nothing's selected at all) still just means that
    // one song, same as before multiselect existed.
    selectedOrSingle(song: Song, index?: number): Song[] {
      return this.selectionMode && index != null && this.selectedRowKeys.has(index)
        ? this.selectedSongs
        : [song]
    },
    toggleSelect(_song: Song, index: number, event?: MouseEvent) {
      // Shift extends from wherever the selection was last anchored, which
      // is what turns picking out an album's worth of tracks into two
      // clicks instead of twelve. Additive on purpose: a second shift-click
      // grows the same selection rather than silently dropping the range
      // the first one made.
      if (event?.shiftKey && this.selectionAnchor !== null) {
        const from = Math.min(this.selectionAnchor, index)
        const to = Math.max(this.selectionAnchor, index)
        const extended = new Set(this.selectedRowKeys)
        for (let row = from; row <= to; row++) extended.add(row)
        // Replaced rather than added to one key at a time: every mutation
        // of a reactive Set is its own update, and a range can be thousands
        // of rows long.
        this.selectedRowKeys = extended
        this.ensurePlaylistsForSelection()
        return
      }
      if (this.selectedRowKeys.has(index)) {
        this.selectedRowKeys.delete(index)
        // The anchor follows the last row actually touched, deselection
        // included - a shift-click after one extends from there.
        this.selectionAnchor = index
      } else {
        this.selectedRowKeys.add(index)
        this.selectionAnchor = index
        this.ensurePlaylistsForSelection()
      }
    },
    /** Same "fetch eagerly once selection starts" reasoning as SongRow's
     * own openMenu() — the playlist submenu shouldn't open empty on the
     * very first use just because nothing had fetched it yet. */
    ensurePlaylistsForSelection() {
      if (this.libraryStore.playlists.length === 0) {
        void this.libraryStore.fetchPlaylists()
      }
    },
    selectAll() {
      this.selectedRowKeys = new Set(this.sortedSongs.map((_song, index) => index))
      this.ensurePlaylistsForSelection()
    },
    /** The heading row's own checkbox (SongTableHeader.vue): all of it, or
     * none of it. Clearing was Escape-only before, which is not something a
     * list tells anyone about. */
    toggleSelectAll() {
      if (this.selectedRowKeys.size >= this.sortedSongs.length) this.clearSelection()
      else this.selectAll()
    },
    clearSelection() {
      this.selectedRowKeys.clear()
      this.selectionAnchor = null
    },
  },
}
</script>

<style scoped>
/* The last line of defence behind fittedColumns: a row that still cannot
 * fit is cut off here rather than widening the page. `clip`, not `hidden`,
 * so this is no scroll container and the sticky header keeps sticking to
 * the page. */
.song-table {
  overflow-x: clip;
}

/* A wrapping row of tiles, a section's heading forcing a new line (see
 * .letter-divider in base.css). */
.song-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 20px;
}

/* Scroll anchoring would hold on to this and scroll along as the rows
 * before it are drawn. */
.song-table__more {
  overflow-anchor: none;
}

/* Its height is LIST_DIVIDER_HEIGHT (virtualRowHeight.ts), which the
 * virtualized list lays its rows out from. */
.song-section {
  padding: 20px 12px 6px;
}

/* Keeps the rightmost column (song-actions) clear of AlphabetIndexBar's own
 * fixed position (right: 6px + its own ~26px width, see its stylesheet) —
 * only applied while the bar actually renders, so every other SongTable
 * consumer keeps using the full width it always had. */
.song-table--with-alphabet-bar {
  margin-right: 40px;
}

/* The skeleton row's own box — the real rows are SongRow.vue, which
 * carries the identical rule so the two line up column for column. The
 * widths themselves are bound from the column registry, as they are in the
 * header and in the real rows. */
.song-row {
  display: flex;
  align-items: center;
  padding: 4px 8px;
  gap: 12px;
}

.skeleton-cell {
  min-width: 0;
}

/* The placeholder bar sits where the real column's text will: a right-
 * aligned column's figure ends at the column's right edge, so a bar
 * starting at its left edge would jump sideways when the data arrives.
 * Done on the cell rather than on the bone inside it, which the rule
 * further down deliberately strips of every margin. */
.skeleton-cell--end {
  display: flex;
  justify-content: flex-end;
}

.disc-header {
  padding: 12px 8px 4px;
  font-weight: 600;
}

/* v-skeleton-loader's "image"/"text" bones ignore the component's own
 * width/height props (fixed CSS height + a 16px margin baked in) — those
 * props only size the outer wrapper. Forcing the bone to fill that wrapper
 * exactly is what makes each skeleton cell match SongRow.vue's real
 * dimensions (40px cover, 20px text lines) pixel for pixel, so the row
 * height (48px, py-1 + the 40px cover/title-block) never shifts once real
 * rows render in. */
.song-row--skeleton :deep(.v-skeleton-loader__bone) {
  margin: 0;
  width: 100%;
  height: 100%;
}

/* Pins the column-label row right below the page's own sticky title/filter
 * block — --sticky-header-offset is set on this component's root by the
 * consuming view (see SongsView.vue), and --v-layout-top is Vuetify's own
 * app-bar-height variable, so this stays correct regardless of app-bar
 * density or how tall the filter block above it happens to be. :deep()
 * because the sticky class lands on SongTableHeader's own root element,
 * outside this component's own scoped template. */
:deep(.song-table-header--sticky) {
  position: sticky;
  top: calc(var(--beacon-sticky-top, var(--v-layout-top, 0px)) + var(--sticky-header-offset, 0px));
  z-index: 2;
  background: rgb(var(--v-theme-background));
  /* Forces its own compositing layer — without this, Chromium sometimes
   * renders position:sticky content with a faint 1px wobble while scrolling
   * (the compositor and main thread disagree on the sub-pixel offset for a
   * frame or two). */
  transform: translateZ(0);
}
</style>
