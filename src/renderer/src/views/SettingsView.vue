<template>
  <!-- Title above, then one tab per group of settings. Each group lives in
   - components/settings/ and the page is little more than the order of
   - them. A section only one kind of account may change hides itself, or
   - is left out below; a tab with nothing left in it is not offered.
   -
   - Where the page has room the tab bar turns into a column of its own on
   - the left, so the settings get the width a desktop window has instead
   - of a phone-sized strip in the middle of it. Decided on the page's own
   - width rather than the viewport's: the desktop shell never switches to
   - the phone layout, and its sidebar and queue take their share first. -->
  <v-container ref="root" fluid class="settings-view">
    <!-- On a phone a strip of eight tabs shows two and a half of them, cut
       - off mid-word. There Settings is a list of its tabs instead, the way a
       - phone's own settings are, and each tab opens as a page of its own
       - (/settings/casting), so Back returns to the list. -->
    <div v-if="isMobileWeb" class="settings-layout">
      <div class="mobile-header">
        <v-btn
          v-if="phoneTab"
          icon="mdi-chevron-left"
          variant="text"
          class="settings-back"
          :aria-label="$t('nav.back')"
          @click="backToList"
        />
        <h1 class="page-title mobile-header__title">{{ $t('settings.title') }}</h1>
      </div>
      <new-release-card class="settings-release" />
      <library-home-card class="settings-release" />

      <nav v-if="!phoneTab" class="settings-list" :aria-label="$t('settings.title')">
        <div v-for="(group, index) in tabGroups" :key="index" class="settings-list__group">
          <router-link
            v-for="entry in group"
            :key="entry.value"
            :to="{ name: 'settings', params: { tab: entry.value } }"
            class="settings-list__row"
            @click="openedFromList = true"
          >
            <v-icon :icon="entry.icon" size="20" class="settings-list__icon" />
            <span class="text-body-large settings-list__label">{{ $t(entry.label) }}</span>
            <v-icon icon="mdi-chevron-right" size="20" class="settings-list__chevron" />
          </router-link>
        </div>
      </nav>
    </div>

    <div
      class="settings-layout"
      :class="{ 'settings-layout--wide': wide && !isMobileWeb }"
      v-show="!isMobileWeb || phoneTab"
    >
      <template v-if="!isMobileWeb">
        <h1 class="page-title settings-layout__title">{{ $t('settings.title') }}</h1>
        <new-release-card class="settings-release" />
        <library-home-card class="settings-release" />

        <!-- v-tabs is mandatory: a tab this account is not offered (a link to
         - Library with nothing in it) falls back to the first one. -->
        <v-tabs
          v-model="tab"
          color="primary"
          :direction="wide ? 'vertical' : 'horizontal'"
          :show-arrows="!wide"
          class="settings-tabs"
        >
          <v-tab
            v-for="entry in tabs"
            :key="entry.value"
            :value="entry.value"
            :prepend-icon="wide ? entry.icon : undefined"
          >
            {{ $t(entry.label) }}
          </v-tab>
        </v-tabs>
      </template>

      <!-- Every panel stays mounted (`eager`), the way the page used to mount
         - all sections at once: each one loads its own state in created()
         - (the log level, the running scan, the casting policy), and
         - unmounting it on a tab switch would make every visit re-fetch that
         - and lose a half-filled form. Hidden panels are display:none, so
         - nothing shows twice. -->
      <v-tabs-window v-model="tab" class="settings-layout__content">
        <v-tabs-window-item value="general" eager>
          <account-section />
          <sign-ins-section v-if="authStore.ownLibraryBeside" />
          <library-users-section v-if="authStore.administersOwnLibrary" />
          <language-section />
          <appearance-section />
        </v-tabs-window-item>

        <v-tabs-window-item value="playback" eager>
          <playback-section />
        </v-tabs-window-item>

        <v-tabs-window-item value="casting" eager>
          <casting-section />
          <cast-permissions-section />
        </v-tabs-window-item>

        <v-tabs-window-item value="library" eager>
          <libraries-section v-if="authStore.administersOwnLibrary" />
          <linked-servers-section />
          <external-info-section v-if="authStore.administersOwnLibrary" />
          <library-section />
          <external-source-section />
        </v-tabs-window-item>

        <v-tabs-window-item value="services" eager>
          <services-section />
          <profiles-section />
          <!-- The account's in the library, like its passwords: set where the
             - library is, the way Navidrome's are set in Navidrome. -->
          <scrobbling-section v-if="authStore.ownLibraryBeside" />
          <!-- Installation-wide; left out rather than hidden so they do not
             - ask connect for a status nobody here may change. -->
          <audio-muse-section v-if="authStore.managesInstallation" />
          <api-keys-section v-if="authStore.managesInstallation" />
        </v-tabs-window-item>

        <v-tabs-window-item value="connections" eager>
          <server-link-section />
          <app-passwords-section v-if="authStore.ownLibraryBeside" />
          <device-keys-section :music-apps-above="authStore.ownLibraryBeside" />
        </v-tabs-window-item>

        <v-tabs-window-item value="system" eager>
          <updates-section />
          <storage-section />
          <diagnostics-section />
        </v-tabs-window-item>

        <v-tabs-window-item value="about" eager>
          <about-section />
        </v-tabs-window-item>
      </v-tabs-window>
    </div>
  </v-container>
