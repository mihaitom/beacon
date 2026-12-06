import { defineComponent } from 'vue'

/** Where an overlay opened from Now Playing has to go: in fullscreen only
 * the fullscreen element and what is inside it is drawn, so a dialog
 * teleported to <body> as usual would open unseen behind it. Bind
 * `:attach="overlayAttach"` on the v-dialog. Follows fullscreen changes
 * while the dialog is open, too. */
export const fullscreenOverlayMixin = defineComponent({
  data() {
    return { overlayAttach: false as Element | false }
  },
  mounted() {
    this.syncOverlayAttach()
    document.addEventListener('fullscreenchange', this.syncOverlayAttach)
  },
  beforeUnmount() {
    document.removeEventListener('fullscreenchange', this.syncOverlayAttach)
  },
  methods: {
    syncOverlayAttach(): void {
      this.overlayAttach = document.fullscreenElement ?? false
    },
  },
})
