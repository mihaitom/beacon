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
            <p class="text-body-medium">{{ summary }}</p>
            <ul
              v-if="plan.moves.length"
              class="beacon-panel beacon-panel--flush rename-dialog__list"
            >
              <li v-for="move in shownMoves" :key="move.from" class="rename-dialog__move">
                <span class="text-body-small text-medium-emphasis">{{ move.from }}</span>
                <span class="text-body-medium">
                  <v-icon icon="mdi-arrow-right" size="16" :aria-label="$t('tagging.rename.to')" />
                  {{ move.to }}
                </span>
              </li>
            </ul>
            <v-btn
              v-if="shownMoves.length < plan.moves.length"
              variant="text"
              size="small"
              class="rename-dialog__more"
              @click="movesShown += PAGE"
            >
              {{ $t('tools.missing.more') }}
            </v-btn>
            <p
              v-else-if="plan.moveCount > plan.moves.length"
              class="text-body-small text-medium-emphasis"
            >
              {{ moreOf(plan.moveCount - plan.moves.length) }}
            </p>

            <template v-if="plan.stays.length">
              <h3 class="eyebrow-label panel-title">{{ $t('tagging.rename.stays') }}</h3>
              <p v-if="anyTaken" class="text-body-small text-medium-emphasis">
                {{ $t('tagging.rename.duplicateHint') }}
              </p>
              <ul class="beacon-panel beacon-panel--flush rename-dialog__list">
                <li v-for="file in shownStays" :key="file.path" class="rename-dialog__move">
                  <span class="text-body-medium">{{ file.path }}</span>
                  <span class="text-body-small text-warning">{{ whyOf(file) }}</span>
                </li>
              </ul>
              <v-btn
                v-if="shownStays.length < plan.stays.length"
                variant="text"
                size="small"
                class="rename-dialog__more"
                @click="staysShown += PAGE"
              >
                {{ $t('tools.missing.more') }}
              </v-btn>
              <p
                v-else-if="plan.stayCount > plan.stays.length"
                class="text-body-small text-medium-emphasis"
              >
                {{ moreOf(plan.stayCount - plan.stays.length) }}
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
import { previewRename, type RenamePlan } from '@/services/connect/filePaths'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import { describeTagError } from '@/services/connect/tagging'
import { useTaggingStore } from '@/stores/tagging'
import type { AppEvents } from '@/types/events'
import TagSaveProgress from './TagSaveProgress.vue'

/** Rows drawn at a time. */
const PAGE = 50

function fresh() {
  return {
    plan: null as RenamePlan | null,
    loading: false,
    failure: '',
    /** The files are not as they were: the plan has to be made again. */
    stale: false,
    starting: false,
    saving: false,
    movesShown: PAGE,
    staysShown: PAGE,
  }
}

/**
 * Moves files to where their library's pattern puts them, after showing
 * every old and new path (docs/plans/tagging.md, B). Mounted once in
 * App.vue, opened by the `renameFiles` event.
 */
export default {
  name: 'RenameDialog',
  components: { TagSaveProgress },
  data() {
    return {
      PAGE,
      open: false,
      request: null as AppEvents['renameFiles'] | null,
      // Which opening an answer is for.
      opening: 0,
      ...fresh(),
    }
  },
  computed: {
    shownMoves(): RenamePlan['moves'] {
      return this.plan?.moves.slice(0, this.movesShown) ?? []
    },
    shownStays(): RenamePlan['stays'] {
      return this.plan?.stays.slice(0, this.staysShown) ?? []
    },
    anyTaken(): boolean {
      return this.plan?.stays.some((file) => file.reason === 'taken') ?? false
    },
    summary(): string {
      const { songs, right, moveCount } = this.plan!
      const beside = moveCount - songs
      const parts = moveCount ? [] : [this.$t('tagging.rename.none')]
      if (songs) parts.push(this.$t('tagging.rename.songs', { n: this.$n(songs) }, songs))
      if (beside) {
        const words = songs ? 'tagging.rename.beside' : 'tagging.rename.left'
        parts.push(this.$t(words, { n: this.$n(beside) }, beside))
      }
      if (right) parts.push(this.$t('tagging.rename.right', { n: this.$n(right) }, right))
      return parts.join(' ')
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
      const { library, albums } = this.request!
      try {
        const plan = await previewRename({ library, albums })
        if (opening === this.opening) this.plan = plan
      } catch (error) {
        if (opening === this.opening) this.failure = describeTagError(error, this.$t)
      } finally {
        if (opening === this.opening) this.loading = false
      }
    },
    moreOf(n: number): string {
      return this.$t('tagging.rename.more', { n: this.$n(n) }, n)
    },
    whyOf(file: RenamePlan['stays'][number]): string {
      if (file.reason === 'missing') {
        const about = this.$t(`settings.paths.names.${file.detail}`)
        return this.$t('tagging.rename.why.missing', { about })
      }
      return this.$t(`tagging.rename.why.${file.reason}`, { path: file.detail })
    },
    /** A renaming under way goes on, and has its own notice at the end. */
    close(): void {
      this.opening += 1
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
