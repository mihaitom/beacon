<template>
  <div v-if="allowed" class="tag-bulk">
    <header class="tag-bulk__head">
      <v-btn
        variant="text"
        rounded="pill"
        prepend-icon="mdi-arrow-left"
        :to="{ name: 'tools', params: { tool: 'tags' } }"
      >
        {{ $t('tools.tabs.tags') }}
      </v-btn>
      <h1 class="page-title tag-bulk__title">{{ $t('tagging.bulk.title') }}</h1>
      <template v-if="run">
        <v-btn
          v-if="run.undoable"
          variant="tonal"
          rounded="pill"
          prepend-icon="mdi-undo"
          :disabled="writing || sending"
          @click="undo"
        >
          {{ $t('tagging.bulk.undo.button') }}
        </v-btn>
        <v-btn variant="text" rounded="pill" :disabled="writing || sending" @click="discard">
          {{ $t('tagging.bulk.discard.button') }}
        </v-btn>
      </template>
    </header>

    <div v-if="!loaded && !failed" class="tag-bulk__waiting" role="status">
      <v-progress-circular indeterminate color="primary" :aria-label="$t('common.loading')" />
    </div>
    <p v-if="failed" class="text-body-medium text-error" role="alert">
      {{ $t('tagging.bulk.unread') }}
    </p>
    <empty-state
      v-if="loaded && !run"
      icon="mdi-tag-search-outline"
      :title="$t('tagging.bulk.empty.title')"
      :text="$t('tagging.bulk.empty.text')"
    />
    <template v-else-if="run">
      <tag-bulk-progress v-if="run.state !== 'ready'" :run="run" />
      <tag-hardlinks
        v-if="hardlinked && !writing"
        :model-value="!!run.hardlinks"
        :count="hardlinked"
        @update:model-value="setHardlinks"
      />
      <album-worklist
        v-if="group"
        ref="list"
        :label="$t('tagging.bulk.title')"
        :tabs="tabs"
        :group="group"
        :albums="of"
        :text-of="textOf"
        :tickable="acts"
        :hint="$t(`tagging.bulk.hints.${group}`)"
        :failure="failure"
        @open="open"
      >
        <template #beside>
          <segmented-control
            v-if="hasMatches"
            :model-value="mode"
            :options="modes"
            :label="$t('tagging.bulk.mode.label')"
            dense
            @update:model-value="address({ mode: $event })"
          />
        </template>
        <template #instead>
          <v-btn
            color="primary"
            variant="flat"
            rounded="pill"
            class="tag-bulk__loose"
            :to="{ name: 'loose-songs' }"
          >
            {{ $t('tagging.single.title') }}
          </v-btn>
        </template>
        <template #controls="{ picked, shown }">
          <template v-if="acts">
            <v-btn
              v-if="group !== 'clear' && picked.length"
              variant="text"
              rounded="pill"
              :disabled="sending"
              @click="settle(picked)"
            >
              {{ $t('tagging.bulk.settle') }}
            </v-btn>
            <v-btn
              color="primary"
              variant="flat"
              rounded="pill"
              :disabled="!acting(picked, shown).length || run.state === 'undoing'"
              :loading="sending"
              @click="write(acting(picked, shown))"
            >
              {{ actionLabel(acting(picked, shown).length) }}
            </v-btn>
          </template>
        </template>
        <template #row="{ album, current, open: show, ticked, tick }">
          <tag-bulk-row
            :album="album"
            :mode="mode"
            :tickable="acts"
            :ticked="ticked"
            :current="current"
            @open="show"
            @tick="tick"
            @contextmenu.prevent="openMenu($event, album.id)"
          />
        </template>
        <template #detail="{ album }">
          <tag-bulk-details
            :key="album.id"
            :album="album"
            :mode="mode"
            :busy="writing || sending"
            @split="split(album)"
            @back="unsettle(album)"
          />
        </template>
      </album-worklist>
    </template>
    <ask-dialog ref="ask" />
    <library-item-menu ref="menu" />
  </div>
  <v-container v-else fluid>
    <empty-state
      icon="mdi-tools"
      :title="$t('tools.notAllowed')"
      :text="$t('tools.notAllowedText')"
    />
  </v-container>
