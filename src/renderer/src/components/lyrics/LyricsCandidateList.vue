<template>
  <div class="lyrics-candidates">
    <div v-if="currentSong" class="lyrics-candidates__song">
      <span class="lyrics-candidates__song-title">{{ currentSong.title }}</span>
      <span class="lyrics-candidates__song-artist">{{ currentSong.artist }}</span>
      <span v-if="currentSong.duration" class="lyrics-candidates__song-length">
        {{ formatDuration(currentSong.duration) }}
      </span>
    </div>

    <div v-if="lyricsStore.candidatesLoading" class="lyrics-candidates__status">
      <v-progress-circular indeterminate size="22" width="2" color="primary" />
      <span>{{ $t('lyrics.searching') }}</span>
    </div>
    <div v-else-if="groups.length === 0" class="lyrics-candidates__status">
      {{ $t('lyrics.noCandidates') }}
    </div>

    <template v-else>
      <section v-for="group in groups" :key="group.tier" class="lyrics-candidates__group">
        <component
          :is="group.tier === 'other' ? 'button' : 'div'"
          :type="group.tier === 'other' ? 'button' : undefined"
          class="eyebrow-label panel-title lyrics-candidates__heading"
          :class="`lyrics-candidates__heading--${group.tier}`"
          :aria-expanded="group.tier === 'other' ? isOpen(group) : undefined"
          @click="group.tier === 'other' && toggle(group)"
        >
          <v-icon :icon="tierIcon(group.tier)" size="16" />
          {{ tierLabel(group.tier) }}
          <v-icon
            v-if="group.tier === 'other'"
            :icon="isOpen(group) ? 'mdi-chevron-up' : 'mdi-chevron-down'"
            size="16"
          />
        </component>

        <div v-if="shown(group).length > 0" class="lyrics-candidates__grid">
          <button
            v-for="(candidate, i) in shown(group)"
            :key="`${candidate.source}:${candidate.id}`"
            type="button"
            class="lyrics-candidates__card"
            :class="{
              'lyrics-candidates__card--best': candidate === best,
              'lyrics-candidates__card--current': isCurrent(candidate),
            }"
            :style="{ '--card-index': Math.min(i, 8) }"
            :aria-current="isCurrent(candidate) || undefined"
            @click="onSelect(candidate)"
          >
            <span class="lyrics-candidates__card-top">
              <span class="lyrics-candidates__source">{{ candidate.source }}</span>
              <v-icon
                v-if="isCurrent(candidate)"
                icon="mdi-check-circle"
                size="18"
                color="primary"
                :title="$t('lyrics.currentMatch')"
              />
            </span>
            <span class="lyrics-candidates__name" :title="nameOf(candidate)">
              {{ nameOf(candidate) }}
            </span>
            <span class="lyrics-candidates__artist" :title="candidate.artist">
              {{ candidate.artist }}
            </span>
            <span class="lyrics-candidates__card-bottom">
              <span v-if="candidate.duration != null" class="lyrics-candidates__length">
                {{ formatDuration(candidate.duration) }}
                <!-- Far off the song's own length is the strongest sign of
                 - another edit, so it is spelled out rather than left to
                 - be worked out. -->
                <span
                  v-if="candidate.lengthOff"
                  class="lyrics-candidates__length-off"
                  :class="{ 'lyrics-candidates__length-off--far': lengthIsOff(candidate) }"
                  >{{ formatLengthOff(candidate.lengthOff) }}</span
                >
              </span>
              <span v-if="candidate === best" class="lyrics-candidates__best">
                <v-icon icon="mdi-star-four-points" size="11" />
                {{ $t('lyrics.bestMatch') }}
              </span>
            </span>
            <span
              class="lyrics-candidates__fit"
              :title="$t('lyrics.nameMatch', { percent: matchPercent(candidate) })"
            >
              <span
                class="lyrics-candidates__fit-bar"
                :style="{ width: `${matchPercent(candidate)}%` }"
              />
            </span>
          </button>
        </div>

        <button
          v-if="group.tier !== 'other' && hidden(group) > 0"
          type="button"
          class="lyrics-candidates__more"
          @click="toggle(group)"
        >
          {{ $t('lyrics.moreMatches', { n: hidden(group) }) }}
          <v-icon icon="mdi-chevron-down" size="16" />
        </button>
      </section>
    </template>

    <v-btn
      v-if="currentSong"
      :prepend-icon="lyricsStore.turnedOff ? 'mdi-text-search' : 'mdi-text-box-remove-outline'"
      variant="tonal"
      size="small"
      class="lyrics-candidates__off"
      @click="onSwitch"
    >
      {{ $t(lyricsStore.turnedOff ? 'lyrics.turnOnAgain' : 'lyrics.turnOff') }}
    </v-btn>
  </div>
</template>

<script lang="ts">
import { usePlaybackStore } from '@/stores/playback'
import { useLyricsStore } from '@/stores/lyrics'
import { formatTrackTime } from '@/services/trackTime'
import {
  lengthIsOff,
  rankCandidates,
  type CandidateGroup,
  type CandidateTier,
  type RankedCandidate,
} from '@/services/lyrics/rankCandidates'

