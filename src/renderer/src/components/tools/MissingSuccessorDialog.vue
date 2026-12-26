<template>
  <v-dialog :model-value="!!song" max-width="720" scrollable @update:model-value="close">
    <v-card v-if="song" class="beacon-dialog">
      <v-card-title>{{
        $t('tools.missing.successorTitle', { title: titleOf(song) })
      }}</v-card-title>
      <v-card-text class="successor__body">
        <p class="text-body-medium text-medium-emphasis">
          {{ $t('tools.missing.successorIntro') }}
        </p>
        <v-text-field
          v-model="words"
          :label="$t('tools.missing.successorSearch')"
          prepend-inner-icon="mdi-magnify"
          density="compact"
          variant="solo-filled"
          hide-details
          clearable
          @update:model-value="searchSoon"
        />
        <p v-if="loadError" class="text-body-small text-error">{{ loadError }}</p>
        <p v-else-if="loading" class="text-body-small text-medium-emphasis">
          {{ $t('common.loading') }}
        </p>
        <p v-else-if="!songs.length" class="text-body-small text-medium-emphasis">
          {{
            words?.trim()
              ? $t('tools.missing.successorNoneFound')
              : $t('tools.missing.successorNone')
          }}
        </p>
        <div
          v-else
          role="radiogroup"
          :aria-label="$t('tools.missing.successorTitle', { title: titleOf(song) })"
          class="successor__list"
        >
          <label
            v-for="(candidate, index) in songs"
            :key="candidate.id"
            class="successor__item"
            :class="{ 'successor__item--picked': picked === candidate.id }"
          >
            <input
              v-model="picked"
              type="radio"
              name="successor"
              :value="candidate.id"
              class="successor__choice"
            />
            <span class="successor__text">
              <span class="text-body-medium successor__title">
                {{ titleOf(candidate) }}
                <span v-if="candidate.reason && index === 0" class="successor__probably">
                  {{ $t('tools.missing.successorProbably') }}
                </span>
              </span>
              <span class="text-body-small text-medium-emphasis successor__path">
                {{ whereOf(candidate) }}
              </span>
              <span class="text-body-small text-medium-emphasis">
                {{ factsOf(candidate) }}
              </span>
              <span v-if="heldOf(candidate)" class="text-body-small text-medium-emphasis">
                {{ heldOf(candidate) }}
              </span>
              <span v-if="candidate.losingReach.length" class="text-body-small text-warning">
                {{
                  $t('tools.missing.successorLosingReach', {
                    names: candidate.losingReach.join(', '),
                  })
                }}
              </span>
            </span>
          </label>
        </div>
        <p v-if="failure" class="text-body-small text-error">{{ failure }}</p>
        <p v-if="waits" class="text-body-small" role="status">
          {{ waits }}<br />
          <span class="text-medium-emphasis">{{ $t('turns.hint') }}</span>
        </p>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="close">
          {{ $t(waits ? 'common.close' : 'common.cancel') }}
        </v-btn>
        <v-btn color="primary" variant="flat" :disabled="!picked" :loading="taking" @click="take">
          {{ $t('tools.missing.successorTake') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import {
  listSuccessors,
  ownLibraryErrorKey,
  takeOverMissing,
  type MissingSong,
  type Successor,
} from '@/services/connect/ownLibrary'
import { isOutcomeUnknown } from '@/services/connect/patiently'
import { formatDuration, formatSize } from '@/services/library/songFormat'
import { emitter } from '@/emitter'
import { waitingFor } from '@/components/waitingWords'
import { isCalledOff, newTurn, useTurnsStore } from '@/stores/turns'
import { describeHeld } from './held'

/** Typing settles before a search goes out. */
const SEARCH_DELAY_MS = 300

/**
 * Picks the new file of a missing song (docs/plans/own-library.md, phase
 * 5): one the scan could not recognise because it was moved and
 * re-encoded or re-tagged at once. It opens with the library's
 * suggestions, the likeliest picked; words search every song instead.
 * Taking one over hands every account's history to it and removes the
 * missing song.
 */
export default {
  name: 'MissingSuccessorDialog',
  props: {
    /** The missing song; null keeps the dialog closed. */
    song: { type: Object as PropType<MissingSong | null>, default: null },
  },
  emits: ['close', 'taken', 'gone'],
  data() {
    return {
      words: '' as string | null,
      songs: [] as Successor[],
      picked: null as string | null,
      loading: false,
      loadError: '',
      taking: false,
      /** The handing over under way, see newTurn(). */
      turn: 0,
      failure: '',
      searchTimer: undefined as ReturnType<typeof setTimeout> | undefined,
      /** Answers to an older search are dropped. */
      asked: 0,
    }
  },
  computed: {
    /** What the handing over waits for, '' when it does not. */
    waits(): string {
      return this.taking ? waitingFor(this.turn, this) : ''
    },
  },
  watch: {
    song: {
      immediate: true,
      handler(song: MissingSong | null) {
        clearTimeout(this.searchTimer)
        this.words = ''
        this.songs = []
        this.picked = null
        this.failure = ''
        this.taking = false
        this.turn = 0
        if (song) this.load()
      },
    },
  },
  beforeUnmount() {
    clearTimeout(this.searchTimer)
  },
  methods: {
    titleOf(song: { title: string; artist: string }): string {
      return song.artist ? `${song.artist} – ${song.title}` : song.title
    },
    whereOf(song: Successor): string {
      return [song.library, song.path].filter(Boolean).join(' · ')
    },
    factsOf(song: Successor): string {
      return [
        song.reason && this.$t(`tools.missing.successorReason.${song.reason}`),
        song.suffix.toUpperCase(),
        song.bitrate ? `${song.bitrate} kbps` : '',
        formatDuration(song.duration),
        formatSize(song.size),
      ]
        .filter(Boolean)
        .join(' · ')
    },
    heldOf(song: Successor): string {
      return describeHeld(song, this.$t)
    },
    /** Typed, not set: opening another song empties the words without
     * a second search behind the first. */
    searchSoon(): void {
      clearTimeout(this.searchTimer)
      this.searchTimer = setTimeout(() => this.load(), SEARCH_DELAY_MS)
    },
    async load(): Promise<void> {
      if (!this.song) return
      const asked = ++this.asked
      this.loading = true
      this.loadError = ''
      // Only ever one of the songs listed, so never one of the last list.
      this.picked = null
      try {
        const { songs } = await listSuccessors(this.song.id, this.words ?? '')
        if (asked !== this.asked) return
        this.songs = songs
        // The likeliest is picked, never a song found by words: those are
        // only what the words matched.
        this.picked = songs[0]?.reason ? songs[0].id : null
      } catch (error) {
        if (asked !== this.asked) return
        this.songs = []
        this.loadError = this.$t('tools.missing.successorLoadFailed', { error: String(error) })
      } finally {
        if (asked === this.asked) this.loading = false
      }
    },
    async take(): Promise<void> {
      const { song, picked } = this
      if (!song || !picked) return
      const turn = (this.turn = newTurn())
      const still = (): boolean => this.turn === turn
      this.taking = true
      this.failure = ''
      try {
        const done = await useTurnsStore().take(
          this.titleOf(song),
          (at) => takeOverMissing(song.id, picked, at),
          { key: turn },
        )
        this.$emit('taken', done.kept, song.id)
      } catch (error) {
        if (isCalledOff(error)) return
        if (!still()) {
          emitter.emit('toast', ['error', this.titleOf(song), this.failureOf(error)])
          return
        }
        const key = ownLibraryErrorKey(error)
        if (key === 'not_found') {
          // The missing song itself: back, or removed meanwhile.
          this.$emit('gone')
          return
        }
        this.failure = this.failureOf(error)
        if (key === 'successor_gone') await this.load()
      } finally {
        if (still()) this.taking = false
      }
    },
    failureOf(error: unknown): string {
      if (isOutcomeUnknown(error)) return this.$t('turns.noAnswer')
      return ownLibraryErrorKey(error) === 'successor_gone'
        ? this.$t('tools.missing.successorGone')
        : this.$t('tools.missing.successorFailed', { error: String(error) })
    },
    close(): void {
      // One that waits for its turn goes on: WaitingNotice.vue has it.
      if (!this.taking || this.waits) this.$emit('close')
    },
  },
}
</script>

<style scoped>
.successor__body {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.successor__list {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.successor__item {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 8px 12px;
  border-radius: 12px;
  border: 1px solid transparent;
  cursor: pointer;
}

.successor__item--picked {
  border-color: rgb(var(--v-theme-primary));
}

.successor__choice {
  margin-top: 4px;
  accent-color: rgb(var(--v-theme-primary));
}

.successor__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.successor__title,
.successor__path {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.successor__probably {
  margin-left: 8px;
  color: rgb(var(--v-theme-primary));
  font-size: 0.75rem;
  font-weight: 600;
}
</style>
