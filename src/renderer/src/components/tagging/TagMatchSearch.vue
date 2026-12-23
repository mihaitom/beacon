<template>
  <div class="tag-search">
    <form class="tag-search__terms" @submit.prevent="searchTerms">
      <v-text-field
        ref="first"
        v-model="artist"
        :label="$t('tagging.fields.albumartist')"
        variant="outlined"
        density="compact"
        hide-details
      />
      <v-text-field
        v-model="album"
        :label="$t('tagging.fields.album')"
        variant="outlined"
        density="compact"
        hide-details
      />
      <v-text-field
        v-model="link"
        :label="$t('tagging.match.link')"
        placeholder="https://musicbrainz.org/release/..."
        :error-messages="linkWrong ? $t('tagging.match.linkWrong') : ''"
        variant="outlined"
        density="compact"
        hide-details="auto"
        class="tag-search__link"
      />
      <div class="tag-search__buttons">
        <v-btn
          v-if="acoustid && acoustid.state !== 'unavailable'"
          variant="tonal"
          rounded="pill"
          prepend-icon="mdi-ear-hearing"
          :loading="listening"
          :disabled="searching || !!picking"
          @click="listen"
        >
          {{ $t('tagging.match.listen') }}
        </v-btn>
        <v-btn
          type="submit"
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-magnify"
          :loading="searching"
          :disabled="listening || !!picking"
        >
          {{ $t('tagging.match.search') }}
        </v-btn>
      </div>
    </form>

    <div v-if="linking && acoustid?.state !== 'linked'" class="beacon-panel">
      <h3 class="eyebrow-label panel-title">AcoustID</h3>
      <tag-acoust-id :link="acoustid" @update:link="onLink" />
    </div>

    <p v-if="listening" class="text-body-small text-medium-emphasis" role="status">
      {{ $t('tagging.match.listeningHint') }}
    </p>
    <p v-if="heardNote" class="text-body-small text-medium-emphasis" role="status">
      {{ heardNote }}
    </p>
    <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
    <p v-else-if="searching" class="text-body-medium text-medium-emphasis" role="status">
      {{ $t('tagging.match.searching') }}
    </p>
    <p v-else-if="candidates && !candidates.length" class="text-body-medium text-medium-emphasis">
      {{ $t('tagging.match.none') }}
    </p>

    <ul v-if="candidates?.length" class="beacon-panel beacon-panel--flush tag-search__list">
      <li v-for="candidate in candidates" :key="candidate.id">
        <button
          type="button"
          class="tag-search__candidate"
          :disabled="!!picking"
          @click="$emit('pick', candidate, recordings)"
        >
          <span class="tag-search__text">
            <span class="text-body-medium tag-search__title">
              {{ candidate.title }}
              <span v-if="candidate.disambiguation" class="text-medium-emphasis">
                ({{ candidate.disambiguation }})
              </span>
            </span>
            <span class="text-body-small text-medium-emphasis">{{ editionOf(candidate) }}</span>
            <span class="text-body-small">
              <span :class="countClass(candidate)">
                {{
                  $t('tagging.match.songCount', { n: candidate.trackCount }, candidate.trackCount)
                }}
              </span>
              <template v-if="candidate.own"> · {{ $t('tagging.match.own') }}</template>
            </span>
          </span>
          <v-progress-circular
            v-if="picking === candidate.id"
            indeterminate
            size="20"
            width="2"
            color="primary"
          />
          <span
            v-else
            class="text-body-medium tag-search__score"
            :title="$t('tagging.match.score')"
          >
            {{ percent(candidate.score) }}
          </span>
        </button>
      </li>
    </ul>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  describeTagError,
  getAcoustId,
  listenToSongs,
  matchReleases,
  type AcoustIdLink,
  type HeardRecordings,
  type MatchFile,
  type MatchRequest,
  type ReleaseCandidate,
} from '@/services/connect/tagging'
import { releaseIdIn } from '@/services/library/tagEditing'
import { countryName } from '@/services/library/releaseCountries'
import { releaseTypeName } from '@/services/library/releaseTypes'
import { formatPercent } from '@/services/library/statsFormat'
import TagAcoustId from './TagAcoustId.vue'

/** A release for the whole world may list a hundred. */
const COUNTRIES_SHOWN = 3

/** Finding the album on MusicBrainz: by what its files say, by words, by a
 * pasted link, or by how the songs sound. */
