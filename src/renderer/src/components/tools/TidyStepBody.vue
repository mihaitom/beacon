<template>
  <div class="tidy-step">
    <p class="text-body-medium text-medium-emphasis tidy-step__about">
      {{ $t(`tools.steps.${key}.about`) }}
      <router-link
        v-if="key === 'tags' || key === 'artists'"
        :to="{ name: 'settings', params: { tab: 'tags' } }"
        class="tidy-step__link"
        >{{ $t('tools.preferences') }}</router-link
      >
    </p>
    <dl v-if="figures.length" class="tidy-step__figures">
      <div v-for="figure in figures" :key="figure.key" class="tidy-step__figure">
        <dt class="text-body-small text-medium-emphasis">{{ figure.words }}</dt>
        <dd class="tidy-step__number" :class="`tidy-step__number--${figure.key}`">
          {{ $n(figure.count) }}
        </dd>
      </div>
    </dl>

    <sound-check-panel v-if="key === 'sound'" plain :waits="!main || !!numbers.open" />
    <tag-bulk-progress
      v-else-if="key === 'tags' && bulk && bulk.state !== 'ready'"
      plain
      :run="bulk"
    />
    <tool-progress
      v-else-if="key === 'artists' && sorting"
      plain
      :title="sorting.artist"
      :percent="sorting.state === 'looking' ? (sorting.looked / sorting.total) * 100 : null"
      :bar="sorting.state !== 'stopped'"
    >
      <v-btn
        variant="tonal"
        rounded="pill"
        append-icon="mdi-arrow-right"
        :to="{ name: 'sort-artist' }"
      >
        {{ $t('tagging.bulk.show') }}
      </v-btn>
    </tool-progress>
    <tool-progress
      v-else-if="key === 'duplicates' && search?.running"
      plain
      :title="$t('tools.steps.duplicates.running')"
      :percent="search.total ? (search.done / search.total) * 100 : null"
    />
    <v-progress-linear
      v-else-if="key === 'names' && !steps.names.known && !steps.names.failure"
      indeterminate
      color="primary"
      rounded
      height="4"
      :aria-label="$t('tools.steps.names.running')"
    />

    <v-text-field
      v-if="key === 'artists'"
      v-model="typed"
      :placeholder="$t('tools.steps.artists.search')"
      :aria-label="$t('tools.steps.artists.search')"
      prepend-inner-icon="mdi-magnify"
      variant="solo-filled"
      density="compact"
      rounded="pill"
      flat
      clearable
      hide-details
      class="tidy-step__search"
    />
    <div v-if="finds.length" class="beacon-panel beacon-panel--flush">
      <tidy-find
        v-for="find in finds"
        :key="find.id"
        :name="find.name"
        :artist="find.artist"
        :line="find.line"
        :state="find.state"
        :cover-art="find.coverArt"
        :hears="find.hears"
        :load="find.load"
      >
        <v-btn
          variant="tonal"
          rounded="pill"
          size="small"
          :aria-label="`${find.fix}: ${find.name}`"
          :to="find.to"
          :loading="busy === `fix ${find.id}`"
          :disabled="!!busy"
          @click="find.act?.()"
        >
          {{ find.fix }}
        </v-btn>
        <v-btn
          v-if="find.leaves"
          variant="text"
          rounded="pill"
          size="small"
          :aria-label="`${$t('tools.steps.leave')}: ${find.name}`"
          :disabled="!!busy"
          @click="leave(find.id, true)"
        >
          {{ $t('tools.steps.leave') }}
        </v-btn>
      </tidy-find>
    </div>
    <p v-else-if="words && !finding" class="text-body-medium text-medium-emphasis">
      {{ $t('tools.steps.artists.none') }}
    </p>

    <template v-if="key === 'names'">
      <p v-for="missed in steps.names.missed" :key="missed.name" class="text-body-medium">
        {{ missed.name }}: {{ describeTagRefusal(missed.failure, '', $t) }}
      </p>
    </template>
    <p v-if="key === 'names' && steps.names.failure" class="text-body-medium">
      {{ whyNot }}
    </p>
    <p v-if="failure" class="text-body-small text-error" role="alert">{{ failure }}</p>

    <div
      v-if="actions.length || skippable || view.skipped || numbers.left || versions"
      class="tidy-step__buttons"
    >
      <v-btn
        v-for="(action, index) in actions"
        :key="action.label"
        :color="main && !index ? 'primary' : undefined"
        :variant="action.quiet ? 'text' : main && !index ? 'flat' : 'tonal'"
        rounded="pill"
        :to="action.to"
        :disabled="action.disabled"
        @click="action.act?.()"
      >
        {{ action.label }}
      </v-btn>
      <v-btn
        v-if="view.skipped"
        variant="text"
        rounded="pill"
        :disabled="!!busy"
        @click="skip(false)"
      >
        {{ $t('tools.steps.unskip') }}
      </v-btn>
      <v-btn
        v-else-if="skippable"
        variant="text"
        rounded="pill"
        :disabled="!!busy"
        @click="skip(true)"
      >
        {{ $t('tools.steps.skip') }}
      </v-btn>
      <v-btn
        v-if="numbers.left"
        variant="text"
        rounded="pill"
        :aria-expanded="!!left"
        :append-icon="left ? 'mdi-chevron-up' : 'mdi-chevron-down'"
        @click="toggleLeft"
      >
        {{ $t('tools.steps.left', { n: $n(numbers.left) }) }}
      </v-btn>
      <v-btn
        v-if="versions"
        variant="text"
        rounded="pill"
        :aria-expanded="!!otherVersions"
        :append-icon="otherVersions ? 'mdi-chevron-up' : 'mdi-chevron-down'"
        @click="toggleVersions"
      >
        {{ $t('tools.steps.sound.versions', { n: $n(versions) }, versions) }}
      </v-btn>
    </div>
    <template v-if="left?.length">
      <p v-if="key === 'duplicates'" class="text-body-small text-medium-emphasis">
        {{ $t('tools.steps.duplicates.back') }}
      </p>
      <div class="beacon-panel beacon-panel--flush tidy-step__left">
        <tidy-find
          v-for="item in left"
          :key="item.id"
          :name="item.name || $t('tagging.unnamed')"
          :artist="item.artist"
          :cover-art="item.coverArt"
          :hears="item.id"
          :load="hearLeft(item)"
        >
          <v-btn
            variant="tonal"
            rounded="pill"
            size="small"
            :aria-label="`${$t('tools.steps.back')}: ${item.name}`"
            :disabled="!!busy"
            @click="leave(item.id, false)"
          >
            {{ $t('tools.steps.back') }}
          </v-btn>
        </tidy-find>
      </div>
    </template>
    <template v-if="otherVersions?.length">
      <p class="text-body-small text-medium-emphasis">
        {{ $t('tools.steps.sound.versionsAbout') }}
      </p>
      <div class="beacon-panel beacon-panel--flush tidy-step__left">
        <tidy-find
          v-for="item in otherVersions"
          :key="item.id"
          :name="item.name || $t('tagging.unnamed')"
          :artist="item.artist"
          :cover-art="item.coverArt"
          :hears="item.id"
          :load="hearLeft(item)"
        >
          <v-btn
            v-if="item.albumId"
            variant="tonal"
            rounded="pill"
            size="small"
            :aria-label="`${$t('tools.steps.tags.byHand')}: ${item.name}`"
            :to="{ name: 'tag-album', params: { id: item.albumId } }"
          >
            {{ $t('tools.steps.tags.byHand') }}
          </v-btn>
        </tidy-find>
      </div>
    </template>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import type { SortRun } from '@/services/connect/artistSort'
