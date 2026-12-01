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
        <div v-if="step === 'form'" class="form">
          <segmented-control
            v-model="source"
            :options="providerOptions"
            :label="$t('builder.provider')"
          />
          <v-select
            v-model="op"
            :items="sourceOptions"
            :label="$t('lastfm.source')"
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
            <template v-else-if="source === 'lastfm'">
              <v-select
                v-model="chartScope"
                :items="chartScopeOptions"
                :label="$t('lastfm.chartScope')"
                variant="solo-filled"
                hide-details
              />
              <!-- Its own country list, not the station directory's - the
               - two disagree on names, and Last.fm rejects most of the
               - directory's. See services/lastfmCountries.ts.
               - v-autocomplete rather than a select because the list runs
               - to roughly 250 entries. -->
              <v-autocomplete
                v-if="chartScope === 'country'"
                v-model="countryValue"
                :items="countryItems"
                item-title="name"
                item-value="value"
                :label="$t('lastfm.country')"
                :placeholder="$t('lastfm.countryPlaceholder')"
                variant="solo-filled"
                hide-details
                clearable
              />
            </template>
            <!-- ListenBrainz has sitewide charts but no per-country ones,
             - so a range is the only thing to pick. -->
            <v-select
              v-else
              v-model="periodValue"
              :items="periodOptions"
              :label="periodLabel"
              variant="solo-filled"
              hide-details
            />
          </template>

          <!-- A combobox, not a select: these are only the common tags,
           - and both services have a tag for nearly anything. Typing
           - something that isn't in the list is a normal way to use this. -->
          <v-combobox
            v-if="op === 'genre'"
            v-model="genreTag"
            :items="GENRE_SUGGESTIONS"
            :label="$t('lastfm.genre')"
            :placeholder="$t('lastfm.genrePlaceholder')"
            variant="solo-filled"
            hide-details
          />

          <v-text-field
            v-if="op === 'artist' || op === 'radio'"
            v-model="artist"
            :label="$t('lastfm.artist')"
            variant="solo-filled"
            hide-details
          />

          <!-- A search box that starts out listing Deezer's popular
           - playlists, and takes a pasted Deezer link as well as a name. -->
          <v-autocomplete
            v-if="op === 'playlist'"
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

          <!-- The seed is picked from the library rather than typed, so
           - what the service is asked about is always a song this server
           - holds. -->
          <library-song-picker
            v-if="op === 'similar' || op === 'discovery' || op === 'path'"
            v-model="seedSong"
            :label="op === 'path' ? $t('builder.pathFrom') : $t('lastfm.seedTrack')"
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
              :label="usernameLabel"
              :hint="usernameHint"
              persistent-hint
              variant="solo-filled"
            />
            <!-- The collaborative-filtering feed takes no range, so a
             - recommended list has nothing to pick here. -->
            <v-select
              v-if="op === 'mytop'"
              v-model="periodValue"
              :items="periodOptions"
              :label="periodLabel"
              variant="solo-filled"
              hide-details
            />
          </template>

          <!-- A playlist is matched whole: cutting a curated list short
           - would not be that list any more. -->
          <div v-if="showLimit" class="limit">
            <div class="limit__head">
              <span class="eyebrow-label">{{ $t('lastfm.limit') }}</span>
              <span class="limit__value">{{ limit }}</span>
            </div>
            <v-slider
              v-model="limit"
              :min="10"
              :max="200"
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
        <div v-else class="result">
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
                  {{ fromLibrary ? $t('builder.fromLibrary') : $t('lastfm.summaryFound') }}
                </p>
                <p class="text-body-small text-medium-emphasis">
                  {{ fromLibrary ? $t('builder.fromLibraryHint') : $t('lastfm.summaryHint') }}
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
                {{ $t('lastfm.existingPlaylist', { name: existingPlaylist.name }) }}
              </p>
              <v-radio-group v-model="updateMode" hide-details density="compact">
                <v-radio value="append" :label="$t('lastfm.modeAppend')" />
                <v-radio value="replace" :label="$t('lastfm.modeReplace')" />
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
                <span class="column-label">{{ $t('lastfm.columnLibrary') }}</span>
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
                 - gaps would claim a ranking Last.fm never gave. -->
                  <span class="track__rank">{{ index + 1 }}</span>

                  <!-- A song AudioMuse picked is already the library's own:
                   - there is no second side to compare it with. -->
                  <div v-if="!fromLibrary" class="track__side track__side--source">
                    <!-- Every row, found or not: a preview tells a close
                     - match apart from the wrong song as well as it lets a
                     - missing one be heard. Played like an album's or
                     - playlist's preview, so casting it works too. -->
                    <v-btn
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
                      :aria-label="$t('lastfm.copyTrack')"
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
                      {{ $t('lastfm.closeMatch') }}
                    </span>
                  </div>
                  <div v-else class="track__side track__side--missing">
                    <span class="text-body-small text-medium-emphasis">
                      {{ $t('lastfm.missing') }}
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
          {{ $t('lastfm.back') }}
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
              {{ $t('lastfm.queueMenu') }}
            </v-btn>
          </template>
          <v-list density="compact">
            <v-list-item @click="play">
              <template #prepend><v-icon icon="mdi-play" size="small" /></template>
              <v-list-item-title>{{ $t('lastfm.newQueue') }}</v-list-item-title>
            </v-list-item>
            <v-list-item @click="appendQueue">
              <template #prepend><v-icon icon="mdi-playlist-plus" size="small" /></template>
              <v-list-item-title>{{ $t('lastfm.appendQueue') }}</v-list-item-title>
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
          {{ $t('lastfm.search') }}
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
import { useLibraryStore } from '@/stores/library'
import CoverArt from './CoverArt.vue'
import SongContextMenu from './SongContextMenu.vue'
import LibrarySongPicker from './LibrarySongPicker.vue'
import { ConnectApiError } from '@/services/connect/http'
import { useLastfmStore } from '@/stores/lastfm'
import { useListenbrainzStore } from '@/stores/listenbrainz'
import { useAudioMuseStore } from '@/stores/audiomuse'
import {
  getSonicMoods,
  getSonicThemes,
  sonicMix,
  sonicMood,
  sonicPath,
  sonicSearch,
  sonicTheme,
} from '@/services/connect/audiomuse'
import { MOODS } from '@/composables/sonicHomeShelves'
import { pickSoundsLikeYouSeeds } from '@/services/library/soundsLikeYou'
import SegmentedControl, { type SegmentedOption } from '@/components/SegmentedControl.vue'
import {
  getDeezerGenres,
  getDeezerTracks,
  findDeezerPreview,
  searchDeezerPlaylists,
  type DeezerGenre,
  type DeezerOp,
  type DeezerPlaylist,
} from '@/services/connect/deezer'
import { getLocale } from '@/i18n'
import { deezerPreviewSong } from '@/services/playback/preview'
import { previewHeardByGuests } from '@/services/playback/previewAvailability'
import { getLastfmTracks, type LastfmOp, type LastfmPeriod } from '@/services/connect/lastfm'
import {
  getListenbrainzTracks,
  type ListenbrainzOp,
  type ListenbrainzPeriod,
} from '@/services/connect/listenbrainz'
import {
  matchedSongs,
  playlistSongIds,
  resolveTracks,
  type ResolvedTrack,
} from '@/services/library/lastfmMatcher'
import { usePlaybackStore } from '@/stores/playback'
import type { Playlist, Song } from '@/types/library'
import { LASTFM_COUNTRIES, type LastfmCountry } from '@/services/lastfmCountries'
import {
  loadRecentCountries,
  pinRecentCountries,
  saveRecentCountries,
  withRecentCountry,
  type CountryDividerItem,
} from '@/services/recentCountries'

