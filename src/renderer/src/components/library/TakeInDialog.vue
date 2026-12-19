<template>
  <v-dialog v-model="open" max-width="400">
    <v-card v-if="picking">
      <v-card-title>{{
        $t('library.takeIn.pickTitle', { name: picking.request.name })
      }}</v-card-title>
      <v-card-text>
        <v-select
          v-model="library"
          :items="picking.libraries"
          item-title="name"
          item-value="id"
          :label="$t('library.takeIn.into')"
          density="comfortable"
          hide-details
        />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="open = false">{{ $t('common.cancel') }}</v-btn>
        <v-btn color="primary" variant="text" :disabled="library === null" @click="confirm">
          {{ $t('library.takeIn.confirm') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import { useAuthStore } from '@/stores/auth'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { SOURCES_RETRY_MS, useTakeInStore } from '@/stores/takeIn'

/**
 * Which library a download from a linked server goes into, asked only when
 * there is more than one (stores/takeIn.ts, docs/plans/own-library.md,
 * "Downloading from other servers").
 *
 * Mounted once in App.vue, it also asks which servers hand out their files,
 * so the buttons and menus know where to offer this and saving to the device.
 */
export default {
  name: 'TakeInDialog',
  data() {
    return {
      library: null as number | null,
      refresh: null as ReturnType<typeof setInterval> | null,
    }
  },
  computed: {
    picking() {
      return useTakeInStore().picking
    },
    open: {
      get(): boolean {
        return !!this.picking
      },
      set(open: boolean) {
        if (!open) useTakeInStore().picking = null
      },
    },
    /** What decides which servers are asked about. */
    sourcesKey(): string {
      const servers = useLinkedServersStore().servers.map((s) => s.key)
      return `${useAuthStore().authenticated}|${useAuthStore().sessionId}|${servers.join(',')}`
    },
  },
  watch: {
    sourcesKey: {
      handler() {
        void useTakeInStore().load()
      },
      immediate: true,
    },
    picking(now: { libraries: { id: number }[] } | null) {
      this.library = now?.libraries[0]?.id ?? null
    },
  },
  mounted() {
    // Asks again only once the last answer is old (stores/takeIn.ts).
    this.refresh = setInterval(() => void useTakeInStore().load(), SOURCES_RETRY_MS)
  },
  beforeUnmount() {
    if (this.refresh) clearInterval(this.refresh)
  },
  methods: {
    confirm(): void {
      const store = useTakeInStore()
      const picking = store.picking
      if (!picking || this.library === null) return
      store.picking = null
      void store.start(picking.request, this.library)
    },
  },
}
</script>
