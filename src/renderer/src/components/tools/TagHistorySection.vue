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
    <p v-if="failure" class="text-body-small text-error" role="alert">{{ failure }}</p>

    <div v-if="changes.length" class="tag-history__output">
      <template v-for="day in days" :key="day.key">
        <h3 class="eyebrow-label tag-history__day">{{ day.label }}</h3>
        <ul class="beacon-panel beacon-panel--flush tag-history__list">
          <li
            v-for="change in day.changes"
            :key="change.id"
            class="tag-history__change"
            @contextmenu="openMenu($event, change)"
          >
            <div class="tag-history__row">
              <button
                type="button"
                class="tag-history__toggle"
                :aria-expanded="opened === change.id"
                @click="toggle(change)"
              >
                <cover-art
                  v-if="change.coverArt"
                  :cover-art-id="change.coverArt"
                  :size="42"
                  class="tag-history__cover"
                />
                <span v-else class="tag-history__icon">
                  <v-icon
                    :icon="change.what === 'paths' ? 'mdi-folder-edit-outline' : 'mdi-tag-outline'"
                    size="20"
                  />
                </span>
                <span class="tag-history__text">
                  <span class="text-body-medium tag-history__name">{{ change.name }}</span>
                  <span class="text-body-small text-medium-emphasis">{{ lineOf(change) }}</span>
                </span>
              </button>
              <v-btn
                v-if="change.undoable && !change.undone"
                variant="text"
                rounded="pill"
                size="small"
                :prepend-icon="change.kind === 'undo' ? 'mdi-redo-variant' : 'mdi-undo-variant'"
                :loading="busy === change.id"
                :disabled="busy !== '' || running"
                @click="undo(change)"
              >
                {{ $t(change.kind === 'undo' ? 'tools.tags.redo' : 'common.undo') }}
              </v-btn>
            </div>

            <div v-if="opened === change.id" class="tag-history__files">
              <p v-if="detailError" class="text-body-small text-error">{{ detailError }}</p>
              <p v-else-if="!detail" class="text-body-small text-medium-emphasis">
                {{ $t('common.loading') }}
              </p>
              <template v-else>
                <p v-if="detail.error" class="text-body-small text-error">
                  {{ failureOf(detail) }}
                </p>
                <path-list
                  v-if="detail.what === 'paths' && detail.listed"
                  :total="detail.listed"
                  :load="pathsOf(detail.id)"
                  :label="detail.name"
                />
                <div v-for="file in files" :key="file.path" class="tag-history__file">
                  <span class="text-body-medium">{{ file.title || fileName(file.path) }}</span>
                  <span class="text-body-small text-medium-emphasis tag-history__path">
                    {{ file.path }}
                  </span>
                  <tag-change-rows
                    v-if="file.fields.length || file.cover"
                    :changes="file.fields"
                    :cover="file.cover"
                  />
                  <p v-if="file.skipped.length" class="text-body-small text-warning">
                    {{ skippedOf(file) }}
                  </p>
                </div>
                <v-btn
                  v-if="detail.what !== 'paths' && files.length < detail.listed"
                  variant="text"
                  size="small"
                  class="tag-history__more"
                  :loading="loadingFiles"
                  @click="moreFiles"
                >
                  {{ $t('tools.missing.more') }}
                </v-btn>
              </template>
            </div>
          </li>
        </ul>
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
    <ask-dialog ref="ask" />
    <library-item-menu ref="menu" />
  </section>
</template>

<script lang="ts">
import AskDialog from '@/components/AskDialog.vue'
import CoverArt from '@/components/library/CoverArt.vue'
import LibraryItemMenu from '@/components/library/LibraryItemMenu.vue'
import PathList, { type PathRow } from '@/components/tagging/PathList.vue'
import TagChangeRows from '@/components/tagging/TagChangeRows.vue'
import { emitter } from '@/emitter'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  describeTagError,
  describeTagRefusal,
  followTagChange,
  getTagChange,
  getTagChangeFiles,
  listTagChanges,
  tagFieldLabel,
  type TagChange,
  type TagChangedFile,
  type TagChangeList,
  type TagChangeSummary,
} from '@/services/connect/tagging'
import { fileName } from '@/services/library/tagEditing'
import { useTaggingStore } from '@/stores/tagging'

/** Said until the library has answered with its own figure. */
const KEPT_DAYS = 30
const PAGE = 50
/** Files drawn at a time: an album of 200 songs with twenty new values
 * each is a page of its own. */
const FILES_PAGE = 25

/**
 * The tags changed and files renamed in the last 30 days
 * (docs/plans/tagging.md, A3), newest first: what each change did to which
 * file, and taking it back. An undo is a
 * change like any other, so it can be taken back as well.
 */
