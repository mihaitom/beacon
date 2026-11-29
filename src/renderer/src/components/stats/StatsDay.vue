<template>
  <!-- A section like the charts and the year beside or above it, so that
     - on a wide screen the three stand in a row under titles of their own. -->
  <section class="stats-day">
    <h2 class="section-title stats-day__title-row">{{ title }}</h2>

    <div class="beacon-panel stats-day__panel">
      <div class="stats-day__body">
        <!-- The day at a glance above its plays: when in it the music was. -->
        <div v-if="!loading && plays.length" class="stats-day__overview">
          <!-- Drawn like the year's streak beside its hours. -->
          <div>
            <div class="stats-day__count">
              <v-icon icon="mdi-headphones" size="40" color="primary" />
              {{ formatNumber(plays.length) }}
            </div>
            <p class="text-body-medium text-medium-emphasis">{{ detailLine }}</p>
          </div>
          <!-- The year's own tooltip, one moved between the bars. -->
          <stats-tips class="stats-day__hours">
            <p class="stats-day__peak">{{ $t('stats.peakHour', { hour: hourName(peakHour) }) }}</p>
            <div class="stats-day__bars">
              <div
                v-for="(count, hour) in hours"
                :key="hour"
                class="stats-day__bar"
                :class="{ 'stats-day__bar--peak': hour === peakHour }"
                :data-tip="`${hourName(hour)}: ${formatNumber(count)}`"
              >
                <span v-if="count" :style="{ height: `${(count / maxHour) * 100}%` }" />
              </div>
            </div>
            <div class="stats-day__axis text-medium-emphasis">
              <span v-for="hour in AXIS_HOURS" :key="hour" :style="{ gridColumnStart: hour + 1 }">
                {{ hour }}
              </span>
            </div>
          </stats-tips>
        </div>
        <div v-if="loading" class="stats-day__loading">
          <v-progress-circular indeterminate size="28" color="primary" />
        </div>
        <p v-else-if="!plays.length" class="text-body-medium text-medium-emphasis">
          {{ $t('stats.dayEmpty') }}
        </p>
        <div v-else ref="scroll" class="stats-day__scroll">
          <!-- The same timeline the radio's title log is (RadioTitleLog.vue),
         - with the cover as the dot: a day of records on one thread, read
         - from morning down to night. -->
          <v-timeline
            class="stats-day__timeline"
            align="center"
            side="end"
            density="compact"
            truncate-line="both"
            line-thickness="1"
          >
            <template v-for="session in sessions" :key="session.key">
              <v-timeline-item hide-dot class="stats-day__session">
                <div class="stats-day__session-label text-body-small text-medium-emphasis">
                  <span>{{ spanLabel(session.plays) }}</span>
                  <span>{{ playsLabel(session.plays.length) }}</span>
                </div>
              </v-timeline-item>
              <v-timeline-item v-for="play in session.plays" :key="play.id" size="small">
                <template #icon>
                  <cover-art :cover-art-id="play.coverArtId" :size="COVER_SIZE" />
                </template>
                <div
                  class="stats-day__card"
                  :class="{ 'stats-day__card--linked': play.albumId }"
                  @contextmenu="openMenu($event, play)"
                >
                  <!-- Over the card rather than around it: the artist names in
                 - it are links of their own, and a link cannot hold another. -->
                  <router-link
                    v-if="play.albumId"
                    :to="`/albums/${play.albumId}`"
                    :aria-label="play.title"
                    class="stats-day__stretch"
                  />
                  <span class="stats-day__time">{{ timeLabel(play.time) }}</span>
                  <span class="stats-day__text">
                    <span class="stats-day__title">{{ play.title }}</span>
                    <span class="stats-day__line text-body-small text-medium-emphasis">
                      <artist-credit :credit="play.artist" :artist-id="play.artistId" />
                      <template v-if="play.album"> – {{ play.album }}</template>
                    </span>
                  </span>
                  <span class="stats-day__meta text-body-small text-medium-emphasis">
                    <span v-if="play.duration">{{ durationLabel(play.duration) }}</span>
                    <span v-if="play.source !== 'beacon'" class="stats-day__extra">
                      {{ sourceName(play.source) }}
                    </span>
                    <span v-else-if="play.genre" class="stats-day__extra">{{ play.genre }}</span>
                  </span>
                </div>
              </v-timeline-item>
            </template>
          </v-timeline>
          <p v-if="more" class="text-body-small text-medium-emphasis stats-day__more">
            {{ $t('stats.dayMore', { n: formatNumber(plays.length) }) }}
          </p>
        </div>
      </div>
    </div>
    <song-context-menu v-if="menuSong" ref="songMenu" :song="menuSong" />
  </section>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import ArtistCredit from '@/components/library/ArtistCredit.vue'
