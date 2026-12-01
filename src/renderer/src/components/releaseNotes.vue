<template>
  <v-dialog v-model="visible" max-width="920" scrollable>
    <v-card class="release-dialog beacon-dialog">
      <div class="release-hero">
        <div class="release-hero__icon-wrap">
          <v-icon :class="['release-icon', { spin: iconAnimation }]">
            mdi-star-circle-outline
          </v-icon>
        </div>
        <div class="release-hero__text">
          <div class="release-kicker">{{ $t('releaseNotes.title') }}</div>
          <h2>{{ $t('releaseNotes.heading') }}</h2>
          <p>{{ $t('releaseNotes.subheading') }}</p>
          <!-- The changelog is written in English only, like the help pages. -->
          <p v-if="$i18n.locale !== 'en'" class="text-body-small text-medium-emphasis">
            {{ $t('releaseNotes.englishOnly') }}
          </p>
        </div>
      </div>

      <v-divider />

      <v-card-text class="release-body">
        <div class="release-toolbar">
          <v-select
            v-model="selectedVersion"
            :items="versionOptions"
            item-title="title"
            item-value="value"
            :label="$t('releaseNotes.version')"
            variant="solo-filled"
            density="comfortable"
            hide-details
            class="version-select"
          >
          </v-select>
          <v-chip color="primary" variant="flat">{{
            $t('releaseNotes.current', { version: appVersion })
          }}</v-chip>
        </div>

        <section v-if="contributors.length" class="contributors">
          <div class="eyebrow-label">{{ $t('releaseNotes.thanks') }}</div>
          <div class="contributors__list">
            <a
              v-for="login in contributors"
              :key="login"
              class="contributor"
              :href="`https://github.com/${login}`"
              target="_blank"
              rel="noopener noreferrer"
            >
              <span class="contributor__avatar">
                <img
                  v-if="!failedAvatars.includes(login)"
                  :src="`https://github.com/${login}.png?size=64`"
                  alt=""
                  loading="lazy"
                  @error="failedAvatars.push(login)"
                />
                <template v-else>{{ login.charAt(0).toUpperCase() }}</template>
              </span>
              <span class="text-body-small">@{{ login }}</span>
            </a>
          </div>
        </section>

        <template v-if="showingUpcoming">
          <v-alert type="info" variant="tonal" density="compact" class="upcoming-note">
            {{ $t('releaseNotes.upcomingNote') }}
          </v-alert>
          <!-- eslint-disable-next-line vue/no-v-html -- the repo's own CHANGELOG.md from GitHub, through markdown-it with html: false -->
          <div class="changelog-content beacon-markdown" v-html="upcomingHtml"></div>
        </template>
        <template v-else-if="showingThisBuild">
          <v-alert type="info" variant="tonal" density="compact" class="upcoming-note">
            {{ $t('releaseNotes.thisBuildNote') }}
          </v-alert>
          <!-- eslint-disable-next-line vue/no-v-html -- our own CHANGELOG.md, bundled at build time, never user input -->
          <div class="changelog-content beacon-markdown" v-html="thisBuildHtml"></div>
        </template>

        <!-- eslint-disable-next-line vue/no-v-html -- selectedHtml is our own CHANGELOG.md, rendered at build time, never user input -->
        <div
          v-else-if="selectedHtml"
          class="changelog-content beacon-markdown"
          v-html="selectedHtml"
        ></div>

        <div v-else class="empty-state">{{ $t('releaseNotes.empty') }}</div>
      </v-card-text>
      <v-card-actions class="release-actions">
        <v-spacer />
        <v-btn variant="text" @click="closeDialog">{{ $t('common.close') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import { defineComponent } from 'vue'
import MarkdownIt from 'markdown-it'
import { emitter } from '@/emitter'
import { useAuthStore } from '@/stores/auth'
import { accountScopedKey } from '@/services/accountKey'
import { fetchAccountSettings, pushAccountSettings } from '@/services/connect/accountSettings'
import changelogRaw from '../../../../CHANGELOG.md?raw'
import packageJson from '../../../../package.json'
import { isPrerelease } from '@/services/updateCheck'
import {
  creditedLogins,
  fetchUpcoming,
  hasEntries,
  parseChangelog,
  unreleasedSection,
  type ChangelogEntry,
  type UpcomingChanges,
} from '@/services/changelog'

const md = new MarkdownIt({ html: false, linkify: true })

// Every link opens in a window of its own. Followed in place, a link takes
// the app itself off to the page; Electron hands a new window to the system
// browser instead (src/main/index.ts's setWindowOpenHandler).
md.renderer.rules.link_open = (tokens, idx, options, _env, self) => {
  tokens[idx]!.attrSet('target', '_blank')
  tokens[idx]!.attrSet('rel', 'noopener noreferrer')
  return self.renderToken(tokens, idx, options)
}

/** A version's notes as HTML. */
export function renderNotes(markdown: string): string {
  return md.render(markdown)
}

// beacon. prefix added when this became account-scoped (see storageKey()
// below) — matches every other settings key's convention. A returning user
// sees the "what's new" dialog once more after this change, since the old
// un-prefixed key isn't picked up by accountScopedKey()'s migration; a
// one-time, low-stakes cost for the consistency.
const STORAGE_PREFIX = 'beacon.releaseNotesSeen'

type VersionOption = {
  title: string
  value: string
}

/** The version picker's entry for what is still on its way. */
const UPCOMING = 'upcoming'
/** A development build's entry for what it carries beyond the last
 * release: the `[Unreleased]` section it was built with. */
const THIS_BUILD = 'this-build'

/** What a development build has that the last release does not; empty for
 * a release build, whose `[Unreleased]` is not in it. */
function thisBuildNotes(): string {
  if (!isPrerelease(packageJson.version)) return ''
  const notes = unreleasedSection(changelogRaw)
  return hasEntries(notes) ? notes : ''
}

/** The entry the dialog opens on: this build's own notes. */
function ownVersionOption(entries: ChangelogEntry[]): string {
  if (thisBuildNotes()) return THIS_BUILD
  return (
    entries.find((entry) => entry.version === packageJson.version)?.version ??
    entries[0]?.version ??
    packageJson.version
  )
}

export default defineComponent({
  name: 'ReleaseNotes',
  data() {
    const entries = parseChangelog(changelogRaw)
    return {
      visible: false,
      appVersion: packageJson.version,
      selectedVersion: ownVersionOption(entries),
      thisBuild: thisBuildNotes(),
      changelogEntries: entries,
      upcoming: null as UpcomingChanges | null,
      // Asked for once per run of the app, on the first open - see
      // fetchUpcoming(). Nothing is shown for it while it is on its way or
      // if it failed: the picker simply has no extra entries.
      upcomingRequested: false,
      iconAnimation: false,
      // Offline, or a login GitHub no longer knows: those show an initial.
      failedAvatars: [] as string[],
      listener: null as ((payload?: { version?: string }) => void) | null,
    }
  },
  computed: {
    /** Releases published since this version, fetched from GitHub - each
     * its own entry, marked as not yet installed. */
    newerEntries(): ChangelogEntry[] {
      return this.upcoming?.newer ?? []
    },
    /** Newest first: what is in development (only when there is any), the
     * releases newer than this one, then the bundled changelog. */
    versionOptions(): VersionOption[] {
      return [
        ...(this.upcoming?.unreleased
          ? [{ title: this.$t('releaseNotes.upcoming'), value: UPCOMING }]
          : []),
        ...this.newerEntries.map((entry) => ({
          title: `v${entry.version} - ${entry.date} · ${this.$t('releaseNotes.notInstalled')}`,
          value: entry.version,
        })),
        ...(this.thisBuild
          ? [{ title: this.$t('releaseNotes.thisBuild'), value: THIS_BUILD }]
          : []),
        ...this.changelogEntries.map((entry) => ({
          title: `v${entry.version} - ${entry.date}`,
          value: entry.version,
        })),
      ]
    },
    showingUpcoming(): boolean {
      return this.selectedVersion === UPCOMING
    },
    showingThisBuild(): boolean {
      return this.selectedVersion === THIS_BUILD
    },
    thisBuildHtml(): string {
      return this.thisBuild ? renderNotes(this.thisBuild) : ''
    },
    upcomingHtml(): string {
      return this.upcoming?.unreleased ? renderNotes(this.upcoming.unreleased) : ''
    },
    selectedEntry(): ChangelogEntry | null {
      return (
        this.newerEntries.find((entry) => entry.version === this.selectedVersion) ??
        this.changelogEntries.find((entry) => entry.version === this.selectedVersion) ??
        null
      )
    },
    /** Everyone the shown version credits, from its own changelog text. */
    contributors(): string[] {
      if (this.showingUpcoming) return creditedLogins(this.upcoming?.unreleased ?? '')
      if (this.showingThisBuild) return creditedLogins(this.thisBuild)
      return creditedLogins(this.selectedEntry?.body ?? '')
    },
    selectedHtml(): string {
      return this.selectedEntry ? renderNotes(this.selectedEntry.body) : ''
    },
    storageKey(): string {
      return accountScopedKey(`${STORAGE_PREFIX}:${this.appVersion}`)
    },
    authStore() {
      return useAuthStore()
    },
  },
  watch: {
    // Auto-open only once logged in — this used to fire unconditionally on
    // mount (App.vue mounts this globally regardless of route), popping up
    // right on top of the login screen before anyone had even signed in.
    // immediate: true here is safe (unlike App.vue's own authenticated
    // watcher, which deliberately omits it to avoid racing the router
    // guard's restore() with a forced /login redirect) — this only ever
    // *shows* a dialog, never navigates, so there's nothing to race.
    // showAutoIfNeeded() is itself idempotent (see its own comment), so
    // this firing again on a later real login after a logout is harmless.
    'authStore.authenticated': {
      immediate: true,
      handler(authenticated: boolean) {
        if (authenticated) this.showAutoIfNeeded()
      },
    },
  },
  mounted() {
    this.listener = (payload) => void this.openDialog(payload?.version)
    emitter.on('openReleaseNotes', this.listener)
    setTimeout(() => {
      this.iconAnimation = true
    }, 50)
  },
  beforeUnmount() {
    if (this.listener) {
      emitter.off('openReleaseNotes', this.listener)
    }
  },
  methods: {
    /** The server's record of what this account has seen wins; the local key
     * is the fallback for when the account settings cannot be read. A local
     * record the server does not have yet (first run after this change) is
     * pushed up, so existing users are not shown the dialog again. */
    async showAutoIfNeeded() {
      const seenLocally = window.localStorage.getItem(this.storageKey) === this.appVersion
      let seenRemotely = false
      let fetched = false
      try {
        const settings = await fetchAccountSettings()
        seenRemotely = settings.releaseNotesSeen === this.appVersion
        fetched = true
      } catch (error) {
        console.error('[release-notes] Failed to load the seen version:', error)
      }
      // A logout while the settings were on their way would otherwise open
      // the dialog over the login page.
      if (!this.authStore.authenticated) return
      if (seenLocally && fetched && !seenRemotely) {
        this.pushSeen()
      }
      if (!seenLocally && !seenRemotely) {
        void this.openDialog()
      }
    },
    pushSeen() {
      pushAccountSettings({ releaseNotesSeen: this.appVersion }).catch((error) => {
        console.error('[release-notes] Failed to save the seen version:', error)
      })
    },
    async loadUpcoming() {
      if (this.upcomingRequested) return
      this.upcomingRequested = true
      try {
        this.upcoming = await fetchUpcoming(this.appVersion, changelogRaw)
      } catch (error) {
        // Asked again on the next open rather than never this run.
        this.upcomingRequested = false
        console.error('[release-notes] Failed to load the upcoming changes:', error)
      }
    },
    /** `version` is a newer one to show once GitHub has answered: its own
     * notes for a release, what is coming for a development build (which
     * has no section of its own). */
    async openDialog(version?: string) {
      this.selectedVersion = ownVersionOption(this.changelogEntries)
      this.visible = true
      this.markSeen()
      await this.loadUpcoming()
      if (!version || !this.visible) return
      if (this.newerEntries.some((entry) => entry.version === version)) {
        this.selectedVersion = version
      } else if (isPrerelease(version) && this.upcoming?.unreleased) {
        this.selectedVersion = UPCOMING
      }
    },
    closeDialog() {
      this.visible = false
    },
    markSeen() {
      window.localStorage.setItem(this.storageKey, this.appVersion)
      this.pushSeen()
    },
  },
})
</script>

<style scoped>
.release-dialog {
  overflow: hidden;
  color: rgb(var(--v-theme-on-surface));
}

.release-hero {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 1.25rem;
  align-items: center;
  padding: 1.5rem 1.5rem 1rem;
}

.release-hero__icon-wrap {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 72px;
  height: 72px;
  border-radius: 16px;
  background: color-mix(in srgb, rgb(var(--v-theme-primary)) 16%, rgb(var(--v-theme-surface)));
  box-shadow: inset 0 0 0 1px color-mix(in srgb, rgb(var(--v-theme-primary)) 18%, transparent);
}

.release-icon {
  color: rgb(var(--v-theme-primary));
  font-size: 3rem;
  transform: rotateY(0deg);
  transition: transform 0.9s cubic-bezier(0.8, -0.4, 0.5, 1);
}

.release-icon.spin {
  transform: rotateY(540deg);
}

.release-kicker {
  text-transform: uppercase;
  letter-spacing: 0.12em;
  font-size: 0.75rem;
  font-weight: 700;
  color: rgb(var(--v-theme-primary));
  margin-bottom: 0.25rem;
}

.release-hero h2 {
  margin: 0;
  font-size: 1.4rem;
}

.release-hero p {
  margin: 0.5rem 0 0;
  color: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 72%, transparent);
}

.release-body {
  padding: 1.25rem 1.5rem 1rem;
}

.release-toolbar {
  display: flex;
  gap: 0.75rem;
  align-items: center;
  flex-wrap: wrap;
  margin-bottom: 1rem;
}

.version-select {
  max-width: 260px;
  min-width: 220px;
}

/* Lists, links, code and the rest come from base.css's .beacon-markdown;
 * only the changelog's own section headings (Added, Fixed, ...) are drawn
 * as pills here. selectedHtml comes in via v-html and never gets Vue's
 * scope id, hence :deep(). */
.changelog-content :deep(h3) {
  margin: 1.25rem 0 0.5rem;
  padding: 0.5rem 0.9rem;
  border-radius: 12px;
  font-weight: 700;
  font-size: 1rem;
  background: color-mix(in srgb, rgb(var(--v-theme-surface)) 82%, rgb(var(--v-theme-primary)) 18%);
  box-shadow: inset 0 0 0 1px color-mix(in srgb, rgb(var(--v-theme-primary)) 12%, transparent);
}

.changelog-content :deep(h3:first-child) {
  margin-top: 0;
}

.contributors {
  display: grid;
  gap: 0.5rem;
  margin-bottom: 1rem;
}

.contributors__list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.contributor {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
  padding: 3px 12px 3px 3px;
  border-radius: 999px;
  color: inherit;
  text-decoration: none;
  background: color-mix(in srgb, rgb(var(--v-theme-primary)) 10%, transparent);
  transition: background 0.15s ease;
}

.contributor:hover,
.contributor:focus-visible {
  background: color-mix(in srgb, rgb(var(--v-theme-primary)) 20%, transparent);
}

.contributor__avatar {
  display: grid;
  place-items: center;
  width: 26px;
  height: 26px;
  overflow: hidden;
  border-radius: 50%;
  font-size: 0.75rem;
  font-weight: 700;
  color: rgb(var(--v-theme-on-primary));
  background: rgb(var(--v-theme-primary));
}

.contributor__avatar img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.upcoming-note {
  margin-bottom: 1rem;
}

.empty-state {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 1rem 0;
  color: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 60%, transparent);
}

.release-actions {
  padding: 0.75rem 1rem 1rem;
}

@media (max-width: 600px) {
  .release-hero {
    grid-template-columns: auto 1fr;
    gap: 0.75rem;
    padding: 1rem 1rem 0.75rem;
  }

  .release-hero__icon-wrap {
    width: 44px;
    height: 44px;
    border-radius: 14px;
  }

  .release-icon {
    font-size: 1.8rem;
  }

  .release-kicker {
    font-size: 0.65rem;
  }

  .release-hero h2 {
    font-size: 1.05rem;
  }

  .release-hero p {
    font-size: 0.8rem;
    margin-top: 0.25rem;
  }

  .release-body {
    padding: 0.85rem 1rem 0.5rem;
  }

  /* Select-then-chip used to just wrap onto a second line at this width,
   * leaving an odd half-empty row — a clean vertical stack reads better
   * than letting flex-wrap decide where the break falls. */
  .release-toolbar {
    flex-direction: column;
    align-items: stretch;
    gap: 0.5rem;
    margin-bottom: 0.75rem;
  }

  .version-select {
    max-width: 100%;
    min-width: 0;
    width: 100%;
  }

  .release-actions {
    padding: 0.5rem 0.75rem 0.75rem;
  }
}
</style>
