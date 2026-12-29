<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.ownLibrary.librariesTitle') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel beacon-panel--flush libraries">
      <div class="libraries__head">
        <span class="libraries__badge" aria-hidden="true">
          <v-icon icon="mdi-folder-music-outline" size="22" />
        </span>
        <p class="setting__description libraries__intro">
          {{ $t('settings.ownLibrary.librariesWhat') }}
        </p>
        <v-btn
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-folder-plus-outline"
          class="libraries__add"
          :disabled="!freeFolders"
          @click="openNew"
        >
          {{ $t('settings.ownLibrary.librariesAdd') }}
        </v-btn>
      </div>

      <ul v-if="libraries.length" class="libraries__list">
        <li v-for="library in libraries" :key="library.id" class="libraries__row">
          <span class="libraries__art">
            <v-icon icon="mdi-folder-music-outline" />
          </span>
          <div class="libraries__text">
            <span class="libraries__name">{{ library.name }}</span>
            <span class="setting__hint setting__hint--inline">{{ detailsOf(library) }}</span>
          </div>
          <v-menu location="bottom end">
            <template #activator="{ props: menu }">
              <v-btn
                v-bind="menu"
                icon="mdi-dots-vertical"
                variant="text"
                :disabled="busy"
                :aria-label="$t('settings.ownLibrary.libraryActions', { name: library.name })"
              />
            </template>
            <v-list density="compact">
              <v-list-item
                prepend-icon="mdi-pencil-outline"
                :title="$t('settings.ownLibrary.libraryEdit')"
                @click="openEdit(library)"
              />
              <v-list-item
                prepend-icon="mdi-delete-outline"
                base-color="error"
                :title="$t('settings.ownLibrary.libraryDelete')"
                @click="deleting = library"
              />
            </v-list>
          </v-menu>
        </li>
      </ul>
      <libraries-apart-setting v-if="libraries.length > 1" />
    </div>

    <library-dialog
      v-model="dialogOpen"
      :library="editing"
      :users="users"
      :folders="folders"
      @saved="onSaved"
      @stale="load"
    />
    <v-dialog :model-value="!!deleting" max-width="420" @update:model-value="deleting = null">
      <v-card class="libraries__confirm">
        <v-card-title class="libraries__confirm-title">
          {{ $t('settings.ownLibrary.libraryDeleteTitle', { name: deleting?.name ?? '' }) }}
        </v-card-title>
        <v-card-text>{{ $t('settings.ownLibrary.libraryDeleteText') }}</v-card-text>
        <v-card-actions class="libraries__confirm-actions">
          <v-spacer />
          <v-btn variant="text" @click="deleting = null">{{ $t('common.cancel') }}</v-btn>
          <v-btn variant="text" color="error" :loading="busy" @click="confirmDelete">
            {{ $t('settings.ownLibrary.libraryDelete') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </section>
</template>

<script lang="ts">
import LibrariesApartSetting from '@/components/settings/LibrariesApartSetting.vue'
import LibraryDialog from '@/components/settings/LibraryDialog.vue'
import {
  deleteLibrary,
  listLibraries,
  listLibraryFolders,
  listUsers,
  type LibraryFolder,
  type LibraryUser,
  type OwnLibrary,
} from '@/services/connect/ownLibrary'
import { isOutcomeUnknown } from '@/services/connect/patiently'
import { isCalledOff, useTurnsStore } from '@/stores/turns'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

// How often the list looks again while a new library is being read.
const READ_POLL_MS = 5000

/**
 * The libraries of Beacon's own library, for its administrators: each a
 * folder below the music, shown to the accounts it names. Its folder is
 * chosen once; another folder is another library.
 */
export default {
  name: 'LibrariesSection',
  components: { SettingScopes, LibrariesApartSetting, LibraryDialog },
  data() {
    return {
      libraries: [] as OwnLibrary[],
      users: [] as LibraryUser[],
      folders: [] as LibraryFolder[],
      dialogOpen: false,
      editing: null as OwnLibrary | null,
      deleting: null as OwnLibrary | null,
      busy: false,
      watchTimer: null as ReturnType<typeof setInterval> | null,
      /** Only the newest load is shown: the accounts section's changes
       * start one while another, or a look at the reading, may be under
       * way. */
      loadSeq: 0,
    }
  },
  computed: {
    scopeItems(): ScopeItem[] {
      return [{ scope: 'everyone' }]
    },
    freeFolders(): boolean {
      return this.folders.some((f) => f.free)
    },
  },
  created() {
    void this.load()
    this.$emitter.on('ownLibraryAccessChanged', this.onAccessChanged)
  },
  beforeUnmount() {
    this.stopWatching()
    this.$emitter.off('ownLibraryAccessChanged', this.onAccessChanged)
  },
  methods: {
    async load() {
      const seq = ++this.loadSeq
      try {
        const [libraries, users, folders] = await Promise.all([
          listLibraries(),
          listUsers(),
          listLibraryFolders(),
        ])
        if (seq !== this.loadSeq) return
        this.libraries = libraries
        this.users = users
        this.folders = folders
      } catch (error) {
        console.error('[settings] Failed to list the libraries:', error)
      }
      if (seq === this.loadSeq) this.watchReading()
    },
    /** Accounts made, deleted or shown other libraries on the General tab. */
    onAccessChanged(from: 'users' | 'libraries') {
      if (from !== 'libraries') void this.load()
    },
    /** A library not read yet shows its songs once the scan got to it; one
     * whose folder the scan could not read waits for nothing. */
    watchReading() {
      if (!this.libraries.some((l) => !l.read && !l.unavailable)) {
        this.stopWatching()
        return
      }
      this.watchTimer ??= setInterval(() => void this.refresh(), READ_POLL_MS)
    },
    async refresh() {
      const seq = this.loadSeq
      try {
        const libraries = await listLibraries()
        if (seq !== this.loadSeq) return
        this.libraries = libraries
      } catch (error) {
        console.error('[settings] Failed to list the libraries:', error)
      }
      this.watchReading()
    },
    stopWatching() {
      if (this.watchTimer !== null) clearInterval(this.watchTimer)
      this.watchTimer = null
    },
    detailsOf(library: OwnLibrary): string {
      const folder = library.folder || this.$t('settings.ownLibrary.allMusic')
      const songs = library.unavailable
        ? this.$t('settings.ownLibrary.libraryUnavailable')
        : library.read
          ? this.$t('settings.ownLibrary.librarySongs', library.songs)
          : this.$t('settings.ownLibrary.libraryReading')
      const seen = library.users.length
        ? this.users
            .filter((u) => library.users.includes(u.id))
            .map((u) => u.username)
            .join(', ')
        : this.$t('settings.ownLibrary.librarySeenByNobody')
      return `${folder} · ${songs} · ${seen}`
    },
    openNew() {
      this.editing = null
      this.dialogOpen = true
    },
    openEdit(library: OwnLibrary) {
      this.editing = library
      this.dialogOpen = true
    },
    async onSaved(saved: OwnLibrary) {
      const known = this.libraries.some((l) => l.id === saved.id)
      this.libraries = known
        ? this.libraries.map((l) => (l.id === saved.id ? saved : l))
        : [...this.libraries, saved]
      // A new library takes its folder, and those around it, off the list.
      this.$emitter.emit('ownLibraryAccessChanged', 'libraries')
      if (!known) this.folders = await listLibraryFolders().catch(() => this.folders)
      this.watchReading()
    },
    async confirmDelete() {
      const library = this.deleting
      if (!library) return
      // It can have to wait, which WaitingNotice.vue shows.
      this.deleting = null
      this.busy = true
      try {
        await useTurnsStore().take(library.name, (turn) => deleteLibrary(library.id, turn))
        this.libraries = this.libraries.filter((l) => l.id !== library.id)
        this.$emitter.emit('ownLibraryAccessChanged', 'libraries')
        this.folders = await listLibraryFolders().catch(() => this.folders)
      } catch (error) {
        if (isCalledOff(error)) return
        this.$emitter.emit('toast', {
          level: 'error',
          title: library.name,
          message: this.$t(
            isOutcomeUnknown(error) ? 'turns.noAnswer' : 'settings.ownLibrary.failed',
          ),
        })
        console.error('[settings] Deleting a library failed:', error)
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
/* The shape of LibraryUsersSection, the section below it. */
.libraries {
  container-type: inline-size;
}

.libraries__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 18px 20px;
}

.libraries__badge,
.libraries__art {
  flex: none;
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  border-radius: 12px;
  border: 1px solid var(--beacon-hairline);
  background: rgba(var(--v-theme-on-surface), 0.04);
  color: rgba(var(--v-theme-on-surface), 0.85);
}

.libraries__badge {
  color: rgb(var(--v-theme-primary));
}

.libraries__intro.setting__description {
  flex: 1 1 260px;
  margin-bottom: 0;
}

.libraries__list {
  margin: 0;
  padding: 0;
  list-style: none;
  border-top: 1px solid var(--beacon-hairline);
}

.libraries__row {
  display: grid;
  grid-template-columns: 48px minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px 14px;
  padding: 14px 20px;
}

.libraries__row + .libraries__row {
  border-top: 1px solid var(--beacon-hairline);
}

.libraries__text {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.libraries__name {
  overflow: hidden;
  font-size: 1rem;
  font-weight: 600;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.libraries__confirm.v-card {
  border-radius: 16px;
}

.libraries__confirm-title {
  padding-top: 20px;
  white-space: normal;
  overflow-wrap: anywhere;
}

.libraries__confirm-actions {
  padding: 8px 24px 20px;
}

@container (max-width: 480px) {
  .libraries__add {
    width: 100%;
  }
}
</style>
