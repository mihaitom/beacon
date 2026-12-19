<template>
  <v-container fluid class="stats-page">
    <div v-if="accountItems.length > 1" class="stats-page__account">
      <v-select
        v-model="viewedAccount"
        :items="accountItems"
        :aria-label="$t('stats.accountPicker')"
        density="compact"
        variant="solo-filled"
        flat
        hide-details
        prepend-inner-icon="mdi-account-outline"
      />
    </div>

    <div v-if="debugMoments.length" class="stats-page__debug">
      <v-btn
        v-for="entry in debugMoments"
        :key="`${entry.kind}${entry.value}`"
        size="x-small"
        variant="tonal"
        :disabled="moment !== null"
        @click="playDebugMoment(entry)"
      >
        {{ entry.tier ?? entry.kind }} {{ entry.value }}
      </v-btn>
    </div>

    <page-loader v-if="loading && songs.length === 0" />

    <template v-else>
      <stats-hero
        ref="hero"
        :listening-seconds="listeningTime"
        :plays="heroPlays"
        :library-share="libraryShare"
        :streak="streak.current"
        :cover-url="heroCover"
        :label-url="recordLabel"
        :passed-plays="isOwnView ? passedPlays : 0"
        :playing="playbackStore.isPlaying"
        :other-account="viewedAccount"
        :since="sinceLabel"
        :fresh="fresh"
        :line="heroLine"
        :landed-record="landedRecord"
        :timestamps="history?.timestamps ?? []"
        :seen-records="
          debugHeldRecords ?? (isOwnView ? (ownHistory?.milestones?.records ?? null) : null)
        "
      />

      <div class="stats-page__columns">
        <empty-state
          v-if="chartsEmpty && !periodAvailable"
          icon="mdi-chart-box-outline"
          :title="isOwnView ? $t('stats.noPlaysYet') : $t('stats.otherEmpty')"
        />
        <stats-charts
          v-else
          :charts="charts"
          :since="chartSince"
          :period="chartPeriod"
          :show-period="periodAvailable"
          :loading="periodLoading"
          @update:period="chartPeriod = $event"
        />

        <stats-year
          :timestamps="history?.timestamps ?? []"
          :streak="streak"
          :today="today"
          :import-status="isOwnView ? importStatus : null"
          :options="offeredImports"
          :selected-day="selectedDay"
          :can-upload="canUploadExport"
          :uploading="uploadingExport"
          @start-import="beginImport"
          @upload-export="uploadExport"
          @select-day="selectedDay = $event"
        />

        <stats-day
          v-if="selectedDay && history?.timestamps.length"
          class="stats-page__day"
          :date="selectedDay"
          :plays="dayPlays"
          :loading="dayLoading"
          :more="dayPlaysRaw?.more ?? false"
        />
      </div>

      <stats-collection
        :scope="collectionScope"
        :facts="collectionFacts"
        :decades="decadeBreakdown"
        :quality="qualityBreakdown"
        :formats="formatBreakdown.slice(0, TOP_FORMATS)"
      />
    </template>

    <stats-moment
      v-if="moment"
      :moment="moment"
      :subtitle="momentSubtitle"
      :target="momentTarget"
      @closed="onMomentClosed"
    />
  </v-container>
</template>

