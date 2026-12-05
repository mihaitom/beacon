<template>
  <section class="settings-section">
    <h2 class="section-title">{{ $t('settings.about') }}</h2>
    <div class="beacon-panel">
      <div class="setting">
        <div class="about-actions">
          <v-btn
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-star-circle-outline"
            @click="showReleaseNotes"
          >
            {{ $t('settings.whatsNew') }}
          </v-btn>
          <v-btn
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-help-circle-outline"
            @click="$emitter.emit('openHelp', 'features')"
          >
            {{ $t('help.faq') }}
          </v-btn>
          <!-- Sits with the other two rather than in a section of its own:
             - it answers the same kind of question they do — what is this
             - version, what can it do, who does it talk to — and a
             - one-button section would read as more ceremony than the
             - dialog behind it warrants. -->
          <v-btn
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-shield-lock-outline"
            @click="privacyOpen = true"
          >
            {{ $t('privacy.title') }}
          </v-btn>
          <!-- The "?" key opens the same dialog, but nothing on screen says
           - so — this is where someone who has never pressed it finds out
           - the shortcuts exist at all. Which is also why it is not
           - offered on the phone layout: there is no keyboard to press
           - any of them with, and a list of key combinations is the one
           - thing a touch device can do nothing at all with. -->
          <v-btn
            v-if="!isMobileWeb"
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-keyboard-outline"
            @click="showShortcuts"
          >
            {{ $t('shortcuts.title') }}
          </v-btn>
        </div>

        <div class="status-row">
          <span class="status-dot" :class="ffmpegFound ? 'status-dot--ok' : 'status-dot--warn'" />
          <span class="setting__hint setting__hint--inline">
            {{ ffmpegFound ? $t('settings.ffmpegFound') : $t('settings.ffmpegMissing') }}
          </span>
        </div>
        <p class="setting__hint">{{ $t('settings.version', { version: appVersion }) }}</p>
      </div>
      <!-- Desktop only: the web build is updated by whoever runs it, and
         - which image it runs decides what it hears of. -->
      <div v-if="isDesktop" class="setting">
        <v-select
          :model-value="updateStore.channel"
          :items="channelItems"
          :label="$t('settings.updateChannel')"
          variant="solo-filled"
          hide-details
          @update:model-value="updateStore.setChannel($event)"
        />
        <p class="setting__hint">{{ channelHint }}</p>
      </div>
    </div>
  </section>

  <privacy-dialog v-model="privacyOpen" />
</template>

<script lang="ts">
import { useAuthStore } from '@/stores/auth'
import { useUpdateStore } from '@/stores/update'
import { isPrerelease, type UpdateChannel } from '@/services/updateCheck'
import { useIsMobileWeb } from '@/composables/useIsMobileWeb'
import packageJson from '../../../../../package.json'
import PrivacyDialog from './PrivacyDialog.vue'

/**
 * What this copy of Beacon is: version, whether the backend found ffmpeg,
 * which updates the desktop app takes, and the sheets that explain the app
 * itself (shortcuts, privacy). A newer version is announced above every tab
 * instead (NewReleaseCard.vue).
 */
export default {
  name: 'AboutSection',
  components: { PrivacyDialog },
  // Composition API escape hatch just for useIsMobileWeb() - everything
  // else stays Options API, same idiom as App.vue's identical use of it.
  setup() {
    return { isMobileWeb: useIsMobileWeb() }
  },
  data() {
    return {
      appVersion: packageJson.version,
      privacyOpen: false,
      isDesktop: !!window.api,
    }
  },
  computed: {
    updateStore() {
      return useUpdateStore()
    },
    channelItems(): { title: string; value: UpdateChannel }[] {
      return [
        { title: this.$t('settings.updateChannelRelease'), value: 'release' },
        { title: this.$t('settings.updateChannelDev'), value: 'dev' },
      ]
    },
    channelHint(): string {
      if (this.updateStore.channel === 'dev') return this.$t('settings.updateChannelDevHint')
      // A development build is never newer than itself on the release
      // channel; it waits for the release that ends its line.
      return isPrerelease(this.appVersion)
        ? this.$t('settings.updateChannelReleaseFromDev')
        : this.$t('settings.updateChannelReleaseHint')
    },
    authStore() {
      return useAuthStore()
    },
    ffmpegFound(): boolean {
      return this.authStore.health?.ffmpeg ?? true
    },
  },
  methods: {
    showShortcuts() {
      this.$emitter.emit('toggleKeyboardShortcuts')
    },
    showReleaseNotes() {
      this.$emitter.emit('openReleaseNotes')
    },
  },
}
</script>

<style scoped>
.about-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
}
/* The buttons are this section's actions and the lines under them what
 * this copy is; they are one block, so they get a gap rather than the
 * divider a second .setting would have drawn between them. */
.about-actions + .status-row {
  margin-top: 18px;
}
</style>
