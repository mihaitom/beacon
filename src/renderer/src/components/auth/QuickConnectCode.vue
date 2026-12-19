<template>
  <div class="quick-connect">
    <p class="text-body-medium text-medium-emphasis">{{ $t('auth.quickConnectApproveHint') }}</p>
    <div class="quick-connect-code-row">
      <div class="quick-connect-code">{{ code }}</div>
      <v-btn
        :icon="copied ? 'mdi-check' : 'mdi-content-copy'"
        :color="copied ? 'success' : undefined"
        variant="text"
        density="comfortable"
        :title="$t(copied ? 'auth.quickConnectCodeCopied' : 'auth.quickConnectCopyCode')"
        :aria-label="$t('auth.quickConnectCopyCode')"
        @click="copy"
      />
    </div>
  </div>
</template>

<script lang="ts">
import { copyToClipboard } from '@/services/clipboard'

/** The code to approve in Jellyfin, which is often another window on this
 * same machine - hence the copy button. */
export default {
  name: 'QuickConnectCode',
  props: {
    code: { type: String, required: true },
  },
  data() {
    return {
      copied: false,
      timer: undefined as ReturnType<typeof setTimeout> | undefined,
    }
  },
  beforeUnmount() {
    clearTimeout(this.timer)
  },
  methods: {
    async copy(): Promise<void> {
      if (!(await copyToClipboard(this.code))) return
      clearTimeout(this.timer)
      this.copied = true
      this.timer = setTimeout(() => {
        this.copied = false
      }, 2000)
    },
  },
}
</script>

<style scoped>
.quick-connect {
  display: flex;
  flex-direction: column;
  gap: 8px;
  text-align: center;
}

/* The code and its copy button on one line, centred as a pair — which
 * moves the code itself a little left of centre. At this size that reads
 * as one object rather than as an off-centre code, and the alternative
 * (holding the code dead centre and floating the button beside it) leaves
 * the button drifting away from what it belongs to as the panel widens. */
.quick-connect-code-row {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
}

.quick-connect-code {
  font-family: 'JetBrains Mono', ui-monospace, monospace;
  font-size: 2rem;
  font-weight: 700;
  letter-spacing: 0.3em;
  /* Optically balances the letter-spacing above, which otherwise reads as
   * off-center (trailing whitespace after the last digit, none before the
   * first). */
  padding-left: 0.3em;
  color: rgb(var(--v-theme-on-surface));
  user-select: all;
}
</style>