/** Which service the builder reads from. Deezer, Last.fm and ListenBrainz
 * share the whole matcher/result/creation half and differ only in which
 * backend query they send (see search()); AudioMuse answers in library
 * songs, so it skips the matching. */
type BuilderSource = 'deezer' | 'lastfm' | 'listenbrainz' | 'audiomuse'
type AudioMuseOp =
  'mood' | 'theme' | 'describe' | 'similar' | 'discovery' | 'path' | 'soundsLikeYou'
type BuilderOp = LastfmOp | ListenbrainzOp | DeezerOp | AudioMuseOp

// The same draw as Home's "Sounds like you": a blend of all the most
// played songs averages out into the library's middle.
const SOUNDS_LIKE_YOU_SEEDS = 5

// Service names are brands, not copy, so they are not translated.
const PROVIDER_NAMES: Record<BuilderSource, string> = {
  deezer: 'Deezer',
  lastfm: 'Last.fm',
  listenbrainz: 'ListenBrainz',
  audiomuse: 'AudioMuse',
}

// The service picked last, so the builder opens on it again. A per-device
// convenience, not an account setting.
const PROVIDER_KEY = 'beacon.playlist-builder-provider'

function loadProvider(): BuilderSource | null {
  try {
    const stored = localStorage.getItem(PROVIDER_KEY)
    return stored && stored in PROVIDER_NAMES ? (stored as BuilderSource) : null
  } catch {
    return null
  }
}

