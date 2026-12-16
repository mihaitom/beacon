<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.servicesTitle') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel">
      <!-- Beacon already identifies itself to Fanart.tv with its own
         - project key, so this works without any setup; the personal key
         - under API keys only makes the artwork fresher. -->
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
      </div>

      <!-- Discover's seed artists come out of the library, but are looked
         - up outside it (see the hint), which is what puts this here. -->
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
      </div>

      <!-- An opt-out: see stores/lyricsProviders.ts on why every provider
         - is selected by default. Empty is a deliberate state (fully opted
         - out), not an error, so the hint explains it instead. -->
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
        <p class="setting__hint">
          {{
            lyricsProvidersStore.enabled.length === 0
              ? $t('settings.lyricsProvidersEmptyHint')
              : $t('settings.lyricsProvidersActiveHint')
          }}
        </p>
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { useFanartStore } from '@/stores/fanart'
import { LYRIC_PROVIDERS, useLyricsProvidersStore } from '@/stores/lyricsProviders'
import { useRecommendationsStore } from '@/stores/recommendations'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/**
 * What Beacon may look up outside the library and the media server, each
 * an opt-out: artist images from Fanart.tv, Discover's similar artists, and
 * which lyrics services a song's title and artist go to.
 */
export default {
  name: 'ServicesSection',
  components: { SettingScopes },
  computed: {
    scopeItems(): ScopeItem[] {
      return [
        { shared: 'fanartEnabled' },
        { shared: 'recommendationsEnabled' },
        { shared: 'lyricsProviders' },
      ]
    },
    fanartStore() {
      return useFanartStore()
    },
    recommendationsStore() {
      return useRecommendationsStore()
    },
    lyricsProvidersStore() {
      return useLyricsProvidersStore()
    },
    lyricProviders() {
      return LYRIC_PROVIDERS
    },
  },
}
</script>
