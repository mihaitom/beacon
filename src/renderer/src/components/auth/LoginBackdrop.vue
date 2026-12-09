<template>
  <div class="login-backdrop" aria-hidden="true">
    <div class="login-backdrop__glow" />
    <div
      v-for="(url, index) in layers.urls"
      :key="index"
      class="login-backdrop__photo"
      :class="{ 'login-backdrop__photo--active': url && index === layers.active }"
      :style="url ? { backgroundImage: `url('${url}')` } : undefined"
    />
    <transition name="login-backdrop-logo">
      <img v-if="logo" :key="logo" :src="logo" alt="" class="login-backdrop__logo" />
    </transition>
  </div>
</template>

<script lang="ts">
import { prefersReducedMotion } from '@/services/reducedMotion'
import { getLoginBackdrops, type LoginBackdropImage } from '@/services/connect/fanart'
import { createBackdropLayers, showBackdrop } from '@/services/crossfadeBackdrop'
import { preloadImage } from '@/services/preloadImage'
import { useAuthStore } from '@/stores/auth'

// As calm as the library headers' own cycling (DetailHeader.vue).
const PHOTO_MS = 12_000
// A new installation fetches its first pictures while the page is open.
const ASK_AGAIN_MS = 4_000
const MAX_ASKS = 15

/** Artist photos behind the login card, one fading into the next, with the
 * artist's logo in the corner to say who it is. Until
 * there is one, or where there are none, a soft glow. */
export default {
  name: 'LoginBackdrop',
  data() {
    return {
      layers: createBackdropLayers(),
      logo: null as string | null,
      images: [] as LoginBackdropImage[],
      index: 0,
      asks: 0,
      gone: false,
      cycleTimer: undefined as ReturnType<typeof setInterval> | undefined,
      askTimer: undefined as ReturnType<typeof setTimeout> | undefined,
    }
  },
  async created() {
    // Also where a desktop app learns its backend's address.
    await useAuthStore().loadConnectDefaults()
    await this.ask()
  },
  beforeUnmount() {
    this.gone = true
    clearInterval(this.cycleTimer)
    clearTimeout(this.askTimer)
  },
  methods: {
    async ask(): Promise<void> {
      this.asks += 1
      try {
        const { images, more } = await getLoginBackdrops()
        if (this.gone) return
        // Added at the end: the ones on their way come in another order.
        const known = new Set(this.images.map(({ url }) => url))
        this.images.push(...images.filter(({ url }) => !known.has(url)))
        if (more && this.asks < MAX_ASKS) {
          this.askTimer = setTimeout(() => void this.ask(), ASK_AGAIN_MS)
        }
        if (this.images.length && !this.cycleTimer) this.start()
      } catch (error) {
        // Only decoration, the login works without it.
        console.error('[login] Loading the background pictures failed:', error)
      }
    },
    start(): void {
      void this.show(0)
      const still = prefersReducedMotion()
      this.cycleTimer = setInterval(() => {
        if (still || document.hidden || this.images.length < 2) return
        void this.show((this.index + 1) % this.images.length)
      }, PHOTO_MS)
    },
    async show(index: number): Promise<void> {
      this.index = index
      const { url, logo } = this.images[index]!
      await Promise.all([preloadImage(url), logo && preloadImage(logo)])
      if (this.gone) return
      showBackdrop(this.layers, url)
      this.logo = logo
    },
  },
}
</script>

<style scoped>
/* Fixed: on a phone the card can be taller than the screen and scrolls over
 * the picture. */
.login-backdrop {
  position: fixed;
  inset: 0;
  overflow: hidden;
  pointer-events: none;
}

.login-backdrop__glow {
  position: absolute;
  top: -25%;
  left: 50%;
  width: 900px;
  height: 900px;
  transform: translateX(-50%);
  background: radial-gradient(
    circle,
    rgba(var(--v-theme-primary), 0.16) 0%,
    rgba(var(--v-theme-primary), 0.06) 35%,
    transparent 70%
  );
}

.login-backdrop__photo {
  position: absolute;
  inset: 0;
  /* Faces are in the upper half of most of these. */
  background-position: center 25%;
  background-size: cover;
  opacity: 0;
  transition: opacity 0.6s ease;
}

.login-backdrop__photo--active {
  opacity: 1;
}

/* The veil, part of each photo so that it comes and goes with it. */
.login-backdrop__photo::after {
  content: '';
  position: absolute;
  inset: 0;
  background: linear-gradient(
    to bottom,
    rgba(var(--v-theme-background), 0.45),
    rgba(var(--v-theme-background), 0.85)
  );
}

/* By height and width: these logos come in every shape. */
.login-backdrop__logo {
  position: absolute;
  right: 32px;
  bottom: 32px;
  max-width: min(320px, calc(50vw - 284px));
  max-height: 110px;
  /* Mostly white or silver: the tight one keeps the outline on a light theme. */
  filter: drop-shadow(0 0 1px rgba(0, 0, 0, 0.55)) drop-shadow(0 2px 10px rgba(0, 0, 0, 0.6));
}

.login-backdrop-logo-enter-active,
.login-backdrop-logo-leave-active {
  transition: opacity 0.6s ease;
}

.login-backdrop-logo-enter-from,
.login-backdrop-logo-leave-to {
  opacity: 0;
}

/* No room beside the card. */
@media (max-width: 900px) {
  .login-backdrop__logo {
    display: none;
  }
}
</style>
