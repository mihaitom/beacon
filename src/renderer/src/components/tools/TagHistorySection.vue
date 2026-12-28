<template>
  <section class="tag-history">
    <h2 class="section-title">{{ $t('tools.tags.title') }}</h2>
    <p class="text-body-medium text-medium-emphasis tag-history__intro">
      {{ $t('tools.tags.intro', { days: list?.keptDays ?? KEPT_DAYS }) }}
    </p>

    <p v-if="loadError" class="text-body-small text-error">{{ loadError }}</p>
    <p v-else-if="list && !list.total" class="text-body-medium text-medium-emphasis">
      {{ $t('tools.tags.none') }}
    </p>

    <entry-list :entries="changes" :within="inside?.id" @leave="inside = null">
      <template #list="{ current, open }">
        <div class="tag-history__output">
          <template v-for="day in days" :key="day.key">
            <h3 class="eyebrow-label tag-history__day">{{ day.label }}</h3>
            <div class="beacon-panel beacon-panel--flush">
              <tag-history-row
                v-for="change in day.changes"
                :key="change.id"
                :change="change"
                :current="change.id === current"
                :refusal="refusals[change.id]"
                @open="open(change.id)"
                @contextmenu="openMenu($event, change)"
              />
            </div>
          </template>
          <v-btn
            v-if="hasMore"
            variant="text"
            size="small"
            :loading="loadingMore"
            class="tag-history__more"
            @click="more"
          >
            {{ $t('tools.missing.more') }}
          </v-btn>
        </div>
      </template>
      <template #detail="{ entry }">
        <tag-history-batch
          v-if="entry.batch"
          :key="entry.id"
          :change="entry"
          :busy="busy"
          :running="running"
          :refusals="refusals"
          :inside="inside"
          @look="inside = $event"
          @undo="undo"
          @undo-all="undoRun(entry)"
          @menu="openMenu"
        />
        <tag-history-change
          v-else
          :key="`one-${entry.id}`"
          :change="entry"
          :busy="busy.includes(entry.id)"
          :refusal="refusals[entry.id]"
          @undo="undo(entry)"
        />
      </template>
    </entry-list>
    <ask-dialog ref="ask" />
    <library-item-menu ref="menu" />
  </section>
</template>

<script lang="ts">
import AskDialog from '@/components/AskDialog.vue'
import LibraryItemMenu from '@/components/library/LibraryItemMenu.vue'
import { emitter } from '@/emitter'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import { isOutcomeUnknown } from '@/services/connect/patiently'
import {
  describeTagError,
  followTagChange,
  listTagChanges,
  type TagChangeList,
  type TagChangeSummary,
} from '@/services/connect/tagging'
import { albumOfTagChange } from '@/services/library/tagHistoryTelling'
import { useTagBulkStore } from '@/stores/tagBulk'
import { useTaggingStore } from '@/stores/tagging'
import { isCalledOff } from '@/stores/turns'
import EntryList from './EntryList.vue'
import TagHistoryBatch from './TagHistoryBatch.vue'
import TagHistoryChange from './TagHistoryChange.vue'
import TagHistoryRow from './TagHistoryRow.vue'

/** Said until the library has answered with its own figure. */
const KEPT_DAYS = 30
const PAGE = 50
/** The most the library gives at once. */
const MOST = 100

/**
 * The tags changed and files renamed in the last 30 days
 * (docs/plans/tagging.md, A3), newest first: what each change did to which
 * file, and taking it back. An undo is a change like any other, so it can be
 * taken back as well. Many albums tagged at once are one entry.
 */
