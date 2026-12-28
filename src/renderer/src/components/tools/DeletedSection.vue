<template>
  <section class="deleted">
    <tool-head :text="$t('tools.deleted.intro')">
      <template #status>
        <p v-if="loadError" class="text-body-small text-error" role="alert">{{ loadError }}</p>
      </template>
      <!-- Also without a song in the list: what lay beside songs goes too. -->
      <v-btn
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-delete-sweep-outline"
        :disabled="busy !== null"
        :loading="busy === EMPTY"
        @click="emptyNow"
      >
        {{ $t('tools.deleted.empty') }}
      </v-btn>
    </tool-head>

    <entry-list :entries="songs">
      <template #empty>
        <empty-state
          v-if="list && !loadError"
          icon="mdi-delete-empty-outline"
          :title="$t('tools.deleted.none')"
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
          :disabled="!hasMore || loadingMore || busy !== null || !!loadError"
          @trigger="more"
        />
      </template>
      <template #detail="{ entry: song }">
        <gone-song-detail :song="song" :notes="notesOf(song)" :libraries="false">
          <v-btn
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-restore"
            :disabled="song.fileGone || busy !== null"
            :loading="busy === song.id"
            @click="restore(song)"
          >
            {{ $t('tools.deleted.restore') }}
          </v-btn>
        </gone-song-detail>
      </template>
    </entry-list>

    <ask-dialog ref="ask" />
  </section>
</template>

<script lang="ts">
import AskDialog from '@/components/AskDialog.vue'
import EmptyState from '@/components/EmptyState.vue'
import InfiniteScrollTrigger from '@/components/InfiniteScrollTrigger.vue'
import {
  emptyTrash,
  listDeleted,
  ownLibraryErrorKey,
  restoreDeleted,
  type DeletedList,
  type DeletedSong,
} from '@/services/connect/ownLibrary'
import { isOutcomeUnknown } from '@/services/connect/patiently'
import { formatNumber } from '@/services/library/statsFormat'
import { emitter } from '@/emitter'
import { isCalledOff, useTurnsStore } from '@/stores/turns'
import { describeHeld } from './held'
import EntryList from './EntryList.vue'
import GoneSongDetail from './GoneSongDetail.vue'
import ListRow from './ListRow.vue'
import ToolHead from './ToolHead.vue'

/** Marks emptying the trash in flight, where a song id marks a restore. */
const EMPTY = '*'

/** Refusals of a restore the section words itself. */
const REFUSALS = ['occupied', 'trash_gone', 'read_only', 'move_failed', 'not_found'] as const

/**
 * Songs deleted from the library (docs/plans/own-library.md, "Deleting
 * songs"): their files wait in the library's .beacon-deleted folder for
 * 30 days, and until then a song comes back with everything that hung on
 * it. So does a duplicate moved aside, whose favourites and plays went to
 * the copy kept.
 */
