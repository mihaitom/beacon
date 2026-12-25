<template>
  <div v-if="allowed" class="tag-songs">
    <header class="tag-songs__head">
      <p class="eyebrow-label">{{ $t('tagging.single.title') }}</p>
      <h1 class="page-title">{{ name }}</h1>
      <p class="text-body-medium text-medium-emphasis">{{ $t('tagging.single.intro') }}</p>
    </header>

    <div v-if="loading" class="tag-songs__waiting" role="status">
      <v-progress-circular indeterminate color="primary" :aria-label="$t('common.loading')" />
    </div>
    <p v-else-if="loadError" class="text-body-medium text-error" role="alert">{{ loadError }}</p>
    <empty-state
      v-else-if="!files.length"
      icon="mdi-music-note-off-outline"
      :title="$t('tagging.single.empty')"
    />
    <template v-else>
      <div v-if="stage" class="tag-songs__stage" role="status">
        <v-progress-circular indeterminate color="primary" size="20" width="2" />
        <span class="text-body-medium">{{ $t(`tagging.single.${stage}`) }}</span>
      </div>
      <div v-else-if="linking" class="beacon-panel">
        <h2 class="eyebrow-label panel-title">AcoustID</h2>
        <tag-acoust-id :link="acoustid" @update:link="onLink" />
      </div>
      <div v-else-if="failure" class="tag-songs__stage">
        <p class="text-body-medium text-error" role="alert">{{ failure }}</p>
        <v-btn variant="tonal" rounded="pill" size="small" @click="recognise">
          {{ $t('common.retry') }}
        </v-btn>
      </div>
      <tag-hardlinks v-if="hardlinked" v-model="hardlinks" :count="hardlinked" />
      <ul class="beacon-panel beacon-panel--flush tag-songs__list">
        <song-assign-row
          v-for="file in files"
          :key="file.id"
          :file="file"
          :choice="choiceOf(file.id)"
          :found="found[file.id]"
          :sound="sounds[file.id]"
          :verdict="verdicts[file.id]"
          :locked="!isWritable(file, hardlinks)"
          :busy="saving"
          :written="written.includes(file.id)"
          :failure="failed[file.id]"
          @choose="choices[file.id] = $event"
          @trash="trash(file)"
        />
      </ul>
    </template>

    <footer class="tag-songs__foot">
      <v-progress-linear
        v-if="saving"
        :model-value="(done / changing.length) * 100"
        :indeterminate="!done"
        color="primary"
        height="3"
        absolute
        location="top"
        :aria-label="$t('tagging.preparing')"
      />
      <v-btn variant="text" rounded="pill" prepend-icon="mdi-arrow-left" @click="back">
        {{ $t('nav.back') }}
      </v-btn>
      <p class="text-body-medium text-medium-emphasis tag-songs__say" role="status">{{ say }}</p>
      <!-- They still lie together, and show the picture in that folder. -->
      <v-btn
        v-if="albumsNow.length && !saving"
        :color="changing.length ? undefined : 'primary'"
        :variant="changing.length ? 'tonal' : 'flat'"
        rounded="pill"
        prepend-icon="mdi-folder-edit-outline"
        @click="rename"
      >
        {{ $t('tagging.rename.menu') }}
      </v-btn>
      <v-btn
        v-if="changing.length || !written.length"
        color="primary"
        variant="flat"
        rounded="pill"
        prepend-icon="mdi-check"
        :disabled="!changing.length"
        :loading="saving"
        @click="save"
      >
        {{ $t('tagging.single.save', { n: $n(changing.length) }, changing.length) }}
      </v-btn>
    </footer>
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
import EmptyState from '@/components/EmptyState.vue'
import SongAssignRow from '@/components/tagging/SongAssignRow.vue'
import TagAcoustId from '@/components/tagging/TagAcoustId.vue'
import TagHardlinks from '@/components/tagging/TagHardlinks.vue'
import { emitter } from '@/emitter'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  describeTagError,
  describeTagRefusal,
  findSongs,
  getAcoustId,
  readTags,
  type AcoustIdLink,
  type FoundSong,
  type HeardSounds,
  type MatchFile,
  type SoundVerdict,
  type TagFile,
} from '@/services/connect/tagging'
import { hearSongs, soundsKept } from '@/services/library/heardSounds'
import {
  assignSongs,
  NotWritten,
  TrackGone,
  type SongChoice,
} from '@/services/library/songAssigning'
import { inTrackOrder, isWritable, matchFile, valueText } from '@/services/library/tagEditing'
import { useAuthStore } from '@/stores/auth'

