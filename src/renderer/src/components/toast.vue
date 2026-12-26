<template>
  <div class="toast-stack">
    <transition-group name="toast-fade" tag="div" class="toast-list">
      <div
        v-for="(toast, index) in toasts"
        :key="toast.id"
        class="toast"
        :class="toast.level"
        :style="{ zIndex: 9999 + index }"
        @mouseenter="pauseDismiss(toast)"
        @mouseleave="resumeDismiss(toast)"
      >
        <div class="toast-icon">
          <v-icon size="16">{{ getIcon(toast.level) }}</v-icon>
        </div>
        <div class="toast-body">
          <div class="toast-title">{{ toast.title }}</div>
          <div class="toast-message">{{ toast.message }}</div>
          <div v-if="toast.action" class="toast-actions">
            <button class="toast-action" @click="runAction(toast)">
              {{ toast.action.label }}
            </button>
          </div>
        </div>
        <button class="toast-close" @click.stop="removeToast(toast.id)">
          <v-icon size="14">mdi-close</v-icon>
        </button>
      </div>
    </transition-group>
    <waiting-notice />
    <update-notice />
  </div>
</template>

<script lang="ts">
import { emitter } from '@/emitter'
import type { ToastTuple } from '@/types/events'
import type Toast from '@/types/toast'
import { defineComponent } from 'vue'
import UpdateNotice from './UpdateNotice.vue'
import WaitingNotice from './WaitingNotice.vue'

type ToastInternal = Toast & {
  id: number
  visible: boolean
  timer: ReturnType<typeof setTimeout> | null
}

/** Long enough to read a notification in passing. A toast that asks a
 * question should pass its own, longer `timeoutMs` - see Toast.timeoutMs. */
const DEFAULT_TIMEOUT_MS = 12000

export default defineComponent({
  name: 'ToastSnackbar',
  components: { UpdateNotice, WaitingNotice },
  data() {
    return {
      toasts: [] as ToastInternal[],
      nextId: 1,
      maxToasts: 3,
    }
  },
  methods: {
    normalizeToast(payload: Toast | ToastTuple): Toast {
      if (Array.isArray(payload)) {
        const [level, title, message] = payload
        return { level, title, message }
      }
      return payload
    },
    getIcon(level: Toast['level']) {
      switch (level) {
        case 'error':
          return 'mdi-alert'
        case 'information':
          return 'mdi-information'
        case 'success':
          return 'mdi-checkbox-marked-circle'
        default:
          return 'mdi-information'
      }
    },
    addToast(toast: Toast) {
      if (this.toasts.length >= this.maxToasts) {
        this.toasts.shift()
      }
      const id = this.nextId++
      const newToast: ToastInternal = {
        ...toast,
        id,
        visible: true,
        timer: null,
      }
      this.toasts.push(newToast)

      this.logEvent(toast)
      this.startDismiss(newToast)
    },
    startDismiss(toast: ToastInternal) {
      if (toast.sticky) return
      toast.timer = setTimeout(
        () => this.removeToast(toast.id),
        toast.timeoutMs ?? DEFAULT_TIMEOUT_MS,
      )
    },
    /** Hovering means someone is reading it - or reaching for it, since a
     * toast that carries an action button is the target of the very gesture
     * that would otherwise make it disappear. */
    pauseDismiss(toast: ToastInternal) {
      if (toast.timer) {
        clearTimeout(toast.timer)
        toast.timer = null
      }
    },
    /** Restarts the full duration rather than resuming what was left of it.
     * Someone who just read a toast and moved the mouse away should get a
     * fair chance to come back to it, and a few extra seconds on screen
     * costs nothing. */
    resumeDismiss(toast: ToastInternal) {
      if (!toast.timer) this.startDismiss(toast)
    },
    removeToast(id: number) {
      const toast = this.toasts.find((t) => t.id === id)
      if (toast) {
        // Without this a dismissed toast's timer keeps running and fires
        // against an id that is gone - harmless today, but it also means a
        // paused toast could never be cleaned up properly.
        if (toast.timer) clearTimeout(toast.timer)
        toast.visible = false
        this.toasts = this.toasts.filter((t) => t.id !== id)
      }
    },
    /** Acting on a toast also dismisses it — whatever it was asking about
     * has been answered, and leaving it up invites pressing the button
     * twice. */
    runAction(toast: ToastInternal) {
      toast.action?.onClick()
      this.removeToast(toast.id)
    },
    logEvent(toast: Toast) {
      if (toast.level === 'error') {
        console.error(`${toast.title} - ${toast.message}`)
      } else {
        console.info(`${toast.title} - ${toast.message}`)
      }
    },
  },
  created() {
    emitter.on('toast', (payload) => {
      this.addToast(this.normalizeToast(payload))
    })
  },
})
</script>

