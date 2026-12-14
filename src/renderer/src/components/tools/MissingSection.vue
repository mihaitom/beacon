<template>
  <section class="missing">
    <h2 class="section-title">{{ $t('tools.missing.title') }}</h2>
    <p class="text-body-medium text-medium-emphasis missing__intro">
      {{ $t('tools.missing.intro') }}
    </p>

    <div class="beacon-panel missing__panel">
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
                  {{ since(song) }}
                  <template v-if="song.waiting"> · {{ $t('tools.missing.waiting') }}</template>
                </span>
              </div>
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
  </section>
</template>

<script lang="ts">
import {
  listMissing,
  ownLibraryErrorKey,
  removeAllMissing,
  removeMissing,
  type MissingList,
  type MissingRemoved,
  type MissingSong,
} from '@/services/connect/ownLibrary'
import { formatNumber } from '@/services/library/statsFormat'

/** Marks the "remove all" in flight, where a song id marks one. */
const ALL = '*'

/**
 * Songs whose files a scan no longer found (docs/plans/own-library.md,
 * phase 5). They keep their favourites, plays and places in case the file
 * comes back; here an administrator forgets them for good, one at a time
 * or all at once. Never by itself: an unmounted drive looks like an
 * emptied folder.
 */
export default {
  name: 'MissingSection',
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
  },
  mounted() {
    this.load()
  },
  watch: {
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
      return this.$t('tools.missing.since', { when, library: song.library })
    },
    async load(): Promise<void> {
      try {
        this.list = await listMissing()
        this.songs = this.list.songs
        this.loadError = ''
      } catch (error) {
        this.loadError = this.$t('tools.missing.loadFailed', { error: String(error) })
      }
    },
    async more(): Promise<void> {
      // A page read past a removal would be offset by it.
      if (this.removing !== null) return
      this.loadingMore = true
      try {
        const page = await listMissing(this.songs.length)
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
      await this.run(ALL, removeAllMissing)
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

.missing__more {
  align-self: center;
}
</style>