</template>

<script lang="ts">
import { useAuthStore } from '@/stores/auth'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { useExternalSourceStore } from '@/stores/externalSource'
import { libraryHasSettings } from '@/components/settings/libraryHasSettings'
import { useIsMobileWeb } from '@/composables/useIsMobileWeb'
import AboutSection from '@/components/settings/AboutSection.vue'
import NewReleaseCard from '@/components/settings/NewReleaseCard.vue'
import LibraryHomeCard from '@/components/settings/LibraryHomeCard.vue'
import AccountSection from '@/components/settings/AccountSection.vue'
import ApiKeysSection from '@/components/settings/ApiKeysSection.vue'
import AppPasswordsSection from '@/components/settings/AppPasswordsSection.vue'
import ScrobblingSection from '@/components/settings/ScrobblingSection.vue'
import AppearanceSection from '@/components/settings/AppearanceSection.vue'
import AudioMuseSection from '@/components/settings/AudioMuseSection.vue'
import CastingSection from '@/components/settings/CastingSection.vue'
import CastPermissionsSection from '@/components/settings/CastPermissionsSection.vue'
import DeviceKeysSection from '@/components/settings/DeviceKeysSection.vue'
import SignInsSection from '@/components/settings/SignInsSection.vue'
import DiagnosticsSection from '@/components/settings/DiagnosticsSection.vue'
import ExternalSourceSection from '@/components/settings/ExternalSourceSection.vue'
import LanguageSection from '@/components/settings/LanguageSection.vue'
import LinkedServersSection from '@/components/settings/LinkedServersSection.vue'
import LibrarySection from '@/components/settings/LibrarySection.vue'
import LibrariesSection from '@/components/settings/LibrariesSection.vue'
import ExternalInfoSection from '@/components/settings/ExternalInfoSection.vue'
import LibraryUsersSection from '@/components/settings/LibraryUsersSection.vue'
import PlaybackSection from '@/components/settings/PlaybackSection.vue'
import ProfilesSection from '@/components/settings/ProfilesSection.vue'
import ServerLinkSection from '@/components/settings/ServerLinkSection.vue'
import ServicesSection from '@/components/settings/ServicesSection.vue'
import StorageSection from '@/components/settings/StorageSection.vue'
import UpdatesSection from '@/components/settings/UpdatesSection.vue'

/** Room for the tab column, the gap and a settings column that is no
 * narrower than the single column of the narrow layout (200 + 40 + 640). */