export default {
  name: 'TagHistorySection',
  components: { AskDialog, CoverArt, LibraryItemMenu, PathList, TagChangeRows },
  data() {
    return {
      KEPT_DAYS,
      list: null as TagChangeList | null,
      changes: [] as TagChangeSummary[],
      loadError: '',
      loadingMore: false,
      /** The change open in the list, by id. */
      opened: '',
      // Which opening an answer is for: the same one can be opened again.
      opening: 0,
      detail: null as TagChange | null,
      detailError: '',
      /** Files of the change open, as far as asked for. */
      files: [] as TagChangedFile[],
      loadingFiles: false,
      busy: '',
      failure: '',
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
    this.opening += 1
    this.following?.abort()
  },
  methods: {
    /** The cover names the album as it is now: al-<id>, or al-<id>_<version>. */
    openMenu(event: MouseEvent, { coverArt }: TagChangeSummary): void {
      const album = coverArt?.match(/^al-([^_]+)/)?.[1]
      if (!album) return
      event.preventDefault()
      void (this.$refs.menu as InstanceType<typeof LibraryItemMenu>).openAlbum(event, album)
    },
    fileName,
    lineOf(change: TagChangeSummary): string {
      const when = new Date(change.createdAt * 1000).toLocaleTimeString(this.$i18n.locale, {
        timeStyle: 'short',
      })
      const files = change.what === 'paths' ? 'tools.tags.renamed' : 'tools.tags.files'
      const parts = [when, this.$t(files, { n: this.$n(change.total) }, change.total)]
      if (change.kind === 'undo') parts.push(this.$t('tools.tags.wasUndo'))
      if (change.state !== 'done') parts.push(this.$t(`tools.tags.state.${change.state}`))
      if (change.undone) parts.push(this.$t('tools.tags.undone'))
      return parts.join(' · ')
    },
    failureOf(change: TagChange): string {
      return describeTagRefusal(change.error ?? '', change.detail ?? '', this.$t)
    },
    skippedOf(file: TagChangedFile): string {
      if (this.detail?.what === 'paths') {
        const [why = ''] = file.skipped
        if (why === 'song') return this.$t('tools.tags.skippedPath')
        if (why === 'beside') return this.$t('tools.tags.skippedBeside')
        return describeTagRefusal(why, '', this.$t)
      }
      if (file.skipped.includes('song')) return this.$t('tools.tags.skippedSong')
      const names = file.skipped.map((name) => tagFieldLabel(name, this.$t))
      return this.$t('tools.tags.skipped', { fields: names.join(', ') })
    },
    async load(): Promise<void> {
      try {
        const list = await listTagChanges({ limit: PAGE })
        this.list = list
        this.changes = list.changes
        this.loadError = ''
        this.follow()
      } catch (error) {
        this.loadError = describeTagError(error, this.$t)
      }
    },
    /** One still being written, from before a reload or another window. */
    follow(): void {
      const change = this.changes.find(({ state }) => state === 'running')
      if (!change || this.following || useTaggingStore().running?.id === change.id) return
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
    async toggle(change: TagChangeSummary): Promise<void> {
      this.detail = null
      this.detailError = ''
      this.files = []
      this.loadingFiles = false
      const opening = ++this.opening
      this.opened = this.opened === change.id ? '' : change.id
      if (!this.opened) return
      try {
        const detail = await getTagChange(change.id)
        if (opening !== this.opening) return
        this.detail = detail
        // Moved files have a list of their own, which fetches them.
        if (detail.what !== 'paths' && detail.listed) await this.moreFiles()
      } catch (error) {
        if (opening === this.opening) this.detailError = describeTagError(error, this.$t)
      }
    },
    async moreFiles(): Promise<void> {
      const { opened: id, opening } = this
      this.loadingFiles = true
      try {
        const files = await getTagChangeFiles(id, this.files.length, FILES_PAGE)
        if (opening === this.opening) this.files.push(...files)
      } catch (error) {
        if (opening === this.opening) this.detailError = describeTagError(error, this.$t)
      } finally {
        if (opening === this.opening) this.loadingFiles = false
      }
    },
    pathsOf(id: string) {
      return async (offset: number, limit: number): Promise<PathRow[]> =>
        (await getTagChangeFiles(id, offset, limit)).map((file) => ({
          from: file.path,
          to: file.toPath,
          note: file.skipped.length ? this.skippedOf(file) : '',
        }))
    },
    async undo(change: TagChangeSummary, confirmed = false): Promise<void> {
      this.busy = change.id
      this.failure = ''
      try {
        await useTaggingStore().undo(change, { confirmed })
      } catch (error) {
        if (!confirmed && ownLibraryErrorKey(error) === 'confirm') {
          const ask = this.$refs.ask as InstanceType<typeof AskDialog>
          const yes = await ask.ask({
            title: this.$t('tagging.undoRegroupsTitle'),
            lines: [this.$t('tagging.undoRegroups'), this.$t('tagging.undoKeepsMarks')],
            confirm: this.$t('tagging.undoAnyway'),
            cancel: this.$t('common.cancel'),
          })
          if (yes) await this.undo(change, true)
          return
        }
        this.failure = describeTagError(error, this.$t)
        // It was taken back meanwhile, or is not kept any more.
        await this.load()
      } finally {
        this.busy = ''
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

.tag-history__list {
  list-style: none;
  margin: 0;
}

.tag-history__change + .tag-history__change {
  border-top: 1px solid var(--beacon-hairline);
}

.tag-history__row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding-right: 14px;
}

.tag-history__toggle {
  appearance: none;
  display: flex;
  flex: 1;
  align-items: center;
  gap: 12px;
  min-width: 0;
  padding: 10px 14px;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.tag-history__toggle:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.tag-history__cover {
  flex: none;
}

.tag-history__day {
  margin-bottom: 8px;
}

.tag-history__day:not(:first-child) {
  margin-top: 20px;
}

.tag-history__icon {
  display: grid;
  flex: none;
  place-items: center;
  width: 42px;
  height: 42px;
  border-radius: 6px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgb(var(--v-theme-primary));
}

.tag-history__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.tag-history__name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag-history__files {
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 4px 16px 16px;
}

.tag-history__file {
  display: flex;
  flex-direction: column;
}

.tag-history__path {
  margin-bottom: 6px;
  overflow-wrap: anywhere;
}

.tag-history__more {
  align-self: center;
}
</style>