<script lang="ts">
import { reactive, toRaw } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { useLibraryStore } from '@/stores/library'
import { useLibraryFoldersStore } from '@/stores/libraryFolders'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { serverOf } from '@/services/serverIds'
import { useListenbrainzStore } from '@/stores/listenbrainz'
import { usePlaybackStore } from '@/stores/playback'
import EmptyState from '@/components/EmptyState.vue'
import PageLoader from '@/components/PageLoader.vue'
import StatsCharts from '@/components/stats/StatsCharts.vue'
import StatsCollection from '@/components/stats/StatsCollection.vue'
import StatsHero from '@/components/stats/StatsHero.vue'
import StatsMoment from '@/components/stats/StatsMoment.vue'
import StatsDay from '@/components/stats/StatsDay.vue'
import StatsYear from '@/components/stats/StatsYear.vue'
import { dayBounds, streaks } from '@/services/library/listeningYear'
import {
  importAction,
  importFailure,
  importOptions,
  type ImportOption,
} from '@/services/library/playHistoryImport'
import {
  nextMoment,
  reachedMilestones,
  recordDetails,
  recordProgress,
  type MilestoneValues,
  type Moment,
  milestoneMoment,
  milestoneValues,
  momentSubtitle,
  hasMissingMilestones,
} from '@/services/library/statsMilestones'
import {
  topAlbums,
  topArtists,
  topGenres,
  topSongs,
  withCrate,
  type ChartItem,
  type ChartKind,
  type RankingInput,
} from '@/services/library/statsCharts'
import {
  collectionFacts,
  collectionTotals,
  decadeBreakdown,
  formatBreakdown,
  listeningTotals,
  qualityBreakdown,
  ratings,
  type CollectionFact,
  type CollectionTotals,
  type ListeningTotals,
  type Ratings,
  type ShareBase,
} from '@/services/library/statsCollection'
import { formatShare, type Translate } from '@/services/library/statsFormat'
import { dayPlay, logCharts, type DayPlay, type LogLookup } from '@/services/library/statsLog'
import { LibraryNames } from '@/services/library/libraryNames'
import {
  getImportStatus,
  getPlayHistoryAccounts,
  getPlayHistoryCharts,
  getPlayHistoryPlays,
  getPlayHistorySummary,
  saveMilestones,
  startImport,
  uploadListenbrainzExport,
  type PlayHistoryCharts,
  type PlayHistoryPlays,
  type PlayHistoryImportStatus,
  type PlayHistoryPeriod,
  type PlayHistorySummary,
} from '@/services/connect/playHistory'
import { pollingAllowed } from '@/services/connect/pollGate'
import { emitter } from '@/emitter'
import type { Album, Artist, Song } from '@/types/library'
import { movedInPlays, type MovedInPlays } from '@/services/connect/ownLibrary'
import { countOnce, joinCopies, sumOnce, type JoinedSongs } from '@/services/library/statsCopies'
import { lineOfTheDay, statsLines } from '@/services/library/statsLines'

const TOP_FORMATS = 3
const DAY_SECONDS = 86_400
// Comparing against "before the last 30 days" says nothing until the log
// actually covers them: every play would otherwise look like a climb.
const MOVEMENT_DAYS = 30
// After the page's own entrance, so the two do not compete.
const MOMENT_DELAY_MS = 2000
const FRESH_MS = 1000
// One of each kind and size, for looking at the animations.
const DEBUG_MOMENTS: Moment[] = [
  // The first of each metal.
  ...[100, 500, 1000, 2500, 10000].map((value) => milestoneMoment('hours', value)),
  ...[7, 30, 100, 300, 500].map((value) => milestoneMoment('streak', value)),
  // The first record of each tier.
  ...[1, 5, 8, 10, 13].map((value): Moment => ({
    kind: 'pressing',
    value,
    size: 'l',
    tier: recordDetails(value).tier,
  })),
]
const IMPORT_POLL_MS = 2000

/** By id, read raw like countable(); the entries stay the store's own,
 * which a rating changed from the charts' menus shows in. */
function indexById<T extends { id: string }>(items: readonly T[]): Map<string, T> {
  return new Map(toRaw(items).map((item) => [toRaw(item).id, reactive(item) as T]))
}