const WIDE_LAYOUT_MIN_WIDTH = 880

const TABS = [
  { value: 'general', label: 'settings.tabGeneral', icon: 'mdi-account-circle-outline' },
  { value: 'playback', label: 'settings.playbackTitle', icon: 'mdi-play-circle-outline' },
  { value: 'casting', label: 'settings.castingTitle', icon: 'mdi-cast' },
  { value: 'library', label: 'settings.libraryTitle', icon: 'mdi-bookshelf' },
  { value: 'services', label: 'settings.tabServices', icon: 'mdi-web' },
  { value: 'connections', label: 'settings.tabConnections', icon: 'mdi-lan-connect' },
  { value: 'system', label: 'settings.tabSystem', icon: 'mdi-wrench-outline' },
  { value: 'about', label: 'settings.about', icon: 'mdi-information-outline' },
] as const

/** The phone's list, in the groups a phone's settings would make: how
 * Beacon plays, what it reaches outside, and the app itself. */
const TAB_GROUPS: readonly (readonly SettingsTab[])[] = [
  ['general', 'playback', 'casting', 'library'],
  ['services', 'connections'],
  ['system', 'about'],
]

export type SettingsTab = (typeof TABS)[number]['value']

function isTab(value: unknown): value is SettingsTab {
  return TABS.some((entry) => entry.value === value)
}

/** The tab in the address, or General. */
function initialTab(requested: unknown): SettingsTab {
  return isTab(requested) ? requested : 'general'
}

export default {
  name: 'SettingsView',
  components: {
    AboutSection,
    NewReleaseCard,
    LibraryHomeCard,
    AccountSection,
    ApiKeysSection,
    AppPasswordsSection,
    ScrobblingSection,
    AppearanceSection,
    AudioMuseSection,
    CastingSection,
    CastPermissionsSection,
    DeviceKeysSection,
    SignInsSection,
    DiagnosticsSection,
    ExternalSourceSection,
    LanguageSection,
    LibrarySection,
    LibrariesSection,
    ExternalInfoSection,
    LibraryUsersSection,
    LinkedServersSection,
    PlaybackSection,
    ProfilesSection,
    ServerLinkSection,
    ServicesSection,
    StorageSection,
    UpdatesSection,
  },
  // Composition API escape hatch just for useIsMobileWeb(), as in App.vue.
  setup() {
    return { isMobileWeb: useIsMobileWeb() }
  },
  data() {
    return {
      tab: initialTab(this.$route?.params.tab),
      wide: false,
      /** Whether Back can return to the list, or this page was a link's. */
      openedFromList: false,
      resizeObserver: null as ResizeObserver | null,
    }
  },
  computed: {
    tabs(): (typeof TABS)[number][] {
      return TABS.filter((entry) => entry.value !== 'library' || this.libraryVisible)
    },
    authStore() {
      return useAuthStore()
    },
    tabGroups(): (typeof TABS)[number][][] {
      return TAB_GROUPS.map((group) =>
        this.tabs.filter((entry) => group.includes(entry.value)),
      ).filter((group) => group.length > 0)
    },
    /** The tab a phone has open, or none for the list. A tab this account
     * is not offered shows the list rather than an empty page. */
    phoneTab(): SettingsTab | null {
      const requested = this.$route?.params.tab
      return this.tabs.some((entry) => entry.value === requested)
        ? (requested as SettingsTab)
        : null
    },
    /** The scan is the server admin's (the own library's libraries go with
     * it), more media servers whoever may add one or has some, external
     * sources whoever may set them up. */
    libraryVisible(): boolean {
      const linked = useLinkedServersStore()
      return (
        libraryHasSettings(this.authStore) ||
        linked.allowed === true ||
        linked.servers.length > 0 ||
        useExternalSourceStore().mayConfigure
      )
    },
  },
  watch: {
    // The tab is in the address (/settings/casting), so a link or a help
    // page can open the right one and Back returns to it.
    tab(value: SettingsTab) {
      if (this.$route?.name === 'settings' && this.$route.params.tab !== value) {
        void this.$router.replace({ name: 'settings', params: { tab: value } })
      }
    },
    '$route.params.tab'(value: unknown) {
      if (isTab(value)) this.tab = value
    },
  },
  mounted() {
    const root = (this.$refs.root as { $el: HTMLElement }).$el
    this.resizeObserver = new ResizeObserver(([entry]) => {
      this.wide = entry!.contentRect.width >= WIDE_LAYOUT_MIN_WIDTH
    })
    this.resizeObserver.observe(root)
  },
  beforeUnmount() {
    this.resizeObserver?.disconnect()
  },
  methods: {
    /** Back to the list this page was opened from, or to the list in its
     * place when a link opened it: Back would leave Settings then. */
    backToList(): void {
      if (this.openedFromList) this.$router.back()
      else void this.$router.replace({ name: 'settings' })
    },
  },
}
</script>