import {
  listDuplicates,
  resolveDuplicates,
  type DuplicateGroup,
  type DuplicateSearch,
} from '@/services/connect/ownLibrary'
import { isOutcomeUnknown } from '@/services/connect/patiently'
import { bulkGroup, type BulkAlbum, type BulkRun } from '@/services/connect/tagBulk'
import { describeTagError, describeTagRefusal, type AlbumGap } from '@/services/connect/tagging'
import {
  findTidyArtists,
  leaveTidy,
  listTidyLeft,
  listTidyVersions,
  skipTidyStep,
  type TidyArtist,
  type TidyLeft,
  type TidyNumbers,
  type TidyStepKey,
  type TidySteps,
} from '@/services/connect/tidySteps'
import { albumSongs, songToHear } from '@/services/library/listening'
import { isSortOpen, sortReasons } from '@/services/library/artistSorting'
import { waitingMatches, type TidyStepView } from '@/services/library/tidySteps'
import { useArtistSortStore } from '@/stores/artistSort'
import { useSoundCheckStore } from '@/stores/soundCheck'
import { useTagBulkStore } from '@/stores/tagBulk'
import { useTaggingStore } from '@/stores/tagging'
import { useTidyStepsStore } from '@/stores/tidySteps'
import { isCalledOff, useTurnsStore } from '@/stores/turns'
import type { Song } from '@/types/library'
import SoundCheckPanel from './SoundCheckPanel.vue'
import TagBulkProgress from './TagBulkProgress.vue'
import TidyFind from './TidyFind.vue'
import ToolProgress from './ToolProgress.vue'

