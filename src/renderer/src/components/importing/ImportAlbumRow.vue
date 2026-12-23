<template>
  <div class="import-row">
    <v-checkbox-btn
      v-if="tickable"
      :model-value="ticked"
      :aria-label="$t('importing.pick', { name })"
      color="primary"
      density="compact"
      class="import-row__tick"
      @update:model-value="$emit('tick', !!$event)"
    />
    <component
      :is="canOpen ? 'router-link' : 'div'"
      v-bind="canOpen ? { to: { name: 'import-album', params: { id: album.id } } } : {}"
      class="import-row__album"
    >
      <span class="import-row__cover">
        <img v-if="cover" :src="cover" alt="" class="import-row__image" />
        <v-icon v-else icon="mdi-album" size="22" />
      </span>
      <span class="import-row__text">
        <span class="import-row__name">{{ name }}</span>
        <span class="text-body-small text-medium-emphasis">{{ line }}</span>
      </span>
      <span
        class="text-body-small import-row__state"
        :class="refusal ? 'text-error' : 'text-medium-emphasis'"
        :role="refusal ? 'alert' : undefined"
      >
        {{ refusal || state }}
      </span>
      <v-icon v-if="canOpen" icon="mdi-chevron-right" size="20" class="import-row__open" />
    </component>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import {
  describeImportRefusal,
  importGroup,
  songsToTake,
  type ImportAlbum,
} from '@/services/connect/importing'
import { editionCover } from '@/services/library/editionCovers'

/** One album in the import folder: which one it is, and in a few words what
 * is special about it. Everything else is on its page. */
export default {
  name: 'ImportAlbumRow',
  props: {
    album: { type: Object as PropType<ImportAlbum>, required: true },
    /** The library it would go to, 0 while that is not known. */
    library: { type: Number, required: true },
    /** Why it was refused just now. */
    refused: { type: String, default: '' },
    tickable: { type: Boolean, default: false },
    ticked: { type: Boolean, default: false },
  },
  emits: { tick: (on: boolean) => typeof on === 'boolean' },
  data() {
    return { cover: '', left: new AbortController() }
  },
  computed: {
    name(): string {
      return this.album.name || this.album.folder || this.$t('tagging.unnamed')
    },
    line(): string {
      const { artist, year, songs } = this.album
      return [artist, year || '', this.$t('tagging.match.songCount', { n: this.$n(songs) }, songs)]
        .filter(Boolean)
        .join(' · ')
    },
    canOpen(): boolean {
      return this.album.state === 'ready' || this.album.state === 'failed'
    },
    /** What sets it apart from the others in its group. */
    state(): string {
      const { album, library } = this
      const there = album.there[library] ?? 0
      const better = album.better[library] ?? 0
      switch (importGroup(album, library)) {
        case 'new': {
          const n = songsToTake(album, library)
          return there ? this.$t('importing.state.some', { n: this.$n(n), there }, n) : ''
        }
        case 'better':
          return this.$t('importing.state.better', { n: this.$n(better) }, better)
        case 'check':
          return this.doubts
        default:
          return ''
      }
    },
    doubts(): string {
      const { matching, match, unreadable } = this.album
      const lines =
        matching === 'found'
          ? (match?.doubts ?? []).map(({ kind, have, of }) =>
              this.$t(`importing.doubt.${kind}`, { have: this.$n(have), of: this.$n(of) }, have),
            )
          : [this.$t(`importing.matching.${matching}`)]
      if (unreadable) {
        lines.push(this.$t('importing.unreadable', { n: this.$n(unreadable) }, unreadable))
      }
      return lines.join(' · ')
    },
    refusal(): string {
      if (this.refused) return this.refused
      const { state, error, detail } = this.album
      return state === 'failed' ? describeImportRefusal(error, detail, this.$t) : ''
    },
    release(): string {
      return this.album.match?.release ?? ''
    },
  },
  watch: {
    // Only the rows on screen exist, and one is given another album as the
    // list scrolls.
    release: {
      immediate: true,
      handler() {
        void this.loadCover()
      },
    },
  },
  beforeUnmount() {
    this.left.abort()
  },
  methods: {
    async loadCover(): Promise<void> {
      const { release } = this
      this.left.abort()
      this.left = new AbortController()
      const { signal } = this.left
      this.cover = ''
      if (!release) return
      try {
        const cover = await editionCover(release, signal)
        if (!signal.aborted) this.cover = cover
      } catch (error) {
        // Only there to recognise the album by.
        if (!signal.aborted) console.warn('[importing] no small cover:', error)
      }
    },
  },
}
</script>

<style scoped>
.import-row {
  display: flex;
  align-items: center;
  gap: 4px;
  min-height: 64px;
  padding-inline: 12px 18px;
  border-bottom: 1px solid var(--beacon-hairline);
}

.import-row:hover {
  background: var(--beacon-hover);
}

.import-row__tick {
  flex: none;
}

.import-row__album {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 14px;
  min-width: 0;
  padding-block: 8px;
  color: inherit;
  text-decoration: none;
}

.import-row__album:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.import-row__cover {
  display: grid;
  flex: none;
  place-items: center;
  width: 44px;
  height: 44px;
  margin-inline-start: 6px;
  overflow: hidden;
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.35);
}

.import-row__image {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.import-row__text {
  display: flex;
  flex: 1 1 50%;
  flex-direction: column;
  min-width: 0;
}

.import-row__text > * {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.import-row__name {
  font-weight: 600;
}

.import-row__state {
  flex: 0 1 auto;
  max-width: 50%;
  text-align: end;
  overflow-wrap: anywhere;
}

.import-row__open {
  flex: none;
  opacity: 0.5;
}
</style>
