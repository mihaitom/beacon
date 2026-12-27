<template>
  <dl class="sort-places">
    <div class="sort-places__place">
      <dt class="eyebrow-label">{{ $t('tools.sort.now') }}</dt>
      <dd class="sort-places__about">
        <span class="sort-places__album">{{ song.album }}</span>
        <span v-if="song.now" class="text-body-small text-medium-emphasis">
          {{ aboutOf(song.now) }}
        </span>
        <span v-if="verdict" class="text-body-small sort-places__verdict">
          <v-icon :icon="right ? 'mdi-check' : 'mdi-information-outline'" size="16" />
          {{ verdict }}
        </span>
        <router-link v-if="page" :to="page.to" class="text-body-small sort-places__open">
          {{ page.title }}
        </router-link>
      </dd>
    </div>
    <div class="sort-places__place">
      <template v-if="target">
        <dt class="eyebrow-label">{{ $t(`tools.sort.${suggested ? 'there' : 'goes'}`) }}</dt>
        <dd class="sort-places__about">
          <span class="sort-places__album">{{ target.albumArtist }} - {{ target.album }}</span>
          <span class="text-body-small text-medium-emphasis">{{ aboutOf(target) }}</span>
          <span class="text-body-small sort-places__verdict">
            <v-icon :icon="taken ? 'mdi-information-outline' : 'mdi-check'" size="16" />
            {{ room }}
          </span>
          <span v-if="suggested && !taken" class="text-body-small">{{ difference }}</span>
        </dd>
      </template>
      <template v-else-if="alone">
        <dt class="eyebrow-label">{{ $t('tools.sort.goes') }}</dt>
        <dd class="sort-places__about">
          <span class="sort-places__album">{{ song.by?.name }} - {{ aloneName }}</span>
          <span class="text-body-small text-medium-emphasis">
            {{ $t('tools.sort.aloneAlbum') }}
          </span>
        </dd>
      </template>
      <dd v-else-if="song.why === 'best'" class="text-body-small text-medium-emphasis">
        {{ $t('tools.sort.noBetter') }}
      </dd>
    </div>
  </dl>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import type { SortSong, SortTarget } from '@/services/connect/artistSort'
import { sortDifference } from '@/services/library/artistSorting'
import { releaseTypeName } from '@/services/library/releaseTypes'
import { formatDuration } from '@/services/library/songFormat'

/** Where a song of a sorting is, whether it is right there, and where it
 * would go. */
export default {
  name: 'SortPlaces',
  props: {
    song: { type: Object as PropType<SortSong>, required: true },
    aloneName: { type: String, default: '' },
  },
  computed: {
    /** Only to be decided about, as it may be another version. */
    suggested(): boolean {
      return this.song.why === 'there' || (this.song.why !== 'moves' && Boolean(this.song.maybe))
    },
    target(): SortTarget | null {
      const { why, to, maybe } = this.song
      return (why === 'moves' || why === 'there' ? to : maybe) ?? null
    },
    alone(): boolean {
      return this.song.why === 'alone'
    },
    compilation(): boolean {
      const { now } = this.song
      return Boolean(now && (now.various || now.types.includes('Compilation')))
    },
    right(): boolean {
      return this.song.fits === 'listed' && !this.compilation
    },
    verdict(): string {
      const { fits, now, duration } = this.song
      if (!fits || this.song.why === 'unheard') return ''
      const what = fits === 'listed' && this.compilation ? 'compilation' : fits
      return this.$t(`tools.sort.fits.${what}`, {
        length: formatDuration(now?.length ?? 0) ?? '',
        yours: formatDuration(duration) ?? '',
      })
    },
    taken(): boolean {
      return this.song.why === 'there'
    },
    /** Whether its track there is free. */
    room(): string {
      const what = this.taken ? 'taken' : 'free'
      const [disc, before] = this.target?.at ?? []
      if (typeof before !== 'number') return this.$t(`tools.sort.room.${what}`)
      const track = String(before + 1)
      return this.$t(`tools.sort.room.${what}Track`, {
        track: (disc ?? 1) > 1 ? `${disc}-${track}` : track,
      })
    },
    difference(): string {
      const { song, target } = this
      return target ? sortDifference(song, target, this.$t) : ''
    },
    page(): { to: RouteLocationRaw; title: string } | null {
      const { why, albumId } = this.song
      if (why === 'gone') return null
      if (why === 'strange' || why === 'unheard')
        return { to: { name: 'sound-check' }, title: this.$t('tools.sort.openCheck') }
      return {
        to: { name: 'album-detail', params: { id: albumId } },
        title: this.$t('tools.sort.openAlbum'),
      }
    },
  },
  methods: {
    aboutOf({ date, types, of, have }: SortTarget): string {
      return [
        date.slice(0, 4),
        types.map((type) => releaseTypeName(type, this.$t, this.$te)).join(' + '),
        of ? this.$t('tools.sort.tracks', { n: this.$n(Math.min(have, of)), of: this.$n(of) }) : '',
      ]
        .filter(Boolean)
        .join(' · ')
    },
  },
}
</script>

<style scoped>
.sort-places {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 260px), 1fr));
  gap: 16px 32px;
  margin: 0;
}

.sort-places__place,
.sort-places__about {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
}

.sort-places__album {
  font-weight: 600;
}

.sort-places__verdict {
  display: flex;
  align-items: flex-start;
  gap: 6px;
}

.sort-places__open {
  align-self: flex-start;
  color: rgb(var(--v-theme-primary));
}
</style>
