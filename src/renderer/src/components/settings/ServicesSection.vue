<template>
  <section class="settings-section">
    <h2 class="section-title">{{ $t('settings.servicesTitle') }}</h2>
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
      <!-- The name behind the personalized "Recommended for you" shelf on
         - Home, and the default the playlist builder starts from. A public
         - name, not a credential. Not gated on the toggle above: the
         - builder's own history and recommendation sources need it whether
         - or not the shelf is on. -->
      <div class="setting">
        <p class="setting__description">{{ $t('settings.listenbrainzHint') }}</p>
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
      </div>

      <!-- Only with an application key: without one nothing can read it. -->
      <div v-if="lastfmStore.configured" class="setting">
        <p class="setting__description">{{ $t('settings.lastfmUsernameHint') }}</p>
        <v-text-field
          v-model="lastfmUsername"
          :label="$t('settings.lastfmUsername')"
          variant="solo-filled"
          autocomplete="off"
          spellcheck="false"
          hide-details
          @change="saveLastfmUsername"
          @keyup.enter="saveLastfmUsername"
        />
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { useFanartStore } from '@/stores/fanart'
import { useLastfmStore } from '@/stores/lastfm'
import { useListenbrainzStore } from '@/stores/listenbrainz'

/**
 * What this account uses outside services for: artist images from
 * Fanart.tv, and its names on ListenBrainz and Last.fm, which Home's
 * shelves, the playlist builder and the Stats import read.
 */
export default {
  name: 'ServicesSection',
  data() {
    return {
      // Draft of the store's value, saved on blur/enter rather than on
      // every keystroke — the store syncs to the account on each set.
      listenbrainzUsername: '',
      lastfmUsername: '',
    }
  },
  created() {
    this.listenbrainzUsername = this.listenbrainzStore.username
    this.lastfmUsername = this.lastfmStore.username
    void this.lastfmStore.checkConfigured()
  },
  computed: {
    fanartStore() {
      return useFanartStore()
    },
    lastfmStore() {
      return useLastfmStore()
    },
    listenbrainzStore() {
      return useListenbrainzStore()
    },
  },
  methods: {
    /** Stores the name for the whole account (stores/listenbrainz.ts syncs
     * it to the account). An empty value clears it, which simply hides the
     * shelf again. */
    saveListenbrainzUsername(): void {
      this.listenbrainzStore.setUsername(this.listenbrainzUsername ?? '')
    },
    saveLastfmUsername(): void {
      this.lastfmStore.setUsername(this.lastfmUsername ?? '')
    },
  },
}
</script>
