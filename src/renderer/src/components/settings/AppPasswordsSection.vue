<template>
  <section class="settings-section">
    <h2 class="section-title">{{ $t('settings.ownLibrary.passwordsTitle') }}</h2>
    <div class="beacon-panel beacon-panel--flush app-passwords">
      <div class="app-passwords__head">
        <span class="app-passwords__badge" aria-hidden="true">
          <v-icon icon="mdi-music-box-multiple-outline" size="22" />
        </span>
        <p class="setting__description app-passwords__intro">
          {{ $t('settings.ownLibrary.passwordsWhat') }}
        </p>
        <v-btn
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-plus"
          class="app-passwords__add"
          @click="adding = true"
        >
          {{ $t('settings.ownLibrary.passwordsAdd') }}
        </v-btn>
      </div>

      <ul v-if="apps.length" class="app-passwords__list">
        <li v-for="entry in apps" :key="entry.id" class="app-passwords__row">
          <span class="app-passwords__art">
            <v-icon icon="mdi-application-outline" size="22" />
          </span>
          <div class="app-passwords__text">
            <span class="app-passwords__name">{{ entry.name }}</span>
            <span class="setting__hint setting__hint--inline">{{ statusOf(entry) }}</span>
          </div>
          <!-- What the library sends an app that asks for no format itself. -->
          <v-select
            :model-value="streamKey(entry)"
            :items="streamChoices(entry)"
            :label="$t('settings.ownLibrary.streamLabel')"
            :disabled="busy"
            variant="solo-filled"
            density="compact"
            hide-details
            class="app-passwords__stream"
            @update:model-value="setStream(entry, $event)"
          />
          <v-btn
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-key-remove"
            :disabled="busy"
            class="app-passwords__revoke"
            @click="revoke(entry)"
          >
            {{ $t('settings.ownLibrary.revoke') }}
          </v-btn>
        </li>
      </ul>
      <p v-else class="app-passwords__empty">
        <v-icon icon="mdi-music-off" size="18" />
        <span class="setting__hint setting__hint--inline">{{
          $t('settings.ownLibrary.passwordsEmpty')
        }}</span>
      </p>
    </div>
    <app-password-dialog v-model="adding" @created="onCreated" />
  </section>
</template>

<script lang="ts">
import AppPasswordDialog from '@/components/settings/AppPasswordDialog.vue'
import { timeAgo } from '@/services/relativeTime'
import {
  listAppPasswords,
  revokeAppPassword,
  setAppStream,
  type AppPassword,
  type StreamFormat,
} from '@/services/connect/ownLibrary'

/** The usual choices; one set through the API alone is added to them. */
const STREAM_PRESETS: [StreamFormat, number][] = [
  ['', 0],
  ['opus', 160],
  ['opus', 128],
  ['opus', 96],
  ['opus', 64],
  ['mp3', 320],
  ['mp3', 192],
  ['mp3', 128],
  ['aac', 256],
  ['aac', 128],
  ['flac', 0],
]

/**
 * Music apps reach the own library over Subsonic with a password of their
 * own, made here, so a lost phone can be cut off without changing the
 * account password. The same list holds Beacon's sign-ins (SignInsSection)
 * and the passwords of paired desktops, which go with their device key.
 */
