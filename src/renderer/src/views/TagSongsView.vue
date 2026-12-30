<template>
  <div v-if="allowed" class="tag-songs">
    <header class="tag-songs__head">
      <p class="eyebrow-label">{{ $t(all ? 'tools.tabs.tags' : 'tagging.single.title') }}</p>
      <h1 class="page-title">
        {{ all ? $t('tools.steps.sound.name') : loose ? $t('tagging.bulk.groups.loose') : name }}
      </h1>
      <p v-if="!all" class="text-body-medium text-medium-emphasis">
        {{ $t('tagging.single.intro') }}
      </p>
    </header>
    <template v-if="all">
      <sound-check-panel detailed />
      <sound-check-summary v-if="status?.checked" :status="status" />
      <other-versions
        v-if="versions.length"
        :count="versions.length"
        @accepted="(id: string) => (versions = versions.filter((one) => one !== id))"
      />
      <p v-if="beside.length" class="text-body-medium text-medium-emphasis tag-songs__hint">
        {{ $t('tools.sound.assignText') }} {{ $t('tools.sound.hint') }}
      </p>
      <p v-if="cut" class="text-body-medium" role="status">
        {{ $t('tools.sound.cut', { n: $n(open.length), of: $n(others - gone.size) }) }}
      </p>
      <!-- Not by itself: the list would move under the mouse. -->
      <v-btn
        v-if="behind"
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-refresh"
        class="tag-songs__more"
        :loading="refreshing"
        @click="refresh"
      >
        {{ $t('tools.sound.refresh') }}
      </v-btn>
    </template>

    <div v-if="loading" class="tag-songs__waiting" role="status">
      <v-progress-circular indeterminate color="primary" :aria-label="$t('common.loading')" />
    </div>
    <p v-else-if="loadError" class="text-body-medium text-error" role="alert">{{ loadError }}</p>
    <template v-else-if="!stage && !files.length && !unread.length && !unopened.length">
      <empty-state
        v-if="!all"
        icon="mdi-music-note-off-outline"
        :title="$t(loose ? 'tagging.bulk.looseNone' : 'tagging.single.empty')"
      />
      <empty-state
        v-else-if="status?.checked && !behind"
        icon="mdi-check-circle-outline"
        :title="$t('tools.sound.noneOther')"
      />
    </template>
    <template v-else>
      <div v-if="stage" class="tag-songs__stage" role="status">
        <v-progress-circular indeterminate color="primary" size="20" width="2" />
        <span class="text-body-medium">
          {{ $t(`tagging.single.${stage}`) }}
          <template v-if="many">
            {{ $t('tagging.single.gathered', { done: $n(files.length), total: $n(total) }) }}
          </template>
        </span>
      </div>
      <div v-else-if="linking" class="beacon-panel">
        <h2 class="eyebrow-label panel-title">AcoustID</h2>
        <tag-acoust-id :link="acoustid" @update:link="onLink" />
      </div>
      <div v-else-if="failure" class="tag-songs__stage">
        <p class="text-body-medium text-error" role="alert">{{ failure }}</p>
        <v-btn variant="tonal" rounded="pill" size="small" @click="recognise">
          {{ $t('common.retry') }}
        </v-btn>
      </div>
      <tag-hardlinks v-if="hardlinked" v-model="hardlinks" :count="hardlinked" />
      <div v-if="many && files.length" class="tag-songs__groups">
        <v-chip
          v-for="{ key, count } in groups"
          :key="key"
          :variant="key === shownGroup ? 'flat' : 'tonal'"
          :color="key === shownGroup ? 'primary' : undefined"
          :aria-pressed="key === shownGroup"
          @click="openGroup(key)"
        >
          {{ $t(`tagging.single.groups.${key}`) }}
          <strong class="tag-songs__count">{{ $n(count) }}</strong>
        </v-chip>
      </div>
      <div v-if="shownGroup === 'there'" class="tag-songs__stage">
        <p class="text-body-medium text-medium-emphasis">{{ $t('tagging.single.thereHint') }}</p>
        <v-btn
          v-if="bestOnes.length"
          variant="tonal"
          rounded="pill"
          prepend-icon="mdi-check-all"
          @click="keepBetter"
        >
          {{ $t('tagging.single.keepBetter', { n: $n(bestOnes.length) }, bestOnes.length) }}
        </v-btn>
      </div>
      <p
        v-else-if="shownGroup === 'none' || shownGroup === 'rival'"
        class="text-body-medium text-medium-emphasis tag-songs__hint"
      >
        {{ $t(shownGroup === 'none' ? 'tagging.single.noneHint' : 'tools.sound.rival.hint') }}
        <router-link
          v-if="shownGroup === 'rival'"
          :to="{ name: 'tools', params: { tool: 'duplicates' } }"
        >
          {{ $t('tools.sort.toDuplicates') }}
        </router-link>
      </p>
      <list-and-detail
        v-if="current"
        :opened="detailOpen"
        :current="current.id"
        @close="detailOpen = false"
      >
        <template #list>
          <div class="beacon-panel beacon-panel--flush">
            <song-assign-row
              v-for="file in listed"
              :key="file.id"
              :file="file"
              :choice="choiceOf(file.id)"
              :current="file === current"
              :twin="names.get(nameOf(file))! > 1"
              :locked="!isWritable(file, hardlinks)"
              :written="written.includes(file.id)"
              :failed="file.id in failed"
              class="tag-songs__row"
              @open="show(file.id)"
            />
          </div>
        </template>
        <template #detail>
          <!-- Whoever is at it is not to be taken to another song. -->
          <div ref="detail" class="tag-songs__detail" tabindex="-1" @focusin="shownId = current.id">
            <song-assign-detail
              :key="current.id"
              :file="current"
              :choice="choiceOf(current.id)"
              :found="found[current.id]"
              :named="named[current.id]"
              :sound="sounds[current.id]"
              :locked="!isWritable(current, hardlinks)"
              :unwritable="unwritable"
              :spared="spared(current.id)"
              :busy="writing.includes(current.id)"
              :written="written.includes(current.id)"
              :failure="failed[current.id]"
              :beside="all ? wrong : undefined"
              :heard="heard[current.id]"
              :more="many && more"
              @next="showNext(current!.id)"
              @choose="(choice, settled) => choose(current!.id, choice, settled)"
              @update:named="named[current.id] = $event"
              @trash="trash(current)"
            />
          </div>
        </template>
      </list-and-detail>
    </template>

    <footer class="tag-songs__foot">
      <v-progress-linear
        v-if="saving"
        :model-value="(done / writing.length) * 100"
        :indeterminate="!done"
        color="primary"
        height="3"
        absolute
        location="top"
        :aria-label="$t('tagging.preparing')"
      />
      <v-btn variant="text" rounded="pill" prepend-icon="mdi-arrow-left" @click="back">
        {{ $t('nav.back') }}
      </v-btn>
      <p class="text-body-medium text-medium-emphasis tag-songs__say" role="status">{{ say }}</p>
      <!-- They still lie together, and show the picture in that folder. -->
      <v-btn
        v-if="albumsNow.length && !saving"
        :color="changing.length ? undefined : 'primary'"
        :variant="changing.length ? 'tonal' : 'flat'"
        rounded="pill"
        prepend-icon="mdi-folder-edit-outline"
        @click="rename"
      >
        {{ $t('tagging.rename.menu') }}
      </v-btn>
      <v-btn
        v-if="saving && (many || held)"
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-stop"
        :loading="stopping"
        @click="assigning.stop(page)"
      >
        {{ $t('importing.stop') }}
      </v-btn>
      <v-btn
        v-else-if="changing.length || (files.length && !written.length)"
        color="primary"
        variant="flat"
        rounded="pill"
        prepend-icon="mdi-check"
        :disabled="!changing.length"
        :loading="saving"
        @click="save"
      >
        {{ saves }}
      </v-btn>
    </footer>
  </div>
  <v-container v-else fluid>
    <empty-state
      icon="mdi-tools"
      :title="$t('tools.notAllowed')"
      :text="$t('tools.notAllowedText')"
    />
  </v-container>
