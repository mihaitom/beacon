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
        <v-switch
          :model-value="fanartStore.enabled"
          color="primary"
          density="compact"
          hide-details
          :label="$t('settings.fanartEnabled')"
          @update:model-value="fanartStore.setEnabled(!!$event)"
        />
        <p class="setting__hint">{{ $t('settings.fanartEnabledHint') }}</p>
        <fanart-key-setting v-if="authStore.managesInstallation" />
      </div>

      <acoust-id-setting v-if="editsTags" />
      <tag-preferences-setting v-if="editsTags" />

      <!-- Discover's seed artists come out of the library, but are looked
         - up outside it (see the hint), which is what puts this here. The
         - ListenBrainz name is not gated on the switch: the playlist
         - builder's history and sources need it whether or not the shelf
         - is on. A public name, not a credential. -->
      <div class="setting">
        <v-switch
          :model-value="recommendationsStore.enabled"
          color="primary"
          density="compact"
          hide-details
          :label="$t('settings.recommendations')"
          @update:model-value="recommendationsStore.setEnabled(!!$event)"
        />
        <p class="setting__hint">{{ $t('settings.recommendationsHint') }}</p>
        <v-text-field
          v-model="listenbrainzUsername"
          :label="$t('settings.listenbrainzUsername')"
          variant="solo-filled"
          autocomplete="off"
          spellcheck="false"
          hide-details
          class="services__field"
          @change="saveListenbrainzUsername"
          @keyup.enter="saveListenbrainzUsername"
        />
        <p class="setting__hint">{{ $t('settings.listenbrainzHint') }}</p>
        <external-info-setting v-if="authStore.administersOwnLibrary" />
      </div>

      <!-- An opt-out: see stores/lyricsProviders.ts on why every provider
         - is selected by default. Empty is a deliberate state (fully opted
         - out), not an error, so a hint says what that leaves. -->
      <div class="setting">
        <p class="setting__description">{{ $t('settings.lyricsProvidersHint') }}</p>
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
import { editsTags } from '@/services/library/tagEditing'
import { useAuthStore } from '@/stores/auth'
import { useFanartStore } from '@/stores/fanart'
import { useListenbrainzStore } from '@/stores/listenbrainz'
import { LYRIC_PROVIDERS, useLyricsProvidersStore } from '@/stores/lyricsProviders'
import { useRecommendationsStore } from '@/stores/recommendations'
import AcoustIdSetting from './AcoustIdSetting.vue'
import ExternalInfoSetting from './ExternalInfoSetting.vue'
import FanartKeySetting from './FanartKeySetting.vue'
import TagPreferencesSetting from './TagPreferencesSetting.vue'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/**
 * What Beacon may look up outside the library and the media server, one
 * block per service with all that belongs to it: artist images from
 * Fanart.tv and the installation's key for it, its key at AcoustID, the editions
 * MusicBrainz' matches list first, recommendations and the
 * ListenBrainz name they read, with what the own library looks up for
 * everyone, and which lyrics services a song's title and artist go to.
 */
export default {
  name: 'ServicesSection',
  components: {
    AcoustIdSetting,
    ExternalInfoSetting,
    FanartKeySetting,
    SettingScopes,
    TagPreferencesSetting,
  },
  data() {
    return {
      // Draft of the store's value, saved on blur/enter rather than on
      // every keystroke: the store syncs to the account on each set.
      listenbrainzUsername: '',
    }
  },
  computed: {
    // The key carries its own mark: it holds for every account.
    scopeItems(): ScopeItem[] {
      return [
        { shared: 'fanartEnabled' },
        { shared: 'recommendationsEnabled' },
        { shared: 'listenbrainzUsername' },
        { shared: 'lyricsProviders' },
      ]
    },
    editsTags(): boolean {
      return editsTags()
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