</template>

<script lang="ts">
import AskDialog, { type Choice, type Question } from '@/components/AskDialog.vue'
import EmptyState from '@/components/EmptyState.vue'
import LibraryItemMenu from '@/components/library/LibraryItemMenu.vue'
import SegmentedControl from '@/components/SegmentedControl.vue'
import TagHardlinks from '@/components/tagging/TagHardlinks.vue'
import AlbumWorklist, { type WorkGroup } from '@/components/tools/AlbumWorklist.vue'
import TagBulkDetails from '@/components/tools/TagBulkDetails.vue'
import TagBulkProgress from '@/components/tools/TagBulkProgress.vue'
import TagBulkRow from '@/components/tools/TagBulkRow.vue'
import {
  bulkGroup,
  canWrite,
  type BulkAlbum,
  type BulkGroup,
  type BulkMode,
  type BulkRun,
} from '@/services/connect/tagBulk'
import { describeTagError } from '@/services/connect/tagging'
import { useAuthStore } from '@/stores/auth'
import { useTagBulkStore } from '@/stores/tagBulk'

/** In this order, and the first one with albums is open. */
const GROUPS = [
  'clear',
  'join',
  'check',
  'loose',
  'failed',
  'searching',
  'unchanged',
  'none',
  'written',
] as const

/**
 * What the search for many albums found (docs/plans/tagging.md): one group at
 * a time, and one button that takes over all clear matches, those of incomplete albums only if wanted. Parts that become
 * one album are a group of their own, as that replaces values too. A doubtful
 * one is only written when it was ticked, or on the album's own page.
 *
 * The group and the mode are in the address, so coming back from an album
 * shows the same list.
 */
