<template>
  <div v-if="allowed" class="sort-artist">
    <header class="sort-artist__head">
      <v-btn
        v-if="several"
        variant="text"
        rounded="pill"
        prepend-icon="mdi-arrow-left"
        class="sort-artist__back"
        :to="{ name: 'sort-artists' }"
      >
        {{ $t('tools.sort.artists.back') }}
      </v-btn>
      <p class="eyebrow-label">
        {{ $t(several ? 'tools.sort.artists.title' : 'tools.sort.title') }}
      </p>
      <h1 class="page-title">{{ shownName }}</h1>
      <p class="text-body-medium text-medium-emphasis sort-artist__intro">
        {{ $t('tools.sort.intro') }}
        <router-link
          :to="{ name: 'settings', params: { tab: 'tags' } }"
          class="sort-artist__link"
          >{{ $t('tools.preferences') }}</router-link
        >
      </p>
    </header>

    <div v-if="!store.loaded && !store.failed" class="sort-artist__waiting" role="status">
      <v-progress-circular indeterminate color="primary" :aria-label="$t('common.loading')" />
    </div>
    <p v-else-if="store.failed && !store.loaded" class="text-body-medium text-error" role="alert">
      {{ $t('tools.sort.unreachable') }}
    </p>
    <empty-state
      v-else-if="!store.supported"
      icon="mdi-folder-music-outline"
      :title="$t('tools.sort.unsupported')"
    />
    <empty-state
      v-else-if="!run && !artistId"
      icon="mdi-folder-music-outline"
      :title="$t('tools.sort.none')"
    />
    <template v-else>
      <!-- Once there is a result, that comes first. -->
      <section v-if="foldsOptions" class="beacon-panel sort-artist__chosen">
        <h2 class="eyebrow-label">{{ $t('tools.sort.options') }}</h2>
        <strong class="text-body-large">{{ $t(`tools.sort.hows.${how}`) }}</strong>
        <v-btn
          variant="tonal"
          rounded="pill"
          size="small"
          prepend-icon="mdi-tune-variant"
          @click="changing = true"
        >
          {{ $t('tools.sort.change') }}
        </v-btn>
      </section>
      <section v-else-if="!(run && writing)" class="beacon-panel sort-artist__options">
        <h2 class="eyebrow-label panel-title">{{ $t('tools.sort.options') }}</h2>
        <sort-how
          :way="how"
          :ways="several ? ['join', 'fresh'] : ['fill', 'join', 'fresh']"
          :disabled="sending"
          @update:way="setOption(sortWayOptions($event))"
        />
        <p v-if="how !== 'join'" class="text-body-medium text-medium-emphasis sort-artist__intro">
          {{ rules }}
        </p>
        <!-- Joining goes by none of it. -->
        <v-btn
          v-if="how !== 'join'"
          variant="tonal"
          rounded="pill"
          size="small"
          prepend-icon="mdi-tune-variant"
          :append-icon="adjusting ? 'mdi-chevron-up' : 'mdi-chevron-down'"
          :aria-expanded="adjusting"
          @click="adjusting = !adjusting"
        >
          {{ $t('tools.sort.adjust') }}
        </v-btn>
        <template v-if="adjusting && how !== 'join'">
          <v-switch
            v-if="!options.fresh"
            :model-value="options.whole"
            :label="$t('tools.sort.whole')"
            :messages="$t('tools.sort.wholeHint')"
            color="primary"
            density="compact"
            @update:model-value="setOption({ whole: Boolean($event) })"
          />
          <div class="sort-artist__option">
            <span class="text-body-large">{{ $t('tools.sort.compilations') }}</span>
            <segmented-control
              :model-value="way"
              :options="ways"
              :label="$t('tools.sort.compilations')"
              @update:model-value="
                setOption({ compilations: $event as SortOptions['compilations'] })
              "
            />
            <p v-if="way" class="text-body-small text-medium-emphasis">
              {{ wayHint }}
            </p>
          </div>
          <v-switch
            v-if="way === 'dissolve' || !way"
            :model-value="Boolean(options.alone)"
            :label="$t('tools.sort.alone')"
            :messages="$t('tools.sort.aloneHint')"
            color="primary"
            density="compact"
            @update:model-value="setOption({ alone: $event ? $t('tools.sort.aloneName') : '' })"
          />
          <v-text-field
            v-if="options.alone"
            :model-value="options.alone"
            :label="$t('tools.sort.aloneLabel')"
            maxlength="60"
            variant="outlined"
            density="compact"
            hide-details
            class="sort-artist__name"
            @change="rename($event)"
          />
        </template>
      </section>

      <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>

      <section v-if="!run" class="beacon-panel sort-artist__start">
        <p v-if="other" class="text-body-medium">
          {{ $t(store.writing ? 'tools.sort.otherWrites' : 'tools.sort.other', { name: other }) }}
        </p>
        <p class="text-body-medium text-medium-emphasis">{{ $t('tools.sort.takes') }}</p>
        <div class="sort-artist__buttons">
          <v-btn
            color="primary"
            rounded="pill"
            prepend-icon="mdi-magnify"
            :disabled="store.writing"
            :loading="sending"
            @click="start"
          >
            {{ $t('tools.sort.start') }}
          </v-btn>
          <v-btn v-if="other" variant="text" rounded="pill" :to="{ name: 'sort-artist' }">
            {{ $t('tools.sort.showOther', { name: other }) }}
          </v-btn>
        </div>
      </section>

      <template v-else>
        <tool-progress
          v-if="run.state !== 'ready'"
          :title="headline"
          :line="line"
          :percent="percent"
          :bar="run.state !== 'stopped'"
        >
          <v-btn
            v-if="run.state === 'stopped'"
            color="primary"
            rounded="pill"
            :loading="sending"
            @click="act(() => store.resume())"
          >
            {{ $t('tools.sort.resume') }}
          </v-btn>
          <v-btn
            v-else
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-stop"
            :loading="sending"
            @click="act(() => store.stop())"
          >
            {{ $t('importing.stop') }}
          </v-btn>
        </tool-progress>

        <template v-if="placed">
          <div v-if="run.state === 'ready'" class="sort-artist__result">
            <h2 class="section-title">{{ sum }}</h2>
            <sort-album-sum v-if="counts" :counts="counts" :brief="several" />
            <p v-if="grouped.maybe.length" class="text-body-medium text-medium-emphasis">
              {{
                $t('tools.sort.decideSum', { n: $n(grouped.maybe.length) }, grouped.maybe.length)
              }}
            </p>
          </div>
          <div class="sort-artist__groups">
            <v-chip
              v-for="{ key, count } in groups"
              :key="key"
              :variant="key === group ? 'flat' : 'tonal'"
              :color="key === group ? 'primary' : undefined"
              :aria-pressed="key === group"
              @click="openGroup(key)"
            >
              {{ $t(`tools.sort.groups.${key}`) }}
              <strong class="sort-artist__count">{{ $n(count) }}</strong>
            </v-chip>
          </div>
          <p v-if="hint" class="text-body-medium text-medium-emphasis sort-artist__intro">
            {{ hint }}
            <router-link
              v-if="group === 'there'"
              :to="{ name: 'tools', params: { tool: 'duplicates' } }"
            >
              {{ $t('tools.sort.toDuplicates') }}
            </router-link>
          </p>
          <div v-if="group === 'maybe' && doubt" class="sort-artist__doubts">
            <segmented-control
              :model-value="doubt"
              :options="doubts"
              :label="$t('tools.sort.groups.maybe')"
              dense
              @update:model-value="openDoubt($event as SortDoubt)"
            />
            <!-- Not for many artists together: that is nothing to decide unseen. -->
            <template v-if="undecided.length > 1 && !several">
              <v-btn
                variant="text"
                rounded="pill"
                :disabled="writing || sending"
                class="sort-artist__keep-all"
                @click="choose(undecided, 'skip')"
              >
                {{ $t('tools.sort.keepAll', { n: $n(undecided.length) }) }}
              </v-btn>
              <v-btn
                v-if="tracks"
                :variant="doubt === 'near' ? 'tonal' : 'text'"
                rounded="pill"
                :disabled="writing || sending"
                class="sort-artist__move-all"
                @click="moveAll"
              >
                {{ $t('tools.sort.moveAll', { n: $n(tracks) }) }}
              </v-btn>
            </template>
          </div>
          <p
            v-if="group === 'maybe' && doubt"
            class="text-body-medium text-medium-emphasis sort-artist__intro"
          >
            {{ $t(`tools.sort.doubts.${doubt}Hint`) }}
          </p>
          <list-and-detail
            v-if="group && current"
            :opened="opened"
            :current="current"
            @close="opened = false"
          >
            <template #list>
              <div class="beacon-panel beacon-panel--flush">
                <template v-if="group === 'moves' && several">
                  <sort-artist-row
                    v-for="one in artists.slice(0, limit)"
                    :key="one.id"
                    :artist="one"
                    :current="one.id === current"
                    :fates="fates"
                    :locked="writing || sending"
                    @open="openRow(one.id)"
                    @skip="skip"
                  />
                </template>
                <template v-else-if="group === 'moves'">
                  <sort-album-row
                    v-for="album in albums.slice(0, limit)"
                    :key="album.key"
                    :album="album"
                    :current="album.key === current"
                    :alone-name="run.options.alone"
                    :fates="fates"
                    :locked="writing || sending"
                    @open="openRow(album.key)"
                    @skip="skip"
                    @contextmenu="openAlbumMenu($event, album.key)"
                  />
                </template>
                <template v-else>
                  <sort-song-row
                    v-for="song in shown.slice(0, limit)"
                    :key="song.id"
                    :song="song"
                    :current="song.id === current"
                    :refusal="refusalOf(song)"
                    :rival="rivalOf(song)"
                    @open="openRow(song.id)"
                    @contextmenu="openSongMenu($event, song)"
                  />
                </template>
              </div>
              <v-btn
                v-if="listed > limit"
                variant="tonal"
                rounded="pill"
                class="sort-artist__more"
                @click="limit += step"
              >
                {{ $t('tools.sort.more', { n: $n(listed - limit) }) }}
              </v-btn>
            </template>
            <template #detail>
              <sort-artist-detail
                v-if="artist"
                :key="artist.id"
                :artist="artist"
                :there="there"
                :fates="fates"
                :alone-name="run.options.alone"
                :locked="writing || sending"
                @skip="skip"
                @menu="openSongMenu"
              />
              <sort-album-detail
                v-else-if="album"
                :album="album"
                :album-id="there[album.key] ?? ''"
                :fates="fates"
                :alone-name="run.options.alone"
                :locked="writing || sending"
                @skip="skip"
                @menu="openSongMenu"
              />
              <sort-song-detail
                v-else-if="song"
                :song="song"
                :alone-name="run.options.alone"
                :refusal="refusalOf(song)"
                :rival="rivalOf(song)"
                :locked="writing"
                @choose="decide(song.id, $event)"
                @contextmenu="openSongMenu($event, song)"
              />
            </template>
          </list-and-detail>
        </template>
      </template>

      <tag-hardlinks v-if="hardlinked && !writing" v-model="hardlinks" :count="hardlinked" />

      <footer v-if="run && placed" class="sort-artist__foot">
        <p class="text-body-medium sort-artist__say" role="status">
          {{ sum }}
        </p>
        <v-btn
          v-if="open"
          variant="text"
          rounded="pill"
          :disabled="writing || sending"
          @click="discard"
        >
          {{ $t('tools.sort.discard') }}
        </v-btn>
        <v-btn
          v-if="stale && run.state === 'ready'"
          variant="tonal"
          rounded="pill"
          prepend-icon="mdi-magnify"
          :disabled="sending"
          @click="act(() => store.resume())"
        >
          {{ $t('tools.sort.again', { n: $n(stale) }, stale) }}
        </v-btn>
        <v-btn
          v-if="undoable"
          variant="text"
          rounded="pill"
          :disabled="writing || sending"
          @click="undo"
        >
          {{ $t('tools.sort.undo') }}
        </v-btn>
        <v-btn
          v-if="!open"
          color="primary"
          rounded="pill"
          prepend-icon="mdi-check"
          :disabled="sending"
          @click="finish"
        >
          {{ $t('tools.sort.finish') }}
        </v-btn>
        <v-btn
          v-else
          color="primary"
          rounded="pill"
          prepend-icon="mdi-content-save-outline"
          :disabled="!moving || run.state !== 'ready' || sending"
          :loading="writing"
          @click="write"
        >
          {{ $t('tools.sort.write', { n: $n(moving) }, moving) }}
        </v-btn>
      </footer>
    </template>
    <ask-dialog ref="ask" />
    <library-item-menu ref="menu" />
  </div>