export default {
  name: 'TagMatchSearch',
  components: { TagAcoustId },
  props: {
    files: { type: Array as PropType<MatchFile[]>, required: true },
    initialArtist: { type: String, default: '' },
    initialAlbum: { type: String, default: '' },
    /** The candidate being opened, by id. */
    picking: { type: String, default: '' },
  },
  emits: ['pick'],
  data() {
    return {
      artist: this.initialArtist,
      album: this.initialAlbum,
      link: '',
      linkWrong: false,
      candidates: null as ReleaseCandidate[] | null,
      recordings: {} as HeardRecordings,
      searching: false,
      listening: false,
      heardNote: '',
      failure: '',
      acoustid: null as AcoustIdLink | null,
      /** The linking panel is open. */
      linking: false,
      // Which search is the last: an earlier one answers for nobody.
      asked: 0,
    }
  },
  watch: {
    link() {
      this.linkWrong = false
    },
  },
  created() {
    // Without words of ours: the ids in the files go first.
    void this.search({})
    getAcoustId()
      .then((link) => (this.acoustid = link))
      .catch((error) => console.warn('[tagging] AcoustID not asked:', error))
  },
  beforeUnmount() {
    this.asked += 1
  },
  methods: {
    percent(score: number): string {
      return formatPercent(score, this.$i18n.locale)
    },
    editionOf(c: ReleaseCandidate): string {
      const label = [c.label, c.catalogNumber].filter(Boolean).join(' ')
      const types = c.types.map((type) => releaseTypeName(type, this.$t, this.$te)).join(' + ')
      const more = c.countries.length - COUNTRIES_SHOWN
      const countries =
        c.countries
          .slice(0, COUNTRIES_SHOWN)
          .map((code) => countryName(code, this.$i18n.locale, this.$t))
          .join(', ') + (more > 0 ? ` +${this.$n(more)}` : '')
      return [c.artist, types, c.date.slice(0, 4), countries, c.formats, label]
        .filter(Boolean)
        .join(' · ')
    },
    countClass(candidate: ReleaseCandidate): string {
      return candidate.trackCount === this.files.length ? 'text-medium-emphasis' : 'text-warning'
    },
    searchTerms(): Promise<void> {
      if (!this.link.trim()) return this.search({ artist: this.artist, album: this.album })
      const release = releaseIdIn(this.link)
      this.linkWrong = !release
      return release ? this.search({ release }) : Promise.resolve()
    },
    async search(terms: Partial<MatchRequest>): Promise<void> {
      const mine = ++this.asked
      this.searching = true
      this.failure = ''
      try {
        const heard = Object.keys(this.recordings).length ? { recordings: this.recordings } : {}
        const candidates = await matchReleases({ files: this.files, ...terms, ...heard })
        if (mine === this.asked) this.candidates = candidates
      } catch (error) {
        if (mine === this.asked) this.failure = describeTagError(error, this.$t)
      } finally {
        if (mine === this.asked) this.searching = false
      }
    },
    async listen(): Promise<void> {
      if (this.acoustid?.state !== 'linked') {
        this.linking = true
        return
      }
      const mine = ++this.asked
      this.listening = true
      this.searching = false
      this.failure = ''
      this.heardNote = ''
      try {
        const { recordings } = await listenToSongs(this.files.map((file) => file.id))
        if (mine !== this.asked) return
        this.recordings = recordings
        const heard = Object.values(recordings).filter((ids) => ids.length).length
        this.heardNote = this.$t('tagging.match.heard', { n: heard, total: this.files.length })
        if (heard) await this.search({})
      } catch (error) {
        if (mine !== this.asked) return
        if (ownLibraryErrorKey(error) === 'acoustid_key_needed') {
          this.acoustid = { state: 'unlinked' }
          this.linking = true
          return
        }
        this.failure = describeTagError(error, this.$t)
      } finally {
        this.listening = false
      }
    },
    /** Linked: on with what was asked for in the first place. */
    onLink(link: AcoustIdLink): void {
      this.acoustid = link
      if (link.state !== 'linked') return
      this.linking = false
      void this.listen()
    },
  },
}
</script>

<style scoped>
.tag-search {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.tag-search__terms {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
  /* Outlined labels rise over their field's edge. */
  padding-top: 6px;
}

.tag-search__link,
.tag-search__buttons {
  grid-column: 1 / -1;
}

.tag-search__buttons {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
}

.tag-search__list {
  list-style: none;
  margin: 0;
}

.tag-search__list > li + li {
  border-top: 1px solid var(--beacon-hairline);
}

.tag-search__candidate {
  appearance: none;
  display: flex;
  align-items: center;
  gap: 16px;
  width: 100%;
  padding: 10px 18px;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition: background 0.15s ease;
}

.tag-search__candidate:hover:not(:disabled) {
  background: var(--beacon-hover);
}

.tag-search__candidate:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.tag-search__candidate:disabled {
  cursor: default;
}

.tag-search__text {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
}

.tag-search__title {
  font-weight: 600;
}

.tag-search__score {
  font-variant-numeric: tabular-nums;
}
</style>
