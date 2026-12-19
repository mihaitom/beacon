<template>
  <section class="settings-section">
    <h2 class="section-title">{{ $t('settings.ownLibrary.scrobbling.title') }}</h2>
    <div class="beacon-panel beacon-panel--flush scrobbling">
      <div class="scrobbling__head">
        <span class="scrobbling__badge" aria-hidden="true">
          <v-icon icon="mdi-access-point" size="22" />
        </span>
        <p class="setting__description scrobbling__intro">
          {{ $t('settings.ownLibrary.scrobbling.what') }}
        </p>
        <v-btn
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-plus"
          class="scrobbling__add"
          @click="adding = true"
        >
          {{ $t('settings.ownLibrary.scrobbling.add') }}
        </v-btn>
      </div>

      <ul v-if="targets.length" class="scrobbling__list">
        <li v-for="target in targets" :key="target.id" class="scrobbling__row">
          <span class="scrobbling__art" :class="{ 'scrobbling__art--problem': target.problem }">
            <v-icon
              :icon="target.kind === 'listenbrainz' ? 'mdi-brain' : 'mdi-server-network'"
              size="22"
            />
          </span>
          <div class="scrobbling__text">
            <span class="scrobbling__name">{{ nameOf(target) }}</span>
            <span class="setting__hint setting__hint--inline">{{ statusOf(target) }}</span>
            <span v-if="target.problem" class="scrobbling__problem text-body-small">
              {{ problemOf(target) }}
            </span>
          </div>
          <v-btn
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-link-off"
            :disabled="busy"
            class="scrobbling__remove"
            @click="remove(target)"
          >
            {{ $t('settings.ownLibrary.scrobbling.remove') }}
          </v-btn>
        </li>
      </ul>
    </div>
    <scrobble-target-dialog v-model="adding" @saved="onSaved" />
  </section>
</template>

<script lang="ts">
import ScrobbleTargetDialog from '@/components/settings/ScrobbleTargetDialog.vue'
import { timeAgo } from '@/services/relativeTime'
import {
  listScrobbleTargets,
  removeScrobbleTarget,
  type ScrobbleTarget,
} from '@/services/connect/ownLibrary'

const PROBLEM_KEYS: Record<string, string> = {
  token: 'settings.ownLibrary.scrobbling.problemToken',
  not_listenbrainz: 'settings.ownLibrary.scrobbling.problemNotListenbrainz',
  unreachable: 'settings.ownLibrary.scrobbling.problemUnreachable',
  busy: 'settings.ownLibrary.scrobbling.problemBusy',
}

/**
 * Where Beacon's own library scrobbles this account's plays: ListenBrainz,
 * or a service with its API such as Maloja. Every app's plays go, Beacon's
 * and other apps' alike, since all of them reach the library.
 */
export default {
  name: 'ScrobblingSection',
  components: { ScrobbleTargetDialog },
  data() {
    return {
      targets: [] as ScrobbleTarget[],
      adding: false,
      busy: false,
    }
  },
  created() {
    void this.load()
  },
  methods: {
    async load() {
      try {
        this.targets = await listScrobbleTargets()
      } catch (error) {
        console.error('[settings] Failed to list the scrobble services:', error)
      }
    },
    nameOf(target: ScrobbleTarget): string {
      if (target.kind === 'listenbrainz')
        return this.$t('settings.ownLibrary.scrobbling.listenbrainz')
      try {
        return new URL(target.url).host
      } catch {
        return target.url
      }
    },
    statusOf(target: ScrobbleTarget): string {
      const parts: string[] = []
      if (target.remoteUser) {
        parts.push(this.$t('settings.ownLibrary.scrobbling.as', { user: target.remoteUser }))
      }
      if (target.lastSent) {
        const ago = timeAgo(Date.parse(target.lastSent), Date.now(), this.$i18n.locale)
        parts.push(this.$t('settings.ownLibrary.scrobbling.sent', { ago }))
      } else {
        parts.push(this.$t('settings.ownLibrary.scrobbling.notYet'))
      }
      if (target.waiting) {
        parts.push(
          this.$t('settings.ownLibrary.scrobbling.waiting', { n: target.waiting }, target.waiting),
        )
      }
      return parts.join(' · ')
    },
    problemOf(target: ScrobbleTarget): string {
      return this.$t(PROBLEM_KEYS[target.problem] ?? 'settings.ownLibrary.scrobbling.problemFailed')
    },
    onSaved(target: ScrobbleTarget) {
      // The same address again is the same target with a new token.
      this.targets = [...this.targets.filter((other) => other.id !== target.id), target]
    },
    async remove(target: ScrobbleTarget) {
      this.busy = true
      try {
        await removeScrobbleTarget(target.id)
        this.targets = this.targets.filter((other) => other.id !== target.id)
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.ownLibrary.scrobbling.title'),
          message: this.$t('settings.ownLibrary.failed'),
        })
        console.error('[settings] Removing a scrobble service failed:', error)
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
/* The shape of DevicesAndAppsSection: a list of what this account is
 * connected to. */
.scrobbling {
  container-type: inline-size;
}

.scrobbling__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 18px 20px;
}

.scrobbling__badge,
.scrobbling__art {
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

.scrobbling__badge {
  color: rgb(var(--v-theme-primary));
}

.scrobbling__art--problem {
  border-color: rgba(var(--v-theme-error), 0.45);
  color: rgb(var(--v-theme-error));
}

.scrobbling__intro.setting__description {
  flex: 1 1 260px;
  margin-bottom: 0;
}

.scrobbling__list {
  margin: 0;
  padding: 0;
  list-style: none;
  border-top: 1px solid var(--beacon-hairline);
}

.scrobbling__row {
  display: grid;
  grid-template-columns: 48px minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px 14px;
  padding: 14px 20px;
}

.scrobbling__row + .scrobbling__row {
  border-top: 1px solid var(--beacon-hairline);
}

.scrobbling__text {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.scrobbling__name {
  overflow: hidden;
  font-size: 1rem;
  font-weight: 600;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.scrobbling__problem {
  color: rgb(var(--v-theme-error));
}

@container (max-width: 480px) {
  .scrobbling__add {
    width: 100%;
  }

  .scrobbling__row {
    grid-template-columns: 48px minmax(0, 1fr);
  }

  .scrobbling__remove {
    grid-column: 1 / -1;
    justify-self: end;
  }
}
</style>
