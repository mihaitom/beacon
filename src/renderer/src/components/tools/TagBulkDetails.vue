<template>
  <div class="bulk-details">
    <p v-if="loose" class="text-body-medium bulk-details__loose">
      {{ $t('tagging.bulk.looseText') }}
    </p>
    <template v-else>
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
            </template>
            <span v-else class="text-body-small text-medium-emphasis" role="status">
              {{
                $t(
                  loading ? 'common.loading' : `tagging.bulk.${failed ? 'matchUnread' : 'noMatch'}`,
                )
              }}
            </span>
          </dd>
        </div>
      </dl>
      <div v-if="reasons.length" class="bulk-details__about">
        <h3 class="eyebrow-label">{{ $t('tagging.bulk.against') }}</h3>
        <ul class="text-body-small bulk-details__reasons">
          <li v-for="reason in reasons" :key="reason">{{ reason }}</li>
        </ul>
      </div>
      <p v-if="changes" class="text-body-small">
        {{ $t('tagging.bulk.changes', { fields: changes }) }}
      </p>
    </template>
    <div class="bulk-details__buttons">
      <v-btn
        v-if="searched"
        :to="{ name: 'tag-songs', params: { id: album.id } }"
        :variant="loose ? 'flat' : 'text'"
        :color="loose ? 'primary' : undefined"
        rounded="pill"
        size="small"
        class="bulk-details__single"
      >
        {{ $t('tagging.single.title') }}
      </v-btn>
      <v-btn
        :to="page"
        :variant="loose ? 'text' : 'tonal'"
        rounded="pill"
        size="small"
        class="bulk-details__page"
      >
        {{ $t('tagging.bulk.openPage') }}
      </v-btn>
    </div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import { getBulkRelease, isLoose, type BulkAlbum, type BulkMode } from '@/services/connect/tagBulk'
import { tagFieldLabel, type ReleaseCandidate } from '@/services/connect/tagging'
import { releaseTypeName } from '@/services/library/releaseTypes'
import { groupsOf } from '@/services/library/tagEditing'

/** An album of the run beside what was found for it, everything that speaks
 * against that, and what would change. */
export default {
  name: 'TagBulkDetails',
  props: {
    album: { type: Object as PropType<BulkAlbum>, required: true },
    mode: { type: String as PropType<BulkMode>, required: true },
    /** Where it can be looked at song by song. */
    page: { type: Object as PropType<RouteLocationRaw>, required: true },
    reasons: { type: Array as PropType<string[]>, default: () => [] },
  },
  data() {
    return { release: null as ReleaseCandidate | null, loading: false, failed: false }
  },
  computed: {
    loose(): boolean {
      return isLoose(this.album)
    },
    /** Whose songs may be from somewhere else: nothing sure was found. */
    searched(): boolean {
      const { state, clear } = this.album
      return this.loose || state === 'none' || (state === 'found' && !clear)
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
    /** What a match would change; nothing to say once that is done. */
    changes(): string {
      const { album, mode } = this
      if (album.state !== 'found') return ''
      const names = groupsOf(album[mode].fields).map((field) => tagFieldLabel(field, this.$t))
      if (album[mode].cover) names.push(this.$t('tagging.cover.title'))
      return names.join(', ')
    },
  },
  watch: {
    'album.release': { immediate: true, handler: 'load' },
  },
  methods: {
    songs(n: number): string {
      return this.$t('tagging.match.songCount', { n: this.$n(n) }, n)
    },
    async load(): Promise<void> {
      const { id, release } = this.album
      this.release = null
      this.failed = false
      const wanted = Boolean(release) && !this.loose
      this.loading = wanted
      if (!wanted) return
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
  gap: 14px;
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

.bulk-details__loose {
  max-width: 70ch;
}

.bulk-details__buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

/* What is mostly wanted comes first. */
.bulk-details__single.v-btn--variant-text {
  order: 1;
}
</style>
