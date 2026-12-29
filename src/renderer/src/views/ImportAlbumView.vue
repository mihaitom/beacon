<template>
  <tag-bench
    v-if="allowed"
    ref="bench"
    :key="opening"
    v-model:left-out="leftOut"
    :source="source"
    :fallback-name="album?.name || album?.folder"
    optional
  >
    <template #notes>
      <import-parts
        v-if="album"
        :album="album"
        :busy="regrouping"
        :failure="partsFailure"
        @join="join"
        @apart="apart"
        @split="split"
      />
      <p v-for="note in notes" :key="note" class="text-body-medium text-medium-emphasis">
        {{ note }}
      </p>
      <div v-if="upgrades.length" class="import-album__upgrades">
        <p class="text-body-medium">
          {{ $t('importing.bench.upgrades', { n: $n(upgrades.length) }, upgrades.length) }}
        </p>
        <v-btn
          variant="tonal"
          rounded="pill"
          size="small"
          :disabled="upgrades.every((id) => replacing.includes(id))"
          @click="replaceAll"
        >
          {{ $t('importing.bench.replaceAll', { n: $n(upgrades.length) }, upgrades.length) }}
        </v-btn>
      </div>
    </template>
    <template #about="{ file }">
      <import-there
        v-if="thereOf[file.id]"
        :there="thereOf[file.id]!"
        :file="fileOf(file.id)"
        :included="!leftOut.includes(file.id)"
        :replace="replacing.includes(file.id)"
        @update:replace="replace([file.id], $event)"
      />
    </template>
    <template #mark="{ file }">
      <span
        v-if="thereOf[file.id]"
        class="text-body-small import-album__mark"
        :class="
          isUpgrade(thereOf[file.id]!) ? 'import-album__mark--better' : 'text-medium-emphasis'
        "
      >
        {{ $t(`importing.bench.${markOf(file.id)}`) }}
      </span>
    </template>
    <template #actions="{ saved, closed }">
      <import-library-select
        v-if="files.length && !saved"
        :disabled="closed"
        class="import-album__library"
      />
    </template>
  </tag-bench>
  <v-container v-else fluid>
    <empty-state
      icon="mdi-tools"
      :title="$t('tools.notAllowed')"
      :text="$t('tools.notAllowedText')"
    />
  </v-container>
</template>

<script lang="ts">
import type { RouteLocationNormalized } from 'vue-router'
import { emitter } from '@/emitter'
import EmptyState from '@/components/EmptyState.vue'
import ImportParts from '@/components/importing/ImportParts.vue'
import ImportThere from '@/components/importing/ImportThere.vue'
import ImportLibrarySelect from '@/components/importing/ImportLibrarySelect.vue'
import TagBench from '@/components/tagging/TagBench.vue'
import type { BenchOutcome, BenchSaving, BenchSource } from '@/components/tagging/benchSource'
import {
  describeImportError,
  getImportAlbum,
  importErrorKey,
  isUpgrade,
  ImportRefused,
  type ImportAlbum,
  type ImportFile,
  type ImportThere as There,
} from '@/services/connect/importing'
import type { ReleaseCandidate, TagSaveRequest } from '@/services/connect/tagging'
import { useAuthStore } from '@/stores/auth'
import { useImportingStore } from '@/stores/importing'

/** An album waiting in the import folder, put right before it is added to
 * the library (components/tagging/TagBench.vue). Adding it goes on in the
 * background, so the page gives way to the list that shows how far it is. */
const LISTENING_MS = 3_000

