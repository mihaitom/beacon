<template>
  <transition name="update-notice">
    <div v-if="open" class="update-notice" role="status">
      <div class="update-notice-card">
        <div class="update-notice-badge">
          <v-icon size="20">mdi-creation</v-icon>
        </div>
        <div class="update-notice-body">
          <div class="update-notice-title">{{ $t('buildCheck.title') }}</div>
          <div v-if="versionChanged" class="update-notice-versions">
            <span class="update-notice-version">v{{ ownVersion }}</span>
            <v-icon size="14" class="update-notice-arrow">mdi-arrow-right</v-icon>
            <span class="update-notice-version update-notice-version--new">v{{ version }}</span>
          </div>
          <div v-else class="update-notice-message">{{ $t('buildCheck.message') }}</div>
        </div>
        <div class="update-notice-actions">
          <button class="update-notice-later" @click="open = false">
            {{ $t('buildCheck.later') }}
          </button>
          <button
            class="update-notice-reload"
            :class="{ 'update-notice-reload--busy': reloading }"
            @click="reload"
          >
            <v-icon size="16" class="update-notice-reload-icon">mdi-refresh</v-icon>
            {{ $t('buildCheck.reload') }}
          </button>
        </div>
      </div>
    </div>
  </transition>
</template>

<script lang="ts">
import { defineComponent } from 'vue'
import { emitter } from '@/emitter'
import type { AppEvents } from '@/types/events'
import packageJson from '../../../../package.json'

/** The reload hint for a web tab running an older build than the one
 * deployed (services/buildCheck.ts). Its own card rather than a toast: it
 * stays until answered, and it should not be the thing a later error toast
 * pushes out of the stack. */
export default defineComponent({
  name: 'UpdateNotice',
  data() {
    return {
      open: false,
      version: null as string | null,
      reloading: false,
      ownVersion: packageJson.version,
    }
  },
  computed: {
    /** A rebuild without a version bump (a test image) has nothing new to
     * show as a number. */
    versionChanged(): boolean {
      return !!this.version && this.version !== this.ownVersion
    },
  },
  created() {
    emitter.on('buildUpdate', this.show)
  },
  unmounted() {
    emitter.off('buildUpdate', this.show)
  },
  methods: {
    show({ version }: AppEvents['buildUpdate']) {
      this.version = version
      this.open = true
    },
    reload() {
      this.reloading = true
      window.location.reload()
    },
  },
})
</script>

<style scoped>
@property --update-notice-spin {
  syntax: '<angle>';
  inherits: false;
  initial-value: 0deg;
}

/* Top centre: the toasts own the bottom, and this one must not end up
 * stacked under them. */
.update-notice {
  position: fixed;
  top: calc(env(safe-area-inset-top) + 16px);
  left: 50%;
  z-index: 10000;
  width: min(440px, calc(100vw - 32px));
  transform: translateX(-50%);
  padding: 1px;
  border-radius: 15px;
  /* The border: a slowly turning band of light in the theme's own colours,
   * so it reads as "something new" without a colour the app doesn't use. */
  background: conic-gradient(
    from var(--update-notice-spin),
    rgba(var(--v-theme-primary), 0.15),
    rgb(var(--v-theme-primary)) 18%,
    rgb(var(--v-theme-secondary)) 32%,
    rgba(var(--v-theme-primary), 0.15) 50%,
    rgba(var(--v-theme-primary), 0.15)
  );
  box-shadow:
    0 18px 40px rgba(0, 0, 0, 0.45),
    0 0 32px rgba(var(--v-theme-primary), 0.18);
  animation: update-notice-spin 6s linear infinite;
}

@keyframes update-notice-spin {
  to {
    --update-notice-spin: 360deg;
  }
}

.update-notice-card {
  display: flex;
  align-items: center;
  gap: 0.875rem;
  padding: 0.875rem 0.875rem 0.875rem 1rem;
  border-radius: 14px;
  background:
    radial-gradient(120% 160% at 0% 0%, rgba(var(--v-theme-primary), 0.14), transparent 55%),
    rgb(var(--v-theme-surface));
}