function saveProvider(source: BuilderSource): void {
  try {
    localStorage.setItem(PROVIDER_KEY, source)
  } catch {
    // Only costs opening on the default next time.
  }
}

// Common Last.fm tags, offered as suggestions rather than as the only
// choices - the field is a combobox, and anything typed into it is sent
// as-is. Deliberately international: the list a German listener wants is
// not the one a Spanish or Italian one wants, and a picker that leans on
// any single country reads as noise everywhere else. Grouped by family
// rather than sorted alphabetically - the combobox filters as you type, so
// the list is for browsing, and "House/Techno/Trance/Drum And Bass"
// together is easier to scan than those four scattered through the
// alphabet. Not translated: they go out as the search term itself, and
// Last.fm's tags are the English ones (its tag index is case-insensitive,
// so the capitalisation here is cosmetic).
const GENRE_SUGGESTIONS = [
  'Rock',
  'Classic Rock',
  'Alternative',
  'Indie',
  'Punk',
  'Metal',
  'Hard Rock',
  'Pop',
  'Dance',
  'Disco',
  'Electronic',
  'House',
  'Techno',
  'Trance',
  'Drum And Bass',
  'Dubstep',
  'Ambient',
  'Hip Hop',
  'Rap',
  'RnB',
  'Soul',
  'Funk',
  'Reggae',
  'Latin',
  'Jazz',
  'Blues',
  'Classical',
  'Country',
  'Folk',
  'Singer-Songwriter',
  'Soundtrack',
]

/**
 * Filling a new playlist from Deezer, Last.fm or ListenBrainz: a chart, a
 * genre's top tracks, one artist's top tracks, or a listening history,
 * matched against what this library actually holds
 * (services/library/lastfmMatcher.ts).
 *
 * Two steps in one dialog rather than a wizard, because the result is only
 * worth showing as something to approve: a chart import is a guess about
 * which songs were meant, and the list of what was and wasn't found is the
 * point at which that guess is either accepted or thrown away.
 */