import CoverArt from '@/components/library/CoverArt.vue'
import SongContextMenu from '@/components/library/SongContextMenu.vue'
import StatsTips from './StatsTips.vue'
import type { ImportSource } from '@/services/library/playHistoryImport'
import { formatDuration } from '@/services/library/songFormat'
import type { Song } from '@/types/library'

/** One play of the day, with what the library adds to it. */
export interface DayPlay {
  id: string
  /** When the play counted, which is partway into the song. */
  time: Date
  title: string
  artist: string
  artistId?: string | null
  album: string
  albumId?: string
  coverArtId: string | null
  genre: string
  /** Seconds, 0 where the log does not know. */
  duration: number
  source: 'beacon' | ImportSource
  /** For the right-click menu; an imported play the library lacks has none. */
  song?: Song
}

interface Session {
  key: string
  plays: DayPlay[]
}

// The radio title log's break too: longer than any song, shorter than
// putting the music down for a meal.
const SESSION_GAP_MS = 20 * 60 * 1000
// Kept equal to --stats-day-cover in the styles.
const COVER_SIZE = 36
const AXIS_HOURS = [0, 6, 12, 18]

const SOURCE_NAMES: Record<ImportSource, string> = {
  lastfm: 'Last.fm',
  listenbrainz: 'ListenBrainz',
}

export default {
  name: 'StatsDay',
  components: { ArtistCredit, CoverArt, SongContextMenu, StatsTips },
  props: {
    date: { type: Date, required: true },
    /** In the order played. */
    plays: { type: Array as PropType<DayPlay[]>, default: () => [] },
    loading: { type: Boolean, default: false },
    /** The day had more plays than are listed. */
    more: { type: Boolean, default: false },
  },
  data() {
    return { COVER_SIZE, AXIS_HOURS, menuSong: null as Song | null }
  },
  computed: {
    title(): string {
      if (this.isToday) return this.$t('stats.dayToday')
      return new Intl.DateTimeFormat(this.$i18n.locale, { dateStyle: 'full' }).format(this.date)
    },
    /** Runs of plays with no long silence between them. */
    sessions(): Session[] {
      const sessions: Session[] = []
      let previous: DayPlay | null = null
      for (const play of this.plays) {
        const current = sessions[sessions.length - 1]
        if (
          !current ||
          !previous ||
          play.time.getTime() - previous.time.getTime() > SESSION_GAP_MS
        ) {
          sessions.push({ key: play.id, plays: [play] })
        } else {
          current.plays.push(play)
        }
        previous = play
      }
      return sessions
    },
    isToday(): boolean {
      const now = new Date()
      return (
        this.date.getFullYear() === now.getFullYear() &&
        this.date.getMonth() === now.getMonth() &&
        this.date.getDate() === now.getDate()
      )
    },
    /** Plays per hour of this day, midnight first. */
    hours(): number[] {
      const hours = Array.from({ length: 24 }, () => 0)
      for (const play of this.plays) hours[play.time.getHours()]! += 1
      return hours
    },
    maxHour(): number {
      return Math.max(1, ...this.hours)
    },
    peakHour(): number {
      return this.hours.indexOf(Math.max(...this.hours))
    },
    listeningMinutes(): number {
      return Math.round(this.plays.reduce((sum, play) => sum + play.duration, 0) / 60)
    },
    /** What the big number counts, and the day's time and sessions. */
    detailLine(): string {
      const parts = [this.$t('stats.dayCountLabel', this.plays.length)]
      if (this.listeningMinutes > 0) parts.push(this.minutesLabel(this.listeningMinutes))
      if (this.sessions.length > 1) {
        parts.push(this.$t('stats.daySessions', { n: this.sessions.length }, this.sessions.length))
      }
      return parts.join(', ')
    },
  },
  watch: {
    // Today is read for what just played, which is at the end. Immediate:
    // the plays are often in before this panel appears.
    plays: {
      immediate: true,
      async handler(): Promise<void> {
        if (!this.isToday) return
        await this.$nextTick()
        const scroll = this.$refs.scroll as HTMLElement | undefined
        scroll?.scrollTo({ top: scroll.scrollHeight })
      },
    },
  },
  methods: {
    hourName(hour: number): string {
      return new Intl.DateTimeFormat(this.$i18n.locale, { hour: 'numeric' }).format(
        new Date(2000, 0, 1, hour),
      )
    },
    timeLabel(time: Date): string {
      return new Intl.DateTimeFormat(this.$i18n.locale, { timeStyle: 'short' }).format(time)
    },
    spanLabel(plays: DayPlay[]): string {
      const first = plays[0]
      const last = plays[plays.length - 1]
      if (!first || !last || first === last) return first ? this.timeLabel(first.time) : ''
      return `${this.timeLabel(first.time)} – ${this.timeLabel(last.time)}`
    },
    playsLabel(count: number): string {
      return this.$t('stats.dayPlays', { n: this.formatNumber(count) }, count)
    },
    durationLabel(seconds: number): string {
      return formatDuration(seconds) ?? ''
    },
    minutesLabel(minutes: number): string {
      const hours = Math.floor(minutes / 60)
      const rest = minutes % 60
      return hours
        ? this.$t('stats.dayHours', { h: hours, m: rest })
        : this.$t('stats.dayMinutes', { m: rest })
    },
    formatNumber(value: number): string {
      return value.toLocaleString(this.$i18n.locale)
    },
    sourceName(source: ImportSource): string {
      return SOURCE_NAMES[source]
    },
    async openMenu(event: MouseEvent, play: DayPlay): Promise<void> {
      if (!play.song) return
      event.preventDefault()
      this.menuSong = play.song
      await this.$nextTick()
      const menu = this.$refs.songMenu as { open: (event: MouseEvent) => void } | undefined
      menu?.open(event)
    },
  },
}
</script>

