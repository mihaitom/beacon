<template>
  <section v-if="signIns.length" class="settings-section">
    <h2 class="section-title">{{ $t('settings.ownLibrary.signInsTitle') }}</h2>
    <div class="beacon-panel beacon-panel--flush sign-ins">
      <p class="setting__description sign-ins__intro">
        {{ $t('settings.ownLibrary.signInsWhat') }}
      </p>
      <ul class="sign-ins__list">
        <li v-for="entry in shown" :key="entry.id" class="sign-ins__row">
          <span class="sign-ins__art" :class="{ 'sign-ins__art--current': entry.current }">
            <v-icon icon="mdi-monitor-cellphone" size="22" />
          </span>
          <div class="sign-ins__text">
            <span class="sign-ins__name">{{ entry.name }}</span>
            <span class="sign-ins__status">
              <span
                class="status-dot"
                :class="entry.current ? 'status-dot--ok' : 'sign-ins__dot--idle'"
              />
              <span class="setting__hint setting__hint--inline">{{ statusOf(entry) }}</span>
            </span>
          </div>
          <!-- This one's own ends with Log out in the account above, which
             - also clears what this device keeps. -->
          <v-btn
            v-if="!entry.current"
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-logout"
            :disabled="busy"
            class="sign-ins__sign-out"
            @click="signOut(entry)"
          >
            {{ $t('settings.ownLibrary.signOut') }}
          </v-btn>
        </li>
      </ul>
      <div v-if="collapsible" class="sign-ins__more">
        <v-btn
          variant="text"
          size="small"
          :append-icon="expanded ? 'mdi-chevron-up' : 'mdi-chevron-down'"
          :aria-expanded="expanded"
          @click="expanded = !expanded"
        >
          {{
            expanded
              ? $t('library.showLess')
              : $t('settings.ownLibrary.signInsMore', { count: $n(signIns.length - SHOWN) })
          }}
        </v-btn>
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { timeAgo } from '@/services/relativeTime'
import {
  listAppPasswords,
  revokeAppPassword,
  type AppPassword,
} from '@/services/connect/ownLibrary'

// Folded away only past one more than this: a button for a single row
// would take the room of that row.
const SHOWN = 4

function lastUsedAt(entry: AppPassword): number {
  return entry.lastUsed ? Date.parse(entry.lastUsed) : 0
}

/**
 * Every browser and app signed in to Beacon with this account. Each holds
 * a password of its own (the library's list, kind sign_in), so signing one
 * out here cuts it off without changing the account password.
 */
export default {
  name: 'SignInsSection',
  data() {
    return {
      passwords: [] as AppPassword[],
      busy: false,
      expanded: false,
      SHOWN,
    }
  },
  computed: {
    signIns(): AppPassword[] {
      // This one first: it is the one that cannot be signed out here. Then
      // the most recent, so the folded-away ones are the forgotten ones.
      return this.passwords
        .filter((p) => p.kind === 'sign_in')
        .sort((a, b) => Number(b.current) - Number(a.current) || lastUsedAt(b) - lastUsedAt(a))
    },
    collapsible(): boolean {
      return this.signIns.length > SHOWN + 1
    },
    shown(): AppPassword[] {
      return this.collapsible && !this.expanded ? this.signIns.slice(0, SHOWN) : this.signIns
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
        console.error('[settings] Failed to list the sign-ins:', error)
      }
    },
    statusOf(entry: AppPassword): string {
      if (entry.current) return this.$t('settings.ownLibrary.current')
      if (!entry.lastUsed) return this.$t('settings.ownLibrary.neverUsed')
      const ago = timeAgo(Date.parse(entry.lastUsed), Date.now(), this.$i18n.locale)
      return this.$t('settings.ownLibrary.lastUsed', { ago })
    },
    async signOut(entry: AppPassword) {
      this.busy = true
      try {
        await revokeAppPassword(entry.id)
        this.passwords = this.passwords.filter((other) => other.id !== entry.id)
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.ownLibrary.signInsTitle'),
          message: this.$t('settings.ownLibrary.failed'),
        })
        console.error('[settings] Signing out a sign-in failed:', error)
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
/* The rows of the Connections tab's lists, so a sign-in reads like the apps
 * there. */
.sign-ins {
  container-type: inline-size;
}

.sign-ins__intro.setting__description {
  margin: 0;
  padding: 18px 20px;
}

.sign-ins__list {
  margin: 0;
  padding: 0;
  list-style: none;
  border-top: 1px solid var(--beacon-hairline);
}

.sign-ins__row {
  display: grid;
  grid-template-columns: 48px minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px 14px;
  padding: 14px 20px;
}

.sign-ins__row + .sign-ins__row {
  border-top: 1px solid var(--beacon-hairline);
}

.sign-ins__art {
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  border-radius: 12px;
  border: 1px solid var(--beacon-hairline);
  background: rgba(var(--v-theme-on-surface), 0.04);
  color: rgba(var(--v-theme-on-surface), 0.85);
}

.sign-ins__art--current {
  border-color: rgba(var(--v-theme-success), 0.45);
  box-shadow: 0 0 18px rgba(var(--v-theme-success), 0.18);
}

.sign-ins__text {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.sign-ins__name {
  overflow: hidden;
  font-size: 1rem;
  font-weight: 600;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.sign-ins__status {
  display: flex;
  align-items: center;
  gap: 6px;
}

.sign-ins__more {
  display: flex;
  justify-content: center;
  padding: 6px 20px 10px;
  border-top: 1px solid var(--beacon-hairline);
}

.sign-ins__dot--idle {
  background: rgba(var(--v-theme-on-surface), 0.3);
}

/* A phone: the button would leave the name a few letters. */
@container (max-width: 440px) {
  .sign-ins__row {
    grid-template-columns: 48px minmax(0, 1fr);
  }

  .sign-ins__sign-out {
    grid-column: 2;
    justify-self: end;
  }
}
</style>