</template>

<script lang="ts">
import AskDialog from '@/components/AskDialog.vue'
import EmptyState from '@/components/EmptyState.vue'
import SegmentedControl, { type SegmentedOption } from '@/components/SegmentedControl.vue'
import LibraryItemMenu from '@/components/library/LibraryItemMenu.vue'
import TagHardlinks from '@/components/tagging/TagHardlinks.vue'
import ListAndDetail from '@/components/tools/ListAndDetail.vue'
import SortAlbumDetail from '@/components/tools/SortAlbumDetail.vue'
import SortAlbumRow from '@/components/tools/SortAlbumRow.vue'
import SortAlbumSum from '@/components/tools/SortAlbumSum.vue'
import SortArtistDetail from '@/components/tools/SortArtistDetail.vue'
import SortArtistRow from '@/components/tools/SortArtistRow.vue'
import SortHow from '@/components/tools/SortHow.vue'
import SortSongDetail from '@/components/tools/SortSongDetail.vue'
import SortSongRow from '@/components/tools/SortSongRow.vue'
import ToolProgress from '@/components/tools/ToolProgress.vue'
import type { SortOptions, SortRun, SortSong } from '@/services/connect/artistSort'
import { getOwnLibrarySettings } from '@/services/connect/ownLibrary'
import { describeTagError, describeTagRefusal } from '@/services/connect/tagging'
import {
  SORT_DOUBTS,
  SORT_GROUPS,
  isMoving,
  isSortOpen,
  isSortStale,
  sortAlbumCounts,
  sortAlbumFates,
  sortAlbums,
  sortGroupOf,
  type SortAlbum,
  type SortAlbumCounts,
  type SortAlbumFate,
  type SortGroup,
  sortDoubtOf,
  type SortDoubt,
  type SortedArtist,
  sortedArtists,
  type SortWay,
  sortWayOf,
  sortWayOptions,
} from '@/services/library/artistSorting'
import { editsTags } from '@/services/library/tagEditing'
import { useArtistSortStore } from '@/stores/artistSort'

