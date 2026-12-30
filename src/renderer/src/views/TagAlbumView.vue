<template>
  <!-- Keyed by the opening, not by the id: a save may give the album
     - another one, and it is still the same page. -->
  <tag-bench v-if="allowed" ref="bench" :key="opening" :source="source" :progress="progress">
    <template #cover="{ size }">
      <cover-art :cover-art-id="albumId" :size="size" class="cover-shadow" />
    </template>
    <!-- Not for parts of an album that are to become one. -->
    <template v-if="albumIds.length === 1" #verdict="{ verdict }">
      <v-btn
        v-if="verdict !== 'all'"
        :color="verdict === 'wrong' ? 'primary' : undefined"
        :variant="verdict === 'wrong' ? 'flat' : 'tonal'"
        rounded="pill"
        prepend-icon="mdi-music-note-plus"
        :to="{ name: 'tag-songs', params: { id: albumId } }"
      >
        {{ $t('tagging.single.title') }}
      </v-btn>
    </template>
    <template v-if="albumIds.length === 1" #unmatched>
      <v-btn
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-music-note-plus"
        :to="{ name: 'tag-songs', params: { id: albumId } }"
      >
        {{ $t('tagging.single.title') }}
      </v-btn>
    </template>
    <template #actions="{ albumName, saved, saving, dirty, editing, remaining }">
      <!-- By the tags as they are saved: with changes open it would name
           - them after the old ones. -->
      <v-btn
        v-if="saved || (editing && !saving)"
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-folder-edit-outline"
        :disabled="dirty || saving"
        @click="renameFiles(albumName)"
      >
        {{ $t('tagging.rename.menu') }}
      </v-btn>
      <!-- Only them: the others have just been put right. -->
      <v-btn
        v-if="saved && remaining.length"
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-music-note-plus"
        :disabled="saving"
        :to="{ name: 'tag-songs', params: { id: albumId }, query: { song: remaining } }"
      >
        {{ $t('tagging.single.rest', { n: $n(remaining.length) }, remaining.length) }}
      </v-btn>
      <v-btn
        v-if="saved"
        :color="from ? undefined : 'primary'"
        :variant="from ? 'tonal' : 'flat'"
        rounded="pill"
        append-icon="mdi-arrow-right"
        :disabled="saving"
        @click="openAlbum"
      >
        {{ $t('tagging.openAlbum') }}
      </v-btn>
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
import CoverArt from '@/components/library/CoverArt.vue'
import TagBench from '@/components/tagging/TagBench.vue'
import type { BenchOutcome, BenchSaving, BenchSource } from '@/components/tagging/benchSource'
import { saveTagsAsking } from '@/components/tagging/saveTagsAsking'
import { emitter } from '@/emitter'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import { getBulkRelease } from '@/services/connect/tagBulk'
import {
  albumGap,
  describeTagError,
  readTags,
  type AlbumGap,
  type ReleaseCandidate,
  type TagFile,
  type TagSaveRequest,
} from '@/services/connect/tagging'
import { leaveTidy } from '@/services/connect/tidySteps'
import { rememberSounds } from '@/services/library/heardSounds'
import { useAuthStore } from '@/stores/auth'
import { useTagBulkStore } from '@/stores/tagBulk'
import { useTaggingStore } from '@/stores/tagging'
import { useTidyStepsStore } from '@/stores/tidySteps'

/** The list with more albums to go that this page was opened from. */
function openedFrom(address: string): 'overview' | 'results' | '' {
  if (/^\/tools\/tags\/results(\?|$)/.test(address)) return 'results'
  return /^\/tools(\/tags)?(\?|$)/.test(address) ? 'overview' : ''
}

/** The page the tags of an album in the library are edited on
 * (components/tagging/TagBench.vue). */
