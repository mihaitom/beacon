<template>
  <!-- Signed in to another Beacon's library, this one is a player of it:
   - the account's passwords, scrobbling and the library's administration
   - are left out of these settings. This says where they went. -->
  <div v-if="authStore.libraryElsewhere" class="beacon-panel library-home">
    <v-icon icon="mdi-server-network" size="22" class="library-home__icon" />
    <div class="library-home__body">
      <div class="library-home__title">{{ $t('settings.libraryHomeTitle', { host }) }}</div>
      <p class="setting__hint">{{ $t('settings.libraryHomeText') }}</p>
    </div>
    <!-- window.open from a link goes to the system browser in the desktop
       - app (main/index.ts's setWindowOpenHandler). -->
    <v-btn
      :href="authStore.serverUrl"
      target="_blank"
      rel="noopener"
      variant="text"
      rounded="pill"
      append-icon="mdi-open-in-new"
      class="library-home__open"
    >
      {{ $t('settings.libraryHomeOpen') }}
    </v-btn>
  </div>
</template>

<script lang="ts">
import { useAuthStore } from '@/stores/auth'

export default {
  name: 'LibraryHomeCard',
  computed: {
    authStore() {
      return useAuthStore()
    },
    host(): string {
      try {
        return new URL(this.authStore.serverUrl).host
      } catch {
        return this.authStore.serverUrl
      }
    },
  },
}
</script>

<style scoped>
.library-home {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 14px;
}

.library-home__icon {
  flex: none;
  color: rgba(var(--v-theme-on-surface), 0.7);
}

.library-home__body {
  flex: 1 1 280px;
  min-width: 0;
}

.library-home__title {
  font-weight: 600;
  overflow-wrap: anywhere;
}

.library-home__body .setting__hint {
  margin: 2px 0 0;
}
</style>
