<template>
  <div v-if="allowed" class="sort-artists">
    <header class="sort-artists__head">
      <v-btn
        variant="text"
        rounded="pill"
        prepend-icon="mdi-arrow-left"
        class="sort-artists__back"
        :to="{ name: 'tools', params: { tool: 'tags' } }"
      >
        {{ $t('tools.tabs.tags') }}
      </v-btn>
      <h1 class="page-title">{{ $t('tools.sort.artists.title') }}</h1>
      <p class="text-body-medium text-medium-emphasis sort-artists__intro">
        {{ $t('tools.sort.artists.intro') }}
      </p>
    </header>

    <section v-if="underway" class="beacon-panel sort-artists__underway">
      <p class="text-body-medium sort-artists__say">
        {{
          $t(`tools.sort.artists.${writing ? 'otherWrites' : 'openResult'}`, {
            name: underway.artist,
          })
        }}
      </p>
      <v-btn variant="tonal" rounded="pill" :to="{ name: 'sort-artist' }">
        {{ $t('tagging.bulk.show') }}
      </v-btn>
    </section>

    <div v-if="!artists && !failure" class="sort-artists__waiting" role="status">
      <v-progress-circular indeterminate color="primary" :aria-label="$t('common.loading')" />
    </div>
    <p v-else-if="!artists" class="text-body-medium text-error" role="alert">{{ failure }}</p>
    <empty-state
      v-else-if="!artists.length"
      icon="mdi-check-circle-outline"
      :title="$t('tools.sort.artists.none')"
    />
    <template v-else>
      <section class="beacon-panel sort-artists__how">
        <h2 class="eyebrow-label panel-title">{{ $t('tools.sort.options') }}</h2>
        <sort-how v-model:way="way" :ways="['join', 'fresh']" />
      </section>
      <album-worklist
        :label="$t('tools.sort.artists.title')"
        :tabs="tabs"
        :group="group"
        :albums="of[group]"
        :text-of="({ name }: TidyArtist) => name"
        tickable
        :hint="$t(`tools.sort.artists.hints.${group}`)"
        :failure="failure"
        picked-key="tools.sort.artists.picked"
        no-hits-key="tools.sort.artists.noHits"
        @open="open"
      >
        <template #controls="{ picked, shown }">
          <v-btn
            color="primary"
            variant="flat"
            rounded="pill"
            :disabled="writing || !acting(picked, shown).length"
            :loading="sending"
            @click="start(acting(picked, shown))"
          >
            {{ count('start', acting(picked, shown).length) }}
          </v-btn>
        </template>
        <template #row="{ album: artist, current, open: show, ticked, tick }">
          <list-row
            :name="artist.name"
            :state="reasons(artist).join(' · ')"
            opens
            :current="current"
            tickable
            :ticked="ticked"
            @open="show"
            @tick="tick"
          >
            <template #cover><cover-art :cover-art-id="artist.coverArt" :size="44" /></template>
          </list-row>
        </template>
        <template #detail="{ album: artist }">
          <div class="sort-artists__detail">
            <header>
              <h3 class="text-title-large"><name-and-artist :name="artist.name" /></h3>
              <p class="text-body-medium text-medium-emphasis">
                {{ count('songs', artist.songs) }}
              </p>
            </header>
            <ul class="sort-artists__reasons">
              <li v-for="reason in reasons(artist)" :key="reason" class="text-body-medium">
                {{ reason }}
              </li>
            </ul>
            <div class="sort-artists__buttons">
              <v-btn
                variant="tonal"
                rounded="pill"
                :to="{ name: 'sort-artist', query: { artist: artist.id, name: artist.name } }"
              >
                {{ $t('tools.sort.artists.only') }}
              </v-btn>
              <v-btn
                variant="tonal"
                rounded="pill"
                :to="{ name: 'artist-detail', params: { id: artist.id } }"
              >
                {{ $t('tools.sort.artists.page') }}
              </v-btn>
              <v-btn variant="text" rounded="pill" :disabled="sending" @click="leave(artist)">
                {{ $t('tools.steps.leave') }}
              </v-btn>
            </div>
          </div>
        </template>
      </album-worklist>
    </template>
    <ask-dialog ref="ask" />
  </div>
</template>

<script lang="ts">
import AskDialog from '@/components/AskDialog.vue'
import EmptyState from '@/components/EmptyState.vue'
import CoverArt from '@/components/library/CoverArt.vue'
import AlbumWorklist, { type WorkGroup } from '@/components/tools/AlbumWorklist.vue'
import ListRow from '@/components/tools/ListRow.vue'
import NameAndArtist from '@/components/tools/NameAndArtist.vue'
import SortHow from '@/components/tools/SortHow.vue'
import type { SortRun } from '@/services/connect/artistSort'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import { describeTagError } from '@/services/connect/tagging'
import { leaveTidy, openTidyArtists, type TidyArtist } from '@/services/connect/tidySteps'
import {
  isSortOpen,
  sortLookUpTime,
  sortReasons,
  sortWayOptions,
  type SortWay,
} from '@/services/library/artistSorting'
import { editsTags } from '@/services/library/tagEditing'
import { useArtistSortStore } from '@/stores/artistSort'
import { useTidyStepsStore } from '@/stores/tidySteps'

const GROUPS = ['all', 'doubles', 'scattered'] as const
type Group = (typeof GROUPS)[number]

/** The artists there is something to sort for, and sorting many of them in one
 * go (docs/plans/sorting-many-artists.md). What comes of it is shown by
 * SortArtistView.vue. The group is in the address: the preview of new names
 * leads to the albums that are there twice. */
