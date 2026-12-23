<template>
  <div class="tag-acoustid">
    <p class="text-body-medium">{{ $t('tagging.acoustid.intro') }}</p>
    <div class="status-row">
      <span
        class="status-dot"
        :class="link?.state === 'linked' ? 'status-dot--ok' : 'status-dot--warn'"
      />
      <span class="text-body-small text-medium-emphasis" role="status">{{ statusText }}</span>
    </div>

    <template v-if="link?.state === 'linking'">
      <p v-if="link.code" class="text-body-medium">
        {{ $t('tagging.acoustid.code') }}
        <span class="tag-acoustid__code">{{ link.code }}</span>
      </p>
      <div class="tag-acoustid__row">
        <!-- A link and not window.open() after the answer, which a popup
           - blocker takes for an advert. -->
        <v-btn
          v-if="link.url"
          :href="link.url"
          target="_blank"
          rel="noopener noreferrer"
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-open-in-new"
        >
          {{ $t('tagging.acoustid.open') }}
        </v-btn>
        <v-btn variant="text" rounded="pill" :disabled="busy" @click="remove">
          {{ $t('common.cancel') }}
        </v-btn>
      </div>
    </template>
    <v-btn
      v-else-if="link?.state !== 'linked'"
      color="primary"
      variant="flat"
      rounded="pill"
      :loading="busy"
      class="tag-acoustid__start"
      @click="connect('')"
    >
      {{ $t('tagging.acoustid.connect') }}
    </v-btn>

    <form class="tag-acoustid__row" @submit.prevent="connect(key)">
      <v-text-field
        v-model="key"
        :label="$t('tagging.acoustid.key')"
        variant="solo-filled"
        density="compact"
        hide-details
        autocomplete="off"
        spellcheck="false"
      />
      <v-btn type="submit" variant="text" :disabled="!key.trim() || busy">
        {{ $t('common.save') }}
      </v-btn>
    </form>
    <div class="tag-acoustid__row">
      <v-btn
        variant="text"
        rounded="pill"
        :href="KEY_URL"
        target="_blank"
        rel="noopener noreferrer"
        append-icon="mdi-open-in-new"
      >
        {{ $t('settings.apiKeyGet') }}
      </v-btn>
      <v-btn
        v-if="link?.state === 'linked'"
        variant="text"
        rounded="pill"
        :disabled="busy"
        @click="remove"
      >
        {{ $t('settings.apiKeyClear') }}
      </v-btn>
    </div>
    <p v-if="failure" class="text-body-small text-error" role="alert">{{ failure }}</p>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import {
  describeTagError,
  getAcoustId,
  linkAcoustId,
  unlinkAcoustId,
  type AcoustIdLink,
} from '@/services/connect/tagging'

/** How often AcoustID is asked whether Beacon was approved. */
export const LINK_POLL_MS = 3000

/** Where an account's own key stands, to paste. */
const KEY_URL = 'https://acoustid.org/api-key'

/** The installation's key at AcoustID, which a lookup needs: approved on
 * AcoustID's own page, or pasted from there. Without a frame of its own:
 * the settings and the matching dialog each have theirs. */
export default {
  name: 'TagAcoustId',
  props: {
    link: { type: Object as PropType<AcoustIdLink | null>, default: null },
  },
  emits: ['update:link'],
  data() {
    return {
      KEY_URL,
      key: '',
      busy: false,
      failure: '',
      timer: null as ReturnType<typeof setTimeout> | null,
      gone: false,
    }
  },
  computed: {
    statusText(): string {
      if (this.link?.state === 'linked') return this.$t('settings.apiKeyStored')
      if (this.link?.state === 'linking') return this.$t('tagging.acoustid.waiting')
      return this.$t('settings.apiKeyMissing')
    },
  },
  watch: {
    link: {
      immediate: true,
      handler() {
        this.poll()
      },
    },
  },
  beforeUnmount() {
    this.gone = true
    if (this.timer) clearTimeout(this.timer)
  },
  methods: {
    connect(key: string): Promise<void> {
      return this.change(() => linkAcoustId(key.trim()))
    },
    remove(): Promise<void> {
      return this.change(unlinkAcoustId)
    },
    async change(call: () => Promise<AcoustIdLink>): Promise<void> {
      this.busy = true
      this.failure = ''
      try {
        const link = await call()
        this.key = ''
        if (!this.gone) this.$emit('update:link', link)
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      } finally {
        this.busy = false
      }
    },
    poll(): void {
      if (this.timer) clearTimeout(this.timer)
      if (this.link?.state !== 'linking') return
      this.timer = setTimeout(async () => {
        try {
          const link = await getAcoustId()
          if (!this.gone) this.$emit('update:link', link)
        } catch {
          if (!this.gone) this.poll()
        }
      }, LINK_POLL_MS)
    },
  },
}
</script>

<style scoped>
.tag-acoustid {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.tag-acoustid__row {
  display: flex;
  align-items: center;
  gap: 12px;
}

.tag-acoustid__start {
  align-self: flex-start;
}

.tag-acoustid__code {
  margin-left: 6px;
  font-family: 'JetBrains Mono', 'SF Mono', ui-monospace, monospace;
  font-size: 1.1rem;
  font-weight: 600;
  letter-spacing: 0.08em;
  user-select: text;
}
</style>
