<template>
  <v-dialog
    :model-value="modelValue"
    max-width="460"
    @update:model-value="$emit('update:modelValue', $event)"
    @after-leave="reset"
  >
    <v-card class="scrobble-target-dialog">
      <v-card-title class="scrobble-target-dialog__title">
        {{ $t('settings.ownLibrary.scrobbling.add') }}
      </v-card-title>
      <v-card-text class="scrobble-target-dialog__body">
        <choice-tiles
          v-model="kind"
          :options="kinds"
          :label="$t('settings.ownLibrary.scrobbling.kind')"
        />
        <v-text-field
          v-if="kind === 'custom'"
          v-model="url"
          :label="$t('settings.ownLibrary.scrobbling.address')"
          :placeholder="$t('settings.ownLibrary.scrobbling.addressHint')"
          :error-messages="urlError"
          variant="solo-filled"
          type="url"
          maxlength="500"
          hide-details="auto"
          @update:model-value="urlError = ''"
        />
        <v-text-field
          v-model="token"
          :label="$t('settings.ownLibrary.scrobbling.token')"
          :hint="
            $t(
              kind === 'custom'
                ? 'settings.ownLibrary.scrobbling.tokenHintCustom'
                : 'settings.ownLibrary.scrobbling.tokenHintListenbrainz',
            )
          "
          :error-messages="tokenError"
          persistent-hint
          variant="solo-filled"
          type="password"
          autocomplete="off"
          maxlength="500"
          hide-details="auto"
          @update:model-value="tokenError = ''"
          @keyup.enter="save"
        />
      </v-card-text>
      <v-card-actions class="scrobble-target-dialog__actions">
        <v-spacer />
        <v-btn variant="text" @click="$emit('update:modelValue', false)">
          {{ $t('common.cancel') }}
        </v-btn>
        <v-btn color="primary" :loading="busy" :disabled="!canSave" @click="save">
          {{ $t('settings.ownLibrary.scrobbling.save') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import ChoiceTiles, { type ChoiceTile } from '@/components/ChoiceTiles.vue'
import {
  addScrobbleTarget,
  ownLibraryErrorKey,
  type ScrobbleKind,
} from '@/services/connect/ownLibrary'

/** Adds a scrobble service, which the library checks the token with before
 * keeping it. */
export default {
  name: 'ScrobbleTargetDialog',
  components: { ChoiceTiles },
  props: {
    modelValue: { type: Boolean, required: true },
  },
  emits: ['update:modelValue', 'saved'],
  data() {
    return {
      kind: 'listenbrainz' as ScrobbleKind,
      url: '',
      token: '',
      urlError: '',
      tokenError: '',
      busy: false,
    }
  },
  computed: {
    kinds(): ChoiceTile[] {
      return [
        {
          value: 'listenbrainz',
          icon: 'mdi-brain',
          name: this.$t('settings.ownLibrary.scrobbling.listenbrainz'),
          hint: this.$t('settings.ownLibrary.scrobbling.listenbrainzHint'),
        },
        {
          value: 'custom',
          icon: 'mdi-server-network',
          name: this.$t('settings.ownLibrary.scrobbling.custom'),
          hint: this.$t('settings.ownLibrary.scrobbling.customHint'),
        },
      ]
    },
    canSave(): boolean {
      return !!this.token.trim() && (this.kind !== 'custom' || !!this.url.trim()) && !this.busy
    },
  },
  methods: {
    reset() {
      this.kind = 'listenbrainz'
      this.url = ''
      this.token = ''
      this.urlError = ''
      this.tokenError = ''
    },
    async save() {
      if (!this.canSave) return
      this.busy = true
      this.urlError = ''
      this.tokenError = ''
      try {
        const target = await addScrobbleTarget({
          kind: this.kind,
          url: this.kind === 'custom' ? this.url.trim() : undefined,
          token: this.token.trim(),
        })
        this.$emit('saved', target)
        this.$emit('update:modelValue', false)
      } catch (error) {
        const key = ownLibraryErrorKey(error)
        if (key === 'scrobble_token') {
          this.tokenError = this.$t('settings.ownLibrary.scrobbling.errorToken')
        } else if (key === 'scrobble_address') {
          this.urlError = this.$t('settings.ownLibrary.scrobbling.errorAddress')
        } else if (key === 'scrobble_not_listenbrainz') {
          this.urlError = this.$t('settings.ownLibrary.scrobbling.errorNotListenbrainz')
        } else if (key === 'scrobble_unreachable') {
          this.urlError = this.$t('settings.ownLibrary.scrobbling.errorUnreachable')
        } else if (key === 'scrobble_busy') {
          this.urlError = this.$t('settings.ownLibrary.scrobbling.errorBusy')
        } else {
          this.tokenError = this.$t('settings.ownLibrary.failed')
          console.error('[settings] Adding a scrobble service failed:', error)
        }
        // ListenBrainz's own address cannot be wrong: what reaches it not
        // is this server's connection, said under the token instead.
        if (this.kind === 'listenbrainz' && this.urlError) {
          this.tokenError = this.urlError
          this.urlError = ''
        }
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
.scrobble-target-dialog.v-card {
  border-radius: 16px;
}

.scrobble-target-dialog__title {
  padding-top: 20px;
  white-space: normal;
}

.scrobble-target-dialog__body {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.scrobble-target-dialog__actions {
  padding: 0 16px 16px;
}
</style>