<style scoped>
.stats-day {
  --stats-day-cover: 36px;
  container-type: inline-size;
  display: flex;
  flex-direction: column;
}

.stats-day__title-row {
  margin-bottom: 16px;
}

.stats-day__body {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
}

.stats-day__overview {
  display: grid;
  gap: 28px;
  margin-bottom: 20px;
}

/* Side by side like the year's streak and hours, once there is room. */
@container (min-width: 600px) {
  .stats-day__overview {
    grid-template-columns: 180px minmax(0, 1fr);
    align-items: end;
    gap: 28px;
  }
}

.stats-day__count {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 4rem;
  font-weight: 800;
  line-height: 1;
  letter-spacing: -0.03em;
  font-variant-numeric: tabular-nums;
}

.stats-day__bars {
  display: flex;
  align-items: flex-end;
  gap: 3px;
  height: 92px;
  margin-top: 12px;
}

.stats-day__bar {
  display: flex;
  flex: 1 1 0;
  align-items: flex-end;
  min-width: 0;
  height: 100%;
  border-bottom: 1px solid var(--beacon-hairline);
}

.stats-day__bar span {
  display: block;
  width: 100%;
  border-radius: 3px 3px 0 0;
  background: rgba(var(--v-theme-primary), 0.55);
}

/* Spaced and sized as the year's hours are, so the two read as a pair. */
.stats-day__peak {
  font-weight: 600;
}

.stats-day__bar--peak span,
.stats-day__bar:hover span {
  background: rgb(var(--v-theme-primary));
}

/* The same 24 columns as the bars, so a label stands under its own hour. */
.stats-day__axis {
  display: grid;
  grid-template-columns: repeat(24, minmax(0, 1fr));
  column-gap: 3px;
  margin-top: 5px;
  white-space: nowrap;
  font-size: 0.74rem;
}

/* Grows with the section, so a wide page can make it as tall as its row. */
.stats-day__panel {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
}

/* On a phone the page itself scrolls through the day. Anywhere wider a busy
 * day would stretch the page out of shape, so it scrolls in place, faded at
 * both ends the way the radio log is - capped here, or as tall as the room
 * the Stats page gives it beside its charts (StatsView.vue). The inset keeps
 * the first and last card out of the fade. */