</template>

<script lang="ts">
import EmptyState from '@/components/EmptyState.vue'
import SongAssignDetail from '@/components/tagging/SongAssignDetail.vue'
import SongAssignRow from '@/components/tagging/SongAssignRow.vue'
import TagAcoustId from '@/components/tagging/TagAcoustId.vue'
import TagHardlinks from '@/components/tagging/TagHardlinks.vue'
import ListAndDetail from '@/components/tools/ListAndDetail.vue'
import OtherVersions from '@/components/tools/OtherVersions.vue'
import SoundCheckPanel from '@/components/tools/SoundCheckPanel.vue'
import SoundCheckSummary from '@/components/tools/SoundCheckSummary.vue'
import { emitter } from '@/emitter'
import { ConnectApiError } from '@/services/connect/http'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  describeTagError,
  findSongs,
  getAcoustId,
  readTags,
  type AcoustIdLink,
  type FoundSong,
  type HeardSounds,
  type MatchFile,
  type SongAlbums,
  type SongFile,
  type TagFile,
} from '@/services/connect/tagging'
import { isLoose, type BulkAlbum, type BulkRun } from '@/services/connect/tagBulk'
import { hearSongs, rememberSounds, soundsKept } from '@/services/library/heardSounds'
import { lookUpSongs } from '@/services/library/songLookUps'
import {
  choiceKept,
  choiceToKeep,
  describeNotAssigned,
  doesSomething,
  filesToKeep,
  isOpen,
  keepingBest,
  linkFiles,
  staysPut,
  suggestionFor,
  type OneChoice,
  type SongChoice,
} from '@/services/library/songAssigning'
import {
  chooseForSound,
  listOtherSongs,
  type OtherSong,
  type SoundCheckStatus,
} from '@/services/connect/soundCheck'
import { listTidyVersions } from '@/services/connect/tidySteps'
import { inTrackOrder, isWritable, matchFile, valueText } from '@/services/library/tagEditing'
import { useAuthStore } from '@/stores/auth'
import { useSongAssignStore, type SongSave } from '@/stores/songAssign'
import { useSoundCheckStore } from '@/stores/soundCheck'
import { useTagBulkStore } from '@/stores/tagBulk'