export default {
  name: 'TagHistorySection',
  components: {
    AskDialog,
    EntryList,
    LibraryItemMenu,
    TagHistoryBatch,
    TagHistoryChange,
    TagHistoryRow,
  },
  data() {
    return {
      KEPT_DAYS,
      list: null as TagChangeList | null,
      changes: [] as TagChangeSummary[],
      loadError: '',
      loadingMore: false,
      /** The changes being undone, by id. */
      busy: [] as string[],
      /** Why changes could not be taken back, by id. */
      refusals: {} as Record<string, string>,
      /** The album looked at, of many changed at once. */
      inside: null as TagChangeSummary | null,
      // Follows a change found running that nobody here started.
      following: null as AbortController | null,
    }
  },
  computed: {
    hasMore(): boolean {
      return !!this.list && this.changes.length < this.list.total
    },
    /** The changes under the day they were made on. */
    days(): { key: string; label: string; changes: TagChangeSummary[] }[] {
      const days: { key: string; label: string; changes: TagChangeSummary[] }[] = []
      for (const change of this.changes) {
        const made = new Date(change.createdAt * 1000)
        const key = made.toDateString()
        if (days.at(-1)?.key !== key) {
          const label = made.toLocaleDateString(this.$i18n.locale, { dateStyle: 'long' })
          days.push({ key, label, changes: [] })
        }
        days.at(-1)!.changes.push(change)
      }
      return days
    },
    running(): boolean {
      return !!useTaggingStore().running || this.changes.some(({ state }) => state === 'running')
    },
  },
  mounted() {
    void this.load()
    emitter.on('tagsChanged', this.load)
  },
  beforeUnmount() {
    emitter.off('tagsChanged', this.load)
    this.following?.abort()
  },
  methods: {
    openMenu(event: MouseEvent, change: TagChangeSummary): void {
      const album = albumOfTagChange(change)
      if (!album) return
      event.preventDefault()
      void (this.$refs.menu as InstanceType<typeof LibraryItemMenu>).openAlbum(event, album)
    },
    async load(): Promise<void> {
      try {
        const list = await listTagChanges({
          limit: Math.min(Math.max(this.changes.length, PAGE), MOST),
        })
        this.list = list
        this.changes = list.changes
        this.loadError = ''
        this.follow()
      } catch (error) {
        this.loadError = describeTagError(error, this.$t)
      }
    },
    /** One still being written, from before a reload or another window. The
     * tagBulk store follows those of a run. */
    follow(): void {
      const change = this.changes.find(({ state, batch }) => state === 'running' && !batch)
      if (!change || this.following || useTaggingStore().changes.some(({ id }) => id === change.id))
        return
      const following = (this.following = new AbortController())
      followTagChange(change.id, { signal: following.signal })
        .then((ended) => {
          this.following = null
          if (ended) useTaggingStore().refresh({})
        })
        .catch((error) => {
          this.following = null
          console.error('[tagging] lost track of a change:', error)
        })
    },
    async more(): Promise<void> {
      this.loadingMore = true
      try {
        const page = await listTagChanges({ offset: this.changes.length, limit: PAGE })
        this.list = page
        const known = new Set(this.changes.map(({ id }) => id))
        this.changes = [...this.changes, ...page.changes.filter(({ id }) => !known.has(id))]
      } catch (error) {
        this.loadError = describeTagError(error, this.$t)
      } finally {
        this.loadingMore = false
      }
    },
    async undo(change: TagChangeSummary, confirmed = false): Promise<void> {
      // The keyboard still reaches a button that is loading.
      if (!confirmed && this.busy.includes(change.id)) return
      this.busy = [...this.busy, change.id]
      delete this.refusals[change.id]
      try {
        await useTaggingStore().undo(change, { confirmed })
      } catch (error) {
        if (isCalledOff(error)) return
        if (!confirmed && ownLibraryErrorKey(error) === 'confirm') {
          const ask = this.$refs.ask as InstanceType<typeof AskDialog>
          const yes = await ask.ask({
            title: this.$t('tagging.undoRegroupsTitle'),
            lines: [this.$t('tagging.undoRegroups')],
            confirm: this.$t('tagging.undoAnyway'),
            cancel: this.$t('common.cancel'),
          })
          if (yes) await this.undo(change, true)
          return
        }
        this.refusals[change.id] = isOutcomeUnknown(error)
          ? this.$t('tagging.noAnswer')
          : describeTagError(error, this.$t)
        // It was taken back meanwhile, or is not kept any more.
        await this.load()
      } finally {
        this.busy = this.busy.filter((id) => id !== change.id)
      }
    },
    /** All albums of a run, which the library still has. */
    async undoRun(change: TagChangeSummary): Promise<void> {
      const n = useTagBulkStore().run?.undoable ?? 0
      const agreed = await (this.$refs.ask as InstanceType<typeof AskDialog>).ask({
        title: this.$t('tagging.bulk.undo.title', { n: this.$n(n) }, n),
        lines: [this.$t('tagging.bulk.undo.text')],
        confirm: this.$t('common.undo'),
        cancel: this.$t('common.cancel'),
      })
      if (!agreed) return
      this.busy = [...this.busy, change.id]
      delete this.refusals[change.id]
      try {
        await useTagBulkStore().undo()
      } catch (error) {
        this.refusals[change.id] = describeTagError(error, this.$t)
      } finally {
        this.busy = this.busy.filter((id) => id !== change.id)
      }
    },
  },
}
</script>

<style scoped>
.tag-history__intro {
  margin-bottom: 16px;
}

.tag-history__output {
  display: flex;
  flex-direction: column;
}

.tag-history__day {
  margin-bottom: 8px;
}

.tag-history__day:not(:first-child) {
  margin-top: 20px;
}

.tag-history__more {
  align-self: center;
}
</style>