export default {
  name: 'PlaylistBuilderDialog',
  components: { CoverArt, LibrarySongPicker, SegmentedControl, SongContextMenu },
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
      chartScope: 'country' as 'country' | 'global',
      country: '',
      tag: '',
      artist: '',
      // The seed of a "similar tracks" run, or where an AudioMuse path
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
      username: '',
      period: '1month' as LastfmPeriod,
      lbPeriod: 'month' as ListenbrainzPeriod,
      limit: 50,
      // Shared with the radio station directory (services/recentCountries)
      // - a country picked there is offered here too. Keyed by ISO code,
      // which is the one thing the two country lists agree on.
      recentCountryCodes: loadRecentCountries(),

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
    /** The autocomplete's clear button sets the model to null, the same
     * as the two comboboxes below. */
    countryValue: {
      get(): string {
        return this.country
      },
      set(value: string | null) {
        this.country = value ?? ''
      },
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
    lastfmStore() {
      return useLastfmStore()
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
      return this.op !== 'playlist'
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
    /** Last.fm only once connect has a key for it, AudioMuse only while it
     * answers - without either every query could only fail. */
    providerOptions(): SegmentedOption[] {
      const sources: BuilderSource[] = ['deezer']
      if (this.lastfmStore.configured) sources.push('lastfm')
      sources.push('listenbrainz')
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
    usernameLabel(): string {
      return this.source === 'listenbrainz'
        ? this.$t('listenbrainz.username')
        : this.$t('lastfm.username')
    },
    usernameHint(): string {
      return this.source === 'listenbrainz'
        ? this.$t('listenbrainz.usernameHint')
        : this.$t('lastfm.usernameHint')
    },
    periodLabel(): string {
      return this.source === 'listenbrainz'
        ? this.$t('listenbrainz.period')
        : this.$t('lastfm.period')
    },
    sourceOptions(): { title: string; value: BuilderOp }[] {
      if (this.source === 'audiomuse') {
        return [
          { title: this.$t('builder.sourceMood'), value: 'mood' },
          { title: this.$t('builder.sourceTheme'), value: 'theme' },
          { title: this.$t('builder.sourceDescribe'), value: 'describe' },
          { title: this.$t('builder.sourceSimilar'), value: 'similar' },
          { title: this.$t('builder.sourceDiscovery'), value: 'discovery' },
          { title: this.$t('builder.sourcePath'), value: 'path' },
          { title: this.$t('builder.sourceSoundsLikeYou'), value: 'soundsLikeYou' },
        ]
      }
      if (this.source === 'deezer') {
        return [
          { title: this.$t('deezer.sourceCharts'), value: 'charts' },
          { title: this.$t('deezer.sourceArtist'), value: 'artist' },
          { title: this.$t('deezer.sourceRadio'), value: 'radio' },
          { title: this.$t('deezer.sourcePlaylist'), value: 'playlist' },
        ]
      }
      if (this.source === 'listenbrainz') {
        return [
          { title: this.$t('listenbrainz.sourceCharts'), value: 'charts' },
          { title: this.$t('listenbrainz.sourceGenre'), value: 'genre' },
          { title: this.$t('listenbrainz.sourceArtist'), value: 'artist' },
          { title: this.$t('listenbrainz.sourceMyTop'), value: 'mytop' },
          { title: this.$t('listenbrainz.sourceRecommended'), value: 'recommended' },
        ]
      }
      return [
        { title: this.$t('lastfm.sourceCharts'), value: 'charts' },
        { title: this.$t('lastfm.sourceGenre'), value: 'genre' },
        { title: this.$t('lastfm.sourceArtist'), value: 'artist' },
        { title: this.$t('lastfm.sourceSimilar'), value: 'similar' },
        { title: this.$t('lastfm.sourceMyTop'), value: 'mytop' },
      ]
    },
    chartScopeOptions(): { title: string; value: string }[] {
      return [
        { title: this.$t('lastfm.chartCountry'), value: 'country' },
        { title: this.$t('lastfm.chartGlobal'), value: 'global' },
      ]
    },
    periodOptions(): { title: string; value: LastfmPeriod | ListenbrainzPeriod }[] {
      if (this.source === 'listenbrainz') {
        return [
          { title: this.$t('listenbrainz.periodWeek'), value: 'week' },
          { title: this.$t('listenbrainz.periodMonth'), value: 'month' },
          { title: this.$t('listenbrainz.periodQuarter'), value: 'quarter' },
          { title: this.$t('listenbrainz.periodHalfYearly'), value: 'half_yearly' },
          { title: this.$t('listenbrainz.periodYear'), value: 'year' },
          { title: this.$t('listenbrainz.periodAllTime'), value: 'all_time' },
        ]
      }
      return [
        { title: this.$t('lastfm.period7day'), value: '7day' },
        { title: this.$t('lastfm.period1month'), value: '1month' },
        { title: this.$t('lastfm.period3month'), value: '3month' },
        { title: this.$t('lastfm.period6month'), value: '6month' },
        { title: this.$t('lastfm.period12month'), value: '12month' },
        { title: this.$t('lastfm.periodOverall'), value: 'overall' },
      ]
    },
    /** One v-model for the range picker, whichever service is active — the
     * template shows a single select and should not have to know which
     * field it writes to. */
    periodValue: {
      get(): LastfmPeriod | ListenbrainzPeriod {
        return this.source === 'listenbrainz' ? this.lbPeriod : this.period
      },
      set(value: LastfmPeriod | ListenbrainzPeriod) {
        if (this.source === 'listenbrainz') this.lbPeriod = value as ListenbrainzPeriod
        else this.period = value as LastfmPeriod
      },
    },
    canSearch(): boolean {
      if (this.busy) return false
      if (this.source === 'audiomuse') {
        if (this.op === 'mood') return !!this.sonicMood
        if (this.op === 'theme') return !!this.sonicTheme
        if (this.op === 'describe') return !!this.description.trim()
        if (this.op === 'path') {
          return !!this.seedSong && !!this.pathEnd && this.seedSong.id !== this.pathEnd.id
        }
        if (this.op === 'soundsLikeYou') return this.mostPlayed.length > 0
      }
      if (this.op === 'genre') return !!this.tag.trim()
      if (this.op === 'artist' || this.op === 'radio') return !!this.artist.trim()
      if (this.op === 'playlist') return !!this.deezerPlaylist
      if (this.op === 'similar') return !!this.seedSong
      if (this.op === 'mytop' || this.op === 'recommended') return !!this.username.trim()
      if (this.op === 'charts' && this.source === 'lastfm' && this.chartScope === 'country') {
        return !!this.country.trim()
      }
      return true
    },
    foundCount(): number {
      return this.resolved.filter((entry) => entry.match).length
    },
    countryOptions(): LastfmCountry[] {
      return LASTFM_COUNTRIES
    },
    /** The recently picked countries first, then the rest alphabetically.
     * The shared list holds ISO codes, while this picker's value is the
     * name Last.fm wants - the mapping happens through the options, which
     * carry both. */
    countryItems(): (LastfmCountry | CountryDividerItem)[] {
      return pinRecentCountries(this.countryOptions, this.recentCountryCodes)
    },
    /** The picked country as it should read in a playlist name: the
     * friendly label, not the API's own spelling ("Libya", not "Libyan
     * Arab Jamahiriya"). */
    countryName(): string {
      return (
        this.countryOptions.find((option) => option.value === this.country)?.name ?? this.country
      )
    },
    playlistNames(): string[] {
      return this.libraryStore.playlistsAcceptingSongs.map((playlist) => playlist.name)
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
     * case-insensitively on the trimmed name, because "Last.fm Charts" and
     * "last.fm charts" are the same playlist to anyone reading the list -
     * and creating a second one differing only in case is never what was
     * meant. Two playlists really sharing a name (which Subsonic permits)
     * resolve to the first; there is nothing here to tell them apart by.
     * One that cannot take songs (a smart playlist, someone else's) is not
     * offered for updating - the name then simply creates a new one. */
    existingPlaylist(): Playlist | null {
      const wanted = this.playlistName.trim().toLowerCase()
      if (!wanted) return null
      return (
        this.libraryStore.playlistsAcceptingSongs.find(
          (playlist) => playlist.name.trim().toLowerCase() === wanted,
        ) ?? null
      )
    },
    createLabel(): string {
      if (!this.existingPlaylist) return this.$t('common.create')
      return this.updateMode === 'replace'
        ? this.$t('lastfm.replaceAction')
        : this.$t('lastfm.appendAction')
    },
    progressPercent(): number {
      if (!this.progressTotal) return 0
      return (this.progressDone / this.progressTotal) * 100
    },
    progressLabel(): string {
      if (!this.progressTotal) return this.$t('builder.fetching', { provider: this.providerName })
      return this.$t('lastfm.matching', {
        done: this.$n(this.progressDone),
        total: this.$n(this.progressTotal),
      })
    },
  },
  watch: {
    /** The picker is not empty before anything is typed: it opens on
     * Deezer's popular playlists. */
    op(op: BuilderOp) {
      if (op === 'playlist' && !this.playlistOptions.length) void this.searchPlaylists()
    },
    /** Switching service keeps what was typed but drops what the new one
     * cannot do, and brings in that service's own username. */
    source(source: BuilderSource) {
      this.error = ''
      if (!this.sourceOptions.some((option) => option.value === this.op)) {
        this.op = this.sourceOptions[0]!.value
      }
      if (source === 'listenbrainz') this.username = this.listenbrainzStore.username
      else if (source === 'lastfm') this.username = this.lastfmStore.username
      if (source === 'deezer') void this.loadDeezerGenres()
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
      this.playlistQuery = ''
      this.updateMode = 'append'
      this.username =
        this.source === 'listenbrainz'
          ? this.listenbrainzStore.username
          : this.source === 'lastfm'
            ? this.lastfmStore.username
            : ''
      if (this.source === 'deezer') void this.loadDeezerGenres()
      if (this.source === 'audiomuse') void this.loadSonicLists()
      // Cached per session. A remembered Last.fm whose key has since gone
      // falls back to Deezer rather than opening on a service that fails.
      void this.lastfmStore.checkConfigured().then((configured) => {
        if (!configured && this.source === 'lastfm') this.source = 'deezer'
      })
      void this.audiomuseStore.ensure().then((available) => {
        if (!available && this.source === 'audiomuse') this.source = 'deezer'
      })
      this.visible = true
      // The name field matches against these, so they have to be loaded
      // even when the dialog was opened somewhere other than the playlist
      // list. Cached, so this is usually free. Fire-and-forget: a failure
      // only costs the name suggestions, and the store has already recorded
      // it - without the catch this would surface as an unhandled rejection.
      void this.libraryStore.fetchPlaylists().catch(() => {})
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

    /** The songs AudioMuse picks for the chosen source. A path, a similar
     * and a discovery mix start with the song they were built from. */
    async fetchSonicSongs(): Promise<Song[]> {
      const n = this.limit
      const seed = this.seedSong
      switch (this.op as AudioMuseOp) {
        case 'mood':
          return sonicMood(this.sonicMood, n)
        case 'theme':
          return sonicTheme(this.sonicTheme, n)
        case 'describe':
          return sonicSearch('sound', this.description.trim(), n)
        case 'path':
          return [seed!, ...(await sonicPath(seed!.id, this.pathEnd!.id, n))]
        case 'soundsLikeYou':
          return sonicMix({
            method: 'blend',
            add: pickSoundsLikeYouSeeds(this.libraryStore.soundsLikeYouPool, {
              count: SOUNDS_LIKE_YOU_SEEDS,
            }).map((song) => ({ id: song.id })),
            n,
          })
        default:
          return [
            seed!,
            ...(await sonicMix({
              method: this.op === 'discovery' ? 'discovery' : 'similar',
              add: [{ id: seed!.id }],
              n: n - 1,
              exclude: [seed!.id],
            })),
          ]
      }
    },

    /** Stores the country just searched with, so it sits at the top of
     * the picker next time - here and in the radio station directory.
     * Recorded on use rather than on selection: a country clicked through
     * while browsing the list is not one that was meant. */
    rememberCountry(): void {
      if (this.source !== 'lastfm' || this.op !== 'charts' || this.chartScope !== 'country') return
      const picked = this.countryOptions.find((option) => option.value === this.country)
      if (!picked) return
      this.recentCountryCodes = withRecentCountry(this.recentCountryCodes, picked.code)
      saveRecentCountries(this.recentCountryCodes)
    },

    /** Puts one track on the clipboard as "Artist - Title", the shape a
     * search box or a download program expects. Per track rather than in
     * bulk: a missing track is looked up on its own. The button flips to a
     * checkmark for a moment - a failure only logs, the same as the other
     * copy buttons in the app, and the checkmark simply not appearing says
     * enough. */
    async copyTrack(entry: ResolvedTrack, index: number): Promise<void> {
      try {
        await navigator.clipboard.writeText(`${entry.track.artist} - ${entry.track.title}`)
        clearTimeout(this.copyResetTimer)
        this.copiedIndex = index
        this.copyResetTimer = setTimeout(() => {
          this.copiedIndex = -1
        }, 2000)
      } catch (error) {
        console.error('[lastfm] Failed to copy the track:', error)
      }
    },

    /** The name a playlist gets before anyone edits it — descriptive
     * enough that three imports don't sit in the list as "Last.fm",
     * "Last.fm (1)" and "Last.fm (2)". */
    defaultName(): string {
      if (this.source === 'audiomuse') return this.sonicName()
      if (this.source === 'deezer') {
        if (this.op === 'artist')
          return this.$t('deezer.nameArtist', { artist: this.artist.trim() })
        if (this.op === 'radio') return this.$t('deezer.nameRadio', { artist: this.artist.trim() })
        if (this.op === 'playlist') return this.deezerPlaylist?.title ?? ''
        const genre = this.deezerGenres.find((entry) => entry.id === this.deezerGenre)
        return this.deezerGenre && genre
          ? this.$t('deezer.nameGenreCharts', { genre: genre.name })
          : this.$t('deezer.nameCharts')
      }
      if (this.source === 'listenbrainz') {
        if (this.op === 'genre') {
          return this.$t('listenbrainz.nameGenre', { tag: this.tag.trim() })
        }
        if (this.op === 'artist') {
          return this.$t('listenbrainz.nameArtist', { artist: this.artist.trim() })
        }
        if (this.op === 'mytop') {
          const period = this.periodOptions.find((entry) => entry.value === this.lbPeriod)
          return this.$t('listenbrainz.nameMyTop', { period: period?.title ?? '' })
        }
        if (this.op === 'recommended') return this.$t('listenbrainz.nameRecommended')
        return this.$t('listenbrainz.nameCharts')
      }
      if (this.op === 'genre') return this.$t('lastfm.nameGenre', { tag: this.tag.trim() })
      if (this.op === 'artist') return this.$t('lastfm.nameArtist', { artist: this.artist.trim() })
      if (this.op === 'similar') {
        return this.$t('lastfm.nameSimilar', { title: this.seedSong?.title ?? '' })
      }
      if (this.op === 'mytop') {
        const period = this.periodOptions.find((entry) => entry.value === this.period)
        return this.$t('lastfm.nameMyTop', { period: period?.title ?? '' })
      }
      return this.chartScope === 'global'
        ? this.$t('lastfm.nameGlobalCharts')
        : this.$t('lastfm.nameCountryCharts', { country: this.countryName.trim() })
    },

    sonicName(): string {
      const title = this.seedSong?.title ?? ''
      switch (this.op as AudioMuseOp) {
        case 'mood':
          return this.$t('builder.nameMood', { mood: this.$t(`home.moods.${this.sonicMood}`) })
        case 'theme':
          return this.$t('builder.nameTheme', { theme: this.$t(`home.themes.${this.sonicTheme}`) })
        case 'describe':
          return this.description.trim()
        case 'path':
          return this.$t('builder.namePath', { from: title, to: this.pathEnd?.title ?? '' })
        case 'soundsLikeYou':
          return this.$t('home.soundsLikeYou')
        case 'discovery':
          return this.$t('builder.nameDiscovery', { title })
        default:
          return this.$t('builder.nameSimilar', { title })
      }
    },

    /** The backend's own reason when it sent one (an unknown Last.fm
     * username is the common case, and "User not found" says far more than
     * a generic failure would), otherwise the caller's fallback. */
    messageFor(error: unknown, fallback: string): string {
      if (error instanceof ConnectApiError) {
        const detail = (error.body as { detail?: unknown })?.detail
        if (detail === 'lastfm_pro_required') return this.$t('lastfm.proRequired')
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

    /** Plays a row's 30-second Deezer preview the way an album or playlist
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
        const deezerId = await findDeezerPreview({
          artist: entry.track.artist,
          title: entry.track.title,
          id: (entry.track as { deezerId?: number }).deezerId,
        })
        if (!deezerId) {
          this.noPreview.push(index)
          return
        }
        const song = deezerPreviewSong(deezerId, entry.track)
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
        if (this.source === 'audiomuse') {
          const songs = await this.fetchSonicSongs()
          if (this.abortSignal.aborted) return
          if (songs.length === 0) {
            this.error = this.$t('builder.noTracks', { provider: this.providerName })
            this.step = 'form'
            return
          }
          this.resolved = songs.map((song) => ({
            track: { title: song.title, artist: song.artist, mbid: '' },
            match: { song, confidence: 'exact' },
          }))
          this.playlistName = this.defaultName()
          return
        }
        // "similar" sends the picked seed song, not the artist text field -
        // that field belongs to the "top tracks of an artist" source.
        const seed = this.op === 'similar' ? this.seedSong : null
        const tracks =
          this.source === 'deezer'
            ? await getDeezerTracks({
                op: this.op as DeezerOp,
                limit: this.limit,
                genre: this.deezerGenre,
                artist: this.artist.trim(),
                playlist: this.deezerPlaylist?.id,
              })
            : this.source === 'listenbrainz'
              ? await getListenbrainzTracks({
                  op: this.op as ListenbrainzOp,
                  limit: this.limit,
                  tag: this.tag.trim(),
                  artist: this.artist.trim(),
                  username: this.username.trim(),
                  period: this.lbPeriod,
                })
              : await getLastfmTracks({
                  op: this.op as LastfmOp,
                  limit: this.limit,
                  country:
                    this.op === 'charts' && this.chartScope === 'country'
                      ? this.country.trim()
                      : '',
                  tag: this.tag.trim(),
                  artist: seed ? seed.artist : this.artist.trim(),
                  track: seed ? seed.title : '',
                  username: this.username.trim(),
                  period: this.period,
                })

        // The usernames are only read from Settings: typing one here to look
        // at someone else's charts must not repoint Home's shelf or the
        // Stats import.
        if (this.source === 'lastfm') this.rememberCountry()
        if (this.abortSignal.aborted) return

        if (tracks.length === 0) {
          this.error = this.$t('builder.noTracks', { provider: this.providerName })
          this.step = 'form'
          return
        }

        this.progressTotal = tracks.length
        const client = this.libraryStore.client()
        this.resolved = await resolveTracks(
          tracks,
          async (query, limit) => (await client.search3(query, limit, 0, 0)).songs,
          (done) => {
            this.progressDone = done
          },
          this.abortSignal,
        )
        this.playlistName = this.defaultName()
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
        this.error = this.messageFor(error, this.$t('lastfm.createFailed'))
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
        this.error = this.messageFor(error, this.$t('lastfm.playFailed'))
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
   * a long Last.fm title nor a long album name can squeeze the other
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