const TYPING_MS = 250
/** As many as the library names for the other steps. */
const FINDS = 3

interface Action {
  /** What happens, or what is there to see. */
  label: string
  to?: RouteLocationRaw
  act?: () => void
  disabled?: boolean
  /** Not what to do next. */
  quiet?: boolean
}

interface Find {
  id: string
  name: string
  artist?: string
  line?: string
  /** Why it is named. */
  state: string
  coverArt: string
  /** What the cover plays; an artist is not played. */
  hears?: string
  load?: () => Promise<Song[]>
  fix: string
  to?: RouteLocationRaw
  act?: () => void
  leaves: boolean
}

/** One step for tidying up, opened: what it does, how far it is, a few of the
 * things it found, and its button. What takes more than a click is done on the
 * pages it leads to. */
export default {
  name: 'TidyStepBody',
  components: { SoundCheckPanel, TagBulkProgress, TidyFind, ToolProgress },
  props: {
    view: { type: Object as PropType<TidyStepView>, required: true },
    steps: { type: Object as PropType<TidySteps>, required: true },
    /** Whether its button is the one that stands out. */
    main: { type: Boolean, default: false },
    /** The search for duplicates, or the last one. */
    search: { type: Object as PropType<DuplicateSearch | null>, default: null },
    results: { type: Object as PropType<RouteLocationRaw>, required: true },
  },
  /** `search` looks up the incomplete albums, `duplicates` the duplicates,
   * `wall` goes to the albums below. */
  emits: ['search', 'wall', 'duplicates'],
  data() {
    return {
      /** What is being done, and to what. */
      busy: '',
      failure: '',
      left: null as TidyLeft[] | null,
      otherVersions: null as TidyLeft[] | null,
      groups: [] as DuplicateGroup[],
      /** Which reading of them is the last. */
      reading: 0,
      typed: '' as string | null,
      words: '',
      finding: false,
      named: [] as TidyArtist[],
      timer: undefined as ReturnType<typeof setTimeout> | undefined,
    }
  },
  computed: {
    key(): TidyStepKey {
      return this.view.key
    },
    numbers(): TidyNumbers {
      return this.steps[this.key]
    },
    versions(): number {
      return this.key === 'sound' ? (this.steps.sound.versions ?? 0) : 0
    },
    bulk(): BulkRun | null {
      return useTagBulkStore().run as BulkRun | null
    },
    /** An artist being sorted, not one whose result is waiting on its page. */
    sorting(): SortRun | null {
      const run = useArtistSortStore().run as SortRun | null
      return run?.state === 'ready' ? null : run
    },
    figures(): { key: 'right' | 'fine' | 'open' | 'stays'; count: number; words: string }[] {
      const { right, fine, open } = this.numbers
      const stays = this.key === 'names' ? this.steps.names.stays : (this.numbers.nothingMore ?? 0)
      if (!right && !fine && !open && !stays) return []
      if (this.key === 'duplicates' && !this.steps.duplicates.searched) return []
      return [
        { key: 'right', count: right, words: this.$t('tools.steps.right') },
        { key: 'fine', count: fine, words: this.$t('tools.steps.fine') },
        { key: 'open', count: open, words: this.$t('tools.steps.needsYou', open) },
        // Why is in the preview of the names, or in the group of its own.
        ...(stays
          ? [
              {
                key: 'stays' as const,
                count: stays,
                words: this.$t(
                  `tools.steps.${this.key === 'names' ? 'names.cannot' : 'nothingMore'}`,
                ),
              },
            ]
          : []),
      ]
    },
    whyNot(): string {
      return describeTagRefusal(this.steps.names.failure, '', this.$t)
    },
    /** Its progress is shown, with the ways to stop it or go on. */
    halfway(): boolean {
      const { state } = this.view
      return this.key !== 'sound' && (state === 'running' || state === 'stopped')
    },
    skippable(): boolean {
      return ['idle', 'found', 'stopped'].includes(this.view.state)
    },
    matches(): number {
      return waitingMatches(this.bulk)
    },
    finds(): Find[] {
      if (this.halfway) return []
      switch (this.key) {
        case 'sound':
          return this.steps.sound.finds.map((song) => ({
            id: song.id,
            name: song.title,
            artist: song.artist,
            line: song.album,
            state: song.rival
              ? this.$t('tagging.single.groups.rival')
              : this.$t('tools.steps.sound.heard', {
                  song: [song.heardTitle, song.heardArtist].filter(Boolean).join(' - '),
                }),
            coverArt: song.coverArt ?? '',
            hears: song.id,
            load: () => songToHear(song.id),
            fix: this.$t('tools.steps.sound.compare'),
            to: { name: 'sound-check' },
            act: () => (useSoundCheckStore().lastShown = song.id),
            leaves: true,
          }))
        case 'tags':
          return this.steps.tags.finds.map(this.albumFind)
        case 'artists':
          return (this.words ? this.named : this.steps.artists.finds).map((artist) => ({
            id: artist.id,
            name: artist.name,
            state: sortReasons(artist, this.$t, this.$n).join(' · '),
            coverArt: artist.coverArt,
            fix: this.$t('tools.steps.artists.sort'),
            to: this.sortPage(artist),
            leaves: !this.words,
          }))
        case 'duplicates':
          return this.numbers.open ? this.groups.map(this.groupFind) : []
        default:
          return []
      }
    },
    actions(): Action[] {
      const { open } = this.numbers
      if (this.halfway) return []
      const count = (key: string, n: number) => this.$t(`tools.steps.${key}`, { n: this.$n(n) }, n)
      switch (this.key) {
        // To begin with is SoundCheckPanel's own button.
        case 'sound':
          return open ? [{ label: count('sound.see', open), to: { name: 'sound-check' } }] : []
        case 'tags': {
          const { supported, writing } = useTagBulkStore()
          // It takes the place of the matches there are.
          const again = this.matches > 0
          const lookUp: Action[] =
            open && supported
              ? [
                  {
                    label: again
                      ? this.$t('tagging.bulk.replace.confirm')
                      : count('tags.lookUp', open),
                    act: () => this.$emit('search'),
                    disabled: writing,
                    quiet: again,
                  },
                ]
              : []
          if (again) return [{ label: this.$t('tagging.bulk.show'), to: this.results }, ...lookUp]
          // Looked up already: what is left is put right by hand.
          const byHand = open
            ? [{ label: count('tags.see', open), act: () => this.$emit('wall') }]
            : []
          // Those without a match, and loose songs, are only there.
          const results = this.bulk?.albums.length
            ? [{ label: this.$t('tagging.bulk.show'), to: this.results }]
            : []
          return this.bulk || !supported ? [...byHand, ...results, ...lookUp] : lookUp
        }
        case 'artists': {
          // One artist's is behind the button on their page as well.
          const run = useArtistSortStore().run as SortRun | null
          const result: Action[] =
            run && isSortOpen(run)
              ? [{ label: this.$t('tagging.bulk.show'), to: { name: 'sort-artist' } }]
              : []
          return open
            ? [...result, { label: count('artists.see', open), to: { name: 'sort-artists' } }]
            : result
        }
        case 'duplicates': {
          const again: Action = {
            label: this.$t(
              `tools.steps.duplicates.${this.steps.duplicates.searched ? 'again' : 'start'}`,
            ),
            act: () => this.$emit('duplicates'),
          }
          return open
            ? [
                {
                  label: count('duplicates.see', open),
                  to: { name: 'tools', params: { tool: 'duplicates' } },
                },
                again,
              ]
            : [again]
        }
        default: {
          const { libraries } = this.steps.names
          return libraries.map(({ id, name, files, pattern }) => {
            // Only files that cannot go where they should: the preview says why.
            const label = files ? count('names.see', files) : this.$t('tools.steps.names.why')
            return {
              label: libraries.length > 1 ? `${name}: ${label}` : label,
              act: () => this.$emitter.emit('renameFiles', { library: id, name, pattern }),
              disabled: !!useTaggingStore().running,
            }
          })
        }
      }
    },
  },
  watch: {
    typed(text: string | null) {
      clearTimeout(this.timer)
      this.timer = setTimeout(() => void this.findArtists((text ?? '').trim()), TYPING_MS)
    },
    /** One decided here or on its tab makes room for another, and a search may
     * find as many other ones. */
    steps: {
      immediate: true,
      handler: 'readGroups',
    },
    'numbers.left'() {
      if (this.left) void this.readLeft()
    },
    versions() {
      if (this.otherVersions) void this.readVersions()
    },
  },
  beforeUnmount() {
    clearTimeout(this.timer)
  },
  methods: {
    describeTagRefusal,
    sortPage({ id, name }: TidyArtist): RouteLocationRaw {
      return { name: 'sort-artist', query: { artist: id, name } }
    },
    /** A clear match that only fills in what is missing is a click, all else
     * is decided on the album's page. */
    albumFind(album: AlbumGap): Find {
      const match = this.bulk?.albums.find(({ id }) => id === album.id)
      const find = {
        id: album.id,
        name: album.name || this.$t('tagging.unnamed'),
        artist: album.artist,
        state: album.lacks.map((kind) => this.$t(`tools.overview.lacks.${kind}`)).join(' · '),
        coverArt: album.coverArt,
        hears: album.id,
        load: () => albumSongs([album.id]),
        leaves: true,
      }
      if (match && this.bulk?.state === 'ready' && bulkGroup(match, 'missing') === 'clear')
        return { ...find, fix: this.fillsIn(match), act: () => void this.fillIn(match) }
      return {
        ...find,
        fix: this.$t(
          match?.state === 'found' ? 'tools.steps.tags.edition' : 'tools.steps.tags.byHand',
        ),
        to: { name: 'tag-album', params: { id: album.id } },
      }
    },
    /** "Year and genre", or how many tags where it would get long. */
    fillsIn({ missing }: BulkAlbum): string {
      const { fields, cover } = missing
      const n = fields.length + Number(cover)
      if (n > 2) return this.$t('tools.steps.tags.fillMany', { n: this.$n(n) }, n)
      const what = [
        ...fields.map((field) => this.$t(`tagging.fields.${field}`)),
        ...(cover ? [this.$t('tools.steps.tags.cover')] : []),
      ]
      return this.$t('tools.steps.tags.fill', {
        what: new Intl.ListFormat(this.$i18n.locale).format(what),
      })
    },
    groupFind(group: DuplicateGroup): Find {
      const best = group.songs.find(({ id }) => id === group.suggested) ?? group.songs[0]!
      const others = group.songs.filter(({ id }) => id !== best.id)
      const format = best.suffix.toUpperCase()
      const tells = format && others.every(({ suffix }) => suffix !== best.suffix)
      // Someone would lose sight of it, or its name is in doubt.
      const unsure = best.losingIfKept?.length || best.damaged || group.kind === 'sound'
      return {
        id: group.id,
        name: best.title,
        artist: best.artist,
        state: group.songs
          .map(({ suffix, bitrate, album }) =>
            [suffix.toUpperCase(), bitrate ? `${this.$n(bitrate)} kbit/s` : '', album]
              .filter(Boolean)
              .join(' '),
          )
          .join(' · '),
        coverArt: best.id,
        hears: best.id,
        load: () => songToHear(best.id),
        leaves: true,
        ...(unsure
          ? {
              fix: this.$t('tools.steps.duplicates.compare'),
              to: { name: 'tools', params: { tool: 'duplicates' } },
            }
          : {
              fix: tells
                ? this.$t('tools.steps.duplicates.keepFormat', { format })
                : this.$t('tools.steps.duplicates.keepBest'),
              act: () => void this.keep(group, best.id),
            }),
      }
    },
    async run(what: string, call: () => Promise<unknown>): Promise<boolean> {
      if (this.busy) return false
      this.busy = what
      this.failure = ''
      try {
        await call()
        return true
      } catch (error) {
        if (isCalledOff(error)) return false
        this.failure = isOutcomeUnknown(error)
          ? this.$t('turns.noAnswer')
          : describeTagError(error, this.$t)
        return false
      } finally {
        this.busy = ''
      }
    },
    async fillIn({ id }: BulkAlbum): Promise<void> {
      await this.run(`fix ${id}`, () => useTagBulkStore().write([id], 'missing'))
    },
    async keep({ id, songs }: DuplicateGroup, song: string): Promise<void> {
      const name = songs.find((one) => one.id === song)?.title ?? ''
      await this.run(`fix ${id}`, () =>
        useTurnsStore().take(name, (turn) => resolveDuplicates(id, song, turn)),
      )
      // Refused may mean that it was decided elsewhere.
      this.$emitter.emit('duplicatesChanged')
    },
    async leave(id: string, leave: boolean): Promise<void> {
      const { key } = this
      const done = await this.run(`leave ${id}`, () =>
        useTidyStepsStore().change(() => leaveTidy(key, id, leave)),
      )
      if (!done) return
      if (key === 'sound') void useSoundCheckStore().load()
      if (key === 'duplicates') this.$emitter.emit('duplicatesChanged')
      if (key === 'tags') this.$emitter.emit('albumsLeft')
    },
    async skip(skip: boolean): Promise<void> {
      await this.run('skip', () => useTidyStepsStore().change(() => skipTidyStep(this.key, skip)))
    },
    /** Duplicates left apart come under an id of several songs. */
    hearLeft({ id }: TidyLeft): (() => Promise<Song[]>) | null {
      if (this.key === 'sound') return () => songToHear(id)
      return this.key === 'tags' ? () => albumSongs([id]) : null
    },
    async toggleLeft(): Promise<void> {
      if (this.left) this.left = null
      else await this.readLeft()
    },
    async readLeft(): Promise<void> {
      try {
        this.left = await listTidyLeft(this.key)
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      }
    },
    async toggleVersions(): Promise<void> {
      if (this.otherVersions) this.otherVersions = null
      else await this.readVersions()
    },
    async readVersions(): Promise<void> {
      try {
        this.otherVersions = await listTidyVersions()
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      }
    },
    async readGroups(): Promise<void> {
      if (this.key !== 'duplicates') return
      const mine = ++this.reading
      try {
        const { groups } = await listDuplicates({})
        if (mine === this.reading) this.groups = groups.slice(0, FINDS)
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      }
    },
    async findArtists(words: string): Promise<void> {
      this.words = words
      this.named = []
      if (!words) return
      this.finding = true
      try {
        const named = await findTidyArtists(words)
        if (words === this.words) this.named = named
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      } finally {
        if (words === this.words) this.finding = false
      }
    },
  },
}
</script>

<style scoped>
.tidy-step {
  display: flex;
  flex-direction: column;
  gap: 16px;
  max-width: 1100px;
  /* Below the step's name. */
  padding: 2px 20px 22px 62px;
}

.tidy-step__about {
  max-width: 80ch;
}

.tidy-step__link {
  color: rgb(var(--v-theme-primary));
}

.tidy-step__figures {
  display: flex;
  flex-wrap: wrap;
  gap: 10px 36px;
  margin: 0;
}

.tidy-step__figure {
  display: flex;
  flex-direction: column-reverse;
}

.tidy-step__number {
  margin: 0;
  font-size: 1.35rem;
  font-variant-numeric: tabular-nums;
  font-weight: 600;
  line-height: 1.25;
}

.tidy-step__number--right {
  color: rgb(var(--v-theme-success));
}

.tidy-step__number--stays {
  opacity: 0.6;
}

.tidy-step__number--open {
  color: rgb(var(--v-theme-primary));
}

.tidy-step__search {
  flex: none;
  max-width: 340px;
}

.tidy-step__left {
  max-height: 340px;
  overflow-y: auto;
}

.tidy-step__buttons {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

@container (max-width: 640px) {
  .tidy-step {
    padding-inline-start: 20px;
  }
}
</style>
