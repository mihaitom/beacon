<template>
  <v-app>
    <!-- Switched, not hovered. expand-on-hover moved the whole layout
     - whenever the pointer crossed the left edge on its way somewhere
     - else, and gave no way to just keep the labels up; the state is a
     - deliberate choice now, remembered per device (see
     - services/sidebarSetting.ts).
     -
     - `width` is set rather than left at Vuetify's 256px default: the
     - longest label in any of the five locales is twelve characters
     - ("Statistiques", "Impostazioni", "Estadísticas"), which with the
     - icon and the list's own padding needs a little over 140px. 200
     - leaves room for a longer one without the rail taking a chunk of the
     - window it has no use for. -->
    <v-navigation-drawer
      v-model="drawerOpen"
      :rail="sidebarCollapsed"
      :width="SIDEBAR_WIDTH"
      permanent
      color="chrome"
      class="beacon-rail"
    >
      <!-- The app's own mark heads the rail, at the app bar's height so the
       - two read as one strip. The name only shows with the labels: in the
       - collapsed rail the lighthouse alone is the brand. -->
      <div class="beacon-rail__brand">
        <v-icon icon="mdi-lighthouse-on" color="primary" size="22" class="beacon-glow" />
        <span v-if="!sidebarCollapsed" class="beacon-rail__name">Beacon</span>
      </div>
      <v-divider class="beacon-rail__divider" />

      <!-- Above the places it narrows, and only with something to choose.
         - A field rather than another destination: filled, with the
         - up-and-down mark of a select at its end, and its menu drops from
         - it (beside it in the collapsed rail). -->
      <template v-if="libraryFolders.choosable">
        <v-list density="compact" nav>
          <library-folder-menu :location="sidebarCollapsed ? 'end' : 'bottom start'">
            <template #activator="{ props: menuProps, icon }">
              <v-list-item
                v-bind="menuProps"
                :prepend-icon="icon"
                :title="libraryFolders.label"
                :append-icon="sidebarCollapsed ? undefined : 'mdi-unfold-more-horizontal'"
                :aria-label="`${$t('library.libraries')}: ${libraryFolders.label}`"
                class="beacon-rail__libraries"
              />
            </template>
          </library-folder-menu>
        </v-list>
        <v-divider class="beacon-rail__divider" />
      </template>

      <!-- In groups, a hairline between them: what is happening now, the
         - library, what is played from outside it, and looking back. A new
         - external source joins its group instead of pushing the library's
         - favourites down. -->
      <template v-for="(group, index) in navGroups" :key="index">
        <v-divider v-if="index > 0" class="beacon-rail__divider beacon-rail__divider--group" />
        <v-list density="compact" nav>
          <v-list-item
            v-for="item in group"
            :key="item.to"
            :to="item.to"
            :prepend-icon="item.icon"
            :title="item.title"
          />
        </v-list>
      </template>

      <template #append>
        <v-list density="compact" nav>
          <!-- Chrome, not a destination - down here with Settings rather
           - than at the top, which belongs to the app's mark. Icon only, no
           - label beside it: a toggle that just opened the rail is
           - self-evidently the way to close it again. The wording lives on
           - aria-label instead, for a reader that cannot see which way the
           - icon points. -->
          <v-list-item
            :prepend-icon="sidebarCollapsed ? 'mdi-menu' : 'mdi-menu-open'"
            :aria-label="$t(sidebarCollapsed ? 'nav.expandSidebar' : 'nav.collapseSidebar')"
            class="beacon-rail__toggle"
            @click="toggleSidebar"
          />
          <!-- Beside Settings rather than among the library's places: it is
           - an administrator's work on the files, not somewhere to listen. -->
          <v-list-item
            v-if="authStore.administersOwnLibrary"
            to="/tools"
            :active="$route.path.startsWith('/tools')"
            prepend-icon="mdi-tools"
            :title="$t('nav.tools')"
          />
          <v-list-item to="/settings" :title="$t('nav.settings')">
            <!-- A newer Beacon is out and Settings, which says so, hasn't
             - been opened since. Deliberately this quiet: releases come
             - often, and none of them needs anyone to act right away. -->
            <template #prepend>
              <v-badge
                dot
                color="primary"
                :model-value="updateStore.unseen"
                :label="$t('settings.updateBadge')"
              >
                <v-icon icon="mdi-cog" />
              </v-badge>
            </template>
          </v-list-item>
        </v-list>
      </template>
    </v-navigation-drawer>

    <!-- Three columns so the search sits in the middle of the window
     - however wide the history arrows on its left are (they only exist in
     - Electron). -->
    <v-app-bar density="comfortable" color="chrome" class="beacon-app-bar">
      <div class="app-bar__layout">
        <div class="app-bar__start">
          <!-- Electron only: in the browser this is the browser's own job,
           - and its buttons are right there above ours. Same `window.api`
           - gate the Remote Control button uses (see PlayerToolbar.vue). -->
          <nav-history-controls v-if="isElectron" />
        </div>
        <top-bar-search />
        <div class="app-bar__end">
          <task-button v-if="authStore.administersOwnLibrary" />
        </div>
      </div>
    </v-app-bar>

    <v-main :class="{ 'is-following-queue': queueDrawerSliding }">
      <router-view />
    </v-main>

    <player-bar />
    <!-- Not mounted at all until first opened (see queueDrawerEverOpened
     - below) — v-navigation-drawer briefly showed
     - its open position on the very first paint at app start even with
     - model-value already false, before the closed transform took effect.
     - Nothing to flash if it isn't in the DOM yet. Stays mounted for the
     - rest of the session once opened — page changes happen under it (this
     - sits outside <router-view>), and closing it only slides it away.
     -
     - Declared after <v-main> and the player bar on purpose: Vuetify sizes
     - a layout drawer against the items registered before it, which is what
     - keeps this one between the app bar and the player bar rather than
     - over either (see QueueDrawer.vue's own template comment, and the
     - layout test that pins it).
     -
     - model-value is forced false for this same first mount, on top of
     - that: queueDrawerOpen is already true in the store by the moment
     - queueDrawerEverOpened flips (that's what triggered it), so without
     - this override the component would be *born* already open, with no
     - closed frame ever committed to the page for the browser to animate
     - its very first opening transition from — the rows inside it
     - (QueueDrawer.vue's own reveal, timed against that transition)
     - visibly overshot and snapped back once real layout caught up.
     - queueDrawerFirstMountSettled releases it a tick later, once the
     - browser has had a real closed frame to start from — every open/close
     - after that first one passes queueDrawerOpen straight through, same
     - as before. Reported live 2026-08-26. -->
    <queue-drawer
      v-if="queueDrawerEverOpened"
      :model-value="queueDrawerFirstMountSettled && drawersStore.queueDrawerOpen"
      :sliding="queueDrawerSliding"
      @update:model-value="drawersStore.setQueueDrawerOpen($event)"
    />
    <cast-takeover-confirm-dialog />
  </v-app>
</template>

<script lang="ts">
import PlayerBar from '@/components/player/PlayerBar.vue'
import QueueDrawer from '@/components/queue/QueueDrawer.vue'
import CastTakeoverConfirmDialog from '@/components/connect/CastTakeoverConfirmDialog.vue'
import TaskButton from '@/components/tasks/TaskButton.vue'
import TopBarSearch from '@/components/TopBarSearch.vue'
import NavHistoryControls from '@/components/NavHistoryControls.vue'
import { usePlaybackStore } from '@/stores/playback'
import { useDrawersStore } from '@/stores/drawers'
import { useAuthStore } from '@/stores/auth'
import { useExternalSourceStore } from '@/stores/externalSource'
import { useUpdateStore } from '@/stores/update'
import { useLibraryFoldersStore } from '@/stores/libraryFolders'
import LibraryFolderMenu from '@/components/library/LibraryFolderMenu.vue'
import { getAccountKey } from '@/services/accountKey'
import { loadSidebarCollapsed, saveSidebarCollapsed } from '@/services/sidebarSetting'

interface NavItem {
  to: string
  icon: string
  title: string
}

// How wide the rail is with its labels showing — see the drawer's own
// comment in the template for where the number comes from.
const SIDEBAR_WIDTH = 200

// The drawer's 0.2s, plus frames that run late.
const QUEUE_SLIDE_MS = 300
let queueSlideTimer = -1

export default {
  name: 'DefaultLayout',
  components: {
    PlayerBar,
    QueueDrawer,
    CastTakeoverConfirmDialog,
    TaskButton,
    TopBarSearch,
    NavHistoryControls,
    LibraryFolderMenu,
  },
  data() {
    return {
      drawerOpen: true,
      sidebarCollapsed: loadSidebarCollapsed(),
      // Flips true the first time the drawer opens and never resets — see
      // the queue-drawer v-if above for why.
      queueDrawerEverOpened: false,
      // See the queue-drawer's own model-value comment above — released
      // one tick after queueDrawerEverOpened first flips true.
      queueDrawerFirstMountSettled: false,
      queueDrawerSliding: false,
    }
  },
  computed: {
    updateStore() {
      return useUpdateStore()
    },
    libraryFolders() {
      return useLibraryFoldersStore()
    },
    SIDEBAR_WIDTH: () => SIDEBAR_WIDTH,
    isElectron(): boolean {
      return !!window.api
    },
    playbackStore() {
      return usePlaybackStore()
    },
    drawersStore() {
      return useDrawersStore()
    },
    authStore() {
      return useAuthStore()
    },
    accountKey(): string | null {
      return getAccountKey()
    },
    externalSourceStore() {
      return useExternalSourceStore()
    },
    navGroups(): NavItem[][] {
      const capabilities = this.authStore.capabilities
      const groups: (NavItem | null)[][] = [
        // First, and above the library places below it: this is the one
        // entry that is about what the app is doing rather than about what
        // is in it. It is also the only way to reach that screen from the
        // rail - the lyrics button in the player bar used to open a drawer
        // instead, and now sends the user here (see PlayerToolbar.vue).
        // Always listed, even with nothing playing: the alternative is a
        // nav that reorders itself the moment playback stops.
        [
          { to: '/now-playing', icon: 'mdi-play-circle-outline', title: this.$t('nav.nowPlaying') },
          { to: '/', icon: 'mdi-home', title: this.$t('nav.home') },
        ],
        [
          { to: '/albums', icon: 'mdi-album', title: this.$t('nav.albums') },
          { to: '/artists', icon: 'mdi-account-music', title: this.$t('nav.artists') },
          { to: '/songs', icon: 'mdi-music-note', title: this.$t('nav.songs') },
          { to: '/genres', icon: 'mdi-tag-multiple', title: this.$t('nav.genres') },
          { to: '/playlists', icon: 'mdi-playlist-play', title: this.$t('nav.playlists') },
          capabilities.favorites
            ? { to: '/favorites', icon: 'mdi-heart', title: this.$t('nav.favorites') }
            : null,
        ],
        [
          capabilities.internetRadio
            ? { to: '/radio', icon: 'mdi-radio', title: this.$t('nav.radio') }
            : null,
          // One per external source, named and drawn as it was set up.
          ...this.externalSourceStore.sources.map((source) => ({
            to: `/external/${source.id}`,
            icon: source.icon,
            title: source.name,
          })),
        ],
        [
          capabilities.playHistoryStats
            ? { to: '/stats', icon: 'mdi-chart-box-outline', title: this.$t('nav.stats') }
            : null,
        ],
      ]
      // A group left empty on this server takes its divider with it.
      return groups
        .map((group) => group.filter((item): item is NavItem => item !== null))
        .filter((group) => group.length > 0)
    },
  },
  watch: {
    // This layout is on screen before the saved login is restored, so the
    // read in data() cannot know whose setting to take.
    accountKey() {
      this.sidebarCollapsed = loadSidebarCollapsed()
    },
    // Immediate: this layout can mount with the drawer already open - an
    // iPad turned from the phone shell, where it was opened or remembered
    // open out of sight. Without it the button showed the queue open and
    // no drawer was ever mounted (#47).
    'drawersStore.queueDrawerOpen': {
      immediate: true,
      handler(open: boolean, before: boolean | undefined) {
        if (open) this.queueDrawerEverOpened = true
        if (before !== undefined) this.holdSlideTransitions()
      },
    },
    // Fires exactly once, right after the mount this same tick's v-if
    // triggers — see the queue-drawer's own model-value comment above for
    // why this can't just be true from the start. Immediate for the case
    // above, where the flag is already true before this watcher exists.
    queueDrawerEverOpened: {
      immediate: true,
      handler(everOpened: boolean) {
        if (everOpened) this.$nextTick(() => (this.queueDrawerFirstMountSettled = true))
      },
    },
  },
  beforeUnmount() {
    window.clearTimeout(queueSlideTimer)
  },
  methods: {
    holdSlideTransitions() {
      this.queueDrawerSliding = true
      window.clearTimeout(queueSlideTimer)
      queueSlideTimer = window.setTimeout(() => (this.queueDrawerSliding = false), QUEUE_SLIDE_MS)
    },
    toggleSidebar() {
      this.sidebarCollapsed = !this.sidebarCollapsed
      saveSidebarCollapsed(this.sidebarCollapsed)
    },
  },
}
</script>

<style scoped>
/* Against Vuetify's inline `transition: none`, set for 100ms whenever the app
 * changes size. Meant for dragging the window, but a page whose height follows
 * its width (Stats) changes size because of the slide, which then jumped. */
.v-main.is-following-queue {
  transition: padding 0.2s cubic-bezier(0.4, 0, 0.2, 1) !important;
}

/* Equal outer columns keep the search centred on the bar, which spans the
 * same width as the player bar - so it stands over the transport controls.
 * Centring it on the whole window (rail included) or on the page left of an
 * open queue were both tried and dropped: the first put it half a rail off
 * everything below, the second moved it away from the controls whenever
 * the queue opened. The search column itself shrinks first when space runs
 * out. */
.app-bar__layout {
  display: grid;
  grid-template-columns: 1fr minmax(0, 480px) 1fr;
  align-items: center;
  gap: 16px;
  width: 100%;
  padding-inline: 16px;
}

.app-bar__start {
  display: flex;
  align-items: center;
}

.app-bar__end {
  display: flex;
  align-items: center;
  justify-content: flex-end;
}

.beacon-app-bar {
  border-bottom: 1px solid var(--beacon-hairline);
}

.beacon-glow {
  filter: drop-shadow(0 0 6px rgba(var(--v-theme-primary), 0.55));
}

.beacon-rail {
  border-right: 1px solid var(--beacon-hairline);
}

/* The toggle is chrome rather than a destination: no active state to ever
 * light up, and a quieter icon than the routes beside it. */
.beacon-rail__toggle :deep(.v-icon) {
  color: rgba(var(--v-theme-on-surface), 0.55);
}

/* The app bar's comfortable height, so the mark lines up with the bar
 * beside it. Left padding centres the icon in the collapsed rail the same
 * way Vuetify centres the nav icons below it. */
.beacon-rail__brand {
  display: flex;
  align-items: center;
  gap: 12px;
  height: 56px;
  padding-left: 17px;
  white-space: nowrap;
  overflow: hidden;
}

.beacon-rail__name {
  font-size: 1.05rem;
  font-weight: 600;
  letter-spacing: 0.04em;
}

.beacon-rail__divider {
  margin: 0 8px 4px;
  border-color: var(--beacon-hairline);
}

/* Between the groups of places: the list's own padding already spaces
 * them, so no margin below. */
.beacon-rail__divider--group {
  margin-bottom: 0;
}

/* Replaces Vuetify's default flat grey hover/active overlay with the
 * app's own language: a warm hover wash, and — for the active route — a
 * lit amber edge instead of a filled pill, like a beam picking one item
 * out of the rail. */
.beacon-rail :deep(.v-list-item__overlay) {
  opacity: 0 !important;
}

/* The library picker is a field, not a route: a faint fill of its own. */
.beacon-rail .beacon-rail__libraries {
  background: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 5%, transparent);
}

.beacon-rail .beacon-rail__libraries :deep(.v-list-item__append .v-icon) {
  color: rgba(var(--v-theme-on-surface), 0.55);
}

.beacon-rail :deep(.v-list-item) {
  position: relative;
  margin-block: 2px;
}

.beacon-rail :deep(.v-list-item:hover) {
  background: var(--beacon-hover);
}

.beacon-rail :deep(.v-list-item--active) {
  background: var(--beacon-hover);
}

.beacon-rail :deep(.v-list-item--active)::before {
  content: '';
  position: absolute;
  left: 0;
  top: 8px;
  bottom: 8px;
  width: 3px;
  border-radius: 0 2px 2px 0;
  background: rgb(var(--v-theme-primary));
  box-shadow: 0 0 10px 1px rgba(var(--v-theme-primary), 0.55);
}

.beacon-rail :deep(.v-list-item--active .v-icon) {
  color: rgb(var(--v-theme-primary));
  filter: drop-shadow(0 0 5px rgba(var(--v-theme-primary), 0.4));
}
</style>
