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

    <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
    <div v-else-if="searching" role="status">
      <p class="visually-hidden">{{ $t('tagging.match.searching') }}</p>
      <div v-for="n in SHOWN" :key="n" class="tag-search__blank" aria-hidden="true" />
    </div>
    <p v-else-if="candidates && !candidates.length" class="text-body-medium text-medium-emphasis">
      {{ $t('tagging.match.none') }}
    </p>

    <template v-if="candidates?.length && !searching">
      <ul class="tag-search__list">
        <li v-for="(candidate, index) in shown" :key="candidate.id">
          <tag-edition
            :edition="candidate"
            :songs="files.length"
            :album="album"
            :best="index === 0 && isSure(candidate)"
            :picked="candidate.id === (picking || picked)"
            :loading="candidate.id === picking"
            @pick="$emit('pick', candidate, recordings)"
          />
        </li>
      </ul>
      <v-btn
        v-if="shown.length < candidates.length"
        variant="text"
        rounded="pill"
        append-icon="mdi-chevron-down"
        class="tag-search__more"
        @click="all = true"
      >
        {{
          $t(
            'tagging.match.moreEditions',
            { n: $n(candidates.length - shown.length) },
            candidates.length - shown.length,
          )
        }}
      </v-btn>
    </template>

    <div v-if="acoustid && acoustid.state !== 'unavailable'" class="tag-search__listen">
      <v-btn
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
import TagAcoustId from './TagAcoustId.vue'
import TagEdition from './TagEdition.vue'

/** Editions listed at first. The best ones come first, and each one more
 * is another cover to fetch. */
const SHOWN = 5
/** From this score on, with the right number of songs, the first one is
 * opened without being asked for: nothing is written by that. */
const SURE = 90

/** Finding the album on MusicBrainz: by what its files say, by words, by a
 * pasted link, or by how the songs sound. */
export default {
  name: 'TagMatchSearch',
  components: { TagAcoustId, TagEdition },
  props: {
    files: { type: Array as PropType<MatchFile[]>, required: true },
    initialArtist: { type: String, default: '' },
    initialAlbum: { type: String, default: '' },
    /** The candidate being opened, by id. */
    picking: { type: String, default: '' },
    /** The one that is open. */
    picked: { type: String, default: '' },
  },
  emits: ['pick'],
  data() {
    return {
      SHOWN,
      termsOpen: false,
      /** The whole list, not only its first few. */
      all: false,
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
  computed: {
    shown(): ReleaseCandidate[] {
      const candidates = this.candidates ?? []
      return this.all ? candidates : candidates.slice(0, SHOWN)
    },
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
    isSure(candidate: ReleaseCandidate): boolean {
      return (
        candidate.own || (candidate.score >= SURE && candidate.trackCount === this.files.length)
      )
    },
    /** A pasted link names one release: that is the one, sure or not. A sure
     * one never takes the place of another that is open: listening takes a
     * while, and pairs may have been put right meanwhile. */
    found(candidates: ReleaseCandidate[], named: boolean): void {
      this.candidates = candidates
      this.all = false
      const [first] = candidates
      const open = this.picking || this.picked
      if (!first) this.termsOpen = true
      else if (named || (this.isSure(first) && (!open || open === first.id)))
        this.$emit('pick', first, this.recordings)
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
        if (mine === this.asked) this.found(candidates, !!terms.release)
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
        const recordings = await listenToSongs(
          this.files.map((file) => file.id),
          () => mine === this.asked,
        )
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
  gap: 4px;
  list-style: none;
  margin: 0;
  padding: 0;
}

/* As high as an edition, so the list does not jump when it comes. */
.tag-search__blank {
  height: 74px;
  margin-bottom: 4px;
  border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), 0.04);
}

.tag-search__more {
  align-self: flex-start;
}

.tag-search__listen {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
}
</style>
