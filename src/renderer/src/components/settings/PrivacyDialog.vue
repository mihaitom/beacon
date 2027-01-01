<template>
  <v-dialog :model-value="modelValue" max-width="720" scrollable @update:model-value="close">
    <v-card class="privacy-card beacon-dialog">
      <v-card-title class="privacy-title">
        <span>{{ $t('privacy.title') }}</span>
        <v-btn
          icon="mdi-close"
          variant="text"
          density="comfortable"
          :title="$t('common.close')"
          @click="close(false)"
        />
      </v-card-title>

      <v-card-text>
        <p class="privacy-intro text-body-medium">{{ $t('privacy.intro') }}</p>

        <section v-for="group in groups" :key="group.key" class="privacy-group">
          <h3 class="privacy-group__title">{{ $t(`privacy.${group.key}Title`) }}</h3>
          <!-- Set off as its own block, because it is a rule about every
             - entry below it and not a line belonging to the first one —
             - which is exactly how it read when it was just another
             - paragraph in the same column. -->
          <p class="privacy-group__rule text-body-small">
            {{ $t(`privacy.${group.key}Hint`) }}
          </p>

          <article v-for="service in group.services" :key="service.key" class="privacy-service">
            <div class="privacy-service__head">
              <span class="privacy-service__name">{{
                $t(`privacy.services.${service.key}.name`)
              }}</span>
              <a
                :href="service.url"
                target="_blank"
                rel="noopener noreferrer"
                class="privacy-service__host"
                >{{ service.host }}</a
              >
              <!-- Only on the ones a setting actually governs, and it names
                 - that setting: "you can turn this off somewhere" is not
                 - worth saying without saying where. -->
              <v-chip v-if="service.optOut" size="x-small" variant="tonal" color="primary">
                {{ $t(`privacy.optOut.${service.optOut}`) }}
              </v-chip>
              <v-chip v-if="service.disabled" size="x-small" variant="tonal">
                {{ $t('privacy.disabled') }}
              </v-chip>
            </div>
            <p class="privacy-service__purpose text-body-small">
              {{ $t(`privacy.services.${service.key}.purpose`) }}
            </p>
            <p class="privacy-service__sent text-body-small">
              <span class="privacy-service__sent-label">{{ $t('privacy.sends') }}</span>
              {{ $t(`privacy.services.${service.key}.sends`) }}
            </p>
          </article>
        </section>

        <!-- The split above means two different things depending on how
           - Beacon is being run, and only one of them is a real separation
           - of addresses — worth saying plainly rather than letting the
           - desktop app read as more separated than it is. -->
        <section class="privacy-builds">
          <h3 class="privacy-group__title">{{ $t('privacy.buildsTitle') }}</h3>
          <p class="privacy-group__rule text-body-small">{{ $t('privacy.builds') }}</p>
        </section>

        <p class="privacy-footnote text-body-small text-medium-emphasis">
          {{ $t('privacy.ownServer') }}
        </p>
      </v-card-text>

      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="close(false)">{{ $t('common.close') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import { GITHUB_URL } from '@/services/project'

// What Beacon says out loud about the connections it makes to services
// that are not yours. Deliberately not called a privacy policy: that is a
// legal document making commitments on someone's behalf, and this is a
// factual list of who gets contacted and what is in the request.
//
// The list is data, not markup, so adding a service is one entry here plus
// its three strings — and so that this file stays something anyone can
// check against the code. Each entry names the host it actually talks to,
// which is what makes it checkable at all.
//
// Split by *who* opens the connection, because that is the part with a
// real consequence: what your Beacon server fetches on your behalf never
// shows the far end your own address, and what your device fetches does.
const SERVICES = {
  fromDevice: [
    {
      key: 'updateCheck',
      host: 'api.github.com',
      url: `${GITHUB_URL}/releases`,
    },
    {
      key: 'changelog',
      host: 'raw.githubusercontent.com',
      url: `${GITHUB_URL}/blob/development/CHANGELOG.md`,
    },
    {
      key: 'contributorAvatars',
      // github.com/<login>.png answers with a redirect to the picture itself.
      host: 'github.com, avatars.githubusercontent.com',
      url: `${GITHUB_URL}/graphs/contributors`,
    },
    { key: 'radioStream', host: '', url: '' },
  ],
  viaServer: [
    {
      key: 'radioBrowser',
      host: 'api.radio-browser.info',
      url: 'https://www.radio-browser.info/',
    },
    { key: 'stationSite', host: '', url: '' },
    // Your own instance at the address entered, and only once one is:
    // no host to name, and not setting it up is the opt-out.
    { key: 'audiomuse', host: '', url: 'https://github.com/NeptuneHub/AudioMuse-AI' },
    { key: 'lrclib', host: 'lrclib.net', url: 'https://lrclib.net/', optOut: 'lyrics' },
    { key: 'lrcred', host: 'lrc.red', url: 'https://lrc.red/', optOut: 'lyrics' },
    { key: 'netease', host: 'music.163.com', url: 'https://music.163.com/', optOut: 'lyrics' },
    { key: 'lastwave', host: 'clashgram.org', url: 'https://clashgram.org/', optOut: 'lyrics' },
    // Still in connect's code, so still listed - but switched off there
    // (connect/lyrics/__init__.py's DISABLED_SOURCES), and the dialog says
    // so rather than claiming a connection that is never made.
    {
      key: 'simpmusic',
      host: 'api-lyrics.simpmusic.org',
      url: 'https://simpmusic.org/',
      disabled: true,
    },
    {
      key: 'musicbrainz',
      host: 'musicbrainz.org',
      url: 'https://musicbrainz.org/',
      // Partial, not full: the toggle stops Home's shelves, but an artist
      // page still looks its own artist up either way (see
      // ArtistDetailView.vue's own comment on why that is deliberate). A
      // plain "can be switched off" chip beside a purpose line saying
      // "whether or not recommendations are on" contradicted itself.
      optOut: 'recommendationsPartial',
    },
    {
      key: 'listenbrainz',
      host: 'labs.api.listenbrainz.org',
      url: 'https://listenbrainz.org/',
      optOut: 'recommendations',
    },
    // Only when an administrator has songs recognised, which needs an account
    // there linked first: not linking one is the opt-out.
    { key: 'acoustid', host: 'api.acoustid.org', url: 'https://acoustid.org/' },
    {
      key: 'coverartarchive',
      host: 'coverartarchive.org',
      url: 'https://coverartarchive.org/',
    },
    // Only for the artist page that is open (and Now Playing), and
    // switchable off under Library.
    {
      key: 'fanart',
      host: 'webservice.fanart.tv',
      url: 'https://fanart.tv/',
      optOut: 'fanart',
    },
    {
      key: 'deezer',
      host: 'api.deezer.com',
      url: 'https://www.deezer.com/',
      // Same partial gating as MusicBrainz above.
      optOut: 'recommendationsPartial',
    },
    // The builder's charts, and previews once Deezer has none.
    {
      key: 'itunes',
      host: 'rss.marketingtools.apple.com, itunes.apple.com',
      url: 'https://www.apple.com/itunes/',
    },
    // Only for a photo neither Deezer nor Fanart.tv has, and off with the
    // latter.
    {
      key: 'commons',
      host: 'www.wikidata.org, commons.wikimedia.org, upload.wikimedia.org, thumb.wikimedia.org',
      url: 'https://commons.wikimedia.org/',
      optOut: 'fanart',
    },
    // Both only ever for the artist page that is open, like the links
    // above, so neither carries a chip.
    { key: 'wikidata', host: 'www.wikidata.org', url: 'https://www.wikidata.org/' },
    { key: 'wikipedia', host: 'wikipedia.org', url: 'https://www.wikipedia.org/' },
    { key: 'plexAuth', host: 'plex.tv', url: 'https://www.plex.tv/' },
    // Beacon's own library asks these for other apps as much as for Beacon,
    // so they are listed apart from Beacon's own Deezer, ListenBrainz, Fanart.tv and Wikimedia.
    {
      key: 'libraryExternal',
      host: 'api.deezer.com, dzcdn.net, labs.api.listenbrainz.org, webservice.fanart.tv, assets.fanart.tv, www.wikidata.org, commons.wikimedia.org, upload.wikimedia.org, thumb.wikimedia.org, musicbrainz.org',
      url: 'https://www.deezer.com/',
      optOut: 'libraryExternal',
    },
    // Only once an account adds a service: not adding one is the opt-out.
    { key: 'libraryScrobbling', host: 'api.listenbrainz.org', url: 'https://listenbrainz.org/' },
    // Only when someone presses "Test setup" for an online party, so no
    // chip either: not pressing it is the opt-out.
    { key: 'publicDns', host: 'cloudflare-dns.com', url: 'https://one.one.one.one/' },
  ],
} as const

export default {
  name: 'PrivacyDialog',
  props: {
    modelValue: { type: Boolean, default: false },
  },
  emits: ['update:modelValue'],
  computed: {
    groups() {
      return [
        { key: 'fromDevice', services: SERVICES.fromDevice },
        { key: 'viaServer', services: SERVICES.viaServer },
      ] as {
        key: string
        services: readonly {
          key: string
          host: string
          url: string
          optOut?: string
          disabled?: boolean
        }[]
      }[]
    },
  },
  methods: {
    close(value: boolean) {
      this.$emit('update:modelValue', value)
    },
  },
}
</script>

<style scoped>
/* The height cap and the scrolling inside it are .beacon-dialog's now
 * (assets/base.css) - this sheet is where that rule was worked out, and
 * every other content dialog wears the same one. */

.privacy-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.privacy-intro {
  margin-bottom: 20px;
}

.privacy-group + .privacy-group,
.privacy-group + .privacy-builds {
  margin-top: 24px;
}

/* Same look as a section, but not one: it lists no services, and the two
 * that do are what "split by who opens the connection" counts.
 *
 * Not called .privacy-note, however well that reads: cookie-banner filter
 * lists (uBlock/AdGuard "annoyances") carry a rule for that exact class,
 * because so many sites label their cookie notice with it - and they hide
 * it with !important, which no stylesheet of ours can outrank. Reported
 * live 2026-09-05 from the web build: the section was in the DOM, the
 * dialog scrolled fine, and the browser extension had simply removed it.
 * Invisible in Electron, where no extension runs, which is what made it
 * look like a build difference. Anything named for privacy, consent or
 * cookies is worth checking against those lists before using it. */
.privacy-builds {
  display: block;
}

.privacy-group__title {
  font-size: 0.875rem;
  font-weight: 600;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  opacity: 0.75;
}

/* Indented behind a rule of its own, so it reads as the heading's small
 * print for the whole section rather than as the first entry's own text. */
.privacy-group__rule {
  margin: 8px 0 16px;
  padding: 8px 12px;
  border-inline-start: 2px solid rgb(var(--v-theme-primary));
  border-radius: 0 6px 6px 0;
  background: rgba(var(--v-theme-on-surface), 0.03);
  opacity: 0.85;
}

/* One block per service, separated the same way the settings panels are —
 * a list of hosts needs the rhythm more than most, since every entry looks
 * like the one above it. */
.privacy-service + .privacy-service {
  margin-top: 14px;
  padding-top: 14px;
  border-top: 1px solid var(--beacon-hairline);
}

.privacy-service__head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.privacy-service__name {
  font-weight: 600;
}

.privacy-service__host {
  font-family: monospace;
  font-size: 0.8125rem;
  opacity: 0.7;
  color: inherit;
}

.privacy-service__purpose {
  margin-top: 4px;
}

.privacy-service__sent {
  margin-top: 2px;
}

/* The one part of an entry worth finding at a glance — what actually
 * leaves. */
.privacy-service__sent-label {
  font-weight: 600;
  margin-inline-end: 4px;
}

.privacy-footnote {
  margin-top: 24px;
}
</style>
