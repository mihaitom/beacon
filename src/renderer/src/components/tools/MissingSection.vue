<template>
  <section class="missing">
    <tool-head :text="$t('tools.missing.intro')">
      <template #status>
        <p v-if="loadError" class="text-body-small text-error" role="alert">{{ loadError }}</p>
      </template>
      <v-btn
        v-if="list?.total"
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-delete-sweep-outline"
        :disabled="removing !== null || removable === 0"
        :loading="removing === ALL"
        @click="removeAll"
      >
        {{ $t('tools.missing.removeAll') }}
      </v-btn>
    </tool-head>

    <div v-if="libraries.length > 1" class="library-filter">
      <v-select
        v-model="library"
        :items="libraryItems"
        :aria-label="$t('tools.missing.library')"
        prepend-inner-icon="mdi-folder-music-outline"
        density="compact"
        variant="solo-filled"
        rounded="pill"
        flat
        hide-details
        class="library-search"
      />
    </div>

    <entry-list :key="library" :entries="songs">
      <template #empty>
        <empty-state
          v-if="list && !loadError"
          icon="mdi-check-circle-outline"
          :title="$t('tools.missing.none')"
        />
      </template>
      <template #list="{ current, open }">
        <div class="beacon-panel beacon-panel--flush">
          <list-row
            v-for="song in songs"
            :key="song.id"
            :name="song.title"
            :line="[song.artist, song.album].filter(Boolean).join(' · ') || song.path"
            :state="stateOf(song)"
            opens
            :current="song.id === current"
            @open="open(song.id)"
          />
        </div>
        <infinite-scroll-trigger
          :disabled="!hasMore || loadingMore || removing !== null || !!loadError"
          @trigger="more"
        />
      </template>
      <template #detail="{ entry: song }">
        <gone-song-detail :song="song" :notes="notesOf(song)" :libraries="libraries.length > 1">
          <v-btn
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-file-replace-outline"
            :disabled="removing !== null"
            @click="successorOf = song"
          >
            {{ $t('tools.missing.successor') }}
          </v-btn>
          <v-btn
            variant="text"
            rounded="pill"
            color="error"
            prepend-icon="mdi-delete-outline"
            :disabled="song.waiting || removing !== null"
            :loading="removing === song.id"
            @click="remove(song)"
          >
            {{ $t('tools.missing.remove') }}
          </v-btn>
        </gone-song-detail>
      </template>
    </entry-list>

    <ask-dialog ref="ask" />
    <missing-successor-dialog
      :song="successorOf"
      @close="successorOf = null"
      @taken="taken"
      @gone="gone"
    />
  </section>
</template>

<script lang="ts">
import AskDialog from '@/components/AskDialog.vue'
import EmptyState from '@/components/EmptyState.vue'
import InfiniteScrollTrigger from '@/components/InfiniteScrollTrigger.vue'
import {
  listLibraries,
  listMissing,
  ownLibraryErrorKey,
  removeAllMissing,
  removeMissing,
  type DuplicateCopy,
  type MissingList,
  type MissingRemoved,
  type MissingSong,
  type OwnLibrary,
} from '@/services/connect/ownLibrary'
import { isOutcomeUnknown, type Turn } from '@/services/connect/patiently'
import { formatNumber } from '@/services/library/statsFormat'
import MissingSuccessorDialog from './MissingSuccessorDialog.vue'
import { describeHeld } from './held'
import EntryList from './EntryList.vue'
import GoneSongDetail from './GoneSongDetail.vue'
import ListRow from './ListRow.vue'
import ToolHead from './ToolHead.vue'
import { emitter } from '@/emitter'
import { isCalledOff, useTurnsStore } from '@/stores/turns'

/** Marks the "remove all" in flight, where a song id marks one. */
const ALL = '*'

/**
 * Songs whose files a scan no longer found (docs/plans/own-library.md,
 * phase 5). They keep their favourites, plays and places in case the file
 * comes back; here an administrator forgets them for good, one at a time
 * or all at once. Never by itself: an unmounted drive looks like an
 * emptied folder. A song whose file came back re-encoded or re-tagged,
 * which the scan cannot recognise, hands its history to the new file
 * (MissingSuccessorDialog.vue).
 */
