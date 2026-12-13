<template>
  <v-dialog
    :model-value="modelValue"
    max-width="460"
    @update:model-value="$emit('update:modelValue', $event)"
    @after-leave="error = ''"
  >
    <v-card class="library-dialog">
      <v-card-title class="library-dialog__title">
        {{
          editing ? $t('settings.ownLibrary.libraryEdit') : $t('settings.ownLibrary.librariesAdd')
        }}
      </v-card-title>
      <v-card-text class="library-dialog__body">
        <v-text-field
          v-model="name"
          autocomplete="off"
          :label="$t('settings.ownLibrary.libraryName')"
          variant="solo-filled"
          maxlength="64"
          hide-details
          autofocus
        />
        <!-- Another folder would be another library: it is chosen once. -->
        <v-select
          v-if="!editing"
          v-model="folder"
          :items="folderItems"
          :label="$t('settings.ownLibrary.libraryFolder')"
          :no-data-text="$t('settings.ownLibrary.noFreeFolder')"
          variant="solo-filled"
          hide-details
        />
        <div>
          <div class="eyebrow-label library-dialog__label">
            {{ $t('settings.ownLibrary.librarySeenBy') }}
          </div>
          <div class="beacon-panel beacon-panel--flush">
            <label v-for="user in users" :key="user.id" class="library-dialog__row">
              <span class="text-body-medium library-dialog__name">{{ user.username }}</span>
              <v-checkbox-btn v-model="seenBy" :value="user.id" color="primary" />
            </label>
          </div>
        </div>
        <p v-if="error" class="library-dialog__error text-body-medium">{{ error }}</p>
      </v-card-text>
      <v-card-actions class="library-dialog__actions">
        <v-spacer />
        <v-btn variant="text" @click="$emit('update:modelValue', false)">
          {{ $t('common.cancel') }}
        </v-btn>
        <v-btn color="primary" :loading="busy" :disabled="!canSave" @click="save">
          {{ editing ? $t('common.save') : $t('settings.ownLibrary.create') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import {
  createLibrary,
  ownLibraryErrorKey,
  updateLibrary,
  type LibraryFolder,
  type LibraryUser,
  type OwnLibrary,
} from '@/services/connect/ownLibrary'

/** A new library from a folder below the music, or an existing one renamed
 * and shown to other accounts (LibrariesSection.vue). */
export default {
  name: 'LibraryDialog',
  props: {
    modelValue: { type: Boolean, required: true },
    /** The library to change; null for a new one. */
    library: { type: Object as PropType<OwnLibrary | null>, default: null },
    users: { type: Array as PropType<LibraryUser[]>, required: true },
    folders: { type: Array as PropType<LibraryFolder[]>, default: () => [] },
  },
  emits: {
    'update:modelValue': (open: boolean) => typeof open === 'boolean',
    saved: (library: OwnLibrary) => !!library,
  },
  data() {
    return {
      name: '',
      folder: null as string | null,
      seenBy: [] as string[],
      busy: false,
      error: '',
    }
  },
  computed: {
    editing(): boolean {
      return this.library !== null
    },
    folderItems(): { title: string; value: string }[] {
      return this.folders
        .filter((f) => f.free)
        .map((f) => ({
          title: f.folder || this.$t('settings.ownLibrary.allMusic'),
          value: f.folder,
        }))
    },
    canSave(): boolean {
      if (this.busy) return false
      return this.editing ? !!this.name.trim() : this.folder !== null
    },
  },
  watch: {
    modelValue(open: boolean) {
      if (!open) return
      // Everyone sees a new library unless the admin says otherwise.
      this.name = this.library?.name ?? ''
      this.folder = null
      this.seenBy = this.library ? [...this.library.users] : this.users.map((u) => u.id)
    },
  },
  methods: {
    async save() {
      if (!this.canSave) return
      this.busy = true
      this.error = ''
      try {
        const saved = this.library
          ? await updateLibrary(this.library.id, { name: this.name.trim(), users: this.seenBy })
          : await createLibrary({
              name: this.name.trim(),
              folder: this.folder!,
              users: this.seenBy,
            })
        this.$emit('saved', saved)
        this.$emit('update:modelValue', false)
      } catch (error) {
        const key = ownLibraryErrorKey(error)
        this.error = this.$t(
          key === 'overlap' ? 'settings.ownLibrary.overlap' : 'settings.ownLibrary.failed',
        )
        if (key !== 'overlap') console.error('[settings] Saving a library failed:', error)
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
.library-dialog.v-card {
  border-radius: 16px;
}

.library-dialog__title {
  padding-top: 20px;
}

.library-dialog__body {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding-top: 12px;
  padding-bottom: 8px;
}

.library-dialog__label {
  margin-bottom: 6px;
}

/* One account per row, the whole row clickable, as the switch rows in
 * LibraryUserDialog. */
.library-dialog__row {
  display: flex;
  align-items: center;
  gap: 16px;
  min-height: 44px;
  padding: 2px 8px 2px 16px;
  cursor: pointer;
  transition: background-color 0.15s ease;
}

.library-dialog__row + .library-dialog__row {
  border-top: 1px solid var(--beacon-hairline);
}

.library-dialog__row:hover {
  background: var(--beacon-hover);
}

.library-dialog__name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.library-dialog__error {
  color: rgb(var(--v-theme-error));
}

.library-dialog__actions {
  padding: 8px 24px 20px;
}
</style>