export default {
  name: 'AppPasswordsSection',
  components: { AppPasswordDialog },
  data() {
    return {
      passwords: [] as AppPassword[],
      adding: false,
      busy: false,
    }
  },
  computed: {
    apps(): AppPassword[] {
      return this.passwords.filter((p) => p.kind === 'app' && !p.forBeacon)
    },
  },
  created() {
    void this.load()
  },
  methods: {
    async load() {
      try {
        this.passwords = await listAppPasswords()
      } catch (error) {
        console.error('[settings] Failed to list the app passwords:', error)
      }
    },
    statusOf(entry: AppPassword): string {
      if (!entry.lastUsed) return this.$t('settings.ownLibrary.neverUsed')
      const ago = timeAgo(Date.parse(entry.lastUsed), Date.now(), this.$i18n.locale)
      return this.$t('settings.ownLibrary.lastUsed', { ago })
    },
    streamKey(entry: { streamFormat: StreamFormat; streamMaxBitRate: number }): string {
      return `${entry.streamFormat}:${entry.streamMaxBitRate}`
    },
    streamChoices(entry: AppPassword): { title: string; value: string }[] {
      const choices = STREAM_PRESETS.map(([format, kbps]) => ({ format, kbps }))
      const own = { format: entry.streamFormat, kbps: entry.streamMaxBitRate }
      if (!choices.some((c) => c.format === own.format && c.kbps === own.kbps)) choices.push(own)
      return choices.map(({ format, kbps }) => ({
        title: this.streamTitle(format, kbps),
        value: this.streamKey({ streamFormat: format, streamMaxBitRate: kbps }),
      }))
    },
    streamTitle(format: StreamFormat, kbps: number): string {
      if (format === 'flac') return this.$t('settings.ownLibrary.streamLossless')
      if (!format) {
        return kbps
          ? this.$t('settings.ownLibrary.streamOriginalUpTo', { kbps })
          : this.$t('settings.ownLibrary.streamOriginal')
      }
      const name = format === 'opus' ? 'Opus' : format.toUpperCase()
      return kbps ? this.$t('settings.ownLibrary.streamKbps', { format: name, kbps }) : name
    },
    async setStream(entry: AppPassword, key: string) {
      const [format, kbps] = key.split(':') as [StreamFormat, string]
      this.busy = true
      try {
        await setAppStream(entry.id, format, Number(kbps))
        entry.streamFormat = format
        entry.streamMaxBitRate = Number(kbps)
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.ownLibrary.passwordsTitle'),
          message: this.$t('settings.ownLibrary.failed'),
        })
        console.error('[settings] Setting what an app is sent failed:', error)
      } finally {
        this.busy = false
      }
    },
    onCreated(entry: AppPassword) {
      this.passwords = [entry, ...this.passwords]
    },
    async revoke(entry: AppPassword) {
      this.busy = true
      try {
        await revokeAppPassword(entry.id)
        this.passwords = this.passwords.filter((other) => other.id !== entry.id)
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.ownLibrary.passwordsTitle'),
          message: this.$t('settings.ownLibrary.failed'),
        })
        console.error('[settings] Revoking an app password failed:', error)
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
/* The shape of DeviceKeysSection, the section beside it on the tab: both
 * list what may reach this server, so they read as one family. */
.app-passwords {
  container-type: inline-size;
}

.app-passwords__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 18px 20px;
}

.app-passwords__badge,
.app-passwords__art {
  flex: none;
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  border-radius: 12px;
  border: 1px solid var(--beacon-hairline);
  background: rgba(var(--v-theme-on-surface), 0.04);
  color: rgba(var(--v-theme-on-surface), 0.85);
}

.app-passwords__badge {
  color: rgb(var(--v-theme-primary));
}

.app-passwords__intro.setting__description {
  flex: 1 1 260px;
  margin-bottom: 0;
}

.app-passwords__list {
  margin: 0;
  padding: 0;
  list-style: none;
  border-top: 1px solid var(--beacon-hairline);
}

.app-passwords__row {
  display: grid;
  grid-template-columns: 48px minmax(0, 1fr) 240px auto;
  grid-template-areas: 'art text stream revoke';
  align-items: center;
  gap: 10px 14px;
  padding: 14px 20px;
}

.app-passwords__row + .app-passwords__row {
  border-top: 1px solid var(--beacon-hairline);
}

.app-passwords__art {
  grid-area: art;
}

.app-passwords__text {
  grid-area: text;
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.app-passwords__name {
  overflow: hidden;
  font-size: 1rem;
  font-weight: 600;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.app-passwords__stream {
  grid-area: stream;
}

.app-passwords__revoke {
  grid-area: revoke;
}

.app-passwords__empty {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0;
  padding: 16px 20px;
  border-top: 1px solid var(--beacon-hairline);
  color: rgba(var(--v-theme-on-surface), 0.45);
}

/* The select beside the name would leave the name a few letters. */
@container (max-width: 620px) {
  .app-passwords__row {
    grid-template-columns: 48px minmax(0, 1fr) auto;
    grid-template-areas:
      'art text revoke'
      '. stream stream';
  }

  .app-passwords__stream {
    max-width: 280px;
  }
}

/* A phone: the button would too. */
@container (max-width: 440px) {
  .app-passwords__add {
    width: 100%;
  }

  .app-passwords__row {
    grid-template-columns: 48px minmax(0, 1fr);
    grid-template-areas:
      'art text'
      '. stream'
      '. revoke';
  }

  .app-passwords__revoke {
    justify-self: end;
  }
}
</style>