export default {
  name: 'MissingSection',
  components: {
    AskDialog,
    EmptyState,
    EntryList,
    GoneSongDetail,
    InfiniteScrollTrigger,
    ListRow,
    MissingSuccessorDialog,
    ToolHead,
  },
  emits: ['count'],
  data() {
    return {
      list: null as MissingList | null,
      /** The songs loaded so far, a page at a time. */
      songs: [] as MissingSong[],
      loadError: '',
      loadingMore: false,
      removing: null as string | null,
      libraries: [] as OwnLibrary[],
      /** The library listed; 0 for all. */
      library: 0,
      /** The song whose new file is being picked. */
      successorOf: null as MissingSong | null,
      /** Lists of another library, or from before a change, are dropped. */
      asked: 0,
      ALL,
    }
  },
  computed: {
    /** What "remove all" takes: the waiting songs stay. */
    removable(): number {
      return this.list ? this.list.total - this.list.waiting : 0
    },
    hasMore(): boolean {
      return !!this.list && this.songs.length < this.list.total
    },
    libraryItems(): { title: string; value: number }[] {
      return [
        { title: this.$t('tools.missing.allLibraries'), value: 0 },
        ...this.libraries.map((l) => ({ title: l.name, value: l.id })),
      ]
    },
    removableHeld(): string {
      return this.list ? describeHeld(this.list.removable, this.$t) : ''
    },
  },
  mounted() {
    this.load()
    this.loadLibraries()
  },
  watch: {
    library() {
      this.load(0)
    },
    'list.total'(total: number | undefined) {
      this.$emit('count', total ?? 0)
    },
  },
  methods: {
    number(value: number): string {
      return formatNumber(value, this.$i18n.locale)
    },
    since(song: MissingSong): string {
      const when = new Date(song.missingSince * 1000).toLocaleDateString(this.$i18n.locale)
      return this.$t('tools.missing.since', { when })
    },
    stateOf(song: MissingSong): string {
      const waiting = song.waiting ? this.$t('tools.missing.waiting') : ''
      return [waiting, this.since(song), describeHeld(song, this.$t)].filter(Boolean).join(' · ')
    },
    notesOf(song: MissingSong): string[] {
      const waiting = song.waiting ? this.$t('tools.missing.waitingHint') : ''
      return [describeHeld(song, this.$t), this.since(song), waiting].filter(Boolean)
    },
    /** Only for the filter: without it the list still works. */
    async loadLibraries(): Promise<void> {
      try {
        this.libraries = await listLibraries()
      } catch {
        this.libraries = []
      }
    },
    async load(upTo?: number): Promise<void> {
      const wanted = upTo ?? this.songs.length
      const asked = ++this.asked
      try {
        let list = await listMissing(0, this.library)
        let { songs } = list
        // As far as it was loaded, or going on in a long list would end.
        while (songs.length < Math.min(wanted, list.total) && list.songs.length) {
          list = await listMissing(songs.length, this.library)
          songs = [...songs, ...list.songs]
        }
        if (asked !== this.asked) return
        this.list = list
        this.songs = songs
        this.loadError = ''
      } catch (error) {
        if (asked !== this.asked) return
        this.loadError = this.$t('tools.missing.loadFailed', { error: String(error) })
      }
    },
    async more(): Promise<void> {
      // A page read past a removal would be offset by it.
      if (this.removing !== null) return
      this.loadingMore = true
      const asked = this.asked
      try {
        const page = await listMissing(this.songs.length, this.library)
        if (asked !== this.asked) return
        this.list = page
        this.songs = [...this.songs, ...page.songs]
      } catch (error) {
        this.loadError = this.$t('tools.missing.loadFailed', { error: String(error) })
      } finally {
        this.loadingMore = false
      }
    },
    async remove(song: MissingSong): Promise<void> {
      await this.run(song.id, song.title, (turn) => removeMissing([song.id], turn))
    },
    async removeAll(): Promise<void> {
      const { removable, removableHeld, library } = this
      const state = this.list?.state ?? ''
      const waiting = this.list?.waiting ?? 0
      const sure = await (this.$refs.ask as InstanceType<typeof AskDialog>).ask({
        title: this.$t('tools.missing.removeAllTitle'),
        lines: [
          this.$t('tools.missing.removeAllText', { n: this.number(removable) }, removable),
          removableHeld ? this.$t('tools.missing.removeAllHeld', { what: removableHeld }) : '',
          waiting
            ? this.$t('tools.missing.removeAllKept', { n: this.number(waiting) }, waiting)
            : '',
        ].filter(Boolean),
        confirm: this.$t('tools.missing.removeAll'),
        cancel: this.$t('common.cancel'),
        destructive: true,
      })
      if (sure)
        await this.run(ALL, this.$t('tools.missing.removeAll'), (turn) =>
          removeAllMissing(library, state, turn),
        )
    },
    say(level: 'success' | 'information' | 'error', message: string): void {
      emitter.emit('toast', { level, title: this.$t('tools.missing.title'), message })
    },
    async gone(): Promise<void> {
      this.successorOf = null
      await this.load()
    },
    async taken(kept: DuplicateCopy, missing: string): Promise<void> {
      // Meanwhile it can be open for another.
      if (this.successorOf?.id === missing) this.successorOf = null
      const title = kept.artist ? `${kept.artist} – ${kept.title}` : kept.title
      this.say('success', this.$t('tools.missing.successorTaken', { title }))
      await this.load()
    },
    async run(
      what: string,
      name: string,
      call: (turn: Turn) => Promise<MissingRemoved>,
    ): Promise<void> {
      this.removing = what
      try {
        const done = await useTurnsStore().take(name, call)
        const n = this.number(done.removed)
        this.say(
          'success',
          done.waiting
            ? this.$t(
                'tools.missing.removedWaiting',
                { n, waiting: this.number(done.waiting) },
                done.removed,
              )
            : this.$t('tools.missing.removed', { n }, done.removed),
        )
        await this.load()
      } catch (error) {
        if (isCalledOff(error)) return
        if (ownLibraryErrorKey(error) === 'list_changed') {
          this.say('information', this.$t('tools.missing.listChanged'))
          return await this.load()
        }
        const why = isOutcomeUnknown(error)
          ? this.$t('turns.noAnswer')
          : this.$t('tools.missing.removeFailed', { error: String(error) })
        this.say('error', why)
      } finally {
        this.removing = null
      }
    },
  },
}
</script>

<style scoped>
.missing {
  display: flex;
  flex-direction: column;
  gap: 20px;
}
</style>