/** So many are looked up or read at once, to show them as they come. */
const AT_ONCE = 50

/** As many as one answer lists (library/internal/api, maxOthers). */
const MOST = 1000

/** In the order they are gone through: what needs no more than a look first. */
const GROUPS = ['clear', 'rival', 'there', 'open', 'none'] as const
type Group = (typeof GROUPS)[number]

/** Songs that were tagged as one album and are not from it, or with `all`
 * every song of the library that sounds like another one, under the check that
 * finds them: each is recognised by its sound and given an album of its own.
 * With `loose` those the matching of many albums found to be on none together. */
export default {
  name: 'TagSongsView',
  components: {
    EmptyState,
    ListAndDetail,
    SongAssignDetail,
    SongAssignRow,
    OtherVersions,
    SoundCheckPanel,
    SoundCheckSummary,
    TagAcoustId,
    TagHardlinks,
  },
  props: {
    all: { type: Boolean, default: false },
    loose: { type: Boolean, default: false },
  },
  beforeRouteUpdate() {
    // The page of another album would carry this one's songs over.
    return false
  },
  data() {
    return {
      files: [] as TagFile[],
      name: '',
      loading: false,
      loadError: '',
      stage: '' as '' | 'listening' | 'looking',
      failure: '',
      acoustid: null as AcoustIdLink | null,
      linking: false,
      sounds: {} as HeardSounds,
      found: {} as Record<string, FoundSong>,
      /** Searched for by name, by the file it is for. */
      named: {} as Record<string, SongAlbums[]>,
      /** The song beside the list, once somebody chose one. */
      shownId: '',
      /** Its detail was asked for, in a window too narrow for both. */
      detailOpen: false,
      choices: {} as Record<string, SongChoice>,
      hardlinks: false,
      /** Of all: every song it was about. */
      beside: [] as string[],
      /** Of many: those to come. */
      unread: [] as string[],
      /** Songs with another file's tags that nobody is asked about. */
      versions: [] as string[],
      /** Of the loose ones: the albums whose songs are not known yet, and
       * those that were read. */
      unopened: [] as BulkAlbum[],
      opened: [] as string[],
      /** As the check listed them, by song. */
      heard: {} as Record<string, OtherSong>,
      /** How many the check had found then, which can be more than it lists. */
      others: 0,
      cut: false,
      /** Off its list since: written, deleted, or their tags being right. */
      gone: new Set<string>(),
      /** The choice the library has of a song, once one was made here, and
       * the songs of which it is just being told. */
      stored: {} as Record<string, SongChoice>,
      telling: new Set<string>(),
      /** Whose album was only suggested along with the song picked. */
      unsettled: new Set<string>(),
      refreshing: false,
      begun: false,
      group: '' as Group | '',
      /** The albums the written songs are in now. */
      albumsNow: [] as string[],
      onDeleted: null as ((gone: { songs: string[] }) => void) | null,
      left: false,
      /** What its saves are kept under. The route is another one by the time
       * the page is gone. */
      page: this.all ? 'all' : this.loose ? 'loose' : `album ${String(this.$route.params.id)}`,
    }
  },
  computed: {
    allowed(): boolean {
      return useAuthStore().administersOwnLibrary
    },
    /** Hundreds of songs, looked up part by part. */
    many(): boolean {
      return this.all || this.loose
    },
    total(): number {
      const toCome = this.unopened.reduce((sum, { songs }) => sum + songs, 0)
      return this.files.length + this.unread.length + toCome
    },
    /** What a save and its folders are named after. */
    label(): string {
      return this.many ? this.$t('tagging.single.title') : this.name
    },
    assigning() {
      return useSongAssignStore()
    },
    kept(): SongSave | undefined {
      return this.assigning.saves[this.page]
    },
    saving(): boolean {
      return this.kept?.saving ?? false
    },
    stopping(): boolean {
      return this.kept?.stopping ?? false
    },
    held(): boolean {
      return this.kept?.held ?? false
    },
    /** The songs of the save under way. The others can be chosen meanwhile. */
    writing(): string[] {
      return this.kept?.writing ?? []
    },
    done(): number {
      return this.kept?.done ?? 0
    },
    written(): string[] {
      return this.kept?.written ?? []
    },
    dropped(): string[] {
      return this.kept?.dropped ?? []
    },
    failed(): Record<string, string> {
      return Object.fromEntries(
        Object.entries(this.kept?.failed ?? {}).map(([id, error]) => [
          id,
          describeNotAssigned(error, this.$t),
        ]),
      )
    },
    status(): SoundCheckStatus | null {
      return useSoundCheckStore().status
    },
    /** Whether the check has others than those here. */
    behind(): boolean {
      if (!this.begun || this.loading || this.stage || this.saving) return false
      const { other = 0 } = this.status ?? {}
      return other > this.others - this.gone.size || (this.cut && this.gone.size > 0)
    },
    /** Of all, those whose tags are still wrong. */
    open(): string[] {
      const right = new Set([...this.written, ...this.gone])
      return this.beside.filter((id) => !right.has(id) && this.choices[id]?.kind !== 'keep')
    },
    /** With the versions nobody is asked about, which would seem to hold the
     * place of the right song: all others count as being where their tags say.
     * No more than one question may name. */
    wrong(): string[] {
      return [...this.open, ...this.versions].slice(0, MOST)
    },
    matchFiles(): MatchFile[] {
      return this.files.map((file) => matchFile(file, { album: {}, songs: {} }))
    },
    hardlinked(): number {
      return this.files.filter(({ locked }) => locked === 'hardlinked').length
    },
    changing(): TagFile[] {
      return this.files.filter((file) => {
        const choice = this.choiceOf(file.id)
        const goes = choice.kind === 'one' && choice.keep !== file.id
        return (
          !this.written.includes(file.id) &&
          !this.writing.includes(file.id) &&
          (goes || isWritable(file, this.hardlinks)) &&
          doesSomething(choice)
        )
      })
    },
    unwritable(): string[] {
      return this.files.filter((file) => !isWritable(file, this.hardlinks)).map(({ id }) => id)
    },
    /** What the save button does. */
    saves(): string {
      const choices = this.changing.map(({ id }) => this.toSave(id))
      const kept = filesToKeep(choices)
      const goes = new Set(kept.flatMap(({ drops }) => drops)).size
      const n =
        choices.filter(({ kind }) => kind !== 'one').length + kept.filter(({ tags }) => tags).length
      const count = (key: string, of: number): string =>
        this.$t(`tagging.single.${key}`, { n: this.$n(of) }, of)
      return [n || !goes ? count('save', n) : '', goes ? count('dropN', goes) : '']
        .filter(Boolean)
        .join(' · ')
    },
    /** By what was suggested: a song stays where it is when decided. */
    grouped(): Record<Group, TagFile[]> {
      const groups: Record<Group, TagFile[]> = {
        clear: [],
        rival: [],
        there: [],
        open: [],
        none: [],
      }
      for (const file of this.files) {
        const { kind } = suggestionFor(this.found[file.id])
        // One that is there under its right tags too is a file too many,
        // whoever else has the tags it has now.
        if (this.heard[file.id]?.rival && kind !== 'there') {
          groups.rival.push(file)
          continue
        }
        // Among all, one nobody knows is still to be decided (choiceOf).
        const rest = kind === 'keep' && !this.all ? 'none' : 'open'
        groups[kind === 'song' ? 'clear' : kind === 'there' ? 'there' : rest].push(file)
      }
      return groups
    },
    /** Each with how many are still to be dealt with, or stay as they are. */
    groups(): { key: Group; count: number }[] {
      const waits = (key: Group, choice: SongChoice) =>
        key === 'clear'
          ? choice.kind === 'song'
          : key === 'none'
            ? choice.kind === 'keep'
            : key === 'rival'
              ? choice.kind !== 'keep'
              : isOpen(choice)
      const always = (key: Group) => key !== 'none' && key !== 'rival'
      return GROUPS.filter((key) => always(key) || this.grouped[key].length).map((key) => ({
        key,
        count: this.grouped[key].filter(
          ({ id }) => !this.written.includes(id) && waits(key, this.choiceOf(id)),
        ).length,
      }))
    },
    shownGroup(): Group | '' {
      if (!this.many) return ''
      if (this.group) return this.group
      const holds = (key: Group) => this.grouped[key].some(({ id }) => id === this.shownId)
      return GROUPS.find(holds) ?? GROUPS.find((key) => this.grouped[key].length) ?? 'clear'
    },
    /** How many files of the list go by each name. */
    names(): Map<string, number> {
      const names = new Map<string, number>()
      for (const file of this.listed) {
        const name = this.nameOf(file)
        names.set(name, (names.get(name) ?? 0) + 1)
      }
      return names
    },
    listed(): TagFile[] {
      return this.shownGroup ? this.grouped[this.shownGroup] : this.files
    },
    /** The best file for each song there more than once of which nobody has
     * said which one stays, and of which nobody has to look: with the tags
     * of another file it may be another version than it seems. */
    bestOnes(): { id: string; best: OneChoice }[] {
      return this.grouped.there.flatMap(({ id }) => {
        const files = this.found[id]?.elsewhere?.files ?? []
        if (this.choiceOf(id).kind !== 'there' || files.some(this.hasOthersTags)) return []
        const best = keepingBest(this.found[id]!)
        const kept = best && filesToKeep([best])[0]
        const can = kept && !(kept.tags && this.unwritable.includes(kept.file.id))
        return can ? [{ id, best }] : []
      })
    },
    /** Until one is chosen, the first there is something to say about. */
    current(): TagFile | undefined {
      return (
        this.listed.find(({ id }) => id === this.shownId) ??
        this.listed.find(({ id }) => isOpen(this.choiceOf(id))) ??
        this.listed[0]
      )
    },
    more(): boolean {
      return this.listed.some(({ id }) => id !== this.current?.id && isOpen(this.choiceOf(id)))
    },
    /** What a save would do, and what is still to be decided. */
    summary(): string {
      const count = (key: string, n: number): string =>
        n ? this.$t(`tagging.single.sum.${key}`, { n: this.$n(n) }, n) : ''
      const albums = this.changing.flatMap(({ id }) => {
        const choice = this.choiceOf(id)
        return choice.kind === 'song' && choice.option.there ? [choice.option.there] : []
      })
      const open = this.files.filter(({ id }) => isOpen(this.choiceOf(id)))
      return [
        count('completes', albums.filter(({ double }) => !double).length),
        count('double', albums.filter(({ double }) => double).length),
        count('open', open.length),
      ]
        .filter(Boolean)
        .join(' · ')
    },
    say(): string {
      if (this.saving) {
        const total = this.writing.length
        const saving = { done: this.$n(this.done), total: this.$n(total) }
        if (this.held) return this.$t('tagging.single.held', saving)
        return [
          this.$t('tagging.single.saving', saving),
          this.many ? this.$t('tagging.single.staysOpen') : '',
        ]
          .filter(Boolean)
          .join(' · ')
      }
      const count = (key: string, n: number): string =>
        n ? this.$t(`tagging.single.${key}`, { n: this.$n(n) }, n) : ''
      const through = [
        count('saved', this.written.length),
        count('droppedN', this.dropped.length),
      ].filter(Boolean)
      return through.join(' ') || this.summary
    },
  },
  watch: {
    saving(saving: boolean) {
      if (!saving && this.kept) void this.settle()
    },
    /** Known only after a moment where the page is opened by its address. */
    allowed: {
      immediate: true,
      handler(allowed: boolean) {
        if (!allowed || this.begun) return
        this.begun = true
        void this.read().then(() => {
          // One that ended while nobody was here.
          if (this.kept && !this.saving) void this.settle()
          if (this.files.length || this.unread.length || this.unopened.length) void this.recognise()
        })
      },
    },
  },
  created() {
    this.assigning.watch(this.page)
    // As they are being written, whatever would be suggested by now.
    this.choices = { ...this.kept?.choices }
    this.onDeleted = ({ songs }) => {
      this.files = this.files.filter(({ id }) => !songs.includes(id))
      this.beside = this.beside.filter((id) => !songs.includes(id))
      if (this.all) void this.offList(songs.filter((id) => id in this.heard))
    }
    emitter.on('songsDeleted', this.onDeleted)
  },
  beforeUnmount() {
    // What is being written goes on.
    this.left = true
    this.assigning.unwatch(this.page)
    if (this.all && this.current) useSoundCheckStore().lastShown = this.current.id
    if (this.onDeleted) emitter.off('songsDeleted', this.onDeleted)
  },
  methods: {
    hasOthersTags({ id, rival }: SongFile): boolean {
      return !!rival || !!this.heard[id]?.rival || this.versions.includes(id)
    },
    /** As a row shows it. */
    nameOf({ fields }: TagFile): string {
      return [valueText(fields.title), valueText(fields.artist)].join('\n').toLowerCase()
    },
    isWritable,
    choiceOf(id: string): SongChoice {
      const { [id]: chosen } = this.choices
      if (chosen) return chosen
      const suggestion = suggestionFor(this.found[id])
      // Among all, one nobody knows is still known to have wrong tags.
      return this.all && suggestion.kind === 'keep' ? { kind: 'open' } : suggestion
    },
    /** As it is to be done: without the files that do not go. */
    toSave(id: string): SongChoice {
      const choice = this.choiceOf(id)
      if (choice.kind !== 'one') return choice
      const spared = this.spared(id)
      return { ...choice, files: choice.files.filter((file) => !spared.includes(file.id)) }
    },
    /** The other files of a song that stay, whichever of them is kept for it:
     * they are to get an album, or somebody said so. */
    spared(id: string): string[] {
      const choice = this.choiceOf(id)
      if (choice.kind !== 'one') return []
      const here = new Set(this.files.map((file) => file.id))
      return choice.files
        .map((file) => file.id)
        .filter((other) => {
          if (other === id || other === choice.keep) return false
          // One not looked up yet was maybe decided on another time.
          const its = here.has(other) ? this.choiceOf(other) : this.heard[other]?.choice
          return staysPut(other, its as SongChoice | undefined)
        })
    },
    /** Sets a choice, for the other songs here too that are files of the same
     * song. Answers what each had before. */
    put(id: string, choice: SongChoice): { id: string; before: SongChoice }[] {
      const before = this.choiceOf(id)
      const others = (this.found[id]?.elsewhere?.files ?? []).flatMap((file) => {
        const known = this.beside.includes(file.id) || this.files.some((f) => f.id === file.id)
        const settled = [this.written, this.writing].some((ids) => ids.includes(file.id))
        if (file.id === id || !known || settled || this.gone.has(file.id)) return []
        return [{ id: file.id, before: this.choiceOf(file.id) }]
      })
      this.choices[id] = choice
      const changed = others.filter(({ id: other, before: had }) => {
        if (choice.kind === 'one') {
          if (had.kind !== 'one' && staysPut(other, had)) return false
          this.choices[other] = choice
          return true
        }
        // This one is spoken for, so it is no longer the one they go for.
        if (had.kind !== 'one' || had.keep !== id) return false
        const { [other]: found } = this.found
        this.choices[other] = found ? suggestionFor(found) : { kind: 'open' }
        return true
      })
      return [{ id, before }, ...changed]
    },
    async choose(id: string, choice: SongChoice, settled: boolean): Promise<void> {
      const changed = this.put(id, choice)
      this.shownId = id
      if (!this.many) return
      const wasOpen = isOpen(changed[0]!.before)
      if (settled && (wasOpen || this.unsettled.has(id))) void this.showNext(id)
      if (settled) this.unsettled.delete(id)
      else this.unsettled.add(id)
      if (!this.all) return
      await Promise.all(changed.map(({ id: one, before }) => this.keepChoice(one, before)))
    },
    /** Of all songs of which nobody has said yet which file stays. */
    async keepBetter(): Promise<void> {
      const changed: { id: string; before: SongChoice }[] = []
      for (const { id, best } of this.bestOnes) {
        // Another file of it was here before.
        if (this.choiceOf(id).kind === 'there') changed.push(...this.put(id, best))
      }
      if (!this.all) return
      for (const { id, before } of changed) await this.keepChoice(id, before)
    },
    /** Has the library keep the choice made, or takes it back. */
    async keepChoice(id: string, before: SongChoice): Promise<void> {
      if (!(id in this.stored)) this.stored[id] = before
      // One at a time, so that the last choice is the one kept.
      if (this.telling.has(id)) return
      this.telling.add(id)
      try {
        while (this.choices[id] !== this.stored[id]) {
          const { [id]: now } = this.choices
          await this.tell(id, now!, this.stored[id]!)
          this.stored[id] = now!
        }
      } catch (error) {
        this.choices[id] = this.stored[id]!
        emitter.emit('toast', {
          level: 'error',
          title: this.$t('tagging.single.notKept'),
          message: describeTagError(error, this.$t),
        })
      } finally {
        this.telling.delete(id)
      }
    },
    /** Has the library keep a choice in place of the one before. */
    async tell(id: string, choice: SongChoice, before: SongChoice): Promise<void> {
      await chooseForSound(id, choiceToKeep(choice))
      const right = choice.kind === 'keep'
      if (right === (before.kind === 'keep')) return
      try {
        await useSoundCheckStore().accept([id], right)
      } catch (error) {
        // Not one half of it: the page goes back to the choice before.
        await chooseForSound(id, choiceToKeep(before)).catch(() => {})
        throw error
      }
      if (right) this.gone.add(id)
      else this.gone.delete(id)
    },
    /** Songs the check no longer lists, counted once its number is new too. */
    async offList(songs: string[]): Promise<void> {
      await useSoundCheckStore().load()
      for (const id of songs) this.gone.add(id)
    },
    /** The next to be decided, after this one or else from the top. */
    async showNext(id: string): Promise<void> {
      const at = this.listed.findIndex((file) => file.id === id)
      const next = [...this.listed.slice(at + 1), ...this.listed.slice(0, at)].find((file) =>
        isOpen(this.choiceOf(file.id)),
      )
      if (!next) return
      this.shownId = next.id
      await this.$nextTick()
      // What had the focus is gone with the other song.
      ;(this.$refs.detail as HTMLElement | undefined)?.focus({ preventScroll: true })
    },
    openGroup(group: Group): void {
      this.group = group
      this.shownId = ''
      this.detailOpen = false
    },
    show(id: string): void {
      this.shownId = id
      this.detailOpen = true
    },
    async read(): Promise<void> {
      this.loading = true
      try {
        if (this.all) {
          this.shownId = useSoundCheckStore().lastShown
          return await this.readOthers()
        }
        if (this.loose) return await this.readLoose()
        // Songs left over from an album may be in another one by now.
        const songs = [this.$route.query.song ?? []].flat().filter((id): id is string => !!id)
        const files = await readTags(
          songs.length ? { songs } : { albums: [String(this.$route.params.id)] },
        )
        if (this.left) return
        rememberSounds(files)
        this.files = inTrackOrder(files)
        this.name = valueText(files[0]?.fields.album) || this.$t('tagging.unnamed')
      } catch (error) {
        if (!this.left) this.loadError = describeTagError(error, this.$t)
      } finally {
        if (!this.left) this.loading = false
      }
    },
    /** The songs the check has found, those not here yet at the end. */
    async readOthers(): Promise<void> {
      const [songs, versions] = await Promise.all([listOtherSongs(), listTidyVersions()])
      this.versions = versions.map(({ id }) => id)
      const fresh = songs.map(({ id }) => id).filter((id) => !this.beside.includes(id))
      for (const song of songs) this.heard[song.id] = song
      this.beside = [...this.beside, ...fresh]
      this.unread = [...this.unread, ...fresh]
      await useSoundCheckStore().load()
      const { other = 0 } = this.status ?? {}
      this.cut = songs.length >= MOST && other > songs.length
      this.others = this.cut ? other : songs.length
      this.gone = new Set()
    },
    async readLoose(): Promise<void> {
      const bulk = useTagBulkStore()
      await bulk.load()
      if (bulk.failed || !bulk.loaded) throw new Error('the run was not read')
      this.unopened = ((bulk.run as BulkRun | null)?.albums ?? []).filter(isLoose)
    },
    /** The songs of the next albums, up to as many as are looked up at once. */
    async openNext(): Promise<void> {
      let songs = 0
      const some = this.unopened.filter((album, at) => (songs += album.songs) <= AT_ONCE || !at)
      const ids = some.map(({ id }) => id)
      const files = await readTags({ albums: ids }).catch((error: unknown) => {
        // All of their songs are on other albums by now.
        if (error instanceof ConnectApiError && error.status === 404) return []
        throw error
      })
      const here = new Set(this.files.map(({ id }) => id))
      this.unread = files.map(({ id }) => id).filter((id) => !here.has(id))
      this.unopened = this.unopened.filter(({ id }) => !ids.includes(id))
      this.opened.push(...ids)
      await this.putAside(new Set(files.map(({ albumId }) => albumId)), ids)
    },
    /** Albums without a song left are done with in the list they are from. */
    async putAside(still: Set<string>, albums: string[]): Promise<void> {
      const empty = albums.filter((id) => !still.has(id))
      if (!empty.length) return
      this.opened = this.opened.filter((id) => !empty.includes(id))
      try {
        await useTagBulkStore().settle(empty)
      } catch (error) {
        console.warn('[tagging] empty albums were not put aside:', error)
      }
    },
    async refresh(): Promise<void> {
      this.refreshing = true
      try {
        await this.readOthers()
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
        return
      } finally {
        this.refreshing = false
      }
      if (this.unread.length && !this.left) await this.recognise()
    },
    /** The next to look up. An album is not cut in two where it fits into one
     * part: several of its songs tell together which edition they are from. */
    nextUnread(): string[] {
      const album = (at: number) => this.heard[this.unread[at] ?? '']?.albumId
      let end = Math.min(AT_ONCE, this.unread.length)
      if (album(end)) while (end && album(end - 1) === album(end)) end -= 1
      return this.unread.slice(0, end || AT_ONCE)
    },
    /** All of them part by part, each shown once it is known what it is.
     * After a failure it goes on where it was, and also when the page is
     * left: whoever comes back finds what was looked up meanwhile. */
    async gather(): Promise<void> {
      while (this.unread.length || this.unopened.length) {
        if (!this.unread.length) {
          await this.openNext()
          continue
        }
        const next = this.nextUnread()
        const rivals = Object.fromEntries(
          next.flatMap((id) => {
            const rival = this.heard[id]?.rival
            return rival ? [[id, rival.sure]] : []
          }),
        )
        const some = await lookUpSongs(next, this.all ? this.wrong : [], rivals)
        for (const { file, sound, found } of some) {
          const { id } = file
          if (sound) this.sounds[id] = sound
          if (found) this.found[id] = found
        }
        const ids = some.map(({ file }) => file.id)
        const here = new Set([...this.files.map(({ id }) => id), ...ids])
        const linked = linkFiles(this.found, here)
        Object.assign(this.found, linked)
        for (const id of [...ids, ...Object.keys(linked)]) {
          const kept = this.choices[id] ? null : choiceKept(this.heard[id]?.choice, this.found[id])
          if (!kept) continue
          this.choices[id] = kept.choice
          if (kept.named) this.named[id] = [kept.named]
        }
        this.files.push(...some.map(({ file }) => file))
        this.unread = this.unread.slice(next.length)
      }
    },
    /** Without AcoustID each song can still be searched for by its name. */
    async recognise(): Promise<void> {
      this.failure = ''
      this.stage = this.many ? 'looking' : 'listening'
      try {
        if (this.many) return await this.gather()
        const { matchFiles: files } = this
        const known = Object.keys(soundsKept(files)).length === files.length
        if (!known) {
          this.acoustid = await getAcoustId()
          if (this.left || this.acoustid.state === 'unavailable') return
          this.linking = this.acoustid.state !== 'linked'
          if (this.linking) return
        }
        const sounds = await hearSongs(files, () => !this.left)
        if (this.left) return
        this.sounds = sounds
        this.stage = 'looking'
        const { songs } = await findSongs(files, sounds)
        if (this.left) return
        this.found = { ...songs, ...linkFiles(songs, new Set(files.map(({ id }) => id))) }
      } catch (error) {
        if (this.left) return
        if (ownLibraryErrorKey(error) === 'acoustid_key_needed') {
          this.acoustid = { state: 'unlinked' }
          this.linking = true
          return
        }
        this.failure = describeTagError(error, this.$t)
      } finally {
        this.stage = ''
      }
    },
    onLink(link: AcoustIdLink): void {
      this.acoustid = link
      if (link.state !== 'linked') return
      this.linking = false
      void this.recognise()
    },
    /** It asks first, and says when it is done (songsDeleted). */
    trash(file: TagFile): void {
      emitter.emit('deleteSongs', { songs: [file.id], name: valueText(file.fields.title) })
    },
    async save(): Promise<void> {
      if (this.saving || !this.changing.length) return
      const files = this.changing
      const choices = Object.fromEntries(files.map(({ id }) => [id, this.toSave(id)]))
      const { sounds, hardlinks, label: name } = this
      await this.assigning.save(this.page, { files, choices, sounds, name, hardlinks })
    },
    /** A save is through, whether this page began it or the one before. */
    async settle(): Promise<void> {
      const { written, failed, choices } = this.kept!
      this.choices = { ...this.choices, ...choices }
      await this.findAlbums([...written, ...Object.keys(failed)])
      const off = written.filter((id) => this.beside.includes(id) && !this.gone.has(id))
      if (this.all && !this.left) await this.offList(off)
      if (this.loose && !this.left) {
        const there = this.files.filter(({ id }) => !this.dropped.includes(id))
        await this.putAside(new Set(there.map(({ albumId }) => albumId)), this.opened)
      }
    },
    /** With the files as they are now: a second try needs their revision. */
    async findAlbums(songs: string[]): Promise<void> {
      try {
        const now = new Map<string, TagFile>()
        for (let start = 0; start < songs.length; start += AT_ONCE) {
          const some = await readTags({ songs: songs.slice(start, start + AT_ONCE) })
          if (this.left) return
          for (const file of some) now.set(file.id, file)
        }
        this.files = this.files.map((old) => now.get(old.id) ?? old)
        // Without an album there is no folder to move to.
        // Some were off the list before this page was opened.
        const all = new Map([...this.files.map((file) => [file.id, file] as const), ...now])
        const moved = [...all.values()].filter(
          ({ id, fields }) => this.written.includes(id) && fields.album?.length,
        )
        this.albumsNow = [...new Set(moved.map(({ albumId }) => albumId))]
      } catch (error) {
        console.warn('[tagging] the songs were not read again:', error)
      }
    },
    rename(): void {
      emitter.emit('renameFiles', {
        albums: this.albumsNow,
        name: this.label,
      })
    },
    back(): void {
      // Opened from a link or a reload there is nothing to go back to.
      if (window.history.state?.back) this.$router.back()
      else if (this.loose) void this.$router.push({ name: 'tag-bulk' })
      else void this.$router.push({ name: 'tools', params: { tool: 'tags' } })
    },
  },
}
</script>

