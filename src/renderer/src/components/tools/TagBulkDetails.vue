<template>
  <div class="bulk-details">
    <header>
      <h3 class="text-title-large">
        <name-and-artist :name="album.name || $t('tagging.unnamed')" :artist="album.artist" />
      </h3>
      <p class="text-body-medium text-medium-emphasis">{{ bulkLine(album, $t, $n) }}</p>
    </header>
    <p v-if="refusal" class="text-body-medium text-error">{{ refusal }}</p>
    <p v-if="stage" class="text-body-medium">{{ stage }}</p>
    <dl class="bulk-details__sides">
      <div class="bulk-details__side">
        <dt class="eyebrow-label">{{ $t('tagging.bulk.yours') }}</dt>
        <dd class="bulk-details__about">
          <span class="bulk-details__name">{{ album.name || $t('tagging.unnamed') }}</span>
          <span class="text-body-small text-medium-emphasis">{{ yours }}</span>
        </dd>
      </div>
      <div class="bulk-details__side">
        <dt class="eyebrow-label">{{ $t('tagging.bulk.match') }}</dt>
        <dd class="bulk-details__about">
          <template v-if="release">
            <span class="bulk-details__name">{{ release.title }}</span>
            <span class="text-body-small text-medium-emphasis">{{ theirs }}</span>
            <span v-if="edition" class="text-body-small text-medium-emphasis">{{ edition }}</span>
            <bulk-cover v-if="newCover" :key="release.id" :release="release" />
          </template>
          <span v-else class="text-body-small text-medium-emphasis" role="status">
            {{
              $t(loading ? 'common.loading' : `tagging.bulk.${failed ? 'matchUnread' : 'noMatch'}`)
            }}
          </span>
        </dd>
      </div>
    </dl>
    <div v-if="reasons.length" class="bulk-details__about">
      <p class="eyebrow-label">{{ $t('tagging.bulk.against') }}</p>
      <ul class="text-body-small bulk-details__reasons">
        <li v-for="reason in reasons" :key="reason">{{ reason }}</li>
      </ul>
    </div>
    <p v-if="changes" class="text-body-small">
      {{ $t('tagging.bulk.changes', { fields: changes }) }}
      <template v-if="inSongs">({{ inSongs }})</template>
    </p>
    <div class="bulk-details__buttons">
      <v-btn
        v-if="searched"
        :to="{ name: 'tag-songs', params: { id: album.id } }"
        variant="text"
        rounded="pill"
        class="bulk-details__single"
      >
        {{ $t('tagging.single.title') }}
      </v-btn>
      <v-btn :to="page" variant="tonal" rounded="pill" class="bulk-details__page">
        {{ $t('tagging.bulk.openPage') }}
      </v-btn>
      <v-btn
        v-if="album.state === 'done'"
        variant="text"
        rounded="pill"
        prepend-icon="mdi-undo"
        class="bulk-details__back"
        :disabled="busy"
        @click="$emit('back')"
      >
        {{ $t('tagging.bulk.unsettle') }}
      </v-btn>
      <v-btn
        v-if="splittable"
        variant="text"
        rounded="pill"
        prepend-icon="mdi-call-split"
        class="bulk-details__split"
        :disabled="busy"
        @click="$emit('split')"
      >
        {{ $t('tagging.bulk.split') }}
      </v-btn>
    </div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import BulkCover from '@/components/tools/BulkCover.vue'
import NameAndArtist from '@/components/tools/NameAndArtist.vue'
import type { RouteLocationRaw } from 'vue-router'
import {
  getBulkRelease,
  type BulkAlbum,
  type BulkMode,
  type BulkRelease,
} from '@/services/connect/tagBulk'
import {
  bulkAgainst,
  bulkChanges,
  bulkInSongs,
  bulkLine,
  bulkRefusal,
  bulkStage,
} from '@/services/library/bulkTelling'
import { releaseTypeName } from '@/services/library/releaseTypes'
import { SETTLED_MS } from './settled'

/** An album of the run beside what was found for it, everything that speaks
 * against that, and what would change. */
