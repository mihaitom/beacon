<template>
  <div class="tag-search">
    <div class="tag-search__head">
      <h2 class="eyebrow-label tag-search__title">{{ $t('tagging.match.which') }}</h2>
      <v-btn
        variant="text"
        size="small"
        rounded="pill"
        :append-icon="termsOpen ? 'mdi-chevron-up' : 'mdi-chevron-down'"
        :aria-expanded="termsOpen"
        @click="termsOpen = !termsOpen"
      >
        {{ $t('tagging.match.otherTerms') }}
      </v-btn>
    </div>
    <form v-show="termsOpen" class="tag-search__terms" @submit.prevent="searchTerms">
      <v-text-field
        v-model="artist"
        :label="$t('tagging.fields.albumartist')"
        variant="solo-filled"
        density="comfortable"
        hide-details
      />
      <v-text-field
        v-model="album"
        :label="$t('tagging.fields.album')"
        variant="solo-filled"
        density="comfortable"
        hide-details
      />
      <v-text-field
        v-model="link"
        :label="$t('tagging.match.link')"
        placeholder="https://musicbrainz.org/release/..."
        :error-messages="linkWrong ? $t('tagging.match.linkWrong') : ''"
        variant="solo-filled"
        density="comfortable"
        hide-details="auto"
      />
      <v-btn
        type="submit"
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-magnify"
        :loading="searching"
        :disabled="listening"
        class="tag-search__submit"
      >
        {{ $t('tagging.match.search') }}
      </v-btn>
    </form>

    <div v-if="acoustid && acoustid.state !== 'unavailable'" class="tag-search__listen">
      <v-btn
        v-if="!allHeard"
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-ear-hearing"
        :loading="listening"
        :disabled="searching"
        @click="listen"
      >
        {{ $t('tagging.match.listen') }}
      </v-btn>
      <p v-if="listening" class="text-body-small text-medium-emphasis" role="status">
        {{ $t('tagging.match.listeningHint') }}
      </p>
      <p v-if="heardNote" class="text-body-small text-medium-emphasis" role="status">
        {{ heardNote }}
      </p>
    </div>
    <div v-if="linking && acoustid?.state !== 'linked'" class="beacon-panel">
      <h3 class="eyebrow-label panel-title">AcoustID</h3>
      <tag-acoust-id :link="acoustid" @update:link="onLink" />
    </div>

    <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
    <div v-else-if="searching" role="status">
      <p class="visually-hidden">{{ $t('tagging.match.searching') }}</p>
      <div v-for="n in BLANKS" :key="n" class="tag-search__blank" aria-hidden="true">
        <v-skeleton-loader type="image" class="tag-search__blank-cover" />
        <v-skeleton-loader type="text@4" color="transparent" class="tag-search__blank-text" />
      </div>
    </div>
    <p v-else-if="candidates && !candidates.length" class="text-body-medium text-medium-emphasis">
      {{ $t('tagging.match.none') }}
    </p>

    <transition-group
      v-if="listed.length && !searching"
      tag="ul"
      name="tag-search"
      class="tag-search__list"
      @mouseenter="pointing = true"
      @mouseleave="letGo"
    >
      <li v-for="candidate in listed" :key="candidate.id">
        <tag-edition
          :edition="candidate"
          :fit="fits[candidate.id]"
          :comparing="comparing"
          :picked="candidate.id === (picking || picked)"
          :loading="candidate.id === picking"
          @pick="$emit('pick', candidate, sounds)"
        />
      </li>
    </transition-group>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  describeTagError,
  fitRelease,
  getAcoustId,
  matchReleases,
  type AcoustIdLink,
  type EditionFit,
  type HeardSounds,
  type MatchFile,
  type MatchRequest,
  type ReleaseCandidate,
} from '@/services/connect/tagging'
import { hearSongs, soundsKept } from '@/services/library/heardSounds'
import { releaseIdIn } from '@/services/library/tagEditing'
import TagAcoustId from './TagAcoustId.vue'
import TagEdition from './TagEdition.vue'

/** As many as fit on a screen, while the search runs. */
const BLANKS = 5
/** After so many in a row that could not be compared, MusicBrainz is left
 * alone. */