@container (min-width: 521px) {
  .stats-day__scroll {
    --stats-day-fade: 20px;
    flex: 1 1 auto;
    min-height: 0;
    max-height: var(--stats-day-max-height, min(70vh, 720px));
    overflow-y: auto;
    padding-block: var(--stats-day-fade);
    mask-image: linear-gradient(
      to bottom,
      transparent 0,
      black var(--stats-day-fade),
      black calc(100% - var(--stats-day-fade)),
      transparent 100%
    );
  }
}

.stats-day__loading {
  display: flex;
  justify-content: center;
  padding: 32px 0;
}

/* Vuetify sizes a timeline to its parent, which a long day runs out of:
 * sized to its rows instead (see RadioTitleLog.vue). */
.stats-day__timeline {
  height: auto;
  padding-inline-start: 4px;
  row-gap: 8px;
  --v-timeline-line-inset: 0px;
}

.stats-day__timeline :deep(.v-timeline-item__body) {
  justify-self: stretch;
  width: 100%;
  min-width: 0;
  padding-block: 0;
  padding-inline-start: 14px;
}

/* The cover is the dot: a sleeve's square corners, not a circle, and no
 * ring around it. */
.stats-day__timeline :deep(.v-timeline-item) {
  --v-timeline-dot-size: var(--stats-day-cover) !important;
  --v-timeline-dot-border-size: 0px;
}

.stats-day__timeline :deep(.v-timeline-divider__dot),
.stats-day__timeline :deep(.v-timeline-divider__inner-dot) {
  width: var(--stats-day-cover);
  height: var(--stats-day-cover);
  overflow: hidden;
  border-radius: 6px;
  background: rgb(var(--v-theme-surface));
  box-shadow: none;
}

.stats-day__timeline :deep(.v-timeline-divider__before),
.stats-day__timeline :deep(.v-timeline-divider__after) {
  min-height: 4px;
  background: color-mix(in srgb, rgb(var(--v-theme-primary)) 22%, rgb(var(--v-theme-background)));
}

/* A session heading is a break in the line, not a stop on it: no line
 * through it, so each session's thread starts afresh below. */
.stats-day__timeline :deep(.stats-day__session .v-timeline-divider) {
  visibility: hidden;
}

/* Lined up with the clocks inside the cards below it. */
.stats-day__timeline :deep(.stats-day__session .v-timeline-item__body) {
  padding-inline: 27px 13px;
}

.stats-day__timeline :deep(.stats-day__session:not(:first-child) .v-timeline-item__body) {
  margin-top: 14px;
}

.stats-day__session-label {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  font-variant-numeric: tabular-nums;
}

/* The radio log's card: same radius, hairline and opaque surface, since
 * the line runs behind it. */
.stats-day__card {
  position: relative;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 8px 12px;
  border: 1px solid var(--beacon-hairline);
  border-radius: 12px;
  background: rgb(var(--v-theme-surface));
}

.stats-day__card--linked:hover {
  border-color: rgba(var(--v-theme-primary), 0.3);
  background: color-mix(in srgb, rgb(var(--v-theme-primary)) 5%, rgb(var(--v-theme-surface)));
}

.stats-day__stretch {
  position: absolute;
  inset: 0;
  border-radius: inherit;
}

.stats-day__card :deep(.artist-credit__link) {
  position: relative;
  z-index: 1;
}

.stats-day__time {
  flex: 0 0 auto;
  font-size: 0.75rem;
  font-variant-numeric: tabular-nums;
  opacity: 0.6;
}

.stats-day__text {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-width: 0;
}

.stats-day__title {
  font-weight: 600;
}

.stats-day__title,
.stats-day__line {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.stats-day__meta {
  display: flex;
  flex: 0 0 auto;
  flex-direction: column;
  align-items: flex-end;
  max-width: 140px;
  min-width: 0;
  font-variant-numeric: tabular-nums;
}

.stats-day__meta span {
  max-width: 100%;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

/* A phone keeps time, song and length; genre and source are what give. */
@container (max-width: 520px) {
  .stats-day__card {
    gap: 10px;
    padding: 7px 10px;
  }

  .stats-day__extra {
    display: none;
  }
}

.stats-day__more {
  margin-top: 12px;
}
</style>