export default {
  name: 'SortArtistsView',
  components: {
    AlbumWorklist,
    AskDialog,
    CoverArt,
    EmptyState,
    ListRow,
    NameAndArtist,
    SortHow,
  },
  data() {
    return {
      artists: null as TidyArtist[] | null,
      /** The one that moves the least. */
      way: 'join' as SortWay,
      sending: false,
      failure: '',
      // Which question is the last: an earlier one answers for nobody.
      asked: 0,
    }
  },
  computed: {
    allowed(): boolean {
      return editsTags()
    },
    store() {
      return useArtistSortStore()
    },
    writing(): boolean {
      return this.store.writing
    },
    /** A run that a new one would take the place of. */
    underway(): SortRun | null {
      const run = this.store.run as SortRun | null
      return run && isSortOpen(run) ? run : null
    },
    of(): Record<Group, TidyArtist[]> {
      const all = this.artists ?? []
      return {
        all,
        doubles: all.filter(({ doubles }) => doubles),
        scattered: all.filter(({ scattered }) => scattered),
      }
    },
    tabs(): WorkGroup[] {
      return GROUPS.map((key) => ({
        key,
        title: this.$t(`tools.sort.artists.groups.${key}`),
        count: this.of[key].length,
      })).filter(({ count }) => count)
    },
    group(): Group {
      const { group } = this.$route.query
      return GROUPS.find((key) => key === group && this.of[key].length) ?? 'all'
    },
  },
  created() {
    if (!this.allowed) {
      void this.$router.replace({ name: 'home' })
      return
    }
    this.store.watch()
    void this.load()
  },
  mounted() {
    this.$emitter.on('tagsChanged', this.load)
  },
  unmounted() {
    this.$emitter.off('tagsChanged', this.load)
    if (this.allowed) this.store.unwatch()
  },
  methods: {
    count(key: string, n: number): string {
      return this.$t(`tools.sort.artists.${key}`, { n: this.$n(n) }, n)
    },
    reasons(artist: TidyArtist): string[] {
      return sortReasons(artist, this.$t, this.$n)
    },
    /** All that are shown, unless some are picked. */
    acting(picked: TidyArtist[], shown: TidyArtist[]): TidyArtist[] {
      return picked.length ? picked : shown
    },
    open(group: string): void {
      void this.$router.replace({ query: group === 'all' ? {} : { group } })
    },
    async load(): Promise<void> {
      const mine = ++this.asked
      try {
        const artists = await openTidyArtists()
        if (mine !== this.asked) return
        this.artists = artists
        this.failure = ''
      } catch (error) {
        if (mine !== this.asked) return
        console.warn('[sorting] the artists were not read:', error)
        this.failure = this.$t('tools.sort.artists.unread')
      }
    },
    async start(artists: TidyArtist[]): Promise<void> {
      const { underway, way } = this
      const songs = artists.reduce((sum, one) => sum + one.songs, 0)
      const { ask } = this.$refs.ask as InstanceType<typeof AskDialog>
      const sure = await ask({
        title: this.count('ask', artists.length),
        lines: [
          this.$t('tools.sort.artists.askLookUp', {
            n: this.$n(songs),
            time: sortLookUpTime(songs, this.$i18n.locale),
          }),
          this.$t('tools.sort.artists.askAfter'),
          ...(underway
            ? [this.$t('tools.sort.artists.openResult', { name: underway.artist })]
            : []),
        ],
        confirm: this.$t('tools.sort.artists.askYes'),
        cancel: this.$t('common.cancel'),
      })
      if (!sure) return
      const done = await this.act(() =>
        this.store.start(
          artists.map(({ id }) => id),
          { compilations: '', whole: false, alone: '', ...sortWayOptions(way) },
        ),
      )
      if (done) void this.$router.push({ name: 'sort-artist' })
    },
    async leave({ id }: TidyArtist): Promise<void> {
      const done = await this.act(() =>
        useTidyStepsStore().change(() => leaveTidy('artists', id, true)),
      )
      if (done) this.artists = (this.artists ?? []).filter((artist) => artist.id !== id)
    },
    async act(what: () => Promise<void>): Promise<boolean> {
      this.sending = true
      this.failure = ''
      try {
        await what()
        return true
      } catch (error) {
        console.error('[sorting]', error)
        this.failure =
          ownLibraryErrorKey(error) === 'too_many_songs'
            ? this.$t('tools.sort.artists.tooMany')
            : describeTagError(error, this.$t)
        return false
      } finally {
        this.sending = false
      }
    },
  },
}
</script>

<style scoped>
.sort-artists {
  display: flex;
  flex-direction: column;
  gap: 20px;
  height: calc(100dvh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px));
  /* v-virtual-scroll measures how far down its list begins from here. */
  position: relative;
  padding: 16px 24px 32px;
  overflow-y: auto;
  overscroll-behavior: contain;
  --list-detail-top: 12px;
}

/* A column with a height would squeeze the list rather than scroll. */
.sort-artists > * {
  flex: none;
  width: 100%;
  max-width: 1400px;
}

.sort-artists__head {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.sort-artists__back {
  align-self: flex-start;
}

.sort-artists__intro {
  max-width: 80ch;
}

.sort-artists__underway {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 16px;
}

.sort-artists__say {
  flex: 1 1 300px;
}

.sort-artists__waiting {
  display: grid;
  place-items: center;
  padding: 48px;
}

.sort-artists__how,
.sort-artists__detail {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.sort-artists__reasons {
  padding-inline-start: 20px;
}

.sort-artists__buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
</style>