export default {
  name: 'TagAlbumView',
  components: { CoverArt, EmptyState, TagBench },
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
    const id = String(this.$route.params.id ?? '')
    return {
      /** Which album this is the page of, counted. */
      opening: 0,
      /** Opened from the tools page, which has more albums to go. */
      from: openedFrom(window.history.state?.back ?? ''),
      /** What the search for many albums found for this one. */
      release: null as ReleaseCandidate | null,
      /** What the album lacks. */
      gap: null as AlbumGap | null,
      /** The album's id when it was opened, and after the save. */
      openedAs: id,
      albumNow: '',
      /** A song that was saved: it knows the album's id from then on. */
      savedSong: '',
    }
  },
  computed: {
    allowed(): boolean {
      return useAuthStore().administersOwnLibrary
    },
    albumId(): string {
      return String(this.$route.params.id ?? '')
    },
    /** Parts that become one album are opened together: the album of the
     * address and those after it. */
    albumIds(): string[] {
      const others = [this.$route.query.with ?? []].flat()
      return [this.albumId, ...others.filter((id): id is string => !!id)]
    },
    progress(): number {
      const running = useTaggingStore().running
      return running?.total ? (running.done / running.total) * 100 : 0
    },
    source(): BenchSource {
      return {
        title: this.$t('tagging.menu'),
        saveLabel: this.$t('common.save'),
        unchangedToo: false,
        willDo: (songs) => this.$t('tagging.willWrite', { n: this.$n(songs) }, songs),
        read: this.read,
        again: (songs) => readTags({ songs }),
        found: () => this.release,
        onlyMissing: this.from === 'results' && this.$route.query.mode !== 'all',
        joins: this.albumIds.length > 1,
        lacks: this.gap?.lacks,
        leave: this.gap?.open ? this.leave : undefined,
        save: this.save,
        saved: this.findAlbum,
        back: this.goBack,
        home: this.openAlbum,
        describe: (error) => describeTagError(error, this.$t),
        refusal: ownLibraryErrorKey,
      }
    },
  },
  watch: {
    albumId(id: string) {
      // The id also changes on the way out to another page, and the album's
      // own with its save (findAlbum).
      if (this.$route.name !== 'tag-album' || id === this.albumNow) return
      this.opening += 1
      Object.assign(this, { openedAs: id, albumNow: '', savedSong: '', release: null, gap: null })
    },
  },
  beforeUnmount() {
    // An answer still on its way was for this page.
    this.opening += 1
  },
  methods: {
    mayLeave(to: RouteLocationNormalized): Promise<boolean> {
      const bench = this.$refs.bench as InstanceType<typeof TagBench> | undefined
      return bench?.mayLeave(to) ?? Promise.resolve(true)
    },
    async read(): Promise<TagFile[]> {
      const { opening, albumId } = this
      void this.findGap()
      const [files, release] = await Promise.all([
        readTags({ albums: this.albumIds }),
        this.from === 'results' ? this.findRelease(albumId) : null,
      ])
      rememberSounds(files)
      if (opening === this.opening) this.release = release
      return files
    },
    /** Only said beside the edition: the page does without. */
    async findGap(): Promise<void> {
      const { opening, albumId } = this
      if (this.albumIds.length > 1) return
      try {
        const gap = await albumGap(albumId)
        if (opening === this.opening && albumId === this.albumId) this.gap = gap ?? null
      } catch (error) {
        console.warn('[tagging] what the album lacks was not read:', error)
      }
    },
    async leave(): Promise<void> {
      const { albumId } = this
      await useTidyStepsStore().change(() => leaveTidy('tags', albumId, true))
      if (this.from === 'results') await this.settle(this.openedAs)
      emitter.emit('albumsLeft')
    },
    /** Without it the page searches itself, as for any album. */
    async findRelease(album: string): Promise<ReleaseCandidate | null> {
      try {
        return await getBulkRelease(album)
      } catch (error) {
        console.warn('[tagging] the release found before was not read:', error)
        return null
      }
    },
    /** Off the list it was opened from. */
    async settle(album: string): Promise<void> {
      try {
        await useTagBulkStore().settle([album])
      } catch (error) {
        console.warn('[tagging] the album stays in the list:', error)
      }
    },
    async save(request: TagSaveRequest, saving: BenchSaving): Promise<BenchOutcome> {
      const target = {
        songs: request.changes.map(({ id }) => id),
        albums: this.albumIds,
      }
      const { ask, wanted, started, staying, turn } = saving
      const { from, openedAs } = this
      const change = await saveTagsAsking(request, target, {
        ask,
        wanted,
        started,
        staying,
        turn,
        t: this.$t,
      })
      if (change === false) return { state: 'called-off' }
      // Lost sight of: the files may be written or not.
      if (!change) return { state: 'lost' }
      if (change.state === 'failed') return { state: 'failed' }
      if (from === 'results' && change.state === 'done') await this.settle(openedAs)
      if (wanted()) this.savedSong = target.songs[0] ?? ''
      // Of a save that got only part of the way it is not known here which
      // files it reached; the notice says how many.
      return change.state === 'partial'
        ? {
            state: 'saved',
            written: [],
            partly: true,
            say: this.$t('tagging.filesWritten', { n: this.$n(change.done) }, change.done),
          }
        : { state: 'saved', written: target.songs, say: this.$t('tagging.savedHint') }
    },
    pageOf(id: string) {
      return { name: 'album-detail', params: { id } }
    },
    /** The album's page this one was opened from, if it was. */
    cameFromAlbum(): boolean {
      const { fullPath } = this.$router.resolve(this.pageOf(this.openedAs))
      return window.history.state?.back === fullPath
    },
    openAlbum(): void {
      if (this.cameFromAlbum()) this.goBack()
      else void this.$router.push(this.pageOf(this.albumId))
    },
    /** A save may have given the album another id: then the page before is
     * one of an album that is gone, and the new one takes its place. */
    goBack(): void {
      const { $router } = this
      if (this.openedAs !== this.albumId && this.cameFromAlbum()) {
        const now = this.pageOf(this.albumId)
        const before = $router.resolve(this.pageOf(this.openedAs)).fullPath
        const stop = $router.beforeEach((to) => {
          stop()
          return to.fullPath === before ? { ...now, replace: true } : true
        })
      }
      $router.back()
    },
    renameFiles(name: string): void {
      emitter.emit('renameFiles', { albums: [this.albumId], name })
    },
    /** Two albums that became one have a new id, and the songs know which. */
    async findAlbum(): Promise<void> {
      const { opening, savedSong } = this
      try {
        const [file] = savedSong ? await readTags({ songs: [savedSong] }) : []
        if (!file || opening !== this.opening) return
        if (file.albumId === this.albumId && this.albumIds.length === 1) return
        this.albumNow = file.albumId
        // The old address would show nothing when it is come back to.
        await this.$router.replace({ name: 'tag-album', params: { id: file.albumId } })
      } catch (error) {
        console.warn('[tagging] album not found again:', error)
      } finally {
        // What was saved may have filled the gap.
        if (opening === this.opening) void this.findGap()
      }
    },
  },
}
</script>
