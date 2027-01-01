import { defineComponent } from 'vue'

/** A card's or row's right-click menu, mounted by the first openMenu() and
 * kept from then on. Even closed, a menu and its dialogs are up to seven
 * components, which every row of a list would mount while scrolling.
 *
 * The host's template carries the menu as `v-if="menuMounted" ref="menu"`.
 * Left mounted after closing, because a dialog opened from it (a new
 * playlist's name) lives inside it. */
export const lazyMenuMixin = defineComponent({
  data() {
    return { menuMounted: false }
  },
  methods: {
    /** The event is read after a wait the first time: its pointer position
     * is still there, its currentTarget is not. Preventing the browser's own
     * menu is up to the listener, which does not wait. */
    async openMenu(event: MouseEvent): Promise<void> {
      if (!this.menuMounted) {
        this.menuMounted = true
        await this.$nextTick()
      }
      const menu = this.$refs.menu as { open: (event: MouseEvent) => void } | undefined
      menu?.open(event)
    },
  },
})
