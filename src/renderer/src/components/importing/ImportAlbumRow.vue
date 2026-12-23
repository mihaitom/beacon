<template>
  <li v-intersect.once="onSeen" class="import-row">
    <span class="import-row__cover">
      <img v-if="cover" :src="cover" alt="" class="import-row__image" />
      <v-icon v-else icon="mdi-album" size="28" />
    </span>
    <div class="import-row__text">
      <component
        :is="canOpen ? 'router-link' : 'span'"
        v-bind="canOpen ? { to: { name: 'import-album', params: { id: album.id } } } : {}"
        class="import-row__name"
      >
        {{ name }}
      </component>
      <p class="text-body-small text-medium-emphasis">{{ line }}</p>
      <p v-if="album.folder && album.folder !== name" class="text-body-small text-medium-emphasis">
        {{ album.folder }}
      </p>
      <p v-for="doubt in doubts" :key="doubt" class="text-body-small text-warning">{{ doubt }}</p>
      <p v-if="there" class="text-body-small text-medium-emphasis">
        {{ songs ? $t('importing.there', { n: $n(there) }, there) : $t('importing.allThere') }}
      </p>
      <p v-if="better" class="text-body-small import-row__better">
        {{ $t('importing.better', { n: $n(better) }, better) }}
      </p>
      <p v-if="refusal" class="text-body-small text-error" role="alert">{{ refusal }}</p>
    </div>
    <div v-if="underway" class="import-row__progress">
      <span class="text-body-small text-medium-emphasis">
        {{
          album.state === 'queued'
            ? $t('importing.queued')
            : $t('importing.adding', { done: $n(album.done), total: $n(album.total) })
        }}
      </span>
      <v-progress-linear
        v-if="album.state === 'taking'"
        :model-value="album.total ? (album.done / album.total) * 100 : 0"
        :indeterminate="!album.done"
        color="primary"
        rounded
        :aria-label="name"
      />
    </div>
    <div v-else-if="canOpen" class="import-row__actions">
      <v-btn
        v-if="songs && canAdd"
        variant="text"
        rounded="pill"
        :disabled="busy"
        @click="$emit('take', false)"
      >
        {{ $t('importing.asItIs') }}
      </v-btn>
      <v-btn
        variant="tonal"
        rounded="pill"
        :to="{ name: 'import-album', params: { id: album.id } }"
      >
        {{ $t('importing.check') }}
      </v-btn>
      <v-btn
        v-if="songs && canAdd && album.match?.clear"
        color="primary"
        variant="flat"
        rounded="pill"
        :disabled="busy"
        @click="$emit('take', true)"
      >
        {{ $t('importing.add') }}
      </v-btn>
    </div>
  </li>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { describeImportRefusal, songsToTake, type ImportAlbum } from '@/services/connect/importing'
import { editionCover } from '@/services/library/editionCovers'
import { formatDuration, formatSize } from '@/services/library/songFormat'

/** One album in the import folder: what it is taken for, what speaks
 * against that, and what can be done with it. */
export default {
  name: 'ImportAlbumRow',
  props: {
    album: { type: Object as PropType<ImportAlbum>, required: true },
    /** The library it would go to, 0 while that is not known. */
    library: { type: Number, required: true },
    /** Why it was refused just now. */
    refused: { type: String, default: '' },
    busy: { type: Boolean, default: false },
  },
  emits: { take: (matched: boolean) => typeof matched === 'boolean' },
  data() {
    return { cover: '', seen: false, left: new AbortController() }
  },
  computed: {
    name(): string {
      return this.album.name || this.album.folder || this.$t('tagging.unnamed')
    },
    line(): string {
      const { artist, year, songs, formats, duration, size } = this.album
      return [
        artist,
        year || '',
        this.$t('tagging.match.songCount', { n: this.$n(songs) }, songs),
        formats.join(', '),
        formatDuration(duration),
        formatSize(size),
      ]
        .filter(Boolean)
        .join(' · ')
    },
    canOpen(): boolean {
      return this.album.state === 'ready' || this.album.state === 'failed'
    },
    canAdd(): boolean {
      return this.library > 0
    },
    underway(): boolean {
      return this.album.state === 'queued' || this.album.state === 'taking'
    },
    there(): number {
      return this.album.there[this.library] ?? 0
    },
    /** Reason enough to open an album the library has. */
    better(): number {
      return this.canOpen ? (this.album.better[this.library] ?? 0) : 0
    },
    /** How many a library could still get. */
    songs(): number {
      return songsToTake(this.album, this.library)
    },
    /** Why it is worth a look, in words. */
    doubts(): string[] {
      if (!this.canOpen) return []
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
      return lines
    },
    refusal(): string {
      if (this.refused) return this.refused
      const { state, error, detail } = this.album
      return state === 'failed' ? describeImportRefusal(error, detail, this.$t) : ''
    },
    release(): string {
      return this.album.match?.release.id ?? ''
    },
  },
  watch: {
    release() {
      void this.loadCover()
    },
  },
  beforeUnmount() {
    this.left.abort()
  },
  methods: {
    /** Of hundreds of albums, only the covers looked at are fetched. */
    onSeen(seen: boolean): void {
      if (!seen || this.seen) return
      this.seen = true
      void this.loadCover()
    },
    async loadCover(): Promise<void> {
      const { release } = this
      this.left.abort()
      this.left = new AbortController()
      const { signal } = this.left
      this.cover = ''
      if (!release || !this.seen) return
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
  gap: 16px;
  padding: 12px 18px;
}

.import-row + .import-row {
  border-top: 1px solid var(--beacon-hairline);
}

.import-row__cover {
  display: grid;
  flex: none;
  place-items: center;
  width: 64px;
  height: 64px;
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
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}

.import-row__name {
  color: inherit;
  font-weight: 600;
  text-decoration: none;
}

a.import-row__name:hover {
  text-decoration: underline;
}

a.import-row__name:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.import-row__better {
  color: rgb(var(--v-theme-primary));
}

.import-row__progress {
  display: flex;
  flex: 0 1 220px;
  flex-direction: column;
  gap: 6px;
}

.import-row__actions {
  display: flex;
  flex: none;
  gap: 8px;
}

/* Measured on the tools page. */
@container (max-width: 879px) {
  .import-row {
    flex-wrap: wrap;
  }

  .import-row__text {
    flex-basis: calc(100% - 80px);
  }

  .import-row__actions {
    flex-wrap: wrap;
  }
}
</style>