export default {
  name: 'TagBulkView',
  components: {
    AlbumWorklist,
    AskDialog,
    EmptyState,
    LibraryItemMenu,
    SegmentedControl,
    TagBulkDetails,
    TagBulkProgress,
    TagBulkRow,
    TagHardlinks,
  },
  data() {
    return { sending: false, failure: '' }
  },
  computed: {
    allowed(): boolean {
      return useAuthStore().administersOwnLibrary
    },
    run(): BulkRun | null {
      return useTagBulkStore().run as BulkRun | null
    },
    loaded(): boolean {
      return useTagBulkStore().loaded
    },
    failed(): boolean {
      return useTagBulkStore().failed
    },
    writing(): boolean {
      return useTagBulkStore().writing
    },
    /** Files with a second name that writing is still about. */
    hardlinked(): number {
      return (this.run?.albums ?? [])
        .filter(({ state }) => state === 'found' || state === 'failed')
        .reduce((sum, { hardlinked = 0 }) => sum + hardlinked, 0)
    },
    mode(): BulkMode {
      return this.$route.query.mode === 'all' ? 'all' : 'missing'
    },
    modes() {
      return ['missing', 'all'].map((value) => ({
        value,
        title: this.$t(`tagging.bulk.mode.${value}`),
      }))
    },
    albums(): BulkAlbum[] {
      return this.run?.albums ?? []
    },
    byGroup(): Map<BulkGroup, BulkAlbum[]> {
      const groups = new Map<BulkGroup, BulkAlbum[]>()
      for (const album of this.albums) {
        const key = bulkGroup(album, this.mode)
        if (!key) continue
        const group = groups.get(key)
        if (group) group.push(album)
        else groups.set(key, [album])
      }
      return groups
    },
    tabs(): (WorkGroup & { key: BulkGroup })[] {
      return GROUPS.map((key) => ({
        key,
        title: this.$t(`tagging.bulk.groups.${key}`),
        count: this.countOf(key),
      })).filter(({ count }) => count > 0)
    },
    group(): BulkGroup | '' {
      const asked = this.$route.query.group
      const shown =
        this.tabs.find(({ key }) => key === asked) ??
        this.tabs.find(({ key }) => key !== 'loose') ??
        this.tabs[0]
      return shown?.key ?? ''
    },
    /** Null for the loose songs: they are no albums, and have their own page. */
    of(): BulkAlbum[] | null {
      if (this.group === 'loose') return null
      return this.group ? (this.byGroup.get(this.group) ?? []) : []
    },
    /** Whether something can be done about many of them at once. */
    acts(): boolean {
      return ['clear', 'join', 'check', 'failed'].includes(this.group)
    },
    /** Without any, the choice of what to take from them says nothing. */
    hasMatches(): boolean {
      return ['clear', 'join', 'check', 'unchanged'].some((key) =>
        this.byGroup.has(key as BulkGroup),
      )
    },
  },
  watch: {
    allowed: {
      immediate: true,
      handler(allowed: boolean, before?: boolean) {
        if (allowed) useTagBulkStore().watch()
        else if (before) useTagBulkStore().unwatch()
      },
    },
    group() {
      this.failure = ''
    },
  },
  beforeUnmount() {
    if (this.allowed) useTagBulkStore().unwatch()
  },
  methods: {
    countOf(group: BulkGroup): number {
      const albums = this.byGroup.get(group) ?? []
      return group === 'loose' ? albums.reduce((sum, { songs }) => sum + songs, 0) : albums.length
    },
    open(group: string): void {
      if (group === 'loose') void this.$router.push({ name: 'loose-songs' })
      else this.address({ group })
    },
    openMenu(event: MouseEvent, album: string): void {
      void (this.$refs.menu as InstanceType<typeof LibraryItemMenu>).openAlbum(event, album)
    },
    address(change: Record<string, string>): void {
      void this.$router.replace({ query: { ...this.$route.query, ...change } })
    },
    textOf({ artist, name }: BulkAlbum): string {
      return `${artist} ${name}`
    },
    /** All clear ones, or those ticked; of doubtful ones only the ticked. */
    acting(picked: BulkAlbum[], shown: BulkAlbum[]): BulkAlbum[] {
      const albums = picked.length || this.group === 'check' ? picked : shown
      return albums.filter((album) => canWrite(album, this.mode))
    },
    actionLabel(n: number): string {
      if (!n && this.group === 'check') return this.$t('tagging.bulk.writePicked')
      const what = this.group === 'failed' ? 'retry' : this.group === 'join' ? 'join' : 'write'
      return this.$t(`tagging.bulk.${what}`, { n: this.$n(n) }, n)
    },
    ask(question: Question): Promise<boolean> {
      return (this.$refs.ask as InstanceType<typeof AskDialog>).ask(question)
    },
    choose(choice: Choice): Promise<boolean | null> {
      return (this.$refs.ask as InstanceType<typeof AskDialog>).choose(choice)
    },
    async attempt(call: () => Promise<void>): Promise<boolean> {
      this.sending = true
      this.failure = ''
      try {
        await call()
        return true
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
        return false
      } finally {
        this.sending = false
      }
    },
    clearTicks(): void {
      ;(this.$refs.list as InstanceType<typeof AlbumWorklist> | undefined)?.clear()
    },
    async write(albums: BulkAlbum[]): Promise<void> {
      // What was asked about is what is written.
      const { mode } = this
      const send = async (chosen: BulkAlbum[]) => {
        const ids = chosen.map(({ id }) => id)
        if (await this.attempt(() => useTagBulkStore().write(ids, mode))) this.clearTicks()
      }
      // Only looked for once more: no file is touched, so nothing to ask.
      if (albums.every(({ retry }) => retry === 'search')) return send(albums)
      const complete = albums.filter(({ incomplete }) => !incomplete)
      const incomplete = albums.length - complete.length
      // Those tried again were chosen before.
      if (this.group !== 'clear' || !incomplete || !complete.length) {
        if (await this.ask(this.question(albums, mode, incomplete))) await send(albums)
        return
      }
      const on = await this.choose({
        label: this.$t('tagging.bulk.incomplete', { n: this.$n(incomplete) }, incomplete),
        ask: (on) => this.question(on ? albums : complete, mode),
      })
      if (on !== null) await send(on ? albums : complete)
    },
    /** `incomplete`: how many are, where no switch says so. */
    question(albums: BulkAlbum[], mode: BulkMode, incomplete = 0): Question {
      const back = albums.filter(({ retry }) => retry === 'undo').length
      const written = albums.filter(({ retry }) => retry !== 'undo' && retry !== 'search')
      const songs = written.reduce((sum, album) => sum + album[mode].songs, 0)
      return {
        title: `${this.actionLabel(albums.length)}?`,
        lines: [
          incomplete
            ? this.$t('tagging.bulk.areIncomplete', { n: this.$n(incomplete) }, incomplete)
            : '',
          songs ? this.$t('tagging.bulk.willWrite', { n: this.$n(songs) }, songs) : '',
          back ? this.$t('tagging.bulk.takesBack', { n: this.$n(back) }, back) : '',
          written.length ? this.$t(`tagging.bulk.will.${mode}`) : '',
          mode === 'missing' && written.some(({ joins }) => joins)
            ? this.$t('tagging.bulk.will.join')
            : '',
          written.length ? this.$t('tagging.bulk.canUndo') : '',
        ].filter(Boolean),
        confirm: this.$t('importing.go'),
        cancel: this.$t('common.cancel'),
      }
    },
    async settle(albums: BulkAlbum[]): Promise<void> {
      const ids = albums.map(({ id }) => id)
      if (await this.attempt(() => useTagBulkStore().settle(ids))) this.clearTicks()
    },
    async unsettle({ id }: BulkAlbum): Promise<void> {
      await this.attempt(() => useTagBulkStore().unsettle([id]))
    },
    async setHardlinks(on: boolean): Promise<void> {
      await this.attempt(() => useTagBulkStore().setHardlinks(on))
    },
    async split({ id }: BulkAlbum): Promise<void> {
      await this.attempt(() => useTagBulkStore().split(id))
    },
    async undo(): Promise<void> {
      const n = this.run?.undoable ?? 0
      const agreed = await this.ask({
        title: this.$t('tagging.bulk.undo.title', { n: this.$n(n) }, n),
        lines: [this.$t('tagging.bulk.undo.text')],
        confirm: this.$t('common.undo'),
        cancel: this.$t('common.cancel'),
        destructive: true,
      })
      if (agreed) await this.attempt(() => useTagBulkStore().undo())
    },
    async discard(): Promise<void> {
      const agreed = await this.ask({
        title: this.$t('tagging.bulk.discard.title'),
        lines: [
          this.$t('tagging.bulk.discard.text'),
          this.run?.undoable ? this.$t('tagging.bulk.onlySingly') : '',
        ].filter(Boolean),
        confirm: this.$t('tagging.discard.confirm'),
        cancel: this.$t('common.cancel'),
        destructive: true,
      })
      if (agreed && (await this.attempt(() => useTagBulkStore().discard()))) {
        await this.$router.replace({ name: 'tools', params: { tool: 'tags' } })
      }
    },
  },
}
</script>

<style scoped>
.tag-bulk__loose {
  align-self: flex-start;
}

.tag-bulk {
  display: flex;
  flex-direction: column;
  gap: 20px;
  height: calc(100dvh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px));
  /* v-virtual-scroll measures how far down its list begins from here. */
  position: relative;
  padding: 16px 24px 32px;
  overflow-y: auto;
  overscroll-behavior: contain;
  --list-detail-top: 12px;
}

/* A column with a height would squeeze the list rather than scroll. */
.tag-bulk > * {
  flex: none;
  width: 100%;
  max-width: 1400px;
}

.tag-bulk__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
}

.tag-bulk__title {
  flex: 1 1 auto;
}

.tag-bulk__waiting {
  display: grid;
  place-items: center;
  padding: 48px;
}
</style>
