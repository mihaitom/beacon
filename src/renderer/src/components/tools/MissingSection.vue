<template>
  <section class="missing">
    <h2 class="section-title">{{ $t('tools.missing.title') }}</h2>
    <p class="text-body-medium text-medium-emphasis missing__intro">
      {{ $t('tools.missing.intro') }}
    </p>

    <div class="beacon-panel missing__panel">
      <v-select
        v-if="libraries.length > 1"
        v-model="library"
        :items="libraryItems"
        :label="$t('tools.missing.library')"
        density="compact"
        variant="solo-filled"
        hide-details
        class="missing__library"
      />
      <p v-if="loadError" class="text-body-small text-error">{{ loadError }}</p>
      <p v-else-if="list" class="text-body-medium">
        {{
          list.total
            ? $t('tools.missing.count', { n: number(list.total) }, list.total)
            : $t('tools.missing.none')
        }}
      </p>
      <p v-if="result" class="text-body-small text-medium-emphasis">{{ result }}</p>
      <div v-if="list?.total" class="missing__actions">
        <v-btn
          variant="text"
          rounded="pill"
          prepend-icon="mdi-delete-sweep-outline"
          :disabled="removing !== null || removable === 0"
          :loading="removing === ALL"
          @click="confirmingAll = true"
        >
          {{ $t('tools.missing.removeAll') }}
        </v-btn>
      </div>
    </div>

    <!-- The songs: beside the controls when the page has room
       - (ToolsView.vue), so removing one keeps the count in view. -->
    <Teleport :to="outputTo || 'body'" :disabled="!outputTo" defer>
      <div v-if="songs.length" class="missing__output">
        <h3 v-if="outputTo" class="eyebrow-label panel-title">{{ $t('tools.missing.title') }}</h3>
        <div class="beacon-panel missing__songs">
          <ul class="missing__list">
            <li v-for="song in songs" :key="song.id" class="missing__row">
              <div class="missing__text">
                <span class="text-body-medium missing__title">
                  {{ song.title }}<template v-if="song.artist"> - {{ song.artist }}</template>
                </span>
                <span class="text-body-small text-medium-emphasis missing__path">{{
                  song.path
                }}</span>
                <span class="text-body-small text-medium-emphasis">
                  {{ factsOf(song) }}
                </span>
                <span v-if="heldOf(song)" class="text-body-small text-medium-emphasis">
                  {{ heldOf(song) }}
                </span>
                <span class="text-body-small text-medium-emphasis">
                  {{ since(song) }}
                  <template v-if="song.waiting"> · {{ $t('tools.missing.waiting') }}</template>
                </span>
              </div>
              <v-btn
                icon="mdi-file-replace-outline"
                variant="text"
                size="small"
                :aria-label="$t('tools.missing.successor')"
                :title="$t('tools.missing.successor')"
                :disabled="removing !== null"
                @click="successorOf = song"
              />
              <v-btn
                icon="mdi-delete-outline"
                variant="text"
                size="small"
                :aria-label="$t('tools.missing.remove')"
                :title="song.waiting ? $t('tools.missing.waitingHint') : $t('tools.missing.remove')"
                :disabled="song.waiting || removing !== null"
                :loading="removing === song.id"
                @click="remove(song)"
              />
            </li>
          </ul>
          <v-btn
            v-if="hasMore"
            variant="text"
            size="small"
            :loading="loadingMore"
            :disabled="removing !== null"
            class="missing__more"
            @click="more"
          >
            {{ $t('tools.missing.more') }}
          </v-btn>
        </div>
      </div>
    </Teleport>

    <v-dialog v-model="confirmingAll" max-width="420">
      <v-card>
        <v-card-title>{{ $t('tools.missing.removeAllTitle') }}</v-card-title>
        <v-card-text>
          <p>{{ $t('tools.missing.removeAllText', { n: number(removable) }, removable) }}</p>
          <p v-if="removableHeld" class="missing__kept">
            {{ $t('tools.missing.removeAllHeld', { what: removableHeld }) }}
          </p>
          <p v-if="list?.waiting" class="missing__kept">
            {{ $t('tools.missing.removeAllKept', { n: number(list.waiting) }, list.waiting) }}
          </p>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="confirmingAll = false">{{ $t('common.cancel') }}</v-btn>
          <v-btn color="error" variant="flat" @click="removeAll">
            {{ $t('tools.missing.removeAll') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <MissingSuccessorDialog
      :song="successorOf"
      @close="successorOf = null"
      @taken="taken"
      @gone="gone"
    />
  </section>
</template>

<script lang="ts">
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
import { formatSize } from '@/services/library/songFormat'
import { formatNumber } from '@/services/library/statsFormat'
import MissingSuccessorDialog from './MissingSuccessorDialog.vue'
import { describeHeld } from './held'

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
  components: { MissingSuccessorDialog },
  props: {
    /** Where the songs go; left out, they stay here. */
    outputTo: { type: String, default: null },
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
      confirmingAll: false,
      result: '',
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
      this.result = ''
      this.load()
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
    factsOf(song: MissingSong): string {
      return [song.library, formatSize(song.size)].filter(Boolean).join(' · ')
    },
    heldOf(song: MissingSong): string {
      return describeHeld(song, this.$t)
    },
    /** Only for the filter: without it the list still works. */
    async loadLibraries(): Promise<void> {
      try {
        this.libraries = await listLibraries()
      } catch {
        this.libraries = []
      }
    },
    async load(): Promise<void> {
      const asked = ++this.asked
      try {
        const list = await listMissing(0, this.library)
        if (asked !== this.asked) return
        this.list = list
        this.songs = list.songs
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
      await this.run(song.id, () => removeMissing([song.id]))
    },
    async removeAll(): Promise<void> {
      this.confirmingAll = false
      await this.run(ALL, () => removeAllMissing(this.library))
    },
    async gone(): Promise<void> {
      this.successorOf = null
      await this.load()
    },
    async taken(kept: DuplicateCopy): Promise<void> {
      this.successorOf = null
      this.result = this.$t('tools.missing.successorTaken', {
        title: kept.artist ? `${kept.artist} – ${kept.title}` : kept.title,
      })
      await this.load()
    },
    async run(what: string, call: () => Promise<MissingRemoved>): Promise<void> {
      this.removing = what
      this.result = ''
      try {
        const done = await call()
        this.result = done.waiting
          ? this.$t(
              'tools.missing.removedWaiting',
              { n: this.number(done.removed), waiting: this.number(done.waiting) },
              done.removed,
            )
          : this.$t('tools.missing.removed', { n: this.number(done.removed) }, done.removed)
        await this.load()
      } catch (error) {
        this.result =
          ownLibraryErrorKey(error) === 'busy'
            ? this.$t('tools.missing.busy')
            : this.$t('tools.missing.removeFailed', { error: String(error) })
      } finally {
        this.removing = null
      }
    },
  },
}
</script>

<style scoped>
.missing__intro {
  margin-bottom: 16px;
}

.missing__panel {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.missing__songs {
  display: flex;
  flex-direction: column;
}

/* Under the controls when it was not sent beside them. */
.missing__panel + .missing__output {
  margin-top: 16px;
}

.missing__actions {
  display: flex;
  justify-content: flex-end;
}

.missing__list {
  list-style: none;
  margin: 0;
  padding: 0;
}

.missing__row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 0;
  border-bottom: 1px solid var(--beacon-hairline);
}

.missing__row:last-child {
  border-bottom: none;
}

.missing__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
}

.missing__title,
.missing__path {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.missing__kept {
  margin-top: 8px;
}

.missing__library {
  max-width: 320px;
}

.missing__more {
  align-self: center;
}
</style>