/** Songs that were tagged as one album and are not from it: each is
 * recognised by its sound and given an album of its own. */
export default {
  name: 'TagSongsView',
  components: { EmptyState, SongAssignRow, TagAcoustId, TagHardlinks },
  beforeRouteUpdate() {
    // The page of another album would carry this one's songs over.
    return false
  },
  data() {
    return {
      files: [] as TagFile[],
      name: '',
      loading: false,
      loadError: '',
      stage: '' as '' | 'listening' | 'looking',
      failure: '',
      acoustid: null as AcoustIdLink | null,
      linking: false,
      sounds: {} as HeardSounds,
      found: {} as Record<string, FoundSong>,
      verdicts: {} as Record<string, SoundVerdict>,
      choices: {} as Record<string, SongChoice>,
      hardlinks: false,
      saving: false,
      done: 0,
      written: [] as string[],
      failed: {} as Record<string, string>,
      /** The albums the written songs are in now. */
      albumsNow: [] as string[],
      onDeleted: null as ((gone: { songs: string[] }) => void) | null,
      left: false,
    }
  },
  computed: {
    allowed(): boolean {
      return useAuthStore().administersOwnLibrary
    },
    matchFiles(): MatchFile[] {
      return this.files.map((file) => matchFile(file, { album: {}, songs: {} }))
    },
    hardlinked(): number {
      return this.files.filter(({ locked }) => locked === 'hardlinked').length
    },
    changing(): TagFile[] {
      return this.files.filter(
        (file) =>
          !this.written.includes(file.id) &&
          isWritable(file, this.hardlinks) &&
          ['song', 'clear'].includes(this.choiceOf(file.id).kind),
      )
    },
    say(): string {
      if (this.saving) {
        const total = this.changing.length
        return this.$t('tagging.single.saving', { done: this.$n(this.done), total: this.$n(total) })
      }
      const n = this.written.length
      return n ? this.$t('tagging.single.saved', { n: this.$n(n) }, n) : ''
    },
  },
  created() {
    if (!this.allowed) return
    this.onDeleted = ({ songs }) => {
      this.files = this.files.filter(({ id }) => !songs.includes(id))
    }
    emitter.on('songsDeleted', this.onDeleted)
    void this.read()
  },
  beforeUnmount() {
    // What is being written goes on.
    this.left = true
    if (this.onDeleted) emitter.off('songsDeleted', this.onDeleted)
  },
  methods: {
    isWritable,
    choiceOf(id: string): SongChoice {
      const { [id]: chosen } = this.choices
      if (chosen) return chosen
      const { [id]: song } = this.found
      if (song?.clear) return { kind: 'song', option: song.options[0]! }
      return { kind: song ? 'open' : 'keep' }
    },
    async read(): Promise<void> {
      this.loading = true
      try {
        const files = await readTags({ albums: [String(this.$route.params.id)] })
        if (this.left) return
        this.files = inTrackOrder(files)
        this.name = valueText(files[0]?.fields.album) || this.$t('tagging.unnamed')
      } catch (error) {
        if (!this.left) this.loadError = describeTagError(error, this.$t)
        return
      } finally {
        if (!this.left) this.loading = false
      }
      if (this.files.length) await this.recognise()
    },
    /** Without AcoustID each song can still be searched for by its name. */
    async recognise(): Promise<void> {
      this.failure = ''
      this.stage = 'listening'
      try {
        const { matchFiles: files } = this
        const known = Object.keys(soundsKept(files)).length === files.length
        if (!known) {
          this.acoustid = await getAcoustId()
          if (this.left || this.acoustid.state === 'unavailable') return
          this.linking = this.acoustid.state !== 'linked'
          if (this.linking) return
        }
        const sounds = await hearSongs(files, () => !this.left)
        if (this.left) return
        this.sounds = sounds
        this.stage = 'looking'
        const { songs, verdicts } = await findSongs(files, sounds)
        if (this.left) return
        this.found = songs
        this.verdicts = verdicts
      } catch (error) {
        if (this.left) return
        if (ownLibraryErrorKey(error) === 'acoustid_key_needed') {
          this.acoustid = { state: 'unlinked' }
          this.linking = true
          return
        }
        this.failure = describeTagError(error, this.$t)
      } finally {
        this.stage = ''
      }
    },
    onLink(link: AcoustIdLink): void {
      this.acoustid = link
      if (link.state !== 'linked') return
      this.linking = false
      void this.recognise()
    },
    /** It asks first, and says when it is done (songsDeleted). */
    trash(file: TagFile): void {
      emitter.emit('deleteSongs', { songs: [file.id], name: valueText(file.fields.title) })
    },
    why(error: unknown): string {
      if (error instanceof TrackGone) return this.$t('tagging.single.trackGone')
      if (!(error instanceof NotWritten)) return describeTagError(error, this.$t)
      return error.key
        ? describeTagRefusal(error.key, error.detail, this.$t)
        : this.$t('tagging.lostTrack')
    },
    async save(): Promise<void> {
      if (this.saving || !this.changing.length) return
      this.saving = true
      this.done = 0
      this.failed = {}
      const files = this.changing
      const choices = Object.fromEntries(files.map(({ id }) => [id, this.choiceOf(id)]))
      try {
        const { written, failed } = await assignSongs(
          { files, choices, sounds: this.sounds, name: this.name, hardlinks: this.hardlinks },
          (done) => (this.done = done),
        )
        if (this.left) return
        this.choices = { ...this.choices, ...choices }
        this.written = [...this.written, ...written]
        this.failed = Object.fromEntries(
          Object.entries(failed).map(([id, error]) => [id, this.why(error)]),
        )
        await this.findAlbums()
      } finally {
        this.saving = false
      }
    },
    /** With the files as they are now: a second try needs their revision. */
    async findAlbums(): Promise<void> {
      try {
        const files = await readTags({ songs: this.files.map(({ id }) => id) })
        if (this.left) return
        this.files = this.files.map((old) => files.find(({ id }) => id === old.id) ?? old)
        // Without an album there is no folder to move to.
        const moved = files.filter(
          ({ id, fields }) => this.written.includes(id) && fields.album?.length,
        )
        this.albumsNow = [...new Set(moved.map(({ albumId }) => albumId))]
      } catch (error) {
        console.warn('[tagging] the songs were not read again:', error)
      }
    },
    rename(): void {
      emitter.emit('renameFiles', { albums: this.albumsNow, name: this.name })
    },
    back(): void {
      // Opened from a link or a reload there is nothing to go back to.
      if (window.history.state?.back) this.$router.back()
      else void this.$router.push({ name: 'tools', params: { tool: 'tags' } })
    },
  },
}
</script>

<style scoped>
.tag-songs {
  container-type: inline-size;
  display: flex;
  flex-direction: column;
  gap: 18px;
  min-height: calc(100dvh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px));
  padding: 20px 24px 0;
}

.tag-songs > :not(.tag-songs__foot) {
  width: 100%;
  max-width: 1200px;
}

.tag-songs__head {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.tag-songs__waiting {
  display: grid;
  place-items: center;
  padding: 48px;
}

.tag-songs__stage {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
}

.tag-songs__list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.tag-songs__foot {
  position: sticky;
  /* The phone shell scrolls a pane that ends above the bars. */
  bottom: var(--beacon-sticky-bottom, var(--v-layout-bottom, 0px));
  z-index: 1;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  margin: auto -24px 0;
  padding: 12px 28px;
  border-top: 1px solid var(--beacon-hairline);
  background: rgb(var(--v-theme-background));
}

.tag-songs__say {
  flex: 1 1 200px;
}
</style>