<style scoped>
.tag-songs {
  display: flex;
  flex-direction: column;
  gap: 18px;
  min-height: calc(100dvh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px));
  padding: 20px 24px 0;
}

.tag-songs > :not(.tag-songs__foot) {
  width: 100%;
  max-width: 1400px;
}

.tag-songs__detail {
  outline: none;
}

.tag-songs__head {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.tag-songs__hint {
  max-width: 80ch;
}

.tag-songs > .tag-songs__more {
  align-self: flex-start;
  width: auto;
}

.tag-songs__waiting {
  display: grid;
  place-items: center;
  padding: 48px;
}

.tag-songs__stage {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
}

.tag-songs__groups {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.tag-songs__count {
  margin-left: 6px;
  font-variant-numeric: tabular-nums;
}

/* Hundreds of them, most far out of sight. */
.tag-songs__row {
  content-visibility: auto;
  contain-intrinsic-block-size: auto 69px;
}

.tag-songs__foot {
  position: sticky;
  /* The phone shell scrolls a pane that ends above the bars. */
  bottom: var(--beacon-sticky-bottom, var(--v-layout-bottom, 0px));
  z-index: 1;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  margin: auto -24px 0;
  padding: 12px 28px;
  border-top: 1px solid var(--beacon-hairline);
  background: rgb(var(--v-theme-background));
}

.tag-songs__say {
  flex: 1 1 200px;
}
</style>
