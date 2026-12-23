<template>
  <tag-bench
    v-if="allowed"
    ref="bench"
    :key="opening"
    v-model:left-out="leftOut"
    :source="source"
    :fallback-name="album?.name || album?.folder"
    :remarks="remarks"
    optional
  >
    <template #notes>
      <p v-for="note in notes" :key="note" class="text-body-medium text-medium-emphasis">
        {{ note }}
      </p>
    </template>
    <template #actions="{ saved }">
      <import-library-select v-if="files.length && !saved" class="import-album__library" />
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
import EmptyState from '@/components/EmptyState.vue'
import ImportLibrarySelect from '@/components/importing/ImportLibrarySelect.vue'
import TagBench from '@/components/tagging/TagBench.vue'
import type { BenchOutcome, BenchSaving, BenchSource } from '@/components/tagging/benchSource'
import {
  describeImportError,
  getImportAlbum,
  importErrorKey,
  ImportRefused,
  type ImportAlbum,
  type ImportFile,
} from '@/services/connect/importing'
import type { TagSaveRequest } from '@/services/connect/tagging'
import { useAuthStore } from '@/stores/auth'
import { useImportingStore } from '@/stores/importing'

/** An album waiting in the import folder, put right before it is added to
 * the library (components/tagging/TagBench.vue). Adding it goes on in the
 * background, so the page gives way to the list that shows how far it is. */
export default {
  name: 'ImportAlbumView',
  components: { EmptyState, ImportLibrarySelect, TagBench },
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
      files: [] as ImportFile[],
      beside: [] as string[],
      leftOut: [] as string[],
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
    remarks(): Record<string, string> {
      return Object.fromEntries(
        this.files.flatMap((file) => {
          const there = file.there.find(({ library }) => library === this.library)
          return there ? [[file.id, this.$t('importing.bench.there', { path: there.path })]] : []
        }),
      )
    },
    notes(): string[] {
      const there = Object.keys(this.remarks).length
      const { length } = this.beside
      return [
        there ? this.$t('importing.bench.someThere', { n: this.$n(there) }, there) : '',
        length
          ? this.$t(
              'importing.bench.beside',
              { n: this.$n(length), files: this.beside.join(', ') },
              length,
            )
          : '',
        useImportingStore().folder?.removes === false ? this.$t('importing.copies') : '',
      ].filter(Boolean)
    },
    source(): BenchSource {
      return {
        title: this.$t('importing.title'),
        lastStep: this.$t('importing.bench.added'),
        saveLabel: this.$t('importing.add'),
        unchangedToo: true,
        willDo: (songs) => this.$t('importing.bench.willAdd', { n: this.$n(songs) }, songs),
        read: this.read,
        found: () => this.album?.match?.release ?? null,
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
      this.show(null, [], [])
    },
    /** Another library has other songs already. */
    library() {
      this.leaveOut()
    },
  },
  created() {
    this.follow(this.allowed)
  },
  beforeUnmount() {
    this.opening += 1
    this.follow(false)
  },
  methods: {
    follow(on: boolean): void {
      if (on === this.following) return
      this.following = on
      const store = useImportingStore()
      if (!on) return store.unwatch()
      store.watch()
      void store.loadLibraries()
    },
    mayLeave(to: RouteLocationNormalized): Promise<boolean> {
      const bench = this.$refs.bench as InstanceType<typeof TagBench> | undefined
      return bench?.mayLeave(to) ?? Promise.resolve(true)
    },
    async read(): Promise<ImportFile[]> {
      const { opening } = this
      const { album, files, beside } = await getImportAlbum(this.albumId)
      if (album.state === 'arriving') throw new ImportRefused('arriving')
      if (album.state === 'queued' || album.state === 'taking') throw new ImportRefused('busy')
      if (opening === this.opening) {
        this.show(album, files, beside)
        this.leaveOut()
      }
      return files
    },
    show(album: ImportAlbum | null, files: ImportFile[], beside: string[]): void {
      this.album = album
      this.files = files
      this.beside = beside
      this.leftOut = []
    },
    /** What the library has, and what cannot be read, is left out at first. */
    leaveOut(): void {
      this.leftOut = this.files
        .filter(({ id, locked }) => locked === 'unreadable' || !!this.remarks[id])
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
          // The cover is the album's: a song without values of its own has
          // no change.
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
</style>