export default {
  name: 'StatsView',
  components: {
    EmptyState,
    PageLoader,
    StatsCharts,
    StatsCollection,
    StatsHero,
    StatsMoment,
    StatsDay,
    StatsYear,
  },
  data() {
    return {
      // Fixed per visit, so a day does not roll over under the listener and
      // the tests can pin it with fake timers.
      now: Date.now(),
      TOP_FORMATS,
      ownHistory: null as PlayHistorySummary | null,
      /** Plays of linked servers the own library has taken over. */
      movedPlays: {} as MovedInPlays,
      movedPlaysLoading: true,
      releaseCatalogue: null as (() => void) | null,
      /** Every library is in: counting before would count it all twice. */
      catalogueHeld: false,
      otherHistory: null as PlayHistorySummary | null,
      /** Null is this listener's own page. */
      viewedAccount: null as string | null,
      /** The charts' window. All-time stays what the page always showed:
       * the media server's own play counts, or the whole log for another
       * account. Every other window is read from the log. */
      chartPeriod: 'all_time' as PlayHistoryPeriod,
      periodCharts: null as PlayHistoryCharts | null,
      periodLoading: false,
      /** The listening-year day whose plays are listed: today until
       * another is clicked. */
      selectedDay: null as Date | null,
      dayPlaysRaw: null as PlayHistoryPlays | null,
      dayLoading: false,
      accounts: [] as string[],
      importStatus: null as PlayHistoryImportStatus | null,
      uploadingExport: false,
      moment: null as Moment | null,
      /** What the moment on screen will have made seen, once it has landed. */
      momentReached: null as MilestoneValues | null,
      fresh: null as Moment['kind'] | null,
      landedRecord: null as number | null,
      /** A debug pressing: that record stays off the shelf until it lands. */
      debugHeldRecords: null as number | null,
      /** Whether this load of the log has been compared with the milestones. */
      milestonesChecked: false,
      momentTimer: 0,
      freshTimer: 0,
      importTimer: 0,
    }
  },
  computed: {
    libraryStore() {
      return useLibraryStore()
    },
    playbackStore() {
      return usePlaybackStore()
    },
    authStore() {
      return useAuthStore()
    },
    loading(): boolean {
      return this.libraryStore.loading
    },
    locale(): string {
      return this.$i18n.locale
    },
    /** $t for the stats services, which know nothing of Vue. */
    translate(): Translate {
      return (key, params = {}, plural) =>
        plural === undefined ? this.$t(key, params) : this.$t(key, params, plural)
    },
    /** Not moved_in alone: the library's own note outlives a server removed
     * and added again. Either may only be known once the page is open. */
    mayHaveMoved(): boolean {
      return this.authStore.isOwnLibrary || useLinkedServersStore().movedFrom.size > 0
    },
    /** Not before every library is in and what moved into the own library
     * is known: each would have it all counted again, over a second each time
     * with four servers (measured 2026-12-15). */
    counting(): boolean {
      return this.catalogueHeld && !this.movedPlaysLoading
    },
    /** Every server's songs, one on several of them counted once. */
    joined(): JoinedSongs {
      const songs = this.counting ? this.countable(this.libraryStore.allSongs) : []
      return joinCopies(songs, this.movedPlays)
    },
    songs(): Song[] {
      return this.joined.songs
    },
    artists(): Artist[] {
      return this.counting ? this.libraryStore.artists : []
    },
    /** "Your collection" is what is in the libraries chosen in the sidebar;
     * everything about listening stays with every library. */
    collectionSongs(): Song[] {
      if (!this.counting) return []
      return joinCopies(this.countable(this.libraryStore.visibleSongs), this.movedPlays).songs
    },
    collectionScope(): string | null {
      const folders = useLibraryFoldersStore()
      return folders.active.length ? folders.label : null
    },
    isOwnView(): boolean {
      return this.viewedAccount === null
    },
    history(): PlayHistorySummary | null {
      return this.isOwnView ? this.ownHistory : this.otherHistory
    },
    today(): Date {
      return new Date(this.now)
    },
    streak(): { current: number; longest: number } {
      return streaks(this.history?.timestamps ?? [], this.today)
    },
    /** The own streak, whichever account is on screen. */
    ownStreak(): { current: number; longest: number } {
      return streaks(this.ownHistory?.timestamps ?? [], this.today)
    },
    accountItems(): { title: string; value: string | null }[] {
      const own = this.authStore.username
      return [
        { title: this.$t('stats.accountOwn'), value: null },
        ...this.accounts
          .filter((name) => name !== own)
          .map((name) => ({ title: name, value: name })),
      ]
    },
    heroPlays(): number {
      return this.isOwnView ? this.totalPlays : (this.history?.total ?? 0)
    },
    heroCover(): string | null {
      const cover = this.isOwnView
        ? this.topAlbums[0]?.coverArtId
        : this.history?.top.albums.find((album) => album.cover_art_id)?.cover_art_id
      return cover ? this.libraryStore.client().coverArtUrl(cover, 300) : null
    },
    /** How much of the whole library was ever played; the own page only. */
    libraryShare(): string | null {
      if (!this.isOwnView || !this.songs.length) return null
      return formatShare(this.playedCount, this.songs.length, this.locale)
    },
    /** The record plays what is playing; with nothing on, it stays the top
     * album the page is built around. Someone else's page keeps theirs. */
    recordLabel(): string | null {
      const cover = this.isOwnView ? this.playbackStore.currentSong?.coverArtId : null
      return cover ? this.libraryStore.client().coverArtUrl(cover, 300) : null
    },
    /** When another account's log starts, which is what their figures mean. */
    sinceLabel(): string | null {
      const first = this.history?.timestamps[0]
      if (this.isOwnView || first === undefined) return null
      return new Intl.DateTimeFormat(this.locale, { dateStyle: 'medium' }).format(
        new Date(first * 1000),
      )
    },
    collectionTotals(): CollectionTotals {
      return collectionTotals(this.collectionSongs)
    },
    totalSongs(): number {
      return this.collectionTotals.songs
    },
    totalArtists(): number {
      return this.collectionTotals.artists
    },
    totalAlbums(): number {
      return this.collectionTotals.albums
    },
    totalGenres(): number {
      return this.collectionTotals.genres
    },
    libraryDuration(): number {
      return this.collectionTotals.duration
    },
    storageBytes(): number {
      return this.collectionTotals.bytes
    },
    // All-time, from the media server's counts, which the log (a year at
    // most) cannot be.
    listeningTotals(): ListeningTotals {
      return listeningTotals(this.songs)
    },
    totalPlays(): number {
      return this.listeningTotals.plays
    },
    listeningTime(): number {
      return this.listeningTotals.seconds
    },
    playedCount(): number {
      return this.listeningTotals.played
    },
    ratings(): Ratings {
      return ratings(this.collectionSongs)
    },
    collectionFacts(): CollectionFact[] {
      // Favourites and ratings are the signed-in account's, not the viewed one's.
      const own = this.isOwnView
        ? {
            favourites: countOnce(
              this.countable(this.libraryStore.starred.songs).map((song) => song.id),
              this.joined,
            ),
            ratings: this.ratings,
          }
        : null
      return collectionFacts(this.collectionTotals, own, this.locale, this.translate)
    },
    /** Rank changes need a log that reaches back over the whole window. */
    recentPlays(): Record<string, number> | null {
      const since = this.ownHistory?.live_since
      if (!since || this.now / 1000 - since < MOVEMENT_DAYS * DAY_SECONDS) return null
      const plays = this.ownHistory?.recent_plays
      return plays ? sumOnce(plays, this.joined) : null
    },
    rankingInput(): RankingInput {
      return { songs: this.songs, locale: this.locale, recentPlays: this.recentPlays }
    },
    topSongs(): ChartItem[] {
      return topSongs(this.rankingInput)
    },
    // For the artists' own artwork, see topArtists.
    artistsById(): Map<string, Artist> {
      return indexById(this.artists)
    },
    albumsById(): Map<string, Album> {
      return indexById(this.counting ? this.libraryStore.albums : [])
    },
    songsById(): Map<string, Song> {
      const byId = new Map(this.songs.map((song) => [song.id, song]))
      for (const [copy, id] of this.joined.countedAs) byId.set(copy, byId.get(id)!)
      return byId
    },
    /** The day's plays with what the library knows about them. */
    dayPlays(): DayPlay[] {
      return (this.dayPlaysRaw?.items ?? []).map((play) =>
        dayPlay(play, this.songsById, this.libraryNames),
      )
    },
    libraryNames(): LibraryNames {
      return new LibraryNames(this.songs, this.artists)
    },
    logLookup(): LogLookup {
      return {
        songs: this.songs,
        artistsById: this.artistsById,
        albumsById: this.albumsById,
        names: this.libraryNames,
        locale: this.locale,
      }
    },
    topArtists(): ChartItem[] {
      return topArtists(this.rankingInput, this.artistsById)
    },
    topAlbums(): ChartItem[] {
      return topAlbums(this.rankingInput, this.albumsById)
    },
    topGenres(): ChartItem[] {
      return topGenres(this.rankingInput)
    },
    charts(): Record<ChartKind, ChartItem[]> {
      // A chosen window always comes from the log: the media server only
      // knows an all-time count per song.
      if (this.chartPeriod !== 'all_time') return logCharts(this.periodCharts?.top, this.logLookup)
      if (this.isOwnView) {
        return {
          songs: this.topSongs,
          artists: this.topArtists,
          albums: this.topAlbums,
          genres: withCrate(this.topGenres, this.songs),
        }
      }
      return logCharts(this.history?.top, this.logLookup)
    },
    chartsEmpty(): boolean {
      return Object.values(this.charts).every((items) => items.length === 0)
    },
    /** The picker only earns its place once the log has something in it. */
    periodAvailable(): boolean {
      return (this.history?.available ?? false) && (this.history?.total ?? 0) > 0
    },
    chartSince(): string | null {
      return this.isOwnView || this.chartPeriod !== 'all_time' ? null : this.sinceLabel
    },
    /** The collection's breakdowns are shares of the whole library. */
    shareBase(): ShareBase {
      return { librarySize: this.songs.length, locale: this.locale }
    },
    formatBreakdown(): ChartItem[] {
      return formatBreakdown(this.collectionSongs, this.shareBase)
    },
    qualityBreakdown(): ChartItem[] {
      return qualityBreakdown(this.collectionSongs, this.shareBase, this.translate)
    },
    decadeBreakdown(): ChartItem[] {
      return decadeBreakdown(this.collectionSongs, this.shareBase, this.translate)
    },
    /** The last round number of plays, marked on the record. */
    passedPlays(): number {
      return reachedMilestones(this.milestoneValues).plays
    },
    milestoneValues(): MilestoneValues {
      return milestoneValues(this.totalPlays, this.listeningTime, this.ownStreak.current)
    },
    /** Both halves of a milestone have to be in: a comparison against a
     * library still loading would set the baseline too low. */
    milestonesReady(): boolean {
      return (
        this.ownHistory !== null &&
        this.ownHistory.available &&
        this.songs.length > 0 &&
        this.libraryStore.allSongsLoaded &&
        !this.movedPlaysLoading &&
        !this.loading
      )
    },
    /** Not until the library and the log are both in: it would change under
     * the reader as each arrives. */
    heroLine(): string | null {
      if (!this.isOwnView || !this.libraryStore.allSongsLoaded || !this.ownHistory) return null
      const line = lineOfTheDay(
        statsLines({
          songs: this.songs,
          timestamps: this.ownHistory.timestamps,
          today: this.today,
          locale: this.locale,
        }),
        this.today,
      )
      return line && this.$t(`stats.heroLines.${line.key}`, line.params)
    },
    /** Only when running from source; a build replaces the condition. */
    debugMoments(): Moment[] {
      return import.meta.env.DEV ? DEBUG_MOMENTS : []
    },
    momentSubtitle(): string {
      if (!this.moment) return ''
      return momentSubtitle(this.moment, this.ownStreak, this.locale, this.translate)
    },
    importChoices(): ImportOption[] {
      return importOptions(useListenbrainzStore().username)
    },
    canUploadExport(): boolean {
      return this.isOwnView && !!this.importStatus
    },
    offeredImports(): ImportOption[] {
      // A paired desktop's connect passes the import on to the server.
      if (!this.isOwnView || !this.importStatus) return []
      const action = importAction(this.importStatus.status, this.importChoices)
      return action === 'retry' || action === 'again' ? this.importChoices : []
    },
  },
  watch: {
    milestonesReady(ready: boolean): void {
      if (ready) this.checkMilestones()
    },
    // Often still unknown when the page opens: the check is a request.
    'authStore.isAdmin'(): void {
      void this.loadAccounts()
    },
    mayHaveMoved: {
      handler(): void {
        void this.loadMovedPlays()
      },
      immediate: true,
    },
    viewedAccount(name: string | null): void {
      this.otherHistory = null
      this.selectedDay = this.startOfToday()
      // Not the previous account's charts either.
      this.periodCharts = null
      if (name !== null) void this.loadOther(name)
      void this.loadPeriodCharts()
    },
    chartPeriod(): void {
      void this.loadPeriodCharts()
    },
    selectedDay(): void {
      void this.loadDayPlays()
    },
  },
  created() {
    this.selectedDay = this.startOfToday()
    // The history spans every server, the ones switched off too: their
    // catalogues come back into memory for as long as the page is open.
    const { ready, release } = this.libraryStore.holdCatalogue()
    this.releaseCatalogue = release
    void ready.then(() => (this.catalogueHeld = true))
    this.libraryStore.fetchAllSongs()
    this.libraryStore.fetchStarred()
    // For the artists' own artwork, see artistsById. A no-op once loaded.
    this.libraryStore.fetchArtists()
    // For the album chart's right-click menu, see albumsById.
    void this.libraryStore.fetchAlbums()
    void this.loadOwn()
    void this.loadAccounts()
    void this.prepareImport()
  },
  beforeUnmount() {
    this.releaseCatalogue?.()
    clearTimeout(this.momentTimer)
    clearTimeout(this.freshTimer)
    clearTimeout(this.importTimer)
  },
  methods: {
    /** Without a server moved from into the own library of which is not
     * known what came along: all of it might count twice. */
    countable<T extends { id: string }>(items: T[]): T[] {
      const unknown = new Set(
        [...useLinkedServersStore().movedFrom].filter((key) => !this.movedPlays[key]),
      )
      // Raw: an id does not change, and following each through its proxy
      // is most of what counting costs.
      const raw = toRaw(items)
      return unknown.size ? raw.filter((item) => !unknown.has(serverOf(toRaw(item).id))) : raw
    },
    async loadMovedPlays(): Promise<void> {
      try {
        if (this.mayHaveMoved) this.movedPlays = await movedInPlays()
      } catch (error) {
        console.error('[stats] What was moved in is not known:', error)
      } finally {
        this.movedPlaysLoading = false
      }
    },
    async loadOwn(): Promise<void> {
      try {
        this.ownHistory = await getPlayHistorySummary()
        this.milestonesChecked = false
        if (this.milestonesReady) this.checkMilestones()
      } catch {
        // The log is an addition to this page: without connect's answer the
        // figures the media server provides still stand.
      }
    },
    async loadOther(name: string): Promise<void> {
      try {
        const summary = await getPlayHistorySummary(name)
        if (this.viewedAccount === name) this.otherHistory = summary
      } catch {
        // Stays empty; the picker is still there to go elsewhere.
      }
    },
    async loadAccounts(): Promise<void> {
      if (!this.authStore.isAdmin) return
      try {
        this.accounts = await getPlayHistoryAccounts()
      } catch {
        // A server that says no just means no picker.
      }
    },
    /** The chosen window's charts, or none at all for all-time (the page's
     * own rankings already stand there). A late answer for a window or
     * account the reader has since left is dropped, not applied. */
    async loadPeriodCharts(): Promise<void> {
      const period = this.chartPeriod
      if (period === 'all_time') {
        this.periodCharts = null
        this.periodLoading = false
        return
      }
      const account = this.viewedAccount
      this.periodCharts = null
      this.periodLoading = true
      try {
        const charts = await getPlayHistoryCharts(period, account ?? undefined)
        if (this.chartPeriod === period && this.viewedAccount === account) {
          this.periodCharts = charts
        }
      } catch {
        // The empty panel is the answer: no plays in that window, or no
        // answer from connect.
      } finally {
        if (this.chartPeriod === period && this.viewedAccount === account) {
          this.periodLoading = false
        }
      }
    },
    /** Midnight, as the listening year's days are dated. */
    startOfToday(): Date {
      const today = this.today
      return new Date(today.getFullYear(), today.getMonth(), today.getDate())
    },
    /** Like the period charts: an answer for a day or account the reader
     * has since left is dropped. */
    async loadDayPlays(): Promise<void> {
      const day = this.selectedDay
      const account = this.viewedAccount
      this.dayPlaysRaw = null
      if (!day) {
        this.dayLoading = false
        return
      }
      const current = (): boolean => this.selectedDay === day && this.viewedAccount === account
      this.dayLoading = true
      try {
        const { since, until } = dayBounds(day)
        const plays = await getPlayHistoryPlays(since, until, account ?? undefined)
        if (current()) this.dayPlaysRaw = plays
      } catch {
        // An empty list is the answer: nothing that day, or no answer.
      } finally {
        if (current()) this.dayLoading = false
      }
    },
    checkMilestones(): void {
      if (this.milestonesChecked || !this.ownHistory) return
      this.milestonesChecked = true
      const seen = this.ownHistory.milestones ?? null
      const reached = reachedMilestones(this.milestoneValues)
      const moment = nextMoment(seen, this.milestoneValues)
      if (!moment) {
        // A figure nothing can be compared against yet is taken on silently.
        if (hasMissingMilestones(seen)) {
          this.ownHistory.milestones = reached
          void this.rememberMilestones(reached)
        }
        return
      }
      this.momentTimer = window.setTimeout(() => {
        // Someone browsing another account did not come for this.
        if (!this.isOwnView) return
        this.moment = moment
        this.momentReached = reached
        // Now rather than on closing: leaving mid-animation has still shown it.
        void this.rememberMilestones(reached)
      }, MOMENT_DELAY_MS)
    },
    async rememberMilestones(seen: MilestoneValues): Promise<void> {
      try {
        await saveMilestones(seen)
      } catch {
        // Worst case the same moment comes once more.
      }
    },
    momentTarget(): { x: number; y: number; size: number } | null {
      const hero = this.$refs.hero as InstanceType<typeof StatsHero> | undefined
      if (!hero) return null
      if (this.moment?.kind === 'pressing') {
        return hero.shelfRect(this.moment.value) ?? hero.labelRect()
      }
      if (this.moment?.kind === 'hours' || this.moment?.kind === 'streak') {
        return hero.figureRect(this.moment.kind)
      }
      return hero.labelRect()
    },
    /** Shows a moment and nothing else: no milestone is marked as seen. */
    playDebugMoment(entry: Moment): void {
      clearTimeout(this.momentTimer)
      this.momentReached = null
      if (entry.kind === 'pressing') {
        // One not earned yet has no place to land: it goes to the turntable.
        const { finished } = recordProgress(this.totalPlays)
        this.debugHeldRecords = entry.value <= finished ? entry.value - 1 : null
      }
      this.moment = entry
    },
    onMomentClosed(): void {
      this.debugHeldRecords = null
      this.fresh = this.moment?.kind ?? null
      this.landedRecord = this.moment?.kind === 'pressing' ? this.moment.value : null
      // Only now, so a new ring appears as the record lands in the hero.
      if (this.ownHistory && this.momentReached) this.ownHistory.milestones = this.momentReached
      this.moment = null
      this.freshTimer = window.setTimeout(() => {
        this.fresh = null
        this.landedRecord = null
      }, FRESH_MS)
    },
    async prepareImport(): Promise<void> {
      try {
        const status = await getImportStatus()
        this.importStatus = status
        if (status.status === 'running') this.pollImport()
        const [only] = this.importChoices
        if (only && importAction(status.status, this.importChoices) === 'start') {
          await this.beginImport(only)
        }
      } catch {
        // No import offer, and the year fills from the next song on.
      }
    },
    async beginImport(option: ImportOption): Promise<void> {
      try {
        const again = this.importStatus?.status === 'done'
        this.importStatus = await startImport(option.source, option.username, again)
        if (this.importStatus.status === 'running') this.pollImport()
      } catch {
        // connect refused it or is away: the offer stays as it was.
      }
    },
    async uploadExport(file: File): Promise<void> {
      this.uploadingExport = true
      try {
        this.importStatus = await uploadListenbrainzExport(file)
        if (this.importStatus.status === 'running') this.pollImport()
      } catch {
        // Refused (an import already running) or connect away: what is shown
        // stays, and the next poll or visit says how things stand.
      } finally {
        this.uploadingExport = false
      }
    },
    pollImport(): void {
      // An answer can still arrive after the page has been left.
      if (this.$.isUnmounted) return
      this.importTimer = window.setTimeout(async () => {
        if (!pollingAllowed()) {
          this.pollImport()
          return
        }
        try {
          this.importStatus = await getImportStatus()
        } catch {
          this.pollImport()
          return
        }
        if (this.importStatus.status === 'running') this.pollImport()
        else void this.loadOwn()
        this.reportFailure()
      }, IMPORT_POLL_MS)
    },
    /** An import often starts by itself, with its dialog closed: without
     * this, a failure would only turn the button red. */
    reportFailure(): void {
      const failure = importFailure(this.importStatus)
      if (!failure) return
      emitter.emit('toast', {
        level: 'error',
        title: this.$t('stats.importFailedTitle'),
        message: this.$t(failure.key, failure.params),
      })
    },
  },
}
</script>