export default {
  name: 'DeletedSection',
  components: {
    AskDialog,
    EmptyState,
    EntryList,
    GoneSongDetail,
    InfiniteScrollTrigger,
    ListRow,
    ToolHead,
  },
  emits: ['count'],
  data() {
    return {
      list: null as DeletedList | null,
      songs: [] as DeletedSong[],
      loadError: '',
      loadingMore: false,
      busy: null as string | null,
      EMPTY,
    }
  },
  computed: {
    hasMore(): boolean {
      return !!this.list && this.songs.length < this.list.total
    },
  },
  watch: {
    'list.total'(total: number | undefined) {
      this.$emit('count', total ?? 0)
    },
  },
  mounted() {
    this.load()
    emitter.on('songsDeleted', this.load)
  },
  beforeUnmount() {
    emitter.off('songsDeleted', this.load)
  },
  methods: {
    number(value: number): string {
      return formatNumber(value, this.$i18n.locale)
    },
    date(unix: number): string {
      return new Date(unix * 1000).toLocaleDateString(this.$i18n.locale)
    },
    stateOf(song: DeletedSong): string {
      // The end of a long line is cut off: when it goes matters most.
      return this.notesOf(song).reverse().join(' · ')
    },
    notesOf(song: DeletedSong): string[] {
      if (song.fileGone) return [this.$t('tools.deleted.fileGone')]
      const dates = { deleted: this.date(song.deletedAt), goes: this.date(song.goesAt) }
      const held = song.duplicate ? this.$t('tools.deleted.duplicate') : describeHeld(song, this.$t)
      return [held, this.$t('tools.deleted.dates', dates)].filter(Boolean)
    },
    say(level: 'success' | 'information' | 'error', message: string): void {
      emitter.emit('toast', { level, title: this.$t('tools.deleted.title'), message })
    },
    failed(error: unknown): void {
      const why = isOutcomeUnknown(error)
        ? this.$t('turns.noAnswer')
        : this.$t('tools.deleted.failed', { error: String(error) })
      this.say('error', why)
    },
    async load(): Promise<void> {
      try {
        const wanted = this.songs.length
        let list = await listDeleted()
        let { songs } = list
        // As far as it was loaded, or going on in a long list would end.
        while (songs.length < Math.min(wanted, list.total) && list.songs.length) {
          list = await listDeleted(songs.length)
          songs = [...songs, ...list.songs]
        }
        this.list = list
        this.songs = songs
        this.loadError = ''
      } catch (error) {
        this.loadError = this.$t('tools.missing.loadFailed', { error: String(error) })
      }
    },
    async more(): Promise<void> {
      if (this.busy !== null) return
      this.loadingMore = true
      try {
        const page = await listDeleted(this.songs.length)
        this.list = page
        this.songs = [...this.songs, ...page.songs]
      } catch (error) {
        this.loadError = this.$t('tools.missing.loadFailed', { error: String(error) })
      } finally {
        this.loadingMore = false
      }
    },
    async restore(song: DeletedSong): Promise<void> {
      this.busy = song.id
      try {
        await useTurnsStore().take(song.title, (turn) => restoreDeleted(song.id, turn))
        this.say('success', this.$t('tools.deleted.restored', { title: song.title }))
        await this.load()
      } catch (error) {
        if (isCalledOff(error)) return
        const key = ownLibraryErrorKey(error)
        if ((REFUSALS as readonly (string | null)[]).includes(key))
          this.say('information', this.$t(`tools.deleted.refused.${key}`))
        else this.failed(error)
        if (key === 'not_found' || key === 'trash_gone') await this.load()
      } finally {
        this.busy = null
      }
    },
    async emptyNow(): Promise<void> {
      const sure = await (this.$refs.ask as InstanceType<typeof AskDialog>).ask({
        title: this.$t('tools.deleted.emptyTitle'),
        lines: [this.$t('tools.deleted.emptyText')],
        confirm: this.$t('tools.deleted.empty'),
        cancel: this.$t('common.cancel'),
        destructive: true,
      })
      if (!sure) return
      this.busy = EMPTY
      try {
        const done = await useTurnsStore().take(this.$t('tools.deleted.empty'), emptyTrash)
        const lines = [
          done.waiting
            ? this.$t(
                'tools.deleted.emptiedWaiting',
                { n: this.number(done.files), waiting: this.number(done.waiting) },
                done.files,
              )
            : this.$t('tools.deleted.emptied', { n: this.number(done.files) }, done.files),
          done.outOfReach
            ? this.$t(
                'tools.deleted.keptOutOfReach',
                { n: this.number(done.outOfReach) },
                done.outOfReach,
              )
            : '',
        ]
        this.say(done.outOfReach ? 'information' : 'success', lines.filter(Boolean).join(' '))
        await this.load()
      } catch (error) {
        if (!isCalledOff(error)) this.failed(error)
      } finally {
        this.busy = null
      }
    },
  },
}
</script>

<style scoped>
.deleted {
  display: flex;
  flex-direction: column;
  gap: 20px;
}
</style>