.update-notice-badge {
  flex: none;
  display: grid;
  place-items: center;
  width: 38px;
  height: 38px;
  border-radius: 12px;
  color: rgb(var(--v-theme-on-primary));
  background: linear-gradient(135deg, rgb(var(--v-theme-primary)), rgb(var(--v-theme-secondary)));
  box-shadow: 0 0 18px rgba(var(--v-theme-primary), 0.45);
}

.update-notice-badge .v-icon {
  animation: update-notice-twinkle 2.4s ease-in-out infinite;
}

@keyframes update-notice-twinkle {
  50% {
    transform: scale(0.82) rotate(-12deg);
    opacity: 0.75;
  }
}

.update-notice-body {
  flex: 1 1 auto;
  min-width: 0;
}

.update-notice-title {
  font-size: 0.9rem;
  font-weight: 600;
  line-height: 1.3;
  color: rgb(var(--v-theme-on-surface));
}

.update-notice-message {
  margin-top: 2px;
  font-size: 0.8rem;
  line-height: 1.45;
  color: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 68%, transparent);
}

.update-notice-versions {
  display: flex;
  align-items: center;
  gap: 0.375rem;
  margin-top: 4px;
}

.update-notice-version {
  padding: 1px 7px;
  border-radius: 8px;
  font-size: 0.75rem;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 60%, transparent);
  box-shadow: inset 0 0 0 1px var(--beacon-hairline);
}

.update-notice-version--new {
  color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.12);
  box-shadow: inset 0 0 0 1px rgba(var(--v-theme-primary), 0.35);
}

.update-notice-arrow {
  color: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 45%, transparent);
}

.update-notice-actions {
  flex: none;
  display: flex;
  align-items: center;
  gap: 0.25rem;
}

.update-notice-later,
.update-notice-reload {
  border: none;
  font: inherit;
  font-size: 0.8rem;
  font-weight: 600;
  cursor: pointer;
  transition:
    background 0.15s ease,
    color 0.15s ease,
    box-shadow 0.15s ease;
}

.update-notice-later {
  padding: 0.4rem 0.625rem;
  border-radius: 999px;
  background: transparent;
  color: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 60%, transparent);
}

.update-notice-later:hover {
  background: var(--beacon-hover);
  color: rgb(var(--v-theme-on-surface));
}

.update-notice-reload {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0.4rem 0.875rem 0.4rem 0.7rem;
  border-radius: 999px;
  color: rgb(var(--v-theme-on-primary));
  background: rgb(var(--v-theme-primary));
  box-shadow: 0 4px 14px rgba(var(--v-theme-primary), 0.35);
}

.update-notice-reload:hover {
  box-shadow: 0 4px 20px rgba(var(--v-theme-primary), 0.55);
}

.update-notice-reload:hover .update-notice-reload-icon {
  transform: rotate(90deg);
}

.update-notice-reload-icon {
  transition: transform 0.3s cubic-bezier(0.2, 0.8, 0.4, 1);
}

.update-notice-reload--busy .update-notice-reload-icon {
  animation: update-notice-reloading 0.8s linear infinite;
}

@keyframes update-notice-reloading {
  to {
    transform: rotate(360deg);
  }
}

/* A phone has no room for the buttons beside the text. */
@media (max-width: 480px) {
  .update-notice-card {
    flex-wrap: wrap;
  }

  .update-notice-actions {
    width: 100%;
    justify-content: flex-end;
  }
}

.update-notice-enter-active {
  transition:
    opacity 0.3s ease,
    transform 0.3s cubic-bezier(0.2, 0.8, 0.4, 1);
}

.update-notice-leave-active {
  transition:
    opacity 0.2s ease,
    transform 0.2s ease;
}

.update-notice-enter-from {
  opacity: 0;
  transform: translate(-50%, -24px) scale(0.96);
}

.update-notice-leave-to {
  opacity: 0;
  transform: translate(-50%, -12px) scale(0.98);
}

@media (prefers-reduced-motion: reduce) {
  .update-notice,
  .update-notice-badge .v-icon {
    animation: none;
  }
}
</style>
