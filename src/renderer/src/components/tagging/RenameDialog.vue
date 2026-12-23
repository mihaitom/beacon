<template>
  <v-dialog :model-value="open" max-width="920" scrollable @update:model-value="close">
    <v-card v-if="request" class="beacon-dialog">
      <v-card-title class="rename-dialog__title">
        {{ $t('tagging.rename.title', { name: request.name }) }}
      </v-card-title>
      <v-card-text class="rename-dialog">
        <div v-if="loading" class="rename-dialog__checking" role="status">
          <v-progress-linear indeterminate color="primary" height="6" rounded />
          <p class="text-body-medium">{{ $t('tagging.rename.checking') }}</p>
        </div>
        <tag-save-progress v-else-if="saving" />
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
                variant="text"
                prepend-icon="mdi-arrow-left"
                class="rename-dialog__back"
                @click="listed = null"
              >
                {{ $t('tagging.rename.overview') }}
              </v-btn>
              <path-list
                :key="listed.reason ?? ''"
                :total="listed.total"
                :load="listed.load"
                :label="listed.label"
              />
            </template>
            <template v-else>
              <p v-if="!plan.moveCount" class="text-body-medium">
                {{ $t('tagging.rename.none') }}
              </p>
              <ul v-if="facts.length" class="beacon-panel beacon-panel--flush rename-dialog__list">
                <li v-for="fact in facts" :key="fact.words" class="rename-dialog__fact">
                  <span class="rename-dialog__count text-body-large">{{ $n(fact.count) }}</span>
                  <span class="text-body-medium">{{ fact.words }}</span>
                </li>
              </ul>

              <template v-if="plan.moves.length">
                <h3 v-if="long" class="eyebrow-label panel-title">
                  {{ $t('tagging.rename.examples') }}
                </h3>
                <ul class="beacon-panel beacon-panel--flush rename-dialog__list">
                  <li v-for="move in plan.moves" :key="move.from" class="rename-dialog__move">
                    <span class="text-body-small text-medium-emphasis">{{ move.from }}</span>
                    <span class="text-body-medium">
                      <v-icon
                        icon="mdi-arrow-right"
                        size="16"
                        :aria-label="$t('tagging.rename.to')"
                      />
                      {{ move.to }}
                    </span>
                  </li>
                </ul>
                <v-btn
                  v-if="long"
                  variant="tonal"
                  rounded="pill"
                  prepend-icon="mdi-format-list-bulleted"
                  class="rename-dialog__more"
                  @click="listMoves"
                >
                  {{ $t('tagging.rename.showAll', { n: $n(plan.moveCount) }) }}
                </v-btn>
              </template>

              <template v-if="plan.stayCount">
                <h3 class="eyebrow-label panel-title">{{ $t('tagging.rename.stays') }}</h3>
                <p v-if="anyTaken" class="text-body-small text-medium-emphasis">
                  {{ $t('tagging.rename.duplicateHint') }}
                </p>
                <ul class="beacon-panel beacon-panel--flush rename-dialog__list">
                  <template v-if="plan.stays.length">
                    <li v-for="file in plan.stays" :key="file.path" class="rename-dialog__move">
                      <span class="text-body-medium">{{ file.path }}</span>
                      <span class="text-body-small text-warning">{{ whyOf(file) }}</span>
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
        <v-btn variant="text" @click="close">
          {{ $t(saving || !plan?.moveCount ? 'common.close' : 'common.cancel') }}
        </v-btn>
        <v-btn
          v-if="!saving && plan?.moveCount && !stale"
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
import { describeTagError } from '@/services/connect/tagging'
import { useTaggingStore } from '@/stores/tagging'
import type { AppEvents } from '@/types/events'
import PathList, { type PathRow } from './PathList.vue'
import TagSaveProgress from './TagSaveProgress.vue'

interface Listed {
  reason?: StaysReason
  total: number
  label: string
  load: (offset: number, limit: number) => Promise<PathRow[]>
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
  components: { PathList, TagSaveProgress },
  data() {
    return {
      open: false,
      request: null as AppEvents['renameFiles'] | null,
      // Which opening an answer is for.
      opening: 0,
      asking: null as AbortController | null,
      ...fresh(),
    }
  },
  computed: {
    /** Too many to list right away: the moves shown are examples. */
    long(): boolean {
      return !!this.plan && this.plan.moves.length < this.plan.moveCount
    },
    anyTaken(): boolean {
      return this.plan?.reasons.some(({ reason }) => reason === 'taken') ?? false
    },
    /** What will happen, in numbers. */
    facts(): { count: number; words: string }[] {
      const { songs, renamed, folders, right, moveCount, stayCount } = this.plan!
      const fact = (key: string, count: number, named = {}) => ({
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
      const { token, moveCount } = this.plan!
      this.listed = {
        total: moveCount,
        label: this.$t('tagging.rename.showAll', { n: this.$n(moveCount) }),
        load: (offset, limit) => plannedMoves(token, offset, limit),
      }
    },
    listStays({ reason, count }: RenamePlan['reasons'][number]): void {
      const { token } = this.plan!
      this.listed = {
        reason,
        total: count,
        label: this.$t(`tagging.rename.reason.${reason}`),
        load: async (offset, limit) =>
          (await plannedStays(token, reason, offset, limit)).map((file) => ({
            from: file.path,
            note: this.whyOf(file),
          })),
      }
    },
    whyOf(file: PathStays): string {
      if (file.reason === 'missing') {
        const about = this.$t(`settings.paths.names.${file.detail}`)
        return this.$t('tagging.rename.why.missing', { about })
      }
      return this.$t(`tagging.rename.why.${file.reason}`, { path: file.detail })
    },
    /** A renaming under way goes on, and has its own notice at the end. */
    close(): void {
      this.opening += 1
      this.asking?.abort()
      this.open = false
    },
    async rename(): Promise<void> {
      if (!this.request || !this.plan || this.starting) return
      const { opening, request, plan } = this
      const still = (): boolean => opening === this.opening
      this.starting = true
      this.failure = ''
      try {
        const change = await useTaggingStore().rename({ ...request, token: plan.token }, () => {
          if (still()) this.saving = true
        })
        if (!still()) return
        if (change?.state === 'failed') {
          this.failure = this.$t('tagging.rename.nothingDone')
          this.stale = true
          return
        }
        this.open = false
      } catch (error) {
        if (!still()) return
        this.failure = describeTagError(error, this.$t)
        this.stale = ownLibraryErrorKey(error) === 'changed'
      } finally {
        if (still()) {
          this.starting = false
          this.saving = false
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

.rename-dialog__back {
  align-self: flex-start;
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
</style>
