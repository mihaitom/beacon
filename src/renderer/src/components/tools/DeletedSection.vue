<template>
  <section class="deleted">
    <h2 class="section-title">{{ $t('tools.deleted.title') }}</h2>
    <p class="text-body-medium text-medium-emphasis deleted__intro">
      {{ $t('tools.deleted.intro') }}
    </p>

    <div class="beacon-panel deleted__panel">
      <p v-if="loadError" class="text-body-small text-error">{{ loadError }}</p>
      <p v-else-if="list" class="text-body-medium">
        {{
          list.total
            ? $t('tools.deleted.count', { n: number(list.total) }, list.total)
            : $t('tools.deleted.none')
        }}
      </p>
      <p v-if="result" class="text-body-small text-medium-emphasis">{{ result }}</p>
      <div class="deleted__actions">
        <v-btn
          variant="text"
          rounded="pill"
          prepend-icon="mdi-delete-sweep-outline"
          :disabled="busy !== null"
          :loading="busy === EMPTY"
          @click="confirming = true"
        >
          {{ $t('tools.deleted.empty') }}
        </v-btn>
      </div>
    </div>

    <!-- The songs: beside the controls when the page has room
       - (ToolsView.vue), as in MissingSection.vue. -->
    <Teleport :to="outputTo || 'body'" :disabled="!outputTo" defer>
      <div v-if="songs.length" class="deleted__output">
        <h3 v-if="outputTo" class="eyebrow-label panel-title">{{ $t('tools.deleted.title') }}</h3>
        <div class="beacon-panel deleted__songs">
          <ul class="deleted__list">
            <li v-for="song in songs" :key="song.id" class="deleted__row">
              <div class="deleted__text">
                <span class="text-body-medium deleted__ellipsis">
                  {{ song.title }}<template v-if="song.artist"> - {{ song.artist }}</template>
                </span>
                <span class="text-body-small text-medium-emphasis deleted__ellipsis">{{
                  song.path
                }}</span>
                <span v-if="heldOf(song)" class="text-body-small text-medium-emphasis">
                  {{ heldOf(song) }}
                </span>
                <span class="text-body-small text-medium-emphasis">{{ datesOf(song) }}</span>
                <span v-if="song.fileGone" class="text-body-small text-medium-emphasis">
                  {{ $t('tools.deleted.fileGone') }}
                </span>
              </div>
              <v-btn
                icon="mdi-restore"
                variant="text"
                size="small"
                :aria-label="$t('tools.deleted.restore')"
                :title="song.fileGone ? $t('tools.deleted.fileGone') : $t('tools.deleted.restore')"
                :disabled="song.fileGone || busy !== null"
                :loading="busy === song.id"
                @click="restore(song)"
              />
            </li>
          </ul>
          <v-btn
            v-if="hasMore"
            variant="text"
            size="small"
            :loading="loadingMore"
            :disabled="busy !== null"
            class="deleted__more"
            @click="more"
          >
            {{ $t('tools.missing.more') }}
          </v-btn>
        </div>
      </div>
    </Teleport>

    <v-dialog v-model="confirming" max-width="420">
      <v-card>
        <v-card-title>{{ $t('tools.deleted.emptyTitle') }}</v-card-title>
        <v-card-text>{{ $t('tools.deleted.emptyText') }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="confirming = false">{{ $t('common.cancel') }}</v-btn>
          <v-btn color="error" variant="flat" @click="emptyNow">
            {{ $t('tools.deleted.empty') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </section>
</template>

<script lang="ts">
import {
  emptyTrash,
  listDeleted,
  ownLibraryErrorKey,
  restoreDeleted,
  type DeletedList,
  type DeletedSong,
} from '@/services/connect/ownLibrary'
import { formatNumber } from '@/services/library/statsFormat'
import { emitter } from '@/emitter'
import { describeHeld } from './held'

/** Marks emptying the trash in flight, where a song id marks a restore. */
const EMPTY = '*'

/** Refusals of a restore the section words itself. */
const REFUSALS = [
  'busy',
  'occupied',
  'trash_gone',
  'read_only',
  'move_failed',
  'not_found',
] as const

/**
 * Songs deleted from the library (docs/plans/own-library.md, "Deleting
 * songs"): their files wait in the library's .beacon-deleted folder for
 * 30 days, and until then a song comes back with everything that hung on
 * it. Emptying now deletes every file waiting, the duplicates moved aside
 * included.
 */
export default {
  name: 'DeletedSection',
  props: {
    /** Where the songs go; left out, they stay here. */
    outputTo: { type: String, default: null },
  },
  emits: ['count'],
  data() {
    return {
      list: null as DeletedList | null,
      songs: [] as DeletedSong[],
      loadError: '',
      loadingMore: false,
      busy: null as string | null,
      confirming: false,
      result: '',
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
    datesOf(song: DeletedSong): string {
      return this.$t('tools.deleted.dates', {
        deleted: this.date(song.deletedAt),
        goes: this.date(song.goesAt),
      })
    },
    heldOf(song: DeletedSong): string {
      return describeHeld(song, this.$t)
    },
    async load(): Promise<void> {
      try {
        const list = await listDeleted()
        this.list = list
        this.songs = list.songs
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
      this.result = ''
      try {
        await restoreDeleted(song.id)
        this.result = this.$t('tools.deleted.restored', { title: song.title })
        await this.load()
      } catch (error) {
        const key = ownLibraryErrorKey(error)
        this.result = (REFUSALS as readonly (string | null)[]).includes(key)
          ? this.$t(`tools.deleted.refused.${key}`)
          : this.$t('tools.deleted.failed', { error: String(error) })
        if (key === 'not_found' || key === 'trash_gone') await this.load()
      } finally {
        this.busy = null
      }
    },
    async emptyNow(): Promise<void> {
      this.confirming = false
      this.busy = EMPTY
      this.result = ''
      try {
        const done = await emptyTrash()
        this.result = done.waiting
          ? this.$t(
              'tools.deleted.emptiedWaiting',
              { n: this.number(done.files), waiting: this.number(done.waiting) },
              done.files,
            )
          : this.$t('tools.deleted.emptied', { n: this.number(done.files) }, done.files)
        if (done.outOfReach) {
          this.result += ` ${this.$t('tools.deleted.keptOutOfReach', { n: this.number(done.outOfReach) }, done.outOfReach)}`
        }
        await this.load()
      } catch (error) {
        this.result =
          ownLibraryErrorKey(error) === 'busy'
            ? this.$t('tools.deleted.refused.busy')
            : this.$t('tools.deleted.failed', { error: String(error) })
      } finally {
        this.busy = null
      }
    },
  },
}
</script>

<style scoped>
.deleted__intro {
  margin-bottom: 16px;
}

.deleted__panel {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.deleted__songs {
  display: flex;
  flex-direction: column;
}

/* Under the controls when it was not sent beside them. */
.deleted__panel + .deleted__output {
  margin-top: 16px;
}

.deleted__actions {
  display: flex;
  justify-content: flex-end;
}

.deleted__list {
  list-style: none;
  margin: 0;
  padding: 0;
}

.deleted__row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 0;
  border-bottom: 1px solid var(--beacon-hairline);
}

.deleted__row:last-child {
  border-bottom: none;
}

.deleted__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
}

.deleted__ellipsis {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.deleted__more {
  align-self: center;
}
</style>
