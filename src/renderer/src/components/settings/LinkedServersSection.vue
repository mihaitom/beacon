<template>
  <!-- Gone where whoever runs this Beacon keeps it to one server. -->
  <section v-if="store.allowed || store.servers.length" class="settings-section">
    <h2 class="section-title">{{ $t('settings.linkedTitle') }}</h2>
    <div class="beacon-panel beacon-panel--flush linked-servers">
      <div class="linked-servers__head">
        <p class="setting__description linked-servers__intro">
          {{ $t(store.accountConfirmed ? 'settings.linkedWhat' : 'settings.linkedUnconfirmed') }}
        </p>
        <v-btn
          v-if="store.allowed"
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-plus"
          :disabled="!store.accountConfirmed"
          class="linked-servers__add"
          @click="signIn(null)"
        >
          {{ $t('settings.linkAdd') }}
        </v-btn>
      </div>
      <ul v-if="store.servers.length" class="linked-servers__list">
        <li v-for="server in store.servers" :key="server.key" class="linked-servers__row">
          <span class="linked-servers__icon">
            <component :is="iconOf(server)" />
          </span>
          <div class="linked-servers__text">
            <span class="linked-servers__name">{{ server.name }}</span>
            <span class="text-body-small text-medium-emphasis linked-servers__account">
              {{ [server.username, server.url].filter(Boolean).join(' · ') }}
            </span>
            <span v-if="server.state !== 'ok'" class="status-row">
              <span class="status-dot status-dot--warn" />
              <span class="setting__hint setting__hint--inline">
                {{ $t(`settings.linkedState.${server.state}`) }}
              </span>
            </span>
          </div>
          <v-btn
            v-if="server.state === 'sign_in'"
            variant="tonal"
            rounded="pill"
            size="small"
            class="linked-servers__sign-in"
            @click="signIn(server)"
          >
            {{ $t('settings.linkSignIn') }}
          </v-btn>
          <v-menu location="bottom end">
            <template #activator="{ props: menuProps }">
              <v-btn
                v-bind="menuProps"
                icon="mdi-dots-vertical"
                variant="text"
                size="small"
                :loading="reloading === server.key"
                :aria-label="$t('settings.linkedActions', { name: server.name })"
              />
            </template>
            <v-list density="compact">
              <v-list-item
                prepend-icon="mdi-pencil-outline"
                :title="$t('settings.linkRename')"
                @click="askName(server)"
              />
              <v-list-item
                prepend-icon="mdi-refresh"
                :title="$t('settings.refreshLibrary')"
                @click="reload(server)"
              />
              <v-list-item
                prepend-icon="mdi-login"
                :title="$t('settings.linkSignIn')"
                @click="signIn(server)"
              />
              <v-list-item
                prepend-icon="mdi-link-variant-off"
                :title="$t('settings.linkRemove')"
                @click="removing = server"
              />
            </v-list>
          </v-menu>
        </li>
      </ul>
    </div>

    <link-server-dialog ref="linkDialog" />

    <v-dialog :model-value="!!renaming" max-width="400" @update:model-value="renaming = null">
      <v-card>
        <v-card-title>{{ $t('settings.linkRename') }}</v-card-title>
        <v-card-text>
          <v-text-field
            v-model="newName"
            :label="$t('settings.linkName')"
            variant="solo-filled"
            maxlength="200"
            hide-details
            autofocus
            @keyup.enter="rename"
          />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="renaming = null">{{ $t('common.cancel') }}</v-btn>
          <v-btn
            color="primary"
            variant="flat"
            rounded="pill"
            :loading="busy"
            :disabled="!newName.trim()"
            @click="rename"
          >
            {{ $t('common.save') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog :model-value="!!removing" max-width="400" @update:model-value="removing = null">
      <v-card>
        <v-card-title>{{ $t('settings.linkRemove') }}</v-card-title>
        <v-card-text>
          {{ $t('settings.linkRemoveConfirm', { name: removing?.name ?? '' }) }}
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="removing = null">{{ $t('common.cancel') }}</v-btn>
          <v-btn color="error" :loading="busy" @click="remove">
            {{ $t('settings.linkRemove') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </section>
</template>

<script lang="ts">
import type { Component } from 'vue'
import LinkServerDialog from './LinkServerDialog.vue'
import NavidromeIcon from '@/components/auth/NavidromeIcon.vue'
import JellyfinIcon from '@/components/auth/JellyfinIcon.vue'
import PlexIcon from '@/components/auth/PlexIcon.vue'
import { linkErrorMessage, type LinkedServer } from '@/services/connect/linkedServers'
import { useLibraryStore } from '@/stores/library'
import { useLinkedServersStore } from '@/stores/linkedServers'

/** The media servers whose libraries join the main one's. */
export default {
  name: 'LinkedServersSection',
  components: { LinkServerDialog },
  data() {
    return {
      renaming: null as LinkedServer | null,
      newName: '',
      removing: null as LinkedServer | null,
      reloading: '',
      busy: false,
    }
  },
  computed: {
    store() {
      return useLinkedServersStore()
    },
  },
  created() {
    // connect notices along the way which of them do not answer.
    void this.store.load()
  },
  methods: {
    iconOf(server: LinkedServer): Component {
      if (server.server_type === 'jellyfin') return JellyfinIcon
      return server.server_type === 'plex' ? PlexIcon : NavidromeIcon
    },
    signIn(server: LinkedServer | null): void {
      ;(this.$refs.linkDialog as InstanceType<typeof LinkServerDialog>).open(server)
    },
    askName(server: LinkedServer): void {
      this.newName = server.name
      this.renaming = server
    },
    async rename(): Promise<void> {
      const server = this.renaming
      const name = this.newName.trim()
      if (!server || !name) return
      await this.change(() => this.store.rename(server.key, name))
      this.renaming = null
    },
    async remove(): Promise<void> {
      const server = this.removing
      if (!server) return
      await this.change(() => this.store.unlink(server.key))
      this.removing = null
    },
    async change(action: () => Promise<void>): Promise<void> {
      if (this.busy) return
      this.busy = true
      try {
        await action()
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.linkedTitle'),
          message: linkErrorMessage(error),
        })
        console.error('[settings] Changing a linked server failed:', error)
      } finally {
        this.busy = false
      }
    },
    async reload(server: LinkedServer): Promise<void> {
      this.reloading = server.key
      await useLibraryStore().reloadServer(server.key)
      await this.store.load()
      this.reloading = ''
    },
  },
}
</script>

<style scoped>
.linked-servers {
  container-type: inline-size;
}

.linked-servers__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 18px 20px;
}

.linked-servers__intro.setting__description {
  flex: 1 1 260px;
  margin-bottom: 0;
}

.linked-servers__list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.linked-servers__row {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 12px 12px 12px 20px;
  border-top: 1px solid var(--beacon-hairline);
}

/* The account strip's badge above it (AccountSection.vue), without its glow:
 * that one says where you are signed in. */
.linked-servers__icon {
  display: grid;
  place-items: center;
  flex: none;
  width: 40px;
  height: 40px;
  border-radius: 50%;
  font-size: 22px;
  background: rgba(var(--v-theme-on-surface), 0.06);
}

.linked-servers__text {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.linked-servers__name {
  font-weight: 600;
}

.linked-servers__name,
.linked-servers__account {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

@container (max-width: 480px) {
  .linked-servers__add {
    width: 100%;
  }

  /* On a line of its own under the name, which it would squeeze. */
  .linked-servers__row {
    flex-wrap: wrap;
  }

  /* All but the icon, the menu and the gaps. */
  .linked-servers__text {
    flex-basis: calc(100% - 110px);
  }

  .linked-servers__sign-in {
    order: 1;
    margin-left: 54px;
  }
}
</style>