/** Rows shown at once: an artist can have thousands of songs. */
const STEP = 100

const DEFAULTS: SortOptions = {
  compilations: '',
  whole: false,
  fresh: false,
  join: false,
  alone: '',
}

/** Why a song was not written, where it is no refusal of the tag editor's. */
const OWN_ERRORS: readonly string[] = [
  'changed_since',
  'track_gone',
  'cover_unreachable',
  'locked',
  'gone',
  'track_taken',
  'no_answer',
]

/** The songs of artists put onto the albums they belong on: how to, what would
 * move where, and writing it. The library does the work; the page can be left
 * at any time. One artist is started here, several in SortArtistsView.vue. */
export default {
  name: 'SortArtistView',
  components: {
    AskDialog,
    EmptyState,
    LibraryItemMenu,
    ListAndDetail,
    SegmentedControl,
    SortAlbumDetail,
    SortAlbumRow,
    SortAlbumSum,
    SortArtistDetail,
    SortArtistRow,
    SortHow,
    SortSongDetail,
    SortSongRow,
    TagHardlinks,
    ToolProgress,
  },
  data() {
    return {
      draft: { ...DEFAULTS },
      adjusting: false,
      /** The options are opened again beside a result. */
      changing: false,
      /** What the settings say about compilations, '' until that is known. */
      usual: '' as SortRun['compilations'],
      /** Best-ofs have their own place in the settings. */
      bestOfListed: false,
      picked: null as SortGroup | null,
      pickedDoubt: null as SortDoubt | null,
      limit: STEP,
      step: STEP,
      /** The row clicked last. */
      row: '',
      /** Its detail was asked for, in a window too narrow for both. */
      opened: false,
      sending: false,
      hardlinks: false,
      failure: '',
    }
  },
  computed: {
    allowed(): boolean {
      return editsTags()
    },
    store() {
      return useArtistSortStore()
    },
    /** The artist it was opened for, '' for whatever is under way. */
    artistId(): string {
      const { artist } = this.$route.query
      return typeof artist === 'string' ? artist : ''
    },
    run(): SortRun | null {
      const run = this.store.run as SortRun | null
      return run && (!this.artistId || run.artistId === this.artistId) ? run : null
    },
    several(): boolean {
      return (this.run?.artists.length ?? 0) > 1
    },
    how(): SortWay {
      return sortWayOf(this.options)
    },
    /** Whose songs are being sorted instead. A result with nothing left to do
     * is in nobody's way. */
    other(): string {
      const run = this.store.run as SortRun | null
      return !this.run && run && isSortOpen(run) ? run.artist : ''
    },
    open(): boolean {
      return !!this.run && isSortOpen(this.run)
    },
    stale(): number {
      return (this.run?.songs ?? []).filter(isSortStale).length
    },
    shownName(): string {
      const { name } = this.$route.query
      if (this.several) {
        const n = this.run!.artists.length
        return this.$t('tools.sort.artists.several', { n: this.$n(n) }, n)
      }
      return this.run?.artist ?? (typeof name === 'string' ? name : '')
    },
    options(): SortOptions {
      return this.run?.options ?? this.draft
    },
    foldsOptions(): boolean {
      return this.placed && this.run?.state === 'ready' && !this.changing
    },
    way(): SortRun['compilations'] {
      return this.options.compilations || this.run?.compilations || this.usual
    },
    wayHint(): string {
      const { way } = this
      if (!way) return ''
      const hint = this.$t(`tools.sort.ways.${way}Hint`)
      if (this.bestOfListed) return `${hint} ${this.$t('tools.sort.ways.bestOfListed')}`
      return way === 'dissolve' ? `${hint} ${this.$t('tools.sort.ways.bestOfAlbum')}` : hint
    },
    /** How it is sorted, for who does not want to adjust anything. */
    rules(): string {
      const { way } = this
      const { whole, alone, fresh } = this.options
      return [
        fresh ? '' : this.$t('tools.sort.rule'),
        whole || fresh ? '' : this.$t('tools.sort.ruleWhole'),
        this.wayHint,
        alone && (way === 'dissolve' || !way)
          ? this.$t('tools.sort.ruleAlone', { name: alone })
          : '',
      ]
        .filter(Boolean)
        .join(' ')
    },
    ways(): SegmentedOption[] {
      return ['dissolve', 'equal', 'gather'].map((value) => ({
        value,
        title: this.$t(`tools.sort.ways.${value}`),
      }))
    },
    writing(): boolean {
      return this.store.writing
    },
    /** Whether there is a result to show, if an older one while it is made anew. */
    placed(): boolean {
      return Boolean(this.run?.songs.some(({ why }) => why))
    },
    /** Songs changed by hand to what they were to become are not. */
    undoable(): number {
      return (this.run?.songs ?? []).filter((s) => s.state === 'written' && s.changeId).length
    },
    grouped(): Record<SortGroup, SortSong[]> {
      const out: Record<SortGroup, SortSong[]> = {
        failed: [],
        moves: [],
        maybe: [],
        there: [],
        stays: [],
        done: [],
      }
      for (const song of this.run?.songs ?? []) {
        const group = sortGroupOf(song)
        if (group) out[group].push(song)
      }
      return out
    },
    groups(): { key: SortGroup; count: number }[] {
      return SORT_GROUPS.map((key) => ({ key, count: this.grouped[key].length })).filter(
        ({ count }) => count,
      )
    },
    /** The one picked, for as long as anything is in it. */
    group(): SortGroup | null {
      const { groups, picked } = this
      return groups.some(({ key }) => key === picked) ? picked : (groups[0]?.key ?? null)
    },
    albums(): SortAlbum[] {
      return sortAlbums(this.grouped.moves)
    },
    /** Those of a run with several, with what moves. */
    artists(): SortedArtist[] {
      return this.several ? sortedArtists(this.run!.artists, this.grouped.moves) : []
    },
    fates(): Map<string, SortAlbumFate> {
      return sortAlbumFates(this.run?.songs ?? [], this.options.alone)
    },
    counts(): SortAlbumCounts | null {
      return sortAlbumCounts(this.fates)
    },
    listed(): number {
      return this.keys.length
    },
    /** Those to decide about, by what the doubt is. */
    doubted(): Record<SortDoubt, SortSong[]> {
      const out: Record<SortDoubt, SortSong[]> = { near: [], length: [], version: [] }
      for (const song of this.grouped.maybe) out[sortDoubtOf(song)].push(song)
      return out
    },
    doubt(): SortDoubt | null {
      const { doubted, pickedDoubt } = this
      if (pickedDoubt && doubted[pickedDoubt].length) return pickedDoubt
      return SORT_DOUBTS.find((doubt) => doubted[doubt].length) ?? null
    },
    doubts(): SegmentedOption[] {
      return SORT_DOUBTS.filter((value) => this.doubted[value].length).map((value) => ({
        value,
        title: `${this.$t(`tools.sort.doubts.${value}`)} ${this.$n(this.doubted[value].length)}`,
      }))
    },
    shown(): SortSong[] {
      if (!this.group) return []
      return this.group === 'maybe' && this.doubt
        ? this.doubted[this.doubt]
        : this.grouped[this.group]
    },
    keys(): string[] {
      if (this.group !== 'moves') return this.shown.map(({ id }) => id)
      return this.several ? this.artists.map(({ id }) => id) : this.albums.map(({ key }) => key)
    },
    /** The row with its detail beside it. */
    current(): string {
      return this.keys.includes(this.row) ? this.row : (this.keys[0] ?? '')
    },
    artist(): SortedArtist | null {
      if (this.group !== 'moves') return null
      return this.artists.find(({ id }) => id === this.current) ?? null
    },
    album(): SortAlbum | null {
      if (this.group !== 'moves' || this.several) return null
      return this.albums.find(({ key }) => key === this.current) ?? null
    },
    song(): SortSong | null {
      return this.shown.find(({ id }) => id === this.current) ?? null
    },
    /** The albums in the library, by their release. */
    there(): Record<string, string> {
      const here = (this.run?.songs ?? []).filter(
        ({ release, state, why }) => release && state !== 'written' && why !== 'gone',
      )
      return Object.fromEntries(here.map(({ release, albumId }) => [release, albumId]))
    },
    undecided(): string[] {
      return this.shown.filter(({ choice }) => !choice).map(({ id }) => id)
    },
    /** The song chosen for each track. */
    chosenFor(): Record<string, SortSong> {
      const chosen = (this.run?.songs ?? []).filter(
        ({ choice, state }) => choice === 'take' && state !== 'written',
      )
      return Object.fromEntries(chosen.map((song) => [this.trackOf(song), song]))
    },
    /** Those whose track is still to be had. */
    movable(): SortSong[] {
      return this.shown.filter((song) => !song.choice && !this.chosenFor[this.trackOf(song)])
    },
    /** How many of them can move: several may be after one track. */
    tracks(): number {
      return new Set(this.movable.map(this.trackOf)).size
    },
    hint(): string {
      const key = `tools.sort.hints.${this.group}`
      return this.$te(key) ? this.$t(key) : ''
    },
    /** Songs left where they are as their file has a second name. */
    hardlinked(): number {
      return this.grouped.failed.filter(
        ({ error, detail }) =>
          error === 'hardlinked' || (error === 'locked' && detail === 'hardlinked'),
      ).length
    },
    moving(): number {
      return (this.run?.songs ?? []).filter(isMoving).length
    },
    sum(): string {
      const { moving } = this
      if (!moving) return this.$t('tools.sort.nothing')
      const values = { n: this.$n(moving), of: this.$n(this.run!.total) }
      return this.$t('tools.sort.sum', values, moving)
    },
    headline(): string {
      const { state, looked, total, done, doing } = this.run!
      if (state === 'writing' || state === 'undoing')
        return this.$t(`tools.sort.${state}`, { done: this.$n(done), n: this.$n(doing) })
      if (state === 'looking' && looked >= total) return this.$t('tools.sort.placing')
      return this.$t(`tools.sort.${state}`, { done: this.$n(looked), n: this.$n(total) })
    },
    line(): string {
      const { state, waiting, unreachable } = this.run!
      if (unreachable) return this.$t('tasks.for.folder')
      if (waiting) return this.$t('tools.sort.waiting')
      if (state === 'stopped') return ''
      const leave = this.$t('tools.sort.leave')
      return state === 'writing' ? `${this.$t('tools.sort.writingTakes')} ${leave}` : leave
    },
    percent(): number | null {
      const { state, looked, total, done, doing } = this.run!
      if (state === 'writing' || state === 'undoing') return (done / Math.max(1, doing)) * 100
      return looked >= total ? null : (looked / total) * 100
    },
  },
  watch: {
    artistId(): void {
      this.draft = { ...DEFAULTS }
      this.changing = false
      this.hardlinks = false
      this.picked = null
      this.failure = ''
    },
  },
  created() {
    if (!this.allowed) {
      void this.$router.replace({ name: 'home' })
      return
    }
    this.store.watch()
    void this.readUsual()
  },
  unmounted() {
    if (this.allowed) this.store.unwatch()
  },
  methods: {
    sortWayOptions,
    async act(what: () => Promise<void>): Promise<void> {
      this.sending = true
      this.failure = ''
      try {
        await what()
      } catch (error) {
        console.error('[sorting]', error)
        this.failure = describeTagError(error, this.$t)
        void this.store.load()
      } finally {
        this.sending = false
      }
    },
    setOption(some: Partial<SortOptions>): void {
      const options = { ...this.options, ...some }
      if (this.run) void this.act(() => this.store.setOptions(options))
      else this.draft = options
    },
    async readUsual(): Promise<void> {
      try {
        const { types = [], avoidTypes = [] } = (await getOwnLibrarySettings()).tagPreferences ?? {}
        this.bestOfListed = [...types, ...avoidTypes].includes('Best-of')
        // As connect reads them (Compilations.of in core/song_sort.py).
        if (avoidTypes.includes('Compilation')) this.usual = 'dissolve'
        else this.usual = types.includes('Compilation') ? 'gather' : 'equal'
      } catch (error) {
        console.warn('[sorting] the settings were not read:', error)
      }
    },
    rename(event: Event): void {
      const name = (event.target as HTMLInputElement).value.trim()
      if (name) this.setOption({ alone: name })
    },
    start(): Promise<void> {
      return this.act(() => this.store.start([this.artistId], this.draft))
    },
    openGroup(key: SortGroup): void {
      this.picked = key
      this.limit = STEP
      this.opened = false
    },
    openDoubt(doubt: SortDoubt): void {
      this.pickedDoubt = doubt
      this.limit = STEP
      this.opened = false
    },
    choose(songs: string[], choice: SortSong['choice']): Promise<void> {
      return this.act(() => this.store.choose(songs, choice))
    },
    openRow(key: string): void {
      this.row = key
      this.opened = true
    },
    /** About one song, and on to the next there is something to decide about. */
    async decide(id: string, choice: SortSong['choice']): Promise<void> {
      if (this.sending) return
      const at = this.keys.indexOf(id)
      const order = [...this.keys.slice(at + 1), ...this.keys.slice(0, at)]
      const next = choice && order.find((key) => this.undecided.includes(key))
      this.row = id
      await this.choose([id], choice)
      // Not after somebody who went on by themselves.
      if (!next || this.failure || this.row !== id) return
      this.limit = Math.max(this.limit, this.keys.indexOf(next) + 1)
      this.row = next
    },
    openSongMenu(event: MouseEvent, { id, why }: SortSong): void {
      if (why === 'gone') return
      event.preventDefault()
      void (this.$refs.menu as InstanceType<typeof LibraryItemMenu>).openSong(event, id)
    },
    /** One that is still to be made has nothing to offer. */
    openAlbumMenu(event: MouseEvent, release: string): void {
      const album = this.there[release]
      if (!album) return
      event.preventDefault()
      void (this.$refs.menu as InstanceType<typeof LibraryItemMenu>).openAlbum(event, album)
    },
    rivalOf(song: SortSong): string {
      return song.choice ? '' : (this.chosenFor[this.trackOf(song)]?.album ?? '')
    },
    skip(songs: string[], skip: boolean): Promise<void> {
      return this.choose(songs, skip ? 'skip' : '')
    },
    /** In each library the album is another one. */
    trackOf({ maybe, library }: SortSong): string {
      return maybe ? `${library} ${maybe.release} ${maybe.track}` : ''
    },
    async asked(
      what: 'write' | 'undo' | 'discard' | 'take',
      n: number,
      more: string[] = [],
    ): Promise<boolean> {
      const { ask } = this.$refs.ask as InstanceType<typeof AskDialog>
      return ask({
        title: this.$t(`tools.sort.ask.${what}`, { n: this.$n(n) }, n),
        lines: [this.$t(`tools.sort.ask.${what}Text`), ...more],
        confirm: this.$t(`tools.sort.ask.${what}Yes`),
        cancel: this.$t('common.cancel'),
      })
    },
    /** Those nearly as long are mostly the same version. The others are not. */
    async moveAll(): Promise<void> {
      const songs = this.movable.map(({ id }) => id)
      const { tracks } = this
      const rivals = songs.length - tracks
      const more = rivals
        ? [this.$t('tools.sort.ask.takeRivals', { n: this.$n(rivals) }, rivals)]
        : []
      if (this.doubt === 'near' || (await this.asked('take', tracks, more)))
        await this.choose(songs, 'take')
    },
    async write(): Promise<void> {
      if (await this.asked('write', this.moving))
        await this.act(() => this.store.write(this.hardlinks))
    },
    async undo(): Promise<void> {
      if (await this.asked('undo', this.undoable)) await this.act(() => this.store.undo())
    },
    async discard(): Promise<void> {
      if (await this.asked('discard', 1)) await this.act(() => this.store.discard())
    },
    /** Nothing is left to do, so nothing is lost with the result. */
    async finish(): Promise<void> {
      const { artistId } = this.run!
      await this.act(() => this.store.discard())
      if (this.failure) return
      void this.$router.push(
        artistId ? { name: 'artist-detail', params: { id: artistId } } : { name: 'sort-artists' },
      )
    },
    refusalOf({ state, error, detail }: SortSong): string {
      if (!error || (state !== 'failed' && state !== 'written')) return ''
      const lock = `tagging.locked.${detail}`
      if (error === 'locked' && detail && this.$te(lock)) return this.$t(lock)
      if (OWN_ERRORS.includes(error)) return this.$t(`tools.sort.errors.${error}`)
      return describeTagRefusal(error, detail, this.$t)
    },
  },
}
</script>