const FAILURES_ALLOWED = 2
/** From this score on, with the right number of songs, the first one is
 * opened without being asked for: nothing is written by that. */
const SURE = 90

/** Finding the album on MusicBrainz: by what its files say, by words, by a
 * pasted link, or by how the songs sound. Every edition found is listed,
 * with how many of the files it fits. */
export default {
  name: 'TagMatchSearch',
  components: { TagAcoustId, TagEdition },
  props: {
    files: { type: Array as PropType<MatchFile[]>, required: true },
    initialArtist: { type: String, default: '' },
    initialAlbum: { type: String, default: '' },
    /** Where files of the import folder go. */
    library: { type: Number, default: 0 },
    /** The candidate being opened, by id. */
    picking: { type: String, default: '' },
    /** The one that is open. */
    picked: { type: String, default: '' },
  },
  emits: ['pick', 'heard', 'searching'],
  data() {
    return {
      BLANKS,
      termsOpen: false,
      artist: this.initialArtist,
      album: this.initialAlbum,
      link: '',
      linkWrong: false,
      /** The likeliest by their names first, as connect ranks them. */
      candidates: null as ReleaseCandidate[] | null,
      /** The same, those that fit most of the files first. */
      listed: [] as ReleaseCandidate[],
      /** The mouse is over the list: nothing moves away under it. */
      pointing: false,
      sounds: soundsKept(this.files) as HeardSounds,
      /** How many files each edition fits, as far as they were compared. */
      fits: {} as Record<string, EditionFit>,
      comparing: false,
      comparison: null as AbortController | null,
      searching: false,
      /** What was searched for last, beside what the files say. */
      terms: {} as Partial<MatchRequest>,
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
  computed: {
    /** AcoustID knows every one: nothing is left to listen to. */
    allHeard(): boolean {
      return this.files.every(({ id }) => this.sounds[id]?.id)
    },
  },
  watch: {
    searching(now: boolean) {
      this.$emit('searching', now)
    },
    link() {
      this.linkWrong = false
    },
  },
  created() {
    if (Object.keys(this.sounds).length) this.sayHeard()
    this.openNamed()
    // Without words of ours: the ids in the files go first.
    void this.search({})
    getAcoustId()
      .then((link) => (this.acoustid = link))
      .catch((error) => console.warn('[tagging] AcoustID not asked:', error))
  },
  beforeUnmount() {
    this.asked += 1
    this.comparison?.abort()
  },
  methods: {
    isSure(candidate: ReleaseCandidate): boolean {
      return (
        candidate.own || (candidate.score >= SURE && candidate.trackCount === this.files.length)
      )
    },
    /** The edition all the files name is the one the search would open. That
     * takes several questions to MusicBrainz, one a second, so it is opened
     * without waiting for the list. */
    openNamed(): void {
      if (this.picking || this.picked) return
      const named = new Set(this.files.map((file) => file.mb_release))
      const id = named.size === 1 && releaseIdIn([...named][0] ?? '')
      if (id) this.$emit('pick', { id }, this.sounds)
    },
    /** A pasted link names one release: that is the one, sure or not. A sure
     * one never takes the place of another that is open: listening takes a
     * while, and pairs may have been put right meanwhile. */
    found(candidates: ReleaseCandidate[], named: boolean): void {
      this.candidates = candidates
      this.listed = candidates
      const [first] = candidates
      const open = this.picking || this.picked
      if (!first) this.termsOpen = true
      else if (named || (this.isSure(first) && !open)) this.$emit('pick', first, this.sounds)
      void this.compare(candidates)
    },
    /** One after another, as MusicBrainz answers once a second: the list is
     * there at once, and the numbers follow. */
    async compare(candidates: ReleaseCandidate[]): Promise<void> {
      this.comparison?.abort()
      const { signal } = (this.comparison = new AbortController())
      const heard = this.heard()
      this.fits = {}
      this.comparing = true
      let failures = 0
      for (const { id } of candidates) {
        try {
          const fit = await fitRelease({ release: id, files: this.files, ...heard }, signal)
          if (signal.aborted) return
          this.fits[id] = fit
          failures = 0
        } catch (error) {
          if (signal.aborted) return
          console.warn('[tagging] an edition was not compared:', error)
          if (++failures > FAILURES_ALLOWED) break
        }
      }
      this.comparing = false
      if (!this.pointing) this.sort()
    },
    /** Once, when all are compared: a list that moves with every answer
     * cannot be read. One not compared yet stands before those that fit nothing.
     * Of those that fit alike, an album the files would complete goes first. */
    sort(): void {
      const fitting = ({ id }: ReleaseCandidate) => this.fits[id]?.fits ?? 0.5
      this.listed = [...(this.candidates ?? [])].sort(
        (a, b) =>
          fitting(b) - fitting(a) || Number(!!b.there?.completes) - Number(!!a.there?.completes),
      )
    },
    letGo(): void {
      this.pointing = false
      if (!this.comparing) this.sort()
    },
    heard(): { sounds?: HeardSounds } {
      return Object.keys(this.sounds).length ? { sounds: this.sounds } : {}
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
      this.terms = terms
      this.failure = ''
      try {
        const candidates = await matchReleases({
          files: this.files,
          ...terms,
          ...this.heard(),
          ...(this.library ? { library: this.library } : {}),
        })
        if (mine === this.asked) this.found(candidates, !!terms.release)
      } catch (error) {
        if (mine === this.asked) this.failure = describeTagError(error, this.$t)
      } finally {
        if (mine === this.asked) this.searching = false
      }
    },
    /** For a bug report: what was asked, and what came of it. */
    report(): object {
      const { files, terms, failure, fits, listed } = this
      const editions = listed.map((edition) => ({ ...edition, fit: fits[edition.id] }))
      return { files, terms, failure, editions }
    },
    sayHeard(): number {
      const n = Object.values(this.sounds).filter(({ songs }) => songs.length).length
      this.heardNote = this.$t('tagging.match.heard', { n, total: this.files.length })
      return n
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
        const sounds = await hearSongs(this.files, () => mine === this.asked)
        if (mine !== this.asked) return
        this.sounds = sounds
        this.$emit('heard', sounds)
        if (this.sayHeard()) await this.search({})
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
  gap: 12px;
}

.tag-search__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.tag-search__terms {
  display: flex;
  flex-direction: column;
  gap: 12px;
  /* Outlined labels rise over their field's edge. */
  padding: 6px 0 10px;
}

.tag-search__submit {
  align-self: flex-end;
}

.tag-search__list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  list-style: none;
  margin: 0;
  padding: 0;
}

/* Its cards change places: the view stays where it is, and does not follow
 * the one that was on top. */
.tag-search__list {
  overflow-anchor: none;
}

.tag-search-move {
  transition: transform 0.25s ease;
}

@media (prefers-reduced-motion: reduce) {
  .tag-search-move {
    transition: none;
  }
}

/* Shaped like an edition (TagEdition.vue), so the list does not jump when it
 * comes. */
.tag-search__blank {
  display: flex;
  align-items: center;
  height: 140px;
  margin-bottom: 8px;
  overflow: hidden;
  border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), 0.03);
}

.tag-search__blank-cover {
  flex: none;
  width: 140px;
  height: 100%;
}

.tag-search__blank-cover :deep(.v-skeleton-loader__bone) {
  height: 100%;
  border-radius: 0;
}

.tag-search__blank-text {
  flex: 1;
  padding-inline: 14px;
}

.tag-search__blank-text :deep(.v-skeleton-loader__bone) {
  margin: 8px 0;
}

.tag-search__listen {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
}

/* Above the comparison instead of beside it: a strip, or that would start
 * below twenty editions. */
@container (max-width: 879px) {
  .tag-search__list {
    flex-direction: row;
    overflow-x: auto;
    scroll-snap-type: x proximity;
    padding-bottom: 8px;
  }

  .tag-search__list > li {
    flex: 0 0 min(380px, 88%);
    scroll-snap-align: start;
  }

  .tag-search__blank:nth-of-type(n + 2) {
    display: none;
  }
}
</style>