<style scoped>
.stats-page {
  container: stats-page / inline-size;
  display: flex;
  flex-direction: column;
  gap: 48px;
}

.stats-page__columns {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 48px;
}

/* Side by side once one column would only stretch: a chart's bars and a
 * year's days had grown to absurd lengths on an ultrawide. With a day open
 * it takes the right-hand column whole, the charts and the year stacked
 * beside it, each at a width it reads well at. The day takes the height
 * the two make and scrolls inside it (contain: size gives it none of its
 * own), so a busy day cannot stretch them and a quiet one leaves no gap. */
@container stats-page (min-width: 2000px) {
  .stats-page__columns {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .stats-page__columns:has(> .stats-page__day) {
    grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
  }

  .stats-page__columns:has(> .stats-page__day) > :not(.stats-page__day) {
    grid-column: 1;
  }

  .stats-page__day {
    --stats-day-max-height: none;
    grid-row: 1 / span 2;
    grid-column: 2;
    contain: size;
    min-height: 420px;
  }
}

/* Room for three: the charts, the year, the day, from the overview to the
 * detail. Not sooner - a third of a narrower page leaves the year's weeks a
 * few pixels each. */
@container stats-page (min-width: 2900px) {
  /* Weighted by what each needs: the charts set their number one beside
   * the list only from 760px (StatsCharts.vue), and a day's cards read
   * fine narrower than a year of weeks does. */
  .stats-page__columns:has(> .stats-page__day) {
    grid-template-columns: minmax(0, 1.25fr) minmax(0, 1fr) minmax(0, 0.85fr);
  }

  .stats-page__columns:has(> .stats-page__day) > :not(.stats-page__day),
  .stats-page__day {
    grid-row: auto;
    grid-column: auto;
  }
}

.stats-page__debug {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: -32px;
}

.stats-page__account {
  width: min(100%, 260px);
  margin-bottom: -32px;
  margin-left: auto;
}

/* A rounded pill, as every other control above a page's content. */
.stats-page__account :deep(.v-field) {
  border-radius: 999px;
}
</style>
