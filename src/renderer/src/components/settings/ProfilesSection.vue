<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.profilesTitle') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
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
    </div>
  </section>
</template>

<script lang="ts">
import { useListenbrainzStore } from '@/stores/listenbrainz'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/**
 * This account's public name on ListenBrainz, which Home's shelves, the
 * playlist builder and the Stats import read. Names, not
 * logins: nothing here is a credential.
 */
export default {
  name: 'ProfilesSection',
  components: { SettingScopes },
  data() {
    return {
      // Draft of the store's value, saved on blur/enter rather than on
      // every keystroke — the store syncs to the account on each set.
      listenbrainzUsername: '',
    }
  },
  created() {
    this.listenbrainzUsername = this.listenbrainzStore.username
  },
  computed: {
    scopeItems(): ScopeItem[] {
      return [{ shared: 'listenbrainzUsername' }]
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
  },
}
</script>
