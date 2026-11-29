<template>
  <section class="settings-section">
    <h2 class="section-title">{{ $t('settings.profilesTitle') }}</h2>
    <div class="beacon-panel">
      <!-- The name behind the personalized "Recommended for you" shelf on
         - Home, and the default the playlist builder starts from. A public
         - name, not a credential. Not gated on the recommendations toggle: the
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
import { useLastfmStore } from '@/stores/lastfm'
import { useListenbrainzStore } from '@/stores/listenbrainz'

/**
 * This account's public names on ListenBrainz and Last.fm, which Home's
 * shelves, the playlist builder and the Stats import read. Names, not
 * logins: nothing here is a credential.
 */
export default {
  name: 'ProfilesSection',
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
