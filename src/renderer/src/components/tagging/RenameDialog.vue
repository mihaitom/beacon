<template>
  <v-dialog :model-value="open" max-width="1100" scrollable @update:model-value="close">
    <v-card v-if="request" class="beacon-dialog">
      <v-card-title class="rename-dialog__title">
        {{ $t('tagging.rename.title', { name: request.name }) }}
      </v-card-title>
      <v-card-text ref="body" class="rename-dialog">
        <div v-if="loading" class="rename-dialog__checking" role="status">
          <v-progress-linear indeterminate color="primary" height="6" rounded />
          <p class="text-body-medium">{{ $t('tagging.rename.checking') }}</p>
        </div>
        <tag-save-progress v-else-if="saving || waits" :turn="turn" />
        <template v-else>
          <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
          <v-btn
            v-if="stale"
            variant="tonal"
            rounded="pill"
            class="rename-dialog__again"
            @click="read"
          >
            {{ $t('tagging.rename.checkAgain') }}
          </v-btn>
          <template v-if="plan && !stale">
            <template v-if="listed">
              <v-btn
                ref="back"
                variant="text"
                prepend-icon="mdi-arrow-left"
                class="rename-dialog__back"
                @click="overview"
              >
                {{ $t('tagging.rename.overview') }}
              </v-btn>
              <h3 class="eyebrow-label panel-title">{{ listed.label }}</h3>
              <p v-if="listed.about" class="text-body-medium rename-dialog__about">
                {{ listed.about }}
              </p>
              <p
                v-if="listed.name === 'album' && plan.editions"
                class="text-body-medium rename-dialog__about"
              >
                {{ $t('tagging.rename.editionsHint') }}
                <router-link
                  :to="{ name: 'sort-artists', query: { group: 'doubles' } }"
                  class="rename-dialog__link"
                  @click="close"
                  >{{ $t('tools.sort.artists.title') }}</router-link
                >
              </p>
              <path-list
                :key="listed.name"
                :heads="listed.heads"
                :total="listed.total"
                :load="listed.load"
                :label="listed.label"
              />
            </template>
            <template v-else>
              <p v-if="!plan.moveCount" class="text-body-medium">
                {{ $t('tagging.rename.none') }}
              </p>
              <ul v-if="facts.length" class="beacon-panel rename-dialog__facts">
                <li
                  v-for="fact in facts"
                  :key="fact.key"
                  class="rename-dialog__figure"
                  :class="{ 'rename-dialog__figure--staying': fact.key === 'staying' }"
                >
                  <span class="rename-dialog__number">{{ $n(fact.count) }}</span>
                  <span class="text-body-medium text-medium-emphasis">{{ fact.words }}</span>
                </li>
              </ul>

              <p
                v-if="request.pattern && plan.moveCount"
                class="text-body-small text-medium-emphasis"
              >
                {{ $t('tagging.rename.pattern', { pattern: request.pattern }) }}
                <router-link
                  :to="{ name: 'settings', params: { tab: 'tags' } }"
                  class="rename-dialog__link"
                  @click="close"
                  >{{ $t('tools.rename.change') }}</router-link
                >
              </p>

              <template v-if="plan.moves.length">
                <h3 v-if="long" class="eyebrow-label panel-title">
                  {{ $t('tagging.rename.examples') }}
                </h3>
                <path-trees :plan="plan" />
                <v-btn
                  v-if="long"
                  variant="tonal"
                  rounded="pill"
                  prepend-icon="mdi-format-list-bulleted"
                  class="rename-dialog__more"
                  data-list="moves"
                  @click="listMoves"
                >
                  {{ $t('tagging.rename.showAll', { n: $n(plan.moveCount) }) }}
                </v-btn>
              </template>

              <p v-if="plan.numbered" class="text-body-small text-medium-emphasis">
                {{ $t('tagging.rename.numbered', { n: $n(plan.numbered) }, plan.numbered) }}
                {{ $t('tagging.rename.duplicateHint') }}
              </p>

              <template v-if="plan.stayCount">
                <h3 class="eyebrow-label panel-title">{{ $t('tagging.rename.stays') }}</h3>
                <p v-if="anyTaken && !plan.numbered" class="text-body-small text-medium-emphasis">
                  {{ $t('tagging.rename.duplicateHint') }}
                </p>
                <p v-if="plan.editions" class="text-body-small text-medium-emphasis">
                  {{ $t('tagging.rename.editionsHint') }}
                  <router-link
                    :to="{ name: 'sort-artists', query: { group: 'doubles' } }"
                    class="rename-dialog__link"
                    @click="close"
                    >{{ $t('tools.sort.artists.title') }}</router-link
                  >
                </p>
                <ul class="beacon-panel beacon-panel--flush rename-dialog__list">
                  <template v-if="plan.stays.length">
                    <li v-for="file in plan.stays" :key="file.path" class="rename-dialog__move">
                      <span class="text-body-medium">{{ file.path }}</span>
                      <span class="text-body-small text-medium-emphasis">{{ whyOf(file) }}</span>
                    </li>
                  </template>
                  <template v-else>
                    <li v-for="one in plan.reasons" :key="one.reason" class="rename-dialog__fact">
                      <span class="rename-dialog__count text-body-large">{{ $n(one.count) }}</span>
                      <span class="text-body-medium rename-dialog__reason">
                        {{ $t(`tagging.rename.reason.${one.reason}`) }}
                      </span>
                      <v-btn
                        variant="text"
                        size="small"
                        :data-list="one.reason"
                        :aria-label="`${$t('tagging.rename.show')}: ${$t(`tagging.rename.reason.${one.reason}`)}`"
                        @click="listStays(one)"
                      >
                        {{ $t('tagging.rename.show') }}
                      </v-btn>
                    </li>
                  </template>
                </ul>
              </template>
              <p v-if="long" class="text-body-small text-medium-emphasis">
                {{ $t('tagging.rename.safe') }}
              </p>
            </template>
          </template>
        </template>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :loading="cancelling" @click="close">
          {{ $t(saving || waits || !plan?.moveCount ? 'common.close' : 'common.cancel') }}
        </v-btn>
        <v-btn
          v-if="!saving && !waits && plan?.moveCount && !stale"
          variant="text"
          color="primary"
          :loading="starting"
          @click="rename"
        >
          {{ $t('tagging.rename.confirm', { n: $n(plan.moveCount) }, plan.moveCount) }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import type { VBtn, VCardText } from 'vuetify/components'
import { waitingFor } from '@/components/waitingWords'
import { emitter } from '@/emitter'
import {
  plannedMoves,
  plannedStays,
  previewRename,
  type PathStays,
  type RenamePlan,
  type StaysReason,
} from '@/services/connect/filePaths'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import { isOutcomeUnknown } from '@/services/connect/patiently'
import { describeTagError } from '@/services/connect/tagging'
import { useTaggingStore } from '@/stores/tagging'
import { isCalledOff, newTurn } from '@/stores/turns'
import type { AppEvents } from '@/types/events'
import PathList, { type PathRow } from './PathList.vue'
import PathTrees from './PathTrees.vue'
import TagSaveProgress from './TagSaveProgress.vue'

interface Listed {
  name: StaysReason | 'moves'
  total: number
  label: string
  load: (offset: number, limit: number) => Promise<PathRow[]>
  /** Why these files stay, once for all of them. */
  about?: string
  heads?: { from: string; wanted: string }
}

function fresh() {
  return {
    plan: null as RenamePlan | null,
    loading: false,
    failure: '',
    /** The files are not as they were: the plan has to be made again. */
    stale: false,
    starting: false,
    saving: false,
    /** The library was asked to stop, and has not answered yet. */
    cancelling: false,
    /** The full list open in place of the overview. */
    listed: null as Listed | null,
  }
}

/**
 * Moves files to where their library's pattern puts them, after showing
 * every old and new path (docs/plans/tagging.md, B). Mounted once in
 * App.vue, opened by the `renameFiles` event.
 */
export default {
  name: 'RenameDialog',
  components: { PathList, PathTrees, TagSaveProgress },
  data() {
    return {
      open: false,
      request: null as AppEvents['renameFiles'] | null,
      // Which opening an answer is for.
      opening: 0,
      asking: null as AbortController | null,
      // The renaming under way, see newTurn().
      turn: 0,
      ...fresh(),
    }
  },
  computed: {
    /** What the renaming waits for before it can begin, '' when it does not. */
    waits(): string {
      return this.starting ? waitingFor(this.turn, this) : ''
    },
    /** Too many to list right away: the moves shown are examples. */
    long(): boolean {
      return !!this.plan && this.plan.moves.length < this.plan.moveCount
    },
    anyTaken(): boolean {
      return this.plan?.reasons.some(({ reason }) => reason === 'taken') ?? false
    },
    /** What will happen, in numbers. */
    facts(): { key: string; count: number; words: string }[] {
      const { songs, renamed, folders, right, moveCount, stayCount } = this.plan!
      const fact = (key: string, count: number, named = {}) => ({
        key,
        count,
        words: this.$t(`tagging.rename.${key}`, named, count),
      })
      return [
        fact('moving', songs - renamed, {
          folders: this.$t('tagging.rename.folders', { n: this.$n(folders) }, folders),
        }),
        fact('renaming', renamed),
        fact(songs ? 'beside' : 'left', moveCount - songs),
        fact('staying', stayCount),
        fact('right', right),
      ].filter(({ count }) => count > 0)
    },
  },
  mounted() {
    emitter.on('renameFiles', this.show)
  },
  beforeUnmount() {
    emitter.off('renameFiles', this.show)
  },
  methods: {
    show(request: AppEvents['renameFiles']): void {
      this.request = request
      this.open = true
      void this.read()
    },
    async read(): Promise<void> {
      const opening = ++this.opening
      Object.assign(this, fresh(), { loading: true })
      this.asking?.abort()
      const asking = (this.asking = new AbortController())
      const { library, albums } = this.request!
      try {
        const plan = await previewRename({ library, albums }, asking.signal)
        if (opening === this.opening) this.plan = plan
      } catch (error) {
        if (opening === this.opening) this.failure = describeTagError(error, this.$t)
      } finally {
        if (opening === this.opening) this.loading = false
      }
    },
    listMoves(): void {
      const { list, moveCount } = this.plan!
      this.openList({
        name: 'moves',
        total: moveCount,
        label: this.$t('tagging.rename.showAll', { n: this.$n(moveCount) }),
        load: (offset, limit) => plannedMoves(list, offset, limit),
      })
    },
    listStays({ reason, count }: RenamePlan['reasons'][number]): void {
      const { list } = this.plan!
      const lacks = reason === 'missing'
      const wanted = lacks || reason === 'album' || reason === 'taken'
      this.openList({
        name: reason,
        total: count,
        label: this.$t(`tagging.rename.reason.${reason}`),
        about: this.$t(`tagging.rename.${wanted ? 'about' : 'why'}.${reason}`),
        heads: wanted
          ? {
              from: this.$t('tagging.rename.heads.now'),
              wanted: this.$t(`tagging.rename.heads.${lacks ? 'lacks' : 'wanted'}`),
            }
          : undefined,
        load: async (offset, limit) =>
          (await plannedStays(list, reason, offset, limit)).map(({ path, detail }) => ({
            from: path,
            wanted: lacks ? this.$t(`settings.paths.names.${detail}`) : detail,
          })),
      })
    },
    /** Opens a full list. The button pressed goes away with the overview,
     * so the focus moves along, and back again after. */
    openList(listed: Listed): void {
      const { opening } = this
      const load: Listed['load'] = async (offset, limit) => {
        try {
          return await listed.load(offset, limit)
        } catch (error) {
          // The library does not keep this plan any more.
          if (opening === this.opening && ownLibraryErrorKey(error) === 'changed') {
            this.failure = this.$t('tagging.rename.notKept')
            this.stale = true
          }
          throw error
        }
      }
      this.listed = { ...listed, load }
      this.$nextTick(() => (this.$refs.back as VBtn | undefined)?.$el.focus())
    },
    overview(): void {
      const name = this.listed?.name
      this.listed = null
      this.$nextTick(() => {
        const body = (this.$refs.body as VCardText | undefined)?.$el as HTMLElement | undefined
        body?.querySelector<HTMLElement>(`[data-list="${name}"]`)?.focus()
      })
    },
    whyOf(file: PathStays): string {
      if (file.reason === 'missing') {
        const about = this.$t(`settings.paths.names.${file.detail}`)
        return this.$t('tagging.rename.why.missing', { about })
      }
      return this.$t(`tagging.rename.why.${file.reason}`, { path: file.detail })
    },
    /** One still being checked is stopped, and the dialog stays until that
     * is certain: it can be too late. Files already moving go on, with a
     * notice at the end. A second try closes it whatever comes. */
    close(): void {
      // One that waits for its turn goes on: WaitingNotice.vue has it.
      const waits = !!this.waits
      if (this.starting && !this.saving && !this.cancelling && !waits) {
        this.cancelling = true
        this.asking?.abort()
        return
      }
      this.opening += 1
      if (!waits) this.asking?.abort()
      this.asking = null
      this.open = false
    },
    /** The renaming did not begin, and the dialog is closed or about something
     * else by now. */
    reportMissed(request: AppEvents['renameFiles'], error: unknown): void {
      if (isCalledOff(error)) return
      const unknown = isOutcomeUnknown(error)
      emitter.emit('toast', {
        level: 'error',
        title: unknown ? request.name : this.$t('tagging.rename.notSaved', { name: request.name }),
        message: unknown ? this.$t('tagging.rename.lost') : describeTagError(error, this.$t),
        sticky: true,
        action: {
          label: this.$t('tagging.rename.checkAgain'),
          onClick: () => emitter.emit('renameFiles', request),
        },
      })
    },
    async rename(): Promise<void> {
      if (!this.request || !this.plan || this.starting) return
      const { opening, request, plan } = this
      // Not the pattern: it is only shown, and the library refuses what it
      // does not know.
      const { library, albums, name } = request
      const still = (): boolean => opening === this.opening
      const asking = (this.asking = new AbortController())
      this.starting = true
      this.turn = newTurn()
      this.failure = ''
      try {
        const started = (): void => {
          if (!still()) return
          this.saving = true
          this.cancelling = false
        }
        const change = await useTaggingStore().rename(
          { library, albums, name, token: plan.token },
          started,
          { signal: asking.signal, key: this.turn },
        )
        if (!still()) return
        if (change?.state === 'failed') {
          this.failure = this.$t('tagging.rename.nothingDone')
          this.stale = true
          return
        }
        this.open = false
      } catch (error) {
        if (!still()) {
          this.reportMissed(request, error)
          return
        }
        if (isCalledOff(error)) {
          this.open = false
          return
        }
        const lost = isOutcomeUnknown(error)
        this.failure = lost ? this.$t('tagging.rename.lost') : describeTagError(error, this.$t)
        this.stale = lost || ownLibraryErrorKey(error) === 'changed'
      } finally {
        if (still()) {
          this.starting = false
          this.saving = false
          this.cancelling = false
        }
      }
    },
  },
}
</script>

<style scoped>
.rename-dialog__title {
  white-space: normal;
}

.rename-dialog {
  container-type: inline-size;
  display: flex;
  flex-direction: column;
  gap: 14px;
}

/* As TagSaveProgress.vue, which follows it. */
.rename-dialog__checking {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 24px 0;
}

.rename-dialog__again,
.rename-dialog__more {
  align-self: center;
}

/* Not squeezed by the column: the dialog scrolls, not the list. */
.rename-dialog__list {
  flex-shrink: 0;
  margin: 0;
  list-style: none;
}

.rename-dialog__about {
  max-width: 80ch;
}

.rename-dialog__back {
  align-self: flex-start;
}

.rename-dialog__facts {
  display: flex;
  flex-shrink: 0;
  flex-wrap: wrap;
  gap: 16px 36px;
  margin: 0;
  list-style: none;
}

.rename-dialog__figure {
  display: flex;
  flex-direction: column;
  max-width: 220px;
}

.rename-dialog__number {
  font-size: 1.75rem;
  font-variant-numeric: tabular-nums;
  font-weight: 700;
  line-height: 1.2;
}

.rename-dialog__figure--staying .rename-dialog__number {
  color: rgb(var(--v-theme-primary));
}

.rename-dialog__fact {
  display: grid;
  grid-template-columns: minmax(4.5rem, auto) 1fr auto;
  gap: 14px;
  align-items: center;
  min-height: 48px;
  padding: 6px 14px;
}

.rename-dialog__fact + .rename-dialog__fact {
  border-top: 1px solid var(--beacon-hairline);
}

.rename-dialog__count {
  font-variant-numeric: tabular-nums;
  font-weight: 600;
  text-align: right;
}

.rename-dialog__move {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 8px 14px;
  overflow-wrap: anywhere;
}

.rename-dialog__move + .rename-dialog__move {
  border-top: 1px solid var(--beacon-hairline);
}

.rename-dialog__link {
  color: rgb(var(--v-theme-primary));
}
</style>