export default {
  name: 'TagBulkDetails',
  components: { BulkCover, NameAndArtist },
  props: {
    album: { type: Object as PropType<BulkAlbum>, required: true },
    mode: { type: String as PropType<BulkMode>, required: true },
    /** Something is being written or sent. */
    busy: { type: Boolean, default: false },
  },
  emits: { split: () => true, back: () => true },
  data() {
    return {
      release: null as BulkRelease | null,
      loading: false,
      failed: false,
      timer: undefined as ReturnType<typeof setTimeout> | undefined,
    }
  },
  computed: {
    refusal(): string {
      return bulkRefusal(this.album, this.$t)
    },
    stage(): string {
      return bulkStage(this.album, this.mode, this.$t)
    },
    reasons(): string[] {
      return bulkAgainst(this.album, this.mode, this.$t, this.$n)
    },
    inSongs(): string {
      return bulkInSongs(this.album, this.mode, this.$t, this.$n)
    },
    /** Where it can be looked at song by song. */
    page(): RouteLocationRaw {
      const { album, mode } = this
      // Once written they are one album, and the others are gone.
      const others =
        album.state === 'written'
          ? []
          : (album.parts ?? []).map(({ id }) => id).filter((id) => id !== album.id)
      const query = {
        ...(mode === 'all' ? { mode } : {}),
        ...(others.length ? { with: others } : {}),
      }
      return { name: 'tag-album', params: { id: album.id }, query }
    },
    splittable(): boolean {
      const { parts, state } = this.album
      return (parts?.length ?? 0) > 1 && (state === 'found' || state === 'failed')
    },
    /** Whose songs may be from somewhere else: nothing sure was found. */
    searched(): boolean {
      const { state, clear } = this.album
      return state === 'none' || (state === 'found' && !clear)
    },
    yours(): string {
      return [this.album.artist, this.songs(this.album.songs)].filter(Boolean).join(' · ')
    },
    theirs(): string {
      const { artist, trackCount } = this.release!
      return [artist, trackCount ? this.songs(trackCount) : ''].filter(Boolean).join(' · ')
    },
    edition(): string {
      const { date, country, types, formats, disambiguation } = this.release!
      const kind = types.map((type) => releaseTypeName(type, this.$t, this.$te)).join(' + ')
      return [date.slice(0, 4), kind, formats, country, disambiguation].filter(Boolean).join(' · ')
    },
    newCover(): boolean {
      const { album, mode } = this
      return album.state === 'found' && album[mode].cover
    },
    /** What a match would change; nothing to say once that is done. */
    changes(): string {
      const { album, mode } = this
      return album.state === 'found' ? bulkChanges(album, mode, this.$t).join(', ') : ''
    },
  },
  watch: {
    'album.release': {
      immediate: true,
      handler(release: string): void {
        clearTimeout(this.timer)
        this.release = null
        this.failed = false
        this.loading = Boolean(release)
        // Not for each one the arrow keys pass by.
        if (release) this.timer = setTimeout(() => void this.load(), SETTLED_MS)
      },
    },
  },
  beforeUnmount() {
    clearTimeout(this.timer)
  },
  methods: {
    bulkLine,
    songs(n: number): string {
      return this.$t('tagging.match.songCount', { n: this.$n(n) }, n)
    },
    async load(): Promise<void> {
      const { id, release } = this.album
      const still = (): boolean => this.album.id === id && this.album.release === release
      try {
        const found = await getBulkRelease(id)
        if (still()) this.release = found
      } catch (error) {
        console.warn('[tagging] the match was not read:', error)
        if (still()) this.failed = true
      } finally {
        if (still()) this.loading = false
      }
    },
  },
}
</script>

<style scoped>
.bulk-details {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.bulk-details__sides {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 260px), 1fr));
  gap: 16px 32px;
  margin: 0;
}

.bulk-details__side,
.bulk-details__about {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
}

.bulk-details__name {
  font-weight: 600;
}

.bulk-details__reasons {
  margin: 0;
  padding-inline-start: 18px;
}

.bulk-details__buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

/* What is mostly wanted comes first. */
.bulk-details__single,
.bulk-details__split {
  order: 1;
}
</style>
