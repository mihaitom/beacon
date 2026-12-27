<template>
  <div class="list-detail">
    <div class="list-detail__body" :class="{ 'list-detail__body--opened': opened }">
      <div
        ref="list"
        class="list-detail__list"
        @keydown.down="step($event, 1)"
        @keydown.up="step($event, -1)"
      >
        <slot name="list" />
      </div>
      <section ref="detail" tabindex="-1" class="beacon-panel list-detail__detail">
        <div class="list-detail__back">
          <v-btn
            variant="text"
            rounded="pill"
            size="small"
            prepend-icon="mdi-arrow-left"
            @click="$emit('close')"
          >
            {{ $t('nav.back') }}
          </v-btn>
        </div>
        <slot name="detail" />
      </section>
    </div>
  </div>
</template>

<script lang="ts">
/** A list of ListRow with all about the current one beside it. Where that is
 * too narrow there is one of them at a time: the detail once `opened`. */
export default {
  name: 'ListAndDetail',
  props: {
    opened: { type: Boolean, default: false },
    /** Which one is shown: the list follows it. */
    current: { type: String, default: '' },
  },
  emits: { close: () => true },
  watch: {
    async opened(opened: boolean): Promise<void> {
      await this.$nextTick()
      const { list, detail } = this.$refs as Record<string, HTMLElement>
      if (opened && !this.shows(list!)) {
        detail!.focus({ preventScroll: true })
        detail!.scrollIntoView?.({ block: 'start' })
      } else if (!opened && !this.shows(detail!)) {
        const row = this.row()
        row?.focus({ preventScroll: true })
        row?.scrollIntoView?.({ block: 'center' })
      }
    },
    async current(): Promise<void> {
      await this.$nextTick()
      const { list, detail } = this.$refs as Record<string, HTMLElement>
      detail!.scrollTop = 0
      if (this.shows(list!)) this.row()?.scrollIntoView?.({ block: 'nearest' })
      else detail!.scrollIntoView?.({ block: 'start' })
    },
  },
  methods: {
    shows(pane: HTMLElement): boolean {
      return getComputedStyle(pane).display !== 'none'
    },
    row(): HTMLElement | null {
      return (this.$refs.list as HTMLElement).querySelector('[data-list-row][aria-current]')
    },
    step(event: KeyboardEvent, by: number): void {
      const rows = [
        ...(this.$refs.list as HTMLElement).querySelectorAll<HTMLElement>('[data-list-row]'),
      ]
      const at = rows.indexOf(event.target as HTMLElement)
      if (at < 0) return
      event.preventDefault()
      const next = rows[at + by]
      next?.focus()
      // Alone on the page the detail would take the list's place.
      if (this.shows(this.$refs.detail as HTMLElement)) next?.click()
    },
  },
}
</script>

<style scoped>
.list-detail {
  container-type: inline-size;
}

.list-detail__body {
  display: grid;
  grid-template-columns: minmax(320px, 5fr) minmax(0, 7fr);
  align-items: start;
  gap: 20px;
}

/* Clear of the bar at the bottom when it is gone on to. */
.list-detail__list :deep([data-list-row]) {
  scroll-margin: 80px 0 96px;
}

/* Stays beside a long list; one longer than the window scrolls by itself. */
.list-detail__detail {
  position: sticky;
  top: calc(var(--v-layout-top, 0px) + 12px);
  max-height: calc(100dvh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px) - 96px);
  overflow-y: auto;
  outline: none;
  scroll-margin: calc(var(--v-layout-top, 0px) + 12px) 0 80px;
}

.list-detail__back {
  display: none;
  margin: -6px 0 8px -8px;
}

@container (max-width: 760px) {
  .list-detail__body {
    grid-template-columns: minmax(0, 1fr);
  }

  .list-detail__body--opened > .list-detail__list,
  .list-detail__body:not(.list-detail__body--opened) > .list-detail__detail {
    display: none;
  }

  .list-detail__detail {
    position: static;
    max-height: none;
    overflow: visible;
  }

  .list-detail__back {
    display: block;
  }
}
</style>