<style scoped>
.settings-layout {
  max-width: 640px;
  margin-inline: auto;
}

.settings-back {
  margin-inline-start: -12px;
}

/* The phone's list: rows in the shape of the cast sheet's (a 12px panel,
 * hairlines between rows), the tab's icon in the same small tile. */
.settings-list {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.settings-list__group {
  border: 1px solid var(--beacon-hairline);
  border-radius: 12px;
  background: rgba(255, 255, 255, 0.02);
  overflow: hidden;
}

.settings-list__row {
  display: flex;
  align-items: center;
  gap: 14px;
  min-height: 56px;
  padding: 8px 12px;
  color: inherit;
  text-decoration: none;
}

.settings-list__row + .settings-list__row {
  border-top: 1px solid var(--beacon-hairline);
}

.settings-list__row:active {
  background: rgba(var(--v-theme-on-surface), 0.05);
}

.settings-list__row:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.settings-list__icon {
  box-sizing: content-box;
  padding: 8px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.07);
  color: rgba(var(--v-theme-on-surface), 0.75);
}

.settings-list__label {
  flex: 1 1 auto;
  min-width: 0;
}

.settings-list__chevron {
  color: rgba(var(--v-theme-on-surface), 0.4);
}

.page-title {
  margin-bottom: 16px;
}

.settings-release {
  margin-bottom: 20px;
}

.settings-tabs {
  margin-bottom: 20px;
}

/* Vuetify's tab labels default to a wide-tracked, capitalised treatment
 * that reads as stock Material next to the app's own headings; this is the
 * same label at the app's body weight, so the bar belongs to the page
 * rather than sitting on it. The active indicator stays Vuetify's
 * `primary`, which is the app's amber. */
.settings-tabs :deep(.v-tab) {
  text-transform: none;
  letter-spacing: 0;
  font-weight: 600;
  font-size: 0.95rem;
}

/* The tab bar as a column beside the settings. It stays in view while a
 * long tab (Services, Connections) scrolls, so switching never means scrolling
 * back up first. */
.settings-layout--wide {
  display: grid;
  grid-template-columns: 200px minmax(0, 720px);
  grid-template-areas:
    'title title'
    'release release'
    'nav content';
  column-gap: 40px;
  max-width: 960px;
}

.settings-layout--wide .settings-layout__title {
  grid-area: title;
}

.settings-layout--wide .settings-release {
  grid-area: release;
}

.settings-layout--wide .settings-tabs {
  grid-area: nav;
  align-self: start;
  position: sticky;
  top: 16px;
  margin-bottom: 0;
}

.settings-layout--wide .settings-layout__content {
  grid-area: content;
}

.settings-layout--wide .settings-tabs :deep(.v-tab) {
  border-radius: 8px;
  padding-inline: 14px;
}

.settings-layout--wide .settings-tabs :deep(.v-tab .v-btn__prepend) {
  margin-inline-end: 12px;
}
</style>
