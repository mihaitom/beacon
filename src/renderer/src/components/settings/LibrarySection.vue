<template>
  <!-- A non-admin Navidrome account has neither the scan nor the refresh
     - (services/capabilities.ts's libraryScan), and then nothing to show. -->
  <section v-if="hasContent" class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.libraryTitle') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel">
      <div v-if="authStore.capabilities.libraryScan" class="setting">
        <p class="setting__description">
          {{ $t('settings.libraryScanHint', { server: serverName }) }}
        </p>
        <!-- The label stays put while the scan runs; the progress is the
           - ring in the button and the figure beside it. Vuetify hides a
           - loading button's own content (`.v-btn__content { opacity: 0 }`)
           - but keeps it in the layout, so a label swapped for a progress
           - one was invisible *and* still sized the button: it shrank on
           - the first click, grew again with every digit the count gained,
           - and snapped back to full width at the end. -->
        <div class="setting__control-row">
          <v-btn
            color="primary"
            rounded="pill"
            prepend-icon="mdi-refresh"
            :loading="scanning && scanFolder === null"
            :disabled="scanning"
            @click="rescanLibrary(null)"
          >
            <!-- The spinner Vuetify would draw, made to say how far
               - along the scan is wherever the server knows: Jellyfin and
               - Plex report a percentage, Navidrome counts items with no
               - total to divide by and so keeps the ring turning
               - instead. -->
            <template #loader>
              <v-progress-circular
                :indeterminate="scanPercent === null"
                :model-value="scanPercent ?? undefined"
                size="24"
                width="2"
              />
            </template>
            {{
              $t(mainFolders.length > 1 ? 'settings.rescanAllLibraries' : 'settings.rescanLibrary')
            }}
          </v-btn>
          <!-- Beside the button rather than under it: it is the state of
             - that button, not a note about the section, and a ring that
             - only turns (Navidrome, which counts items with no total)
             - needs the number to say anything at all. -->
          <span v-if="scanning && scanFolder === null" class="setting__status">
            {{ scanLabel }}
          </span>
        </div>
        <!-- One scan at a time: the server reports a single status, so
           - every button waits while any of them runs. -->
        <library-scan-list
          v-if="mainFolders.length > 1"
          :folders="mainFolders"
          class="library-section__folders"
        />
      </div>

      <!-- Jellyfin has no server-side scan-trigger of its own (see
       - capabilities.libraryScan) — this instead forces Beacon's own cached
       - view of the library to refetch now, rather than waiting for
       - CACHE_TTL_MS. Shows real progress since a large Jellyfin library can
       - take a couple of minutes (see stores/library/catalog.ts's refreshLibrary()). -->
      <div v-else-if="authStore.serverType === 'jellyfin'" class="setting">
        <div class="setting__scoped-row library-section__what">
          <p class="setting__description">{{ $t('settings.libraryRefreshHint') }}</p>
          <setting-scopes :items="scopeItems" part="refresh" />
        </div>
        <!-- Same fixed label, same reason as the scan button above. This
           - one already had somewhere to put its progress; it now carries
           - the count as well, which used to be written invisibly into the
           - button. -->
        <v-btn
          color="primary"
          rounded="pill"
          prepend-icon="mdi-refresh"
          :loading="refreshingLibrary"
          :disabled="refreshingLibrary"
          @click="refreshLibrary"
        >
          {{ $t('settings.refreshLibrary') }}
        </v-btn>
        <v-progress-linear
          v-if="refreshingLibrary"
          class="settings-progress"
          :indeterminate="refreshProgressPercent === null"
          :model-value="refreshProgressPercent ?? undefined"
          color="primary"
          height="6"
          rounded
        />
        <p v-if="refreshingLibrary && refreshProgressLabel" class="setting__hint">
          {{ refreshProgressLabel }}
        </p>
      </div>
      <!-- A linked server scans for whoever is its admin, whatever they are
         - on the main one. -->
      <div v-if="linkedFolders.length" class="setting">
        <div class="setting__scoped-row library-section__what">
          <p class="setting__description">{{ $t('settings.linkedScanHint') }}</p>
          <setting-scopes :items="scopeItems" part="linkedScan" />
        </div>
        <library-scan-list :folders="linkedFolders" />
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { useAuthStore } from '@/stores/auth'
import { useLibraryStore } from '@/stores/library'
import { useLibraryFoldersStore } from '@/stores/libraryFolders'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { serverOf } from '@/services/serverIds'
import LibraryScanList from './LibraryScanList.vue'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'
import { libraryHasSettings } from './libraryHasSettings'
import type { MusicFolder } from '@/types/library'

/**
 * The library itself: forcing the server (or, on Jellyfin, Beacon's own
 * cache) to look for changes.
 *
 * The scan belongs to the library store rather than this component — it
 * outlives the page (see its startScan()), so these controls only read and
 * start it.
 */
export default {
  name: 'LibrarySection',
  components: { LibraryScanList, SettingScopes },
  created() {
    // A scan may already be running — one this app started before a
    // restart, or one somebody kicked off on the server itself. Asked
    // once, and only where the control that shows it exists.
    if (this.authStore.capabilities.libraryScan) void this.libraryStore.resumeScanIfRunning()
  },
  computed: {
    authStore() {
      return useAuthStore()
    },
    libraryStore() {
      return useLibraryStore()
    },
    mainFolders(): MusicFolder[] {
      return useLibraryFoldersStore().main
    },
    linkedFolders(): MusicFolder[] {
      const servers = useLinkedServersStore()
      return useLibraryFoldersStore().labelledFolders.filter(
        ({ id }) => servers.byKey.get(serverOf(id))?.is_admin,
      )
    },
    /** A scan is the server's, for everybody on it; the refresh only
     * fetches this device's copy again. */
    scopeItems(): ScopeItem[] {
      const items: ScopeItem[] = []
      if (this.authStore.capabilities.libraryScan) items.push({ id: 'scan', scope: 'server' })
      else if (this.authStore.serverType === 'jellyfin')
        items.push({ id: 'refresh', scope: 'device' })
      if (this.linkedFolders.length) items.push({ id: 'linkedScan', scope: 'server' })
      return items
    },
    scanFolder(): string | null {
      return this.libraryStore.scanFolder
    },
    hasContent(): boolean {
      return libraryHasSettings(this.authStore) || this.linkedFolders.length > 0
    },
    /** What to call the media server in the text next to the scan button.
     * All three server types show that button (it is gated on being an
     * admin, not on which server it is), and it used to tell a Plex or
     * Jellyfin admin that Navidrome was about to scan their files. Same
     * three names the login screen offers, and Beacon for its own library,
     * which signs in as a Subsonic server. */
    serverName(): string {
      if (this.authStore.isOwnLibrary) return 'Beacon'
      if (this.authStore.serverType === 'jellyfin') return this.$t('auth.serverTypeJellyfin')
      if (this.authStore.serverType === 'plex') return this.$t('auth.serverTypePlex')
      return this.$t('auth.serverTypeSubsonic')
    },
    scanning(): boolean {
      return this.libraryStore.scanning
    },
    scanCount(): number | null {
      return this.libraryStore.scanCount
    },
    scanPercent(): number | null {
      return this.libraryStore.scanPercent
    },
    scanLabel(): string {
      if (this.scanCount != null)
        return this.$t('settings.scanning', { count: this.$n(this.scanCount) })
      if (this.scanPercent != null) {
        return this.$t('settings.scanningPercent', { percent: this.scanPercent })
      }
      return this.$t('settings.scanningPlain')
    },
    refreshingLibrary() {
      return this.libraryStore.songScanProgress !== null
    },
    refreshProgressPercent() {
      const progress = this.libraryStore.songScanProgress
      if (!progress || !progress.total) return null
      return Math.min(100, Math.round((progress.loaded / progress.total) * 100))
    },
    refreshProgressLabel() {
      const progress = this.libraryStore.songScanProgress
      if (!progress) return ''
      return progress.total
        ? this.$t('settings.refreshingLibraryWithTotal', {
            loaded: this.$n(progress.loaded),
            total: this.$n(progress.total),
          })
        : this.$t('settings.refreshingLibrary', { loaded: this.$n(progress.loaded) })
    },
  },
  methods: {
    /** Hands the whole scan to the library store — see its startScan() for
     * why it lives there and not here. Only the "could not even start"
     * case is this section's to report; everything after that is announced
     * wherever the person happens to be by then. */
    async rescanLibrary(folderId: string | null) {
      try {
        await this.libraryStore.startScan(folderId)
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.rescanLibrary'),
          message: this.$t('settings.scanFailed'),
        })
        console.error('[settings] Failed to start library scan:', error)
      }
    },
    async refreshLibrary() {
      try {
        await this.libraryStore.refreshLibrary()
        this.$emitter.emit('toast', {
          level: 'success',
          title: this.$t('settings.refreshLibrary'),
          message: this.$t('settings.libraryRefreshed', {
            count: this.$n(this.libraryStore.allSongs.length),
          }),
        })
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.refreshLibrary'),
          message: this.$t('settings.refreshLibraryFailed'),
        })
        console.error('[settings] Failed to refresh library:', error)
      }
    },
  },
}
</script>

<style scoped>
.library-section__what {
  margin-bottom: 12px;
}

.library-section__what .setting__description {
  margin-bottom: 0;
}

.library-section__folders {
  margin-top: 14px;
}
</style>