/** The matches to pick other lyrics from, the same in LyricsPanel.vue's menu
 * and in its bottom sheet. */
export default {
  name: 'LyricsCandidateList',
  // Picking a match is what closes the container showing this list; the
  // list itself has no idea whether it is in a dropdown or a bottom sheet.
  // The held candidates survive it (see the store's loadCandidates()), so
  // reopening to try the next one costs nothing.
  emits: ['select'],
  data() {
    return { open: [] as CandidateTier[] }
  },
  computed: {
    playbackStore() {
      return usePlaybackStore()
    },
    lyricsStore() {
      return useLyricsStore()
    },
    currentSong() {
      return this.playbackStore.currentSong
    },
    groups(): CandidateGroup[] {
      return rankCandidates(this.lyricsStore.candidates ?? {}, this.currentSong?.duration)
    },
    best(): RankedCandidate | null {
      const first = this.groups[0]
      return first && first.tier !== 'other' ? first.front[0]! : null
    },
  },
  methods: {
    lengthIsOff,
    onSelect(candidate: RankedCandidate) {
      if (!this.currentSong) return
      this.$emit('select')
      void this.lyricsStore.selectCandidate(this.currentSong, candidate.source, candidate.id)
    },
    onSwitch() {
      if (!this.currentSong) return
      this.$emit('select')
      if (this.lyricsStore.turnedOff) void this.lyricsStore.turnOnAgain(this.currentSong)
      else this.lyricsStore.turnOff(this.currentSong)
    },
    isCurrent(candidate: RankedCandidate): boolean {
      return (
        this.lyricsStore.source === candidate.source && this.lyricsStore.remoteId === candidate.id
      )
    },
    /** What does not fit starts out folded away, unless there is nothing else. */
    isOpen(group: CandidateGroup): boolean {
      const unfolded = group.tier === 'other' && this.groups.length === 1
      return unfolded !== this.open.includes(group.tier)
    },
    toggle({ tier }: CandidateGroup) {
      this.open = this.open.includes(tier)
        ? this.open.filter((other) => other !== tier)
        : [...this.open, tier]
    },
    /** The one in use is always among them, or it could not be seen which
     * it is. */
    shown(group: CandidateGroup): RankedCandidate[] {
      if (this.isOpen(group)) return [...group.front, ...group.rest]
      if (group.tier === 'other') return [...group.front, ...group.rest].filter(this.isCurrent)
      const current = group.rest.find(this.isCurrent)
      return current ? [...group.front.slice(0, -1), current] : group.front
    },
    hidden(group: CandidateGroup): number {
      return group.front.length + group.rest.length - this.shown(group).length
    },
    // lrc.red lists some recordings without a title. Found by its ISRC, it is
    // this song's.
    nameOf(candidate: RankedCandidate): string {
      return candidate.name || this.currentSong?.title || ''
    },
    // `score` is a distance (0 = identical), and past 1 for a bad match.
    matchPercent(candidate: RankedCandidate): number {
      return Math.round(Math.max(0, Math.min(1, 1 - candidate.score)) * 100)
    },
    formatDuration(seconds: number): string {
      return formatTrackTime(seconds)
    },
    formatLengthOff(seconds: number): string {
      const size = Math.abs(seconds)
      const text = size < 60 ? `${size} s` : formatTrackTime(size)
      return `${seconds > 0 ? '+' : '−'}${text}`
    },
    tierIcon(tier: CandidateTier): string {
      return {
        words: 'mdi-microphone-variant',
        lines: 'mdi-timer-sync-outline',
        plain: 'mdi-text-long',
        unknown: 'mdi-help-circle-outline',
        other: 'mdi-not-equal-variant',
      }[tier]
    },
    tierLabel(tier: CandidateTier): string {
      return {
        words: this.$t('lyrics.tierWords'),
        lines: this.$t('lyrics.tierLines'),
        plain: this.$t('lyrics.tierPlain'),
        unknown: this.$t('lyrics.syncUnknown'),
        other: this.$t('lyrics.tierOther'),
      }[tier]
    },
  },
}
</script>

<style scoped>
.lyrics-candidates {
  display: flex;
  flex-direction: column;
  gap: 18px;
  padding: 16px;
  overflow-y: auto;
  /* A menu is outside the element that sets the text colour. */
  color: rgb(var(--v-theme-on-surface));
}

.lyrics-candidates__song {
  display: flex;
  align-items: baseline;
  gap: 8px;
  min-width: 0;
  white-space: nowrap;
}

.lyrics-candidates__song-title {
  overflow: hidden;
  font-weight: 600;
  text-overflow: ellipsis;
}

.lyrics-candidates__song-artist {
  flex: 1;
  overflow: hidden;
  min-width: 0;
  font-size: 0.8125rem;
  color: rgba(var(--v-theme-on-surface), 0.6);
  text-overflow: ellipsis;
}

.lyrics-candidates__song-length {
  font-size: 0.8125rem;
  font-variant-numeric: tabular-nums;
  color: rgba(var(--v-theme-on-surface), 0.6);
}