export default {
  name: 'ImportAlbumView',
  components: { EmptyState, ImportLibrarySelect, ImportParts, ImportThere, TagBench },
  beforeRouteLeave(to) {
    return (
      this as unknown as { mayLeave(to: RouteLocationNormalized): Promise<boolean> }
    ).mayLeave(to)
  },
  beforeRouteUpdate(to) {
    return (
      this as unknown as { mayLeave(to: RouteLocationNormalized): Promise<boolean> }
    ).mayLeave(to)
  },
  data() {
    return {
      /** Which album this is the page of, counted. */
      opening: 0,
      following: false,
      album: null as ImportAlbum | null,
      release: null as ReleaseCandidate | null,
      /** The library that release is for, 0 before it is read. */
      foundFor: 0,
      files: [] as ImportFile[],
      beside: [] as string[],
      leftOut: [] as string[],
      /** Songs that take the place of the library's own. */
      replacing: [] as string[],
      /** It is being joined with another, or taken apart. */
      regrouping: false,
      /** That is done: the album of this page is gone. */
      gone: false,
      partsFailure: '',
      timer: undefined as ReturnType<typeof setTimeout> | undefined,
    }
  },
  computed: {
    allowed(): boolean {
      return useAuthStore().administersOwnLibrary
    },
    albumId(): string {
      return String(this.$route.params.id ?? '')
    },
    library(): number {
      return useImportingStore().libraryId
    },
    /** What the library chosen has already, by the file's id. */
    thereOf(): Record<string, There> {
      return Object.fromEntries(
        this.files.flatMap((file) => {
          const there = file.there.find(({ library }) => library === this.library)
          return there ? [[file.id, there]] : []
        }),
      )
    },
    /** Files Beacon would take for the library's. */
    upgrades(): string[] {
      return this.files
        .filter(({ id, locked }) => {
          const there = this.thereOf[id]
          return locked !== 'unreadable' && !!there && isUpgrade(there)
        })
        .map(({ id }) => id)
    },
    listening(): boolean {
      return this.files.some(({ there }) => there.some(({ checking }) => checking))
    },
    notes(): string[] {
      const there = Object.keys(this.thereOf).length
      const { length } = this.beside
      return [
        there ? this.$t('importing.bench.someThere', { n: this.$n(there) }, there) : '',
        length ? this.$t('importing.bench.beside', { n: this.$n(length) }, length) : '',
        this.listening ? this.$t('importing.bench.listening') : '',
        useImportingStore().folder?.removes === false ? this.$t('importing.copies') : '',
      ].filter(Boolean)
    },
    source(): BenchSource {
      return {
        title: this.$t('importing.title'),
        saveLabel: this.$t('importing.add'),
        unchangedToo: true,
        waiting: true,
        library: this.library,
        busy: !!this.foundFor && this.foundFor !== this.library,
        willDo: (songs) => {
          const old = this.replacing.length
          const added = this.$t('importing.bench.willAdd', { n: this.$n(songs) }, songs)
          if (!old) return added
          return `${added} ${this.$t('importing.bench.willReplace', { n: this.$n(old) }, old)}`
        },
        read: this.read,
        found: () => this.release,
        save: this.save,
        saved: this.toList,
        home: this.toList,
        describe: (error) => describeImportError(error, this.$t),
        refusal: importErrorKey,
      }
    },
  },
  watch: {
    // Known only a moment later when the page is opened by its address.
    allowed(allowed: boolean) {
      this.follow(allowed)
    },
    albumId() {
      if (this.$route.name !== 'import-album') return
      this.opening += 1
      this.foundFor = 0
      Object.assign(this, { regrouping: false, gone: false, partsFailure: '' })
      this.show(null, [], [])
    },
    /** Another library has other songs already. */
    library(library: number) {
      this.leaveOut()
      if (this.foundFor && this.foundFor !== library) void this.moveTo()
    },
    /** Left out is not replaced with either. */
    leftOut(ids: string[]) {
      this.replacing = this.replacing.filter((id) => !ids.includes(id))
    },
  },
  created() {
    this.follow(this.allowed)
  },
  beforeUnmount() {
    this.opening += 1
    clearTimeout(this.timer)
    this.follow(false)
  },
  methods: {
    isUpgrade,
    follow(on: boolean): void {
      if (on === this.following) return
      this.following = on
      const store = useImportingStore()
      if (!on) return store.unwatch()
      store.watch()
    },
    mayLeave(to: RouteLocationNormalized): Promise<boolean> {
      // Asked before, and there is nothing left to stay for.
      if (this.gone) return Promise.resolve(true)
      const bench = this.$refs.bench as InstanceType<typeof TagBench> | undefined
      return bench?.mayLeave(to) ?? Promise.resolve(true)
    },
    async read(): Promise<ImportFile[]> {
      const { opening } = this
      // The edition found depends on it.
      await useImportingStore().loadLibraries()
      const { library } = this
      const { album, release, files, beside } = await getImportAlbum(this.albumId, library)
      if (album.state === 'arriving' || album.state === 'reading')
        throw new ImportRefused('arriving')
      if (album.state === 'queued' || album.state === 'taking') throw new ImportRefused('busy')
      if (opening === this.opening) {
        this.release = release
        this.foundFor = library
        if (library !== this.library) void this.moveTo()
        const { files: before, thereOf: had, leftOut, replacing } = this
        this.show(album, files, beside)
        this.leaveOut()
        if (before.length) this.keepChoices(before, had, leftOut, replacing)
        this.listenAgain()
      }
      return files
    },
    /** The library chosen now may have the album in another edition. While
     * that is not known, it stays the one before. */
    async moveTo(): Promise<void> {
      const { opening, library, release: before } = this
      try {
        const { release } = await getImportAlbum(this.albumId, library)
        if (opening !== this.opening || library !== this.library) return
        this.release = release
        this.foundFor = library
        await (this.$refs.bench as InstanceType<typeof TagBench> | undefined)?.moved(
          before,
          release,
        )
      } catch (error) {
        if (opening !== this.opening || library !== this.library) return
        console.warn('[importing] the edition was not looked up for the other library:', error)
        useImportingStore().chooseLibrary(this.foundFor)
        const why = describeImportError(error, this.$t)
        emitter.emit('toast', ['error', this.$t('importing.title'), why])
      }
    },
    /** Read again, what was decided about a song holds, as long as it and the
     * library's song beside it are the same ones. */
    keepChoices(
      before: ImportFile[],
      had: Record<string, There>,
      leftOut: string[],
      replacing: string[],
    ): void {
      const revisions = new Map(before.map(({ id, revision }) => [id, revision]))
      const known = new Set(
        this.files
          .filter(({ id, revision }) => revisions.get(id) === revision)
          .map(({ id }) => id)
          .filter((id) => had[id]?.id === this.thereOf[id]?.id),
      )
      this.leftOut = this.files
        .filter(({ id }) => (known.has(id) ? leftOut : this.leftOut).includes(id))
        .map(({ id }) => id)
      this.replacing = replacing.filter((id) => known.has(id) && !this.leftOut.includes(id))
    },
    join(albums: string[]): Promise<void> {
      return this.regroup(async (store) => {
        const id = await store.join(albums)
        return () => this.$router.replace({ name: 'import-album', params: { id } })
      })
    },
    /** The album stays what it is, only the question goes. */
    async apart(albums: string[]): Promise<void> {
      if (this.regrouping) return
      const { opening } = this
      this.regrouping = true
      this.partsFailure = ''
      try {
        await useImportingStore().keepApart(albums)
        if (opening !== this.opening || !this.album) return
        const akin = (this.album.akin ?? []).filter(({ id }) => !albums.includes(id))
        this.album = { ...this.album, akin }
      } catch (error) {
        if (opening === this.opening) this.partsFailure = this.whyNot(error)
      } finally {
        if (opening === this.opening) this.regrouping = false
      }
    },
    whyNot(error: unknown): string {
      return importErrorKey(error) === 'nothing'
        ? this.$t('importing.parts.changed')
        : describeImportError(error, this.$t)
    },
    split(): Promise<void> {
      return this.regroup(async (store) => {
        await store.split(this.albumId)
        return this.toList
      })
    },
    /** Both leave another album or none under this address, so the page goes
     * on to `next` once it is done. */
    async regroup(
      change: (store: ReturnType<typeof useImportingStore>) => Promise<() => unknown>,
    ): Promise<void> {
      if (this.regrouping || !(await this.mayLeave(this.$route))) return
      const { opening } = this
      this.regrouping = true
      this.partsFailure = ''
      try {
        const next = await change(useImportingStore())
        if (opening !== this.opening) return
        clearTimeout(this.timer)
        this.gone = true
        await next()
      } catch (error) {
        if (opening !== this.opening) return
        this.regrouping = false
        this.partsFailure = this.whyNot(error)
      }
    },
    /** Beacon listens to the library's songs only once somebody opens the
     * album. What was ticked meanwhile stays. */
    listenAgain(): void {
      clearTimeout(this.timer)
      if (!this.listening) return
      const { opening, albumId } = this
      this.timer = setTimeout(async () => {
        try {
          const { files } = await getImportAlbum(albumId, this.library)
          if (opening !== this.opening) return
          const before = this.thereOf
          this.files = files
          // Another song after all: it is as new as the rest.
          // A tick is for the song that was shown.
          this.replacing = this.replacing.filter((id) => this.thereOf[id]?.id === before[id]?.id)
          const free = Object.keys(before).filter((id) => !this.thereOf[id])
          if (free.length) this.leftOut = this.leftOut.filter((id) => !free.includes(id))
        } catch (error) {
          if (opening !== this.opening) return
          console.warn('[importing] the songs already there were not read again:', error)
          if (importErrorKey(error) === 'not_found') return
        }
        this.listenAgain()
      }, LISTENING_MS)
    },
    /** What the list says about a song the library has: that a better one came
     * in, or what is to become of the two. */
    markOf(id: string): string {
      const there = this.thereOf[id]!
      if (this.replacing.includes(id)) return 'replace'
      if (!isUpgrade(there)) return 'there'
      return there.damaged ? 'damaged' : 'quality.better'
    },
    fileOf(id: string): ImportFile {
      return this.files.find((file) => file.id === id)!
    },
    replace(ids: string[], on: boolean): void {
      const others = this.replacing.filter((id) => !ids.includes(id))
      this.replacing = on ? [...others, ...ids] : others
      const rest = this.leftOut.filter((id) => !ids.includes(id))
      this.leftOut = on ? rest : [...rest, ...ids]
    },
    replaceAll(): void {
      this.replace(this.upgrades, true)
    },
    show(album: ImportAlbum | null, files: ImportFile[], beside: string[]): void {
      this.album = album
      this.files = files
      this.beside = beside
      this.leftOut = []
      this.replacing = []
    },
    /** What the library has, and what cannot be read, is left out at first. */
    leaveOut(): void {
      this.replacing = []
      this.leftOut = this.files
        .filter(({ id, locked }) => locked === 'unreadable' || !!this.thereOf[id])
        .map(({ id }) => id)
    },
    async save(request: TagSaveRequest, { songs }: BenchSaving): Promise<BenchOutcome> {
      if (!this.album || !this.library) throw new ImportRefused('no_library')
      const [refused] = await useImportingStore().take([
        {
          id: this.album.id,
          revision: this.album.revision,
          library: this.library,
          matched: false,
          files: songs,
          replace: Object.fromEntries(
            this.replacing
              .filter((id) => songs.includes(id) && this.thereOf[id])
              .map((id) => [id, this.thereOf[id]!.id]),
          ),
          // The cover is the album's: a song without values of its own has
          // no change.
          better: false,
          changes: request.changes.filter(({ fields }) => Object.keys(fields).length > 0),
          cover: request.cover,
          coverMode: request.coverMode,
        },
      ])
      if (refused) throw new ImportRefused(refused.error, refused.detail)
      return { state: 'saved', written: [], say: this.$t('importing.bench.queued') }
    },
    /** Back to the list, which is not put into the history a second time. */
    async toList(): Promise<void> {
      if (/^\/tools\/import(\?|$)/.test(window.history.state?.back ?? '')) this.$router.back()
      else await this.$router.replace({ name: 'tools', params: { tool: 'import' } })
    },
  },
}
</script>

<style scoped>
.import-album__library {
  flex: 0 1 220px;
}

.import-album__upgrades {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 16px;
}

.import-album__mark {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.import-album__mark--better {
  color: rgb(var(--v-theme-primary));
}
</style>