<style scoped>
.sort-artist__doubts {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
}

.sort-artist {
  display: flex;
  flex-direction: column;
  gap: 18px;
  min-height: calc(100dvh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px));
  padding: 20px 24px 0;
}

.sort-artist > :not(.sort-artist__foot) {
  width: 100%;
  max-width: 1400px;
}

.sort-artist__head {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.sort-artist__back {
  align-self: flex-start;
}

.sort-artist__result {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.sort-artist__intro {
  max-width: 80ch;
}

.sort-artist__waiting {
  display: grid;
  place-items: center;
  padding: 48px;
}

.sort-artist__options,
.sort-artist__start,
.sort-artist__option {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 12px;
}

.sort-artist__option {
  gap: 8px;
}

.sort-artist__chosen {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 16px;
}

.sort-artist__link {
  color: rgb(var(--v-theme-primary));
}

.sort-artist__name {
  width: min(100%, 360px);
  margin-top: 8px;
}

.sort-artist__buttons,
.sort-artist__groups {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.sort-artist__count {
  margin-left: 6px;
  font-variant-numeric: tabular-nums;
}

.sort-artist__more {
  margin-top: 12px;
}

.sort-artist__foot {
  position: sticky;
  bottom: var(--beacon-sticky-bottom, var(--v-layout-bottom, 0px));
  z-index: 1;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  margin: auto -24px 0;
  padding: 12px 28px;
  border-top: 1px solid var(--beacon-hairline);
  background: rgb(var(--v-theme-background));
}

.sort-artist__say {
  flex: 1 1 200px;
}
</style>