.lyrics-candidates__off {
  flex-shrink: 0;
  align-self: flex-start;
}

.lyrics-candidates__status {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 12px;
  padding: 32px 0;
  font-size: 0.875rem;
  color: rgba(var(--v-theme-on-surface), 0.6);
}

.lyrics-candidates__heading {
  width: 100%;
  margin: 0 0 10px;
}

.lyrics-candidates__heading--plain,
.lyrics-candidates__heading--unknown,
.lyrics-candidates__heading--other {
  color: rgba(var(--v-theme-on-surface), 0.55);
}

button.lyrics-candidates__heading {
  border: none;
  background: none;
  font-family: inherit;
  cursor: pointer;
}

/* As many beside each other as fit: four in the menu, two on a phone. */
.lyrics-candidates__grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(146px, 1fr));
  gap: 10px;
}

.lyrics-candidates__card {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  padding: 10px 12px 14px;
  overflow: hidden;
  border: 1px solid var(--beacon-hairline);
  border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), 0.04);
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition:
    background 0.15s ease,
    border-color 0.15s ease,
    transform 0.15s ease;
  animation: lyrics-candidate-in 0.3s ease-out backwards;
  animation-delay: calc(var(--card-index) * 30ms);
}

.lyrics-candidates__card:focus-visible,
.lyrics-candidates__more:focus-visible,
button.lyrics-candidates__heading:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.lyrics-candidates__card--best {
  background:
    radial-gradient(
      circle at 100% 0%,
      rgba(var(--v-theme-primary), 0.28),
      rgba(var(--v-theme-primary), 0) 70%
    ),
    rgba(var(--v-theme-on-surface), 0.04);
}

.lyrics-candidates__card--current {
  border-color: rgb(var(--v-theme-primary));
}

.lyrics-candidates__card-top,
.lyrics-candidates__card-bottom {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.lyrics-candidates__card-top {
  min-height: 20px;
}

.lyrics-candidates__source {
  font-size: 0.75rem;
  font-weight: 600;
  color: rgba(var(--v-theme-on-surface), 0.6);
}

.lyrics-candidates__name,
.lyrics-candidates__artist {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.lyrics-candidates__name {
  font-size: 0.875rem;
  font-weight: 600;
}

.lyrics-candidates__artist {
  font-size: 0.75rem;
  color: rgba(var(--v-theme-on-surface), 0.6);
}

.lyrics-candidates__card-bottom {
  flex-wrap: wrap;
  margin-top: 6px;
  font-size: 0.75rem;
}

.lyrics-candidates__length {
  font-variant-numeric: tabular-nums;
  color: rgba(var(--v-theme-on-surface), 0.75);
}

.lyrics-candidates__length-off {
  color: rgba(var(--v-theme-on-surface), 0.5);
}

.lyrics-candidates__length-off--far {
  color: rgb(var(--v-theme-error));
}

.lyrics-candidates__best {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 0.7rem;
  font-weight: 600;
  color: rgb(var(--v-theme-primary));
}

/* How alike title and artist are, along the lower edge of the card. */
.lyrics-candidates__fit {
  position: absolute;
  inset: auto 0 0;
  height: 3px;
  background: rgba(var(--v-theme-on-surface), 0.06);
}

.lyrics-candidates__fit-bar {
  display: block;
  height: 100%;
  background: rgba(var(--v-theme-on-surface), 0.25);
}

.lyrics-candidates__card--current .lyrics-candidates__fit-bar {
  background: rgba(var(--v-theme-primary), 0.8);
}

.lyrics-candidates__more {
  display: flex;
  align-items: center;
  gap: 4px;
  margin: 8px auto 0;
  padding: 4px 10px;
  border: none;
  border-radius: 8px;
  background: none;
  color: rgba(var(--v-theme-on-surface), 0.6);
  font: inherit;
  font-size: 0.8125rem;
  cursor: pointer;
  transition: color 0.15s ease;
}

/* Under a finger a hover stays behind on what was tapped. */
@media (hover: hover) {
  .lyrics-candidates__card:hover {
    border-color: rgba(var(--v-theme-primary), 0.5);
    background-color: rgba(var(--v-theme-on-surface), 0.08);
    transform: translateY(-2px);
  }

  .lyrics-candidates__card:hover .lyrics-candidates__fit-bar {
    background: rgba(var(--v-theme-primary), 0.8);
  }

  .lyrics-candidates__more:hover {
    color: rgb(var(--v-theme-on-surface));
  }
}

@media (hover: none) {
  .lyrics-candidates__card:active {
    background-color: rgba(var(--v-theme-on-surface), 0.1);
  }

  .lyrics-candidates__more,
  button.lyrics-candidates__heading {
    min-height: 44px;
  }
}

@keyframes lyrics-candidate-in {
  from {
    opacity: 0;
    transform: translateY(8px);
  }
}

@media (prefers-reduced-motion: reduce) {
  .lyrics-candidates__card {
    animation: none;
    transition: none;
  }
}
</style>
