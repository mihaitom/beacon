<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.servicesTitle') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel">
      <!-- Beacon already identifies itself to Fanart.tv with its own
         - project key, so this works without any setup; the personal key
         - under it only keeps the requests on the installation's own
         - limit. -->
      <div class="setting">
        <div class="setting__scoped-row">
          <v-switch
            :model-value="fanartStore.enabled"
            color="primary"
            density="compact"
            hide-details
            :label="$t('settings.fanartEnabled')"
            @update:model-value="fanartStore.setEnabled(!!$event)"
          />
          <setting-scopes :items="scopeItems" part="fanart" />
        </div>
        <p class="setting__hint">{{ $t('settings.fanartEnabledHint') }}</p>
        <fanart-key-setting v-if="authStore.managesInstallation" />
      </div>

      <!-- Discover's seed artists come out of the library, but are looked
         - up outside it (see the hint), which is what puts this here. The
         - ListenBrainz name is not gated on the switch: the playlist
         - builder's history and sources need it whether or not the shelf
         - is on. A public name, not a credential. -->
      <div class="setting">
        <div class="setting__scoped-row">
          <v-switch
            :model-value="recommendationsStore.enabled"
            color="primary"
            density="compact"
            hide-details
            :label="$t('settings.recommendations')"
            @update:model-value="recommendationsStore.setEnabled(!!$event)"
          />
          <setting-scopes :items="scopeItems" part="recommendations" />
        </div>
        <p class="setting__hint">{{ $t('settings.recommendationsHint') }}</p>
        <div class="setting__scoped-row services__field">
          <v-text-field
            v-model="listenbrainzUsername"
            :label="$t('settings.listenbrainzUsername')"
            variant="solo-filled"
            autocomplete="off"
            spellcheck="false"
            hide-details
            @change="saveListenbrainzUsername"
            @keyup.enter="saveListenbrainzUsername"
          />
          <setting-scopes :items="scopeItems" part="listenbrainz" />
        </div>
        <p class="setting__hint">{{ $t('settings.listenbrainzHint') }}</p>
        <external-info-setting v-if="authStore.administersOwnLibrary" />
      </div>

      <!-- An opt-out: see stores/lyricsProviders.ts on why every provider
         - is selected by default. Empty is a deliberate state (fully opted
         - out), not an error, so a hint says what that leaves. -->
      <div class="setting">
        <p class="setting__description">{{ $t('settings.lyricsProvidersHint') }}</p>
        <div class="setting__scoped-row">
          <v-select
            :model-value="lyricsProvidersStore.enabled"
            :items="lyricProviders"
            :label="$t('settings.lyricsProvidersTitle')"
            variant="solo-filled"
            multiple
            chips
            closable-chips
            hide-details
            @update:model-value="lyricsProvidersStore.setEnabled($event)"
          />
          <setting-scopes :items="scopeItems" part="lyrics" />
        </div>
        <!-- What goes to each provider is in Privacy (About Beacon), with
           - the rest of what leaves the server, rather than here. -->
        <p v-if="lyricsProvidersStore.enabled.length === 0" class="setting__hint">
          {{ $t('settings.lyricsProvidersEmptyHint') }}
        </p>
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { useAuthStore } from '@/stores/auth'
import { useFanartStore } from '@/stores/fanart'
import { useListenbrainzStore } from '@/stores/listenbrainz'
import { LYRIC_PROVIDERS, useLyricsProvidersStore } from '@/stores/lyricsProviders'
import { useRecommendationsStore } from '@/stores/recommendations'
import ExternalInfoSetting from './ExternalInfoSetting.vue'
import FanartKeySetting from './FanartKeySetting.vue'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/**
 * What Beacon may look up outside the library and the media server, one
 * block per service with all that belongs to it: artist images from
 * Fanart.tv and the installation's key for it, recommendations and the
 * ListenBrainz name they read, with what the own library looks up for
 * everyone, and which lyrics services a song's title and artist go to.
 */
export default {
  name: 'ServicesSection',
  components: {
    ExternalInfoSetting,
    FanartKeySetting,
    SettingScopes,
  },
  data() {
    return {
      // Draft of the store's value, saved on blur/enter rather than on
      // every keystroke: the store syncs to the account on each set.
      listenbrainzUsername: '',
    }
  },
  computed: {
    scopeItems(): ScopeItem[] {
      const items: ScopeItem[] = [
        { id: 'fanart', shared: 'fanartEnabled' },
        { id: 'recommendations', shared: 'recommendationsEnabled' },
        { id: 'listenbrainz', shared: 'listenbrainzUsername' },
        { id: 'lyrics', shared: 'lyricsProviders' },
      ]
      // These two never hold like the account's above. They carry their
      // marks themselves, and here only keep the section from having one.
      if (this.authStore.managesInstallation) items.push({ scope: 'everyone' })
      if (this.authStore.administersOwnLibrary) items.push({ scope: 'everyone' })
      return items
    },
    authStore() {
      return useAuthStore()
    },
    fanartStore() {
      return useFanartStore()
    },
    recommendationsStore() {
      return useRecommendationsStore()
    },
    listenbrainzStore() {
      return useListenbrainzStore()
    },
    lyricsProvidersStore() {
      return useLyricsProvidersStore()
    },
    lyricProviders() {
      return LYRIC_PROVIDERS
    },
  },
  created() {
    this.listenbrainzUsername = this.listenbrainzStore.username
  },
  methods: {
    /** An empty name clears it, which simply hides the shelf again. */
    saveListenbrainzUsername(): void {
      this.listenbrainzStore.setUsername(this.listenbrainzUsername ?? '')
    },
  },
}
</script>

<style scoped>
.services__field {
  margin-top: 14px;
}
</style>
