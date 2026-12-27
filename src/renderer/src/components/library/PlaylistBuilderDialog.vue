<template>
  <v-dialog v-model="visible" max-width="880" scrollable>
    <v-card class="beacon-dialog">
      <v-card-title class="dialog-head">
        <div class="dialog-head__text">
          <span class="eyebrow-label">{{ $t('builder.eyebrow') }}</span>
          <h2 class="display-title dialog-head__title">{{ $t('builder.title') }}</h2>
        </div>
        <v-btn
          icon="mdi-close"
          variant="text"
          density="comfortable"
          :aria-label="$t('common.cancel')"
          @click="visible = false"
        />
      </v-card-title>

      <v-card-text>
        <!-- Step 1: what to fetch. Stays mounted behind the result list so
         - going back doesn't lose what was typed. -->
        <div v-show="step === 'form'" class="form">
          <segmented-control
            v-model="source"
            :options="providerOptions"
            :label="$t('builder.provider')"
          />
          <v-select
            v-model="op"
            :items="sourceOptions"
            :label="$t('builder.source')"
            variant="solo-filled"
            hide-details
          />

          <template v-if="op === 'charts'">
            <!-- Deezer's genres are its own fixed list, not free tags, and
             - its chart has no country to pick: it is the server's. -->
            <v-select
              v-if="source === 'deezer'"
              v-model="deezerGenre"
              :items="deezerGenreItems"
              item-title="name"
              item-value="id"
              :label="$t('deezer.genre')"
              :hint="$t('deezer.chartHint')"
              :loading="deezerGenresLoading"
              persistent-hint
              variant="solo-filled"
            />
            <!-- An autocomplete, not a select: some 160 countries. -->
            <v-autocomplete
              v-else-if="source === 'appleMusic'"
              v-model="chartCountryValue"
              :items="countryItems"
              :label="$t('appleMusic.country')"
              variant="solo-filled"
              hide-details
            />
            <!-- ListenBrainz has sitewide charts but no per-country ones,
             - so a range is the only thing to pick. -->
            <v-select
              v-else
              v-model="lbPeriod"
              :items="periodOptions"
              :label="$t('listenbrainz.period')"
              variant="solo-filled"
              hide-details
            />
          </template>

          <!-- A combobox, not a select: these are only the common tags,
           - and ListenBrainz has a tag for nearly anything. Typing
           - something that isn't in the list is a normal way to use this. -->
          <v-combobox
            v-if="op === 'genre'"
            v-model="genreTag"
            :items="GENRE_SUGGESTIONS"
            :label="$t('builder.genre')"
            :placeholder="$t('builder.genrePlaceholder')"
            variant="solo-filled"
            hide-details
          />

          <v-text-field
            v-if="op === 'artist' || op === 'radio'"
            v-model="artist"
            :label="$t('builder.artist')"
            variant="solo-filled"
            hide-details
          />

          <!-- A search box that starts out listing Deezer's popular
           - playlists, and takes a pasted Deezer link as well as a name. -->
          <v-autocomplete
            v-if="source === 'deezer' && op === 'playlist'"
            v-model="deezerPlaylist"
            :search="playlistQuery"
            :items="playlistOptions"
            item-title="title"
            :loading="playlistSearching"
            :label="$t('deezer.playlist')"
            :placeholder="$t('deezer.playlistPlaceholder')"
            variant="solo-filled"
            hide-details
            no-filter
            return-object
            clearable
            @update:search="onPlaylistSearch"
          >
            <template #no-data>
              <v-list-item>
                <v-list-item-title class="text-medium-emphasis">
                  {{ playlistSearching ? $t('common.loading') : $t('deezer.noPlaylists') }}
                </v-list-item-title>
              </v-list-item>
            </template>
            <template #item="{ props: optionProps, item }">
              <v-list-item
                v-bind="optionProps"
                :title="item.title"
                :subtitle="
                  $t('deezer.playlistMeta', { count: $n(item.trackCount), owner: item.owner })
                "
              >
                <template #prepend>
                  <img :src="item.pictureUrl" alt="" class="playlist-option__art" />
                </template>
              </v-list-item>
            </template>
          </v-autocomplete>

          <listenbrainz-playlist-picker
            v-if="source === 'listenbrainz' && op === 'playlist'"
            v-model="lbFoundPlaylist"
          />
          <listenbrainz-playlist-picker
            v-if="source === 'listenbrainz' && op === 'mine'"
            v-model="lbMyPlaylist"
            v-model:username="username"
            mine
          />

          <!-- The seed is picked from the library rather than typed, so
           - what the service is asked about is always a song this server
           - holds. -->
          <library-song-picker
            v-if="op === 'similar' || op === 'discovery' || op === 'path'"
            v-model="seedSong"
            :label="op === 'path' ? $t('builder.pathFrom') : $t('builder.seedTrack')"
          />
          <library-song-picker
            v-if="op === 'path'"
            v-model="pathEnd"
            :label="$t('builder.pathTo')"
          />

          <v-select
            v-if="op === 'mood'"
            v-model="sonicMoodValue"
            :items="moodItems"
            :loading="sonicListsLoading"
            :label="$t('builder.mood')"
            variant="solo-filled"
            hide-details
          />
          <v-select
            v-if="op === 'theme'"
            v-model="sonicThemeValue"
            :items="themeItems"
            :loading="sonicListsLoading"
            :label="$t('builder.theme')"
            variant="solo-filled"
            hide-details
          />
          <v-text-field
            v-if="op === 'describe'"
            v-model="description"
            :label="$t('builder.describe')"
            :placeholder="$t('builder.describePlaceholder')"
            variant="solo-filled"
            hide-details
          />
          <p v-if="op === 'soundsLikeYou'" class="setting-note text-body-small">
            {{
              mostPlayed.length ? $t('builder.soundsLikeYouHint') : $t('builder.soundsLikeYouEmpty')
            }}
          </p>

          <template v-if="op === 'mytop' || op === 'recommended'">
            <v-text-field
              v-model="username"
              :label="$t('listenbrainz.username')"
              :hint="$t('listenbrainz.usernameHint')"
              persistent-hint
              variant="solo-filled"
            />
            <!-- The collaborative-filtering feed takes no range, so a
             - recommended list has nothing to pick here. -->
            <v-select
              v-if="op === 'mytop'"
              v-model="lbPeriod"
              :items="periodOptions"
              :label="$t('listenbrainz.period')"
              variant="solo-filled"
              hide-details
            />
          </template>

          <!-- A playlist is matched whole: cutting a curated list short
           - would not be that list any more. -->
          <div v-if="showLimit" class="limit">
            <div class="limit__head">
              <span class="eyebrow-label">{{ $t('builder.limit') }}</span>
              <span class="limit__value">{{ shownLimit }}</span>
            </div>
            <v-slider
              v-model="shownLimit"
              :min="10"
              :max="limitMax"
              :step="10"
              color="primary"
              hide-details
            />
          </div>

          <v-alert v-if="error" type="error" variant="tonal" density="compact">
            {{ error }}
          </v-alert>
        </div>

        <!-- Step 2: what the library turned out to have. -->
        <div v-if="step === 'result'" class="result">
          <div v-if="busy" class="progress">
            <p class="progress__label text-medium-emphasis">{{ progressLabel }}</p>
            <v-progress-linear
              :model-value="progressPercent"
              :indeterminate="progressTotal === 0"
              color="primary"
              rounded
            />
          </div>

          <template v-else>
            <div class="summary">
              <div class="summary__count">
                <span class="summary__found">{{ $n(foundCount) }}</span>
                <span v-if="!fromLibrary" class="summary__total text-medium-emphasis"
                  >/ {{ $n(resolved.length) }}</span
                >
              </div>
              <div class="summary__text">
                <p class="summary__label">
                  {{ fromLibrary ? $t('builder.fromLibrary') : $t('builder.summaryFound') }}
                </p>
                <p class="text-body-small text-medium-emphasis">
                  {{ fromLibrary ? $t('builder.fromLibraryHint') : $t('builder.summaryHint') }}
                </p>
              </div>
            </div>

            <!-- A combobox, not a plain field: typing over the suggested
             - name is the common case, and picking an existing playlist
             - out of the list is what makes updating one possible at all.
             - v-autocomplete would not take a name that isn't in it. -->
            <v-combobox
              v-model="playlistNameValue"
              :items="playlistNames"
              :label="$t('common.name')"
              variant="solo-filled"
              hide-details
              class="name-field"
            />

            <!-- Only once the name really names an existing playlist. An
             - update is destructive in one of its two forms, so it is
             - never the silent default: the choice is made here. -->
            <div v-if="existingPlaylist" class="existing">
              <p class="setting-note text-body-small">
                {{ $t('builder.existingPlaylist', { name: existingPlaylist.name }) }}
              </p>
              <v-radio-group v-model="updateMode" hide-details density="compact">
                <v-radio value="append" :label="$t('builder.modeAppend')" />
                <v-radio value="replace" :label="$t('builder.modeReplace')" />
              </v-radio-group>
            </div>

            <v-alert v-if="error" type="error" variant="tonal" density="compact">
              {{ error }}
            </v-alert>

            <div class="beacon-panel beacon-panel--flush tracks-panel">
              <!-- Which column is which. Same grid as a row, so the two
               - headings sit exactly over the two sides; hidden on a
               - phone, where the pair stacks and the arrow says it. -->
              <div v-if="!fromLibrary" class="tracks-head">
                <span />
                <span class="column-label">{{ providerName }}</span>
                <span class="tracks-head__gap" />
                <span class="column-label">{{ $t('builder.columnLibrary') }}</span>
              </div>

              <ul class="tracks">
                <li
                  v-for="(entry, index) in resolved"
                  :key="index"
                  class="track"
                  :class="{ 'track--missing': !entry.match, 'track--library': fromLibrary }"
                >
                  <!-- The chart position, so it counts every entry rather
                 - than only the found ones: number 5 is number 5 whether
                 - this library has it or not, and renumbering around the
                 - gaps would claim a ranking the service never gave. -->
                  <span class="track__rank">{{ index + 1 }}</span>

                  <!-- A song AudioMuse picked is already the library's own:
                   - there is no second side to compare it with. -->
                  <div v-if="!fromLibrary" class="track__side track__side--source">
                    <!-- Every row, found or not: a preview tells a close
                     - match apart from the wrong song as well as it lets a
                     - missing one be heard. Played like an album's or
                     - playlist's preview, so casting it works too. -->
                    <v-btn
                      v-if="deezerStore.previews"
                      :icon="previewIcon(index)"
                      :loading="previewLoadingIndex === index"
                      :disabled="!previewAvailable || noPreview.includes(index)"
                      :color="isPreviewing(index) ? 'primary' : undefined"
                      variant="text"
                      size="small"
                      density="comfortable"
                      :aria-label="previewLabel(index)"
                      :title="previewLabel(index)"
                      class="track__preview"
                      @click="togglePreview(entry, index)"
                    />
                    <div class="track__names">
                      <span class="track__title">{{ entry.track.title }}</span>
                      <span class="track__artist text-body-small text-medium-emphasis">{{
                        entry.track.artist
                      }}</span>
                    </div>
                    <!-- One at a time: a missing track is looked up or
                     - fetched on its own, not as a batch. Only offered
                     - where the library has nothing - that is the track
                     - worth taking elsewhere. -->
                    <v-btn
                      v-if="!entry.match"
                      :icon="copiedIndex === index ? 'mdi-check' : 'mdi-content-copy'"
                      :color="copiedIndex === index ? 'success' : undefined"
                      variant="text"
                      size="small"
                      density="comfortable"
                      :aria-label="$t('builder.copyTrack')"
                      @click="copyTrack(entry, index)"
                    />
                  </div>

                  <v-icon
                    v-if="!fromLibrary"
                    :icon="entry.match ? 'mdi-arrow-right' : 'mdi-close'"
                    :color="entry.match ? 'primary' : undefined"
                    size="16"
                    class="track__arrow"
                  />

                  <!-- What the library actually offered, side by side with
                 - what was asked for: the point at which a close match is
                 - either recognised as the right song or spotted as the
                 - wrong one. -->
                  <div
                    v-if="entry.match"
                    class="track__side track__side--found"
                    @contextmenu.prevent="openSongMenu(entry.match.song, $event)"
                  >
                    <cover-art
                      :cover-art-id="entry.match.song.coverArtId"
                      :size="40"
                      class="track__art"
                    />
                    <div class="track__names">
                      <span class="track__title">{{ entry.match.song.title }}</span>
                      <span class="track__artist text-body-small text-medium-emphasis">
                        {{ entry.match.song.artist
                        }}<template v-if="entry.match.song.album">
                          · {{ entry.match.song.album }}</template
                        >
                      </span>
                    </div>
                    <span
                      v-if="entry.match.confidence === 'close'"
                      class="track__note text-body-small text-medium-emphasis"
                    >
                      {{ $t('builder.closeMatch') }}
                    </span>
                  </div>
                  <div v-else class="track__side track__side--missing">
                    <span class="text-body-small text-medium-emphasis">
                      {{ $t('builder.missing') }}
                    </span>
                  </div>
                </li>
              </ul>
              <!-- One menu for every row, pointed at the song right-clicked. -->
              <song-context-menu v-if="menuSong" ref="songMenu" :song="menuSong" />
            </div>
          </template>
        </div>
      </v-card-text>

      <v-card-actions>
        <v-btn v-if="step === 'result' && !busy" variant="text" @click="step = 'form'">
          {{ $t('builder.back') }}
        </v-btn>
        <v-spacer />
        <v-btn variant="text" @click="visible = false">{{ $t('common.cancel') }}</v-btn>
        <!-- The result needs no playlist to be listened to: this puts it
         - into the queue instead, either replacing what is there or
         - appending to it. The drawer opens either way, so the change is
         - visible. Saving it as a playlist is the button on the right, by
         - name. -->
        <v-menu v-if="step === 'result' && !busy" location="top">
          <template #activator="{ props: menuProps }">
            <v-btn
              v-bind="menuProps"
              variant="text"
              prepend-icon="mdi-playlist-play"
              append-icon="mdi-menu-up"
              :disabled="foundCount === 0"
              :loading="queueing"
            >
              {{ $t('builder.queueMenu') }}
            </v-btn>
          </template>
          <v-list density="compact">
            <v-list-item @click="play">
              <template #prepend><v-icon icon="mdi-play" size="small" /></template>
              <v-list-item-title>{{ $t('builder.newQueue') }}</v-list-item-title>
            </v-list-item>
            <v-list-item @click="appendQueue">
              <template #prepend><v-icon icon="mdi-playlist-plus" size="small" /></template>
              <v-list-item-title>{{ $t('builder.appendQueue') }}</v-list-item-title>
            </v-list-item>
          </v-list>
        </v-menu>
        <v-btn
          v-if="step === 'form'"
          color="primary"
          :disabled="!canSearch"
          :loading="busy"
          @click="search"
        >
          {{ $t('builder.search') }}
        </v-btn>
        <v-btn
          v-else
          color="primary"
          :disabled="busy || foundCount === 0 || !playlistName.trim()"
          :loading="creating"
          @click="create"
        >
          {{ createLabel }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import { useDeezerStore } from '@/stores/deezer'
import { useLibraryStore } from '@/stores/library'
import CoverArt from './CoverArt.vue'
import SongContextMenu from './SongContextMenu.vue'
import LibrarySongPicker from './LibrarySongPicker.vue'
import ListenbrainzPlaylistPicker from './ListenbrainzPlaylistPicker.vue'
import { serverOf } from '@/services/serverIds'
import { ConnectApiError } from '@/services/connect/http'
import { useListenbrainzStore } from '@/stores/listenbrainz'
import { useAudioMuseStore } from '@/stores/audiomuse'
import { getSonicMoods, getSonicThemes } from '@/services/connect/audiomuse'
import { MOODS } from '@/services/library/sonicHome'
import SegmentedControl, { type SegmentedOption } from '@/components/SegmentedControl.vue'
import {
  getDeezerGenres,
  searchDeezerPlaylists,
  type DeezerGenre,
  type DeezerPlaylist,
} from '@/services/connect/deezer'
import { getLocale } from '@/i18n'
import { findPreview } from '@/services/connect/previews'
import { previewSong } from '@/services/playback/preview'
import { previewHeardByGuests } from '@/services/playback/previewAvailability'
import type { ListenbrainzPeriod, ListenbrainzPlaylist } from '@/services/connect/listenbrainz'
import { matchedSongs, playlistSongIds, type ResolvedTrack } from '@/services/library/trackMatcher'
import {
  GENRE_SUGGESTIONS,
  LISTENBRAINZ_PERIODS,
  PROVIDER_NAMES,
  canSearch,
  defaultName,
  isPlaylistOp,
  loadProvider,
  maxLimit,
  opsFor,
  runBuilderSearch,
  saveProvider,
  type BuilderOp,
  type BuilderQuery,
  type BuilderSource,
} from '@/services/library/playlistBuilder'
import {
  chartCountries,
  loadChartCountry,
  saveChartCountry,
} from '@/services/library/chartCountries'
import { usePlaybackStore } from '@/stores/playback'
import type { Playlist, Song } from '@/types/library'
import { copyToClipboard } from '@/services/clipboard'

/**
 * Filling a new playlist from Deezer, ListenBrainz, Apple Music or AudioMuse: a chart, a
 * genre's top tracks, one artist's top tracks, or a listening history,
 * matched against what this library actually holds
 * (services/library/trackMatcher.ts).
 *
 * Two steps in one dialog rather than a wizard, because the result is only
 * worth showing as something to approve: a chart import is a guess about
 * which songs were meant, and the list of what was and wasn't found is the
 * point at which that guess is either accepted or thrown away.
 */
export default {
  name: 'PlaylistBuilderDialog',
  components: {
    CoverArt,
    LibrarySongPicker,
    ListenbrainzPlaylistPicker,
    SegmentedControl,
    SongContextMenu,
  },
  data() {
    return {
      GENRE_SUGGESTIONS,
      visible: false,
      step: 'form' as 'form' | 'result',
      busy: false,
      creating: false,
      queueing: false,
      error: '',
      /** The matched song the row menu is open for. */
      menuSong: null as Song | null,

      source: 'deezer' as BuilderSource,
      op: 'charts' as BuilderOp,
      deezerGenre: 0,
      deezerGenres: [] as DeezerGenre[],
      deezerGenresLoading: false,
      chartCountry: loadChartCountry(),
      tag: '',
      artist: '',
      // The seed of an AudioMuse "similar" run, or where a path
      // starts: a song picked out of the library.
      seedSong: null as Song | null,
      pathEnd: null as Song | null,
      // AudioMuse's moods and lyric themes, by Beacon's keys (home.moods,
      // home.themes), loaded once the source is picked.
      sonicMoods: [] as string[],
      sonicThemes: [] as string[],
      sonicListsLoading: false,
      sonicMood: '',
      sonicTheme: '',
      description: '',
      // The Deezer playlist picker, a search box like the seed picker.
      deezerPlaylist: null as DeezerPlaylist | null,
      playlistQuery: '',
      playlistOptions: [] as DeezerPlaylist[],
      playlistSearching: false,
      playlistSeq: 0,
      playlistSearchTimer: undefined as ReturnType<typeof setTimeout> | undefined,
      // Which preview song each row was started as, so its button can tell
      // whether the preview playing is its own.
      previewSongIds: {} as Record<number, string>,
      previewLoadingIndex: -1,
      /** Rows Deezer has no preview for, so their button says so. */
      noPreview: [] as number[],
      // One each, so that switching between the two does not send a pick
      // that is not on screen.
      lbFoundPlaylist: null as ListenbrainzPlaylist | null,
      lbMyPlaylist: null as ListenbrainzPlaylist | null,
      username: '',
      lbPeriod: 'month' as ListenbrainzPeriod,
      limit: 50,

      resolved: [] as ResolvedTrack[],
      playlistName: '',
      /** What to do when the name is an existing playlist's. Append is the
       * default because it cannot lose anything; replace is the one worth
       * choosing deliberately. */
      updateMode: 'append' as 'append' | 'replace',
      progressDone: 0,
      progressTotal: 0,
      /** Which missing row's copy button just flipped to a checkmark, and
       * the timer that flips it back. */
      copiedIndex: -1,
      copyResetTimer: undefined as ReturnType<typeof setTimeout> | undefined,
      // Flipped when the dialog closes mid-search, so the worker loop in
      // resolveTracks() stops issuing lookups for a dialog nobody is
      // looking at any more.
      abortSignal: { aborted: false },
    }
  },
  computed: {
    libraryStore() {
      return useLibraryStore()
    },
    /** v-combobox hands back `null` when its field is cleared, which every
     * `.trim()` on the way out would throw on. Normalised here, once. */
    genreTag: {
      get(): string {
        return this.tag
      },
      set(value: string | null) {
        this.tag = value ?? ''
      },
    },
    /** Emptying the field's text hands back `null`, like the comboboxes. */
    chartCountryValue: {
      get(): string {
        return this.chartCountry
      },
      set(value: string | null) {
        this.chartCountry = value ?? ''
        if (value) saveChartCountry(value)
      },
    },
    countryItems(): { value: string; title: string }[] {
      return chartCountries(getLocale(), this.$t)
    },
    limitMax(): number {
      return maxLimit(this.source)
    },
    /** What was picked, as far as the service goes. The pick itself stays,
     * for switching back. */
    shownLimit: {
      get(): number {
        return Math.min(this.limit, this.limitMax)
      },
      set(value: number) {
        this.limit = value
      },
    },
    deezerStore() {
      return useDeezerStore()
    },
    audiomuseStore() {
      return useAudioMuseStore()
    },
    mostPlayed(): Song[] {
      return this.libraryStore.mostPlayedSongs
    },
    /** AudioMuse answers with the library's own songs: nothing to match,
     * nothing missing. */
    fromLibrary(): boolean {
      return this.source === 'audiomuse'
    },
    showLimit(): boolean {
      return !isPlaylistOp(this.op)
    },
    moodItems(): { title: string; value: string }[] {
      return MOODS.filter((mood) => this.sonicMoods.includes(mood)).map((mood) => ({
        title: this.$t(`home.moods.${mood}`),
        value: mood,
      }))
    },
    themeItems(): { title: string; value: string }[] {
      return this.sonicThemes.map((theme) => ({
        title: this.$t(`home.themes.${theme}`),
        value: theme,
      }))
    },
    /** v-select hands back `null` when cleared, like the comboboxes. */
    sonicMoodValue: {
      get(): string {
        return this.sonicMood
      },
      set(value: string | null) {
        this.sonicMood = value ?? ''
      },
    },
    sonicThemeValue: {
      get(): string {
        return this.sonicTheme
      },
      set(value: string | null) {
        this.sonicTheme = value ?? ''
      },
    },
    listenbrainzStore() {
      return useListenbrainzStore()
    },
    /** Not while party guests listening along would hear it - the same
     * rule as an album's or playlist's preview button. */
    previewAvailable(): boolean {
      return !previewHeardByGuests()
    },
    providerName(): string {
      return PROVIDER_NAMES[this.source]
    },
    /** Deezer and AudioMuse only while they answer - without them every query
     * could only fail. */
    providerOptions(): SegmentedOption[] {
      const sources: BuilderSource[] = ['listenbrainz', 'appleMusic']
      if (this.deezerStore.available) sources.unshift('deezer')
      if (this.audiomuseStore.available) sources.push('audiomuse')
      return sources.map((value) => ({ title: PROVIDER_NAMES[value], value }))
    },
    /** Until the list arrives (or when it cannot), the overall chart is
     * still there to pick. */
    deezerGenreItems(): DeezerGenre[] {
      return this.deezerGenres.length
        ? this.deezerGenres
        : [{ id: 0, name: this.$t('deezer.allGenres') }]
    },
    sourceOptions(): { title: string; value: BuilderOp }[] {
      return opsFor(this.source).map(({ value, key }) => ({ title: this.$t(key), value }))
    },
    periodOptions(): { title: string; value: ListenbrainzPeriod }[] {
      return LISTENBRAINZ_PERIODS.map(({ value, key }) => ({ title: this.$t(key), value }))
    },
    /** The form as the search service takes it. */
    query(): BuilderQuery {
      return {
        source: this.source,
        op: this.op,
        limit: this.shownLimit,
        deezerGenre: this.deezerGenre,
        deezerPlaylist: this.deezerPlaylist,
        listenbrainzPlaylist: this.op === 'mine' ? this.lbMyPlaylist : this.lbFoundPlaylist,
        chartCountry: this.chartCountry,
        tag: this.tag,
        artist: this.artist,
        username: this.username,
        lbPeriod: this.lbPeriod,
        seedSong: this.seedSong,
        pathEnd: this.pathEnd,
        sonicMood: this.sonicMood,
        sonicTheme: this.sonicTheme,
        description: this.description,
      }
    },
    canSearch(): boolean {
      return !this.busy && canSearch(this.query, this.mostPlayed.length)
    },
    foundCount(): number {
      return this.resolved.filter((entry) => entry.match).length
    },
    /** What it builds is the main server's, so are the ones it can update. */
    ownPlaylists(): Playlist[] {
      return this.libraryStore.playlistsAcceptingSongs.filter(({ id }) => !serverOf(id))
    },
    playlistNames(): string[] {
      return this.ownPlaylists.map((playlist) => playlist.name)
    },
    /** v-combobox hands back `null` when cleared, the same as the genre
     * field above. */
    playlistNameValue: {
      get(): string {
        return this.playlistName
      },
      set(value: string | null) {
        this.playlistName = value ?? ''
      },
    },
    /** The playlist this name already belongs to, if any. Compared
     * case-insensitively on the trimmed name, because "Deezer Charts" and
     * "deezer charts" are the same playlist to anyone reading the list -
     * and creating a second one differing only in case is never what was
     * meant. Two playlists really sharing a name (which Subsonic permits)
     * resolve to the first; there is nothing here to tell them apart by.
     * One that cannot take songs (a smart playlist, someone else's) is not
     * offered for updating - the name then simply creates a new one. */
    existingPlaylist(): Playlist | null {
      const wanted = this.playlistName.trim().toLowerCase()
      if (!wanted) return null
      return (
        this.ownPlaylists.find((playlist) => playlist.name.trim().toLowerCase() === wanted) ?? null
      )
    },
    createLabel(): string {
      if (!this.existingPlaylist) return this.$t('common.create')
      return this.updateMode === 'replace'
        ? this.$t('builder.replaceAction')
        : this.$t('builder.appendAction')
    },
    progressPercent(): number {
      if (!this.progressTotal) return 0
      return (this.progressDone / this.progressTotal) * 100
    },
    progressLabel(): string {
      if (!this.progressTotal) return this.$t('builder.fetching', { provider: this.providerName })
      return this.$t('builder.matching', {
        done: this.$n(this.progressDone),
        total: this.$n(this.progressTotal),
      })
    },
  },
  watch: {
    op() {
      this.showPopularPlaylists()
    },
    /** Switching service keeps what was typed but drops what the new one
     * cannot do, and brings in that service's own username. */
    source(source: BuilderSource) {
      this.error = ''
      if (!this.sourceOptions.some((option) => option.value === this.op)) {
        this.op = this.sourceOptions[0]!.value
      }
      if (source === 'listenbrainz') this.username = this.listenbrainzStore.username
      if (source === 'deezer') void this.loadDeezerGenres()
      this.showPopularPlaylists()
      if (source === 'audiomuse') void this.loadSonicLists()
      saveProvider(source)
    },
    /** The menu's album and artist links lead away from here, and the page
     * they open would sit behind this dialog. */
    $route() {
      this.visible = false
    },
    visible(open: boolean) {
      if (open) {
        this.abortSignal = { aborted: false }
      } else {
        this.abortSignal.aborted = true
      }
    },
  },
  beforeUnmount() {
    clearTimeout(this.copyResetTimer)
    clearTimeout(this.playlistSearchTimer)
  },
  methods: {
    /** Opens on `source`, or else the service used last time. */
    open(source?: BuilderSource): void {
      this.source = source ?? loadProvider() ?? 'deezer'
      this.step = 'form'
      this.op = this.sourceOptions[0]!.value
      this.error = ''
      this.resolved = []
      this.seedSong = null
      this.pathEnd = null
      this.deezerPlaylist = null
      this.lbFoundPlaylist = null
      this.lbMyPlaylist = null
      this.playlistQuery = ''
      this.updateMode = 'append'
      this.username = this.source === 'listenbrainz' ? this.listenbrainzStore.username : ''
      if (this.source === 'deezer') void this.loadDeezerGenres()
      if (this.source === 'audiomuse') void this.loadSonicLists()
      void this.audiomuseStore.ensure().then((available) => {
        if (!available && this.source === 'audiomuse') this.leaveSource()
      })
      void this.deezerStore.ensure().then(() => {
        if (!this.deezerStore.available && this.source === 'deezer') this.leaveSource()
      })
      this.visible = true
      // The name field matches against these, so they have to be loaded
      // even when the dialog was opened somewhere other than the playlist
      // list. Cached, so this is usually free. Fire-and-forget: a failure
      // only costs the name suggestions, and the store has already recorded
      // it - without the catch this would surface as an unhandled rejection.
      void this.libraryStore.fetchPlaylists().catch(() => {})
    },

    /** To the first service there is, from one that does not answer. */
    leaveSource(): void {
      this.source = this.providerOptions[0]!.value as BuilderSource
    },

    /** Once per dialog: the genre list only changes with Deezer itself. A
     * failure leaves the overall chart as the one choice. */
    async loadDeezerGenres(): Promise<void> {
      if (this.deezerGenres.length || this.deezerGenresLoading) return
      this.deezerGenresLoading = true
      try {
        this.deezerGenres = await getDeezerGenres(getLocale())
      } catch (error) {
        console.error('[builder] Deezer genres failed:', error)
      } finally {
        this.deezerGenresLoading = false
      }
    },

    /** Deezer's playlist picker is not empty before anything is typed. */
    showPopularPlaylists(): void {
      if (this.source !== 'deezer' || this.op !== 'playlist') return
      if (!this.playlistOptions.length) void this.searchPlaylists()
    },

    /** Same pattern as the song picker (LibrarySongPicker): typing over a picked playlist
     * clears it, and the lookup waits for a pause in typing. */
    onPlaylistSearch(value: string | null): void {
      const query = value ?? ''
      this.playlistQuery = query
      if (this.deezerPlaylist && query === this.deezerPlaylist.title) return
      this.deezerPlaylist = null
      clearTimeout(this.playlistSearchTimer)
      this.playlistSearchTimer = setTimeout(() => void this.searchPlaylists(), 300)
    },

    /** A pasted link names exactly one playlist, so it is picked straight
     * away rather than offered as a list of one. */
    async searchPlaylists(): Promise<void> {
      const query = this.playlistQuery.trim()
      const seq = ++this.playlistSeq
      this.playlistSearching = true
      try {
        const found = await searchDeezerPlaylists(query)
        if (seq !== this.playlistSeq) return
        this.playlistOptions = found
        if (/^https?:\/\//i.test(query) && found.length === 1) this.deezerPlaylist = found[0]!
      } catch (error) {
        console.error('[builder] Deezer playlist search failed:', error)
        if (seq === this.playlistSeq) this.playlistOptions = []
      } finally {
        if (seq === this.playlistSeq) this.playlistSearching = false
      }
    },

    /** Once per dialog: AudioMuse's moods and themes only change with a
     * new analysis. A failure leaves the select empty, and the search
     * button with it. */
    async loadSonicLists(): Promise<void> {
      if (this.sonicMoods.length || this.sonicListsLoading) return
      this.sonicListsLoading = true
      try {
        const [moods, themes] = await Promise.all([getSonicMoods(), getSonicThemes()])
        this.sonicMoods = moods
        this.sonicThemes = themes
      } catch (error) {
        console.error('[builder] AudioMuse moods and themes failed:', error)
      } finally {
        this.sonicListsLoading = false
      }
    },

    /** Puts one track on the clipboard as "Artist - Title", the shape a
     * search box or a download program expects. Per track rather than in
     * bulk: a missing track is looked up on its own. The button flips to a
     * checkmark for a moment. */
    async copyTrack(entry: ResolvedTrack, index: number): Promise<void> {
      if (!(await copyToClipboard(`${entry.track.artist} - ${entry.track.title}`))) return
      clearTimeout(this.copyResetTimer)
      this.copiedIndex = index
      this.copyResetTimer = setTimeout(() => {
        this.copiedIndex = -1
      }, 2000)
    },

    /** The backend's own reason when it sent one (an unknown ListenBrainz
     * username is the common case, and "User not found" says far more than
     * a generic failure would), otherwise the caller's fallback. */
    messageFor(error: unknown, fallback: string): string {
      if (error instanceof ConnectApiError) {
        const detail = (error.body as { detail?: unknown })?.detail
        if (typeof detail === 'string' && detail) return detail
      }
      return fallback
    },

    async openSongMenu(song: Song, event: MouseEvent): Promise<void> {
      this.menuSong = song
      await this.$nextTick()
      const menu = this.$refs.songMenu as { open: (event: MouseEvent) => void } | undefined
      menu?.open(event)
    },

    isPreviewing(index: number): boolean {
      const playback = usePlaybackStore()
      const id = this.previewSongIds[index]
      return !!id && !!playback.preview && playback.currentSong?.id === id
    },

    previewIcon(index: number): string {
      if (this.noPreview.includes(index)) return 'mdi-music-note-off'
      return this.isPreviewing(index) ? 'mdi-stop' : 'mdi-play'
    },

    previewLabel(index: number): string {
      if (this.noPreview.includes(index)) return this.$t('builder.noPreview')
      return this.isPreviewing(index) ? this.$t('builder.stopPreview') : this.$t('builder.preview')
    },

    /** Plays a row's 30-second preview the way an album or playlist
     * preview plays (the store's startTracksPreview()): over the queue,
     * which waits paused, here or on the speakers being cast to. A second
     * click on the same row stops it. It goes on after the dialog closes -
     * the player shows it, and stops it, like any preview. */
    async togglePreview(entry: ResolvedTrack, index: number): Promise<void> {
      const playback = usePlaybackStore()
      if (this.isPreviewing(index)) {
        playback.endPreview()
        return
      }
      this.previewLoadingIndex = index
      try {
        const previewId = await findPreview({
          artist: entry.track.artist,
          title: entry.track.title,
          previewId: (entry.track as { previewId?: string }).previewId,
        })
        if (!previewId) {
          this.noPreview.push(index)
          return
        }
        const song = previewSong(previewId, entry.track)
        this.previewSongIds[index] = song.id
        await playback.startTracksPreview([song])
      } catch (error) {
        console.error('[builder] Preview failed:', error)
      } finally {
        this.previewLoadingIndex = -1
      }
    },

    async search(): Promise<void> {
      this.busy = true
      this.error = ''
      this.step = 'result'
      this.resolved = []
      this.noPreview = []
      this.previewSongIds = {}
      this.progressDone = 0
      this.progressTotal = 0

      try {
        const client = this.libraryStore.client()
        const resolved = await runBuilderSearch(this.query, {
          searchLibrary: async (query, limit) => (await client.search3(query, limit, 0, 0)).songs,
          soundsLikeYouPool: this.libraryStore.soundsLikeYouPool,
          onProgress: (done, total) => {
            this.progressDone = done
            this.progressTotal = total
          },
          signal: this.abortSignal,
        })
        if (this.abortSignal.aborted) return
        if (!resolved.length) {
          this.error = this.$t('builder.noTracks', { provider: this.providerName })
          this.step = 'form'
          return
        }
        this.resolved = resolved
        this.playlistName = defaultName(this.query, this.$t, this.deezerGenres, getLocale())
      } catch (error) {
        this.error = this.messageFor(
          error,
          this.$t('builder.failed', { provider: this.providerName }),
        )
        this.step = 'form'
      } finally {
        this.busy = false
      }
    },

    async create(): Promise<void> {
      const ids = playlistSongIds(this.resolved)
      if (!ids.length) return

      this.creating = true
      this.error = ''
      try {
        const existing = this.existingPlaylist
        if (!existing) {
          await this.libraryStore.createPlaylist(this.playlistName.trim(), ids)
        } else if (this.updateMode === 'replace') {
          await this.libraryStore.restorePlaylistSongs(existing.id, ids)
        } else {
          await this.appendToPlaylist(existing, ids)
        }
        this.visible = false
      } catch (error) {
        this.error = this.messageFor(error, this.$t('builder.createFailed'))
      } finally {
        this.creating = false
      }
    },

    /** Replaces the queue with the tracks the library has, without saving
     * a playlist - the result is worth hearing before it is worth keeping.
     * The queue drawer opens so the replacement is visible instead of
     * happening behind the dialog. */
    async play(): Promise<void> {
      const songs = matchedSongs(this.resolved)
      if (!songs.length) return
      this.queueing = true
      this.error = ''
      try {
        await usePlaybackStore().playSongList(songs, 0, false, songs.length > 1)
        this.visible = false
      } catch (error) {
        this.error = this.messageFor(error, this.$t('builder.playFailed'))
      } finally {
        this.queueing = false
      }
    },

    /** Adds the found tracks to the end of the queue without replacing what
     * is already there. addToQueue() opens the queue drawer itself. */
    appendQueue(): void {
      const songs = matchedSongs(this.resolved)
      if (!songs.length) return
      usePlaybackStore().addToQueue(songs)
      this.visible = false
    },

    /** Adds only what the playlist does not already hold. The list this
     * dialog produces overlaps heavily with a chart imported last week, and
     * appending it wholesale would put a second copy of every one of those
     * songs in there. */
    async appendToPlaylist(playlist: Playlist, ids: string[]): Promise<void> {
      const full = await this.libraryStore.fetchPlaylist(playlist.id)
      const present = new Set(full.songs.map((song) => song.id))
      const missing = ids.filter((id) => !present.has(id))
      // Everything found is already in there: nothing to write, and
      // sending an empty update would report a change that did not happen.
      if (!missing.length) return
      await this.libraryStore.addToPlaylist(playlist.id, missing)
    },
  },
}
</script>

<style scoped>
.dialog-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 0.5rem;
}

.dialog-head__text {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

/* The serif face the styleguide reserves for a dialog's subject. One per
 * dialog: the list below stays on the body scale. */
.dialog-head__title {
  font-size: 1.5rem;
}

.form,
.result {
  display: flex;
  flex-direction: column;
  gap: 1rem;
}

.limit__head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
}

.limit__value {
  font-variant-numeric: tabular-nums;
  font-weight: 600;
}

.progress {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  padding: 2rem 0;
}

.progress__label {
  font-size: 0.875rem;
}

/* The ratio is the headline of this step, so it is set as a figure rather
 * than buried in a sentence. */
.summary {
  display: flex;
  align-items: center;
  gap: 1rem;
  border-radius: 14px;
  border: 1px solid var(--beacon-hairline);
  background: rgba(var(--v-theme-on-surface), 0.02);
  padding: 14px 18px;
}

.summary__count {
  display: flex;
  align-items: baseline;
  gap: 0.2rem;
  font-variant-numeric: tabular-nums;
}

.summary__found {
  font-size: 1.75rem;
  font-weight: 700;
  line-height: 1;
}

.summary__total {
  font-size: 1rem;
}

.summary__text {
  flex: 1;
  min-width: 0;
}

.summary__label {
  font-weight: 600;
}

.existing {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}

.setting-note {
  color: rgb(var(--v-theme-warning));
}

.tracks-panel {
  /* The rows carry their own padding, and their separators have to reach
   * both edges - which is what --flush is for. */
  overflow: hidden;
}

.tracks {
  display: flex;
  flex-direction: column;
  list-style: none;
  padding: 0;
}

.tracks-head,
.track {
  display: grid;
  /* Rank, then the two sides either side of the arrow. The sides share
   * the remaining width evenly (1fr each, min-width 0 below) so neither
   * a long chart title nor a long album name can squeeze the other
   * out of view. */
  grid-template-columns: 1.75rem 1fr auto 1fr;
  align-items: center;
  gap: 0.75rem;
  padding: 0.5rem 18px;
}

.tracks-head {
  border-bottom: 1px solid var(--beacon-hairline);
  padding-top: 10px;
  padding-bottom: 10px;
  background: rgba(var(--v-theme-on-surface), 0.02);
}

/* The eyebrow's shape, in muted white rather than amber: amber is the
 * signal colour, and a pair of column labels is not a signal (styleguide,
 * "Column headings"). */
.column-label {
  font-size: 0.72rem;
  font-weight: 700;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  color: rgba(var(--v-theme-on-surface), 0.6);
}

/* The arrow column has no heading of its own, so the library heading has
 * to clear the width the arrow takes up in every row below it. */
.tracks-head__gap {
  width: 16px;
}

/* Between siblings only - a border after the last row would underline the
 * end of the list instead of separating anything. */
.track + .track {
  border-top: 1px solid var(--beacon-hairline);
}

.track {
  transition: background-color 120ms ease;
}

.track:hover {
  background: var(--beacon-hover);
}

/* A track the library does not have is not an error, it is simply not
 * there - so it steps back rather than colouring itself red. */
.track--missing {
  opacity: 0.62;
}

.track.track--library {
  grid-template-columns: 1.75rem 1fr;
}

/* ... but its copy button has to be readable to be found, so hovering the
 * row brings the whole thing back to full strength. */
.track--missing:hover {
  opacity: 1;
}

.track__rank {
  font-size: 0.875rem;
  font-variant-numeric: tabular-nums;
  font-weight: 600;
  color: rgba(var(--v-theme-on-surface), 0.55);
  text-align: right;
}

.track__side {
  display: flex;
  min-width: 0;
  flex-direction: column;
}

.track__side--found {
  flex-direction: row;
  align-items: center;
  gap: 0.5rem;
}

/* The source side carries the copy button beside the name for a track the
 * library does not have. */
.track__side--source {
  flex-direction: row;
  align-items: center;
  gap: 0.5rem;
}

.track__names {
  display: flex;
  min-width: 0;
  flex: 1;
  flex-direction: column;
}

.track__art {
  border-radius: 4px;
  flex-shrink: 0;
}

/* Vuetify's prepend slot leaves too little gap here, so the title sits
 * against the cover. */
.playlist-option__art {
  border-radius: 4px;
  margin-right: 12px;
  width: 36px;
  height: 36px;
  object-fit: cover;
}

.track__title,
.track__artist {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.track__arrow {
  flex-shrink: 0;
}

.track__note {
  flex-shrink: 0;
}

.track__preview {
  flex-shrink: 0;
}

/* A phone has no room for two columns side by side: the pair stacks, and
 * the arrow turns downwards to keep saying which way it reads. */
@media (max-width: 599px) {
  .tracks-head {
    display: none;
  }

  .track {
    grid-template-columns: 1.5rem 1fr;
    grid-template-areas:
      'rank source'
      'rank arrow'
      'rank found';
    gap: 0.25rem 0.5rem;
    padding: 0.6rem 14px;
  }

  .track__rank {
    grid-area: rank;
    align-self: start;
    padding-top: 0.1rem;
  }

  .track__side:first-of-type {
    grid-area: source;
  }

  .track__arrow {
    grid-area: arrow;
    justify-self: start;
    rotate: 90deg;
  }

  .track__side--found,
  .track__side--missing {
    grid-area: found;
  }

  .track.track--library {
    grid-template-columns: 1.5rem 1fr;
    grid-template-areas: 'rank found';
  }

  .summary {
    padding: 12px 14px;
  }
}
</style>