<style scoped>
/* Fixed to the viewport, centered above the transport bar — same "float
 * above PlayerBar" convention as SongTable.vue's .selection-bar (88px
 * PlayerBar height + 16px gap = 104px), and the same z-index that
 * comment references back to this file, so the two never fight for
 * stacking order if they're ever both on screen. */
.toast-stack {
  position: fixed;
  width: min(360px, calc(100vw - 32px));
  bottom: 104px;
  left: 50%;
  transform: translateX(-50%);
  display: flex;
  flex-direction: column;
  gap: 0.625rem;
  z-index: 9999;
}

/* Toasts sit above the update notice, so it keeps its place under them. */
.toast-list {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 0.625rem;
}

/* Otherwise an empty list still claims the stack's gap above the notice. */
.toast-list:empty {
  display: none;
}

.toast {
  position: relative;
  display: flex;
  align-items: flex-start;
  gap: 0.75rem;
  padding: 0.75rem 0.75rem 0.75rem 1rem;
  border-radius: 12px;
  background: rgb(var(--v-theme-surface));
  box-shadow:
    inset 0 0 0 1px var(--beacon-hairline),
    0 12px 28px rgba(0, 0, 0, 0.4);
  backdrop-filter: blur(10px);
}

/* Same "lit edge" language as .section-title/.beacon-rail's active
 * indicator elsewhere in the app — a thin glowing bar in the level's own
 * color reads as this app's version of a colored toast, instead of the
 * generic filled-gradient-card Material pattern. */
.toast::before {
  content: '';
  position: absolute;
  left: 0;
  top: 10px;
  bottom: 10px;
  width: 3px;
  border-radius: 0 2px 2px 0;
  background: var(--toast-accent);
  box-shadow: 0 0 8px 1px color-mix(in srgb, var(--toast-accent) 60%, transparent);
}

.toast.information {
  --toast-accent: rgb(var(--v-theme-info));
}

.toast.success {
  --toast-accent: rgb(var(--v-theme-success));
}

.toast.error {
  --toast-accent: rgb(var(--v-theme-error));
}

/* The toast's action, as a row of text buttons under the message. */
.toast-actions {
  display: flex;
  gap: 0.75rem;
  margin-top: 0.375rem;
}

.toast-action {
  background: none;
  border: none;
  padding: 0;
  font: inherit;
  font-size: 0.8rem;
  font-weight: 600;
  color: var(--toast-accent);
  cursor: pointer;
}

.toast-action:hover {
  text-decoration: underline;
}

.toast-icon {
  flex: none;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  margin-top: 1px;
  border-radius: 8px;
  background: color-mix(in srgb, var(--toast-accent) 16%, rgb(var(--v-theme-surface)));
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--toast-accent) 30%, transparent);
  color: var(--toast-accent);
}

.toast-body {
  flex: 1 1 auto;
  min-width: 0;
  padding-top: 1px;
}

.toast-title {
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.3;
  color: rgb(var(--v-theme-on-surface));
}

.toast-message {
  margin-top: 2px;
  font-size: 0.8rem;
  line-height: 1.45;
  word-break: break-word;
  color: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 68%, transparent);
}

.toast-close {
  flex: none;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  margin: -2px -2px -2px 0;
  border: none;
  border-radius: 8px;
  background: transparent;
  color: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 55%, transparent);
  cursor: pointer;
  transition:
    background 0.15s ease,
    color 0.15s ease;
}

.toast-close:hover {
  background: var(--beacon-hover);
  color: rgb(var(--v-theme-on-surface));
}

.toast-fade-move,
.toast-fade-enter-active,
.toast-fade-leave-active {
  transition:
    opacity 0.3s ease,
    transform 0.3s cubic-bezier(0.2, 0.8, 0.4, 1);
}

.toast-fade-enter-from {
  opacity: 0;
  transform: translateY(16px) scale(0.98);
}

.toast-fade-leave-active {
  position: absolute;
  width: 100%;
}

.toast-fade-leave-to {
  opacity: 0;
  transform: translateY(-8px) scale(0.98);
}
</style>
