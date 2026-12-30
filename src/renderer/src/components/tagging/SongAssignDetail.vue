<template>
  <div class="song-detail">
    <header class="song-detail__head">
      <listen-button
        :song-id="file.id"
        :name="title"
        :load="() => songsToHear([file], false)"
        :disabled="file.locked === 'unreadable'"
      />
      <div class="song-detail__names">
        <h2
          class="text-body-large song-detail__title"
          :class="{ 'song-detail__title--wrong': isWrong }"
        >
          <name-and-artist :name="title" :artist="valueText(file.fields.artist)" />
        </h2>
        <p class="text-body-small text-medium-emphasis" :title="file.path">{{ about }}</p>
        <template v-if="heard?.rival && !written">
          <p class="text-body-medium">
            <span class="song-detail__sounds">{{ $t(`tools.sound.rival.${rivalry}`) }}</span>
          </p>
          <p class="text-body-small text-medium-emphasis song-detail__rival">
            <listen-button
              :song-id="heard.rival.id"
              :name="heard.rival.path"
              :load="() => songToHear(heard!.rival!.id)"
            />
            {{ heard.rival.path }}
          </p>
        </template>
        <p v-else-if="heard && !written" class="text-body-medium">
          <span class="song-detail__sounds">{{ $t('tools.sound.sounds') }}</span>
          {{ [heard.heardArtist, heard.heardTitle].filter(Boolean).join(' - ') }}
        </p>
        <!-- Else the songs below say it. -->
        <sound-says v-else-if="!found" :sound="sound" />
      </div>
      <v-btn
        v-if="heard && file.albumId"
        variant="text"
        rounded="pill"
        size="small"
        append-icon="mdi-chevron-right"
        class="song-detail__to-album"
        :to="{ name: 'tag-album', params: { id: file.albumId } }"
      >
        {{ $t('tools.sound.toAlbum') }}
      </v-btn>
    </header>

    <p v-if="locked" class="text-body-medium text-error">
      {{ $t(`tagging.locked.${file.locked}`) }}
    </p>
    <p v-if="written" class="text-body-medium song-detail__written">
      <v-icon icon="mdi-check-circle" size="18" color="success" />
      {{ $t('tagging.written') }}
    </p>
    <p v-else-if="failure" class="text-body-medium text-error" role="alert">
      {{ $t('tagging.single.notChanged', { why: failure }) }}
    </p>
    <!-- One that is locked can still be the one to go. -->
    <song-there
      v-if="found?.elsewhere && !written"
      :file="file"
      :there="found.elsewhere"
      :keeps="keeps"
      :disabled="busy"
      :locked="unwritable"
      :spared="spared"
      @keep="keep"
    />
    <template v-if="!locked && !written">
      <template v-if="shown && forAlbum">
        <div>
          <h3 v-if="!settled" class="eyebrow-label song-detail__step">
            {{ $t('tagging.single.whichSong') }}
          </h3>
          <song-choices
            :songs="songs"
            :picked="shown"
            :settled="settled"
            :duration="file.duration"
            :disabled="busy"
            @pick="pickSong"
          />
        </div>
        <div>
          <h3 class="eyebrow-label song-detail__step">{{ $t('tagging.single.whichAlbum') }}</h3>
          <div class="beacon-panel beacon-panel--flush">
            <div v-for="option in shown.options" :key="keyOf(option)" class="song-detail__album">
              <song-option-card
                :option="option"
                :song="shown.song"
                :duration="file.duration"
                :picked="keyOf(option) === chosenKey"
                :disabled="busy"
                @pick="$emit('choose', withAlbum(option), true)"
              >
                <v-btn
                  :icon="opened === keyOf(option) ? 'mdi-chevron-up' : 'mdi-chevron-down'"
                  variant="text"
                  size="small"
                  :title="$t('tagging.single.tracks')"
                  :aria-label="`${$t('tagging.single.tracks')}: ${option.album}`"
                  :aria-expanded="opened === keyOf(option)"
                  @click="opened = opened === keyOf(option) ? '' : keyOf(option)"
                />
              </song-option-card>
              <song-album-tracks
                v-if="opened === keyOf(option)"
                :file="file"
                :option="option"
                :beside="beside"
              />
            </div>
          </div>
          <div v-if="chosenKey" class="song-detail__chosen">
            <p class="text-body-medium text-medium-emphasis" role="status">
              {{ $t('tagging.single.chosenHint') }}
            </p>
            <v-btn
              v-if="more"
              variant="tonal"
              rounded="pill"
              size="small"
              append-icon="mdi-arrow-right"
              @click="$emit('next')"
            >
              {{ $t('tagging.single.next') }}
            </v-btn>
          </div>
        </div>
      </template>

      <form
        v-if="forAlbum && (searchOpen || !songs.length)"
        class="song-detail__search"
        @submit.prevent="search"
      >
        <v-text-field
          v-model="artist"
          :label="$t('tagging.fields.artist')"
          variant="solo-filled"
          density="compact"
          hide-details
        />
        <v-text-field
          v-model="searched"
          :label="$t('tagging.fields.title')"
          variant="solo-filled"
          density="compact"
          hide-details
        />
        <v-btn
          type="submit"
          variant="tonal"
          rounded="pill"
          prepend-icon="mdi-magnify"
          :loading="searching"
          :disabled="!searched.trim()"
        >
          {{ $t('tagging.match.search') }}
        </v-btn>
      </form>
      <p v-if="said" class="text-body-small text-medium-emphasis" role="status">{{ said }}</p>

      <div class="song-detail__others">
        <p v-if="decided" class="text-body-medium song-detail__decided" role="status">
          <v-icon icon="mdi-check" size="18" color="primary" />
          {{ decided }}
        </p>
        <v-menu location="bottom end" max-width="460">
          <template #activator="{ props }">
            <v-btn
              v-bind="props"
              variant="text"
              size="small"
              rounded="pill"
              append-icon="mdi-chevron-down"
              class="song-detail__menu"
              :disabled="busy"
            >
              {{ $t(`tagging.single.${offers ? 'noneFits' : 'otherwise'}`) }}
            </v-btn>
          </template>
          <v-list density="compact">
            <v-list-item
              v-for="{ text, icon, run } in exceptions"
              :key="icon"
              :prepend-icon="icon"
              @click="run"
            >
              <span class="text-body-medium">{{ text }}</span>
            </v-list-item>
          </v-list>
        </v-menu>
      </div>
      <tag-report-dialog ref="report" />
    </template>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import NameAndArtist from '@/components/tools/NameAndArtist.vue'
import {
  describeTagError,
  searchSong,
  type FoundSong,
  type HeardSound,
  type SongAlbums,
  type SongOption,
  type TagFile,
} from '@/services/connect/tagging'
import type { OtherSong } from '@/services/connect/soundCheck'
import { songsToHear, songToHear } from '@/services/library/listening'
import { withRightTags, type SongChoice } from '@/services/library/songAssigning'
import { formatDuration } from '@/services/library/songFormat'
import { fileName, valueText } from '@/services/library/tagEditing'
import ListenButton from './ListenButton.vue'
import SongAlbumTracks from './SongAlbumTracks.vue'
import SongChoices from './SongChoices.vue'
import SongOptionCard from './SongOptionCard.vue'
import SongThere from './SongThere.vue'
import SoundSays from './SoundSays.vue'
import TagReportDialog from './TagReportDialog.vue'

/** A way out where none of what is offered is right. */
interface Exception {
  text: string
  icon: string
  run: () => void
}

/** What one of the songs could be: which song first, then which of its
 * albums. Keyed by the file, so what is typed is one file's. */
export default {
  name: 'SongAssignDetail',
  components: {
    ListenButton,
    NameAndArtist,
    SongAlbumTracks,
    SongChoices,
    SongOptionCard,
    SongThere,
    SoundSays,
    TagReportDialog,
  },
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    choice: { type: Object as PropType<SongChoice>, required: true },
    found: { type: Object as PropType<FoundSong>, default: undefined },
    /** Found by name before, which the page keeps. */
    named: { type: Array as PropType<SongAlbums[]>, default: () => [] },
    sound: { type: Object as PropType<HeardSound>, default: undefined },
    locked: { type: Boolean, default: false },
    /** The songs of the list that cannot be written. */
    unwritable: { type: Array as PropType<string[]>, default: () => [] },
    /** Files of the song that stay whichever is kept. */
    spared: { type: Array as PropType<string[]>, default: () => [] },
    busy: { type: Boolean, default: false },
    written: { type: Boolean, default: false },
    failure: { type: String, default: '' },
    /** The other songs with wrong tags, where it is about all of them.
     * Leaving one alone then says that its tags are right. */
    beside: { type: Array as PropType<string[]>, default: undefined },
    /** Whether another song of the list is still to be decided. */
    more: { type: Boolean, default: false },
    /** What the check of the library heard in it. */
    heard: { type: Object as PropType<OtherSong>, default: undefined },
  },
  /** `choose` says too whether the song is settled with it: not when only
   * the song was picked, whose album may still be another. */
  emits: ['choose', 'next', 'trash', 'update:named'],
  data() {
    return {
      /** The song whose albums are shown, by its name. */
      song: '',
      /** The album whose tracks are shown. */
      opened: '',
      searchOpen: false,
      artist: valueText(this.file.fields.artist),
      searched: valueText(this.file.fields.title),
      searching: false,
      said: '',
    }
  },
  computed: {
    title(): string {
      return valueText(this.file.fields.title) || fileName(this.file.path)
    },
    /** Whose tags are another file's only maybe, may be right. */
    isWrong(): boolean {
      const { heard } = this
      if (!heard || this.written || this.choice.kind === 'keep') return false
      return heard.rival?.sure ?? true
    },
    rivalry(): 'theirs' | 'alike' | 'either' {
      const { rival } = this.heard ?? {}
      return rival?.sure ? 'theirs' : rival?.alike ? 'alike' : 'either'
    },
    about(): string {
      const { file } = this
      return [formatDuration(file.duration || null), fileName(file.path)]
        .filter(Boolean)
        .join(' · ')
    },
    /** Those searched for first: they are what was asked for last. */
    songs(): SongAlbums[] {
      const heard = this.found?.songs ?? []
      return [
        ...this.named,
        ...heard.filter(({ song }) => !this.named.some((n) => n.song === song)),
      ]
    },
    /** Of several files of it: the id of the one that is kept, or `all`. */
    keeps(): string {
      const { choice } = this
      if (choice.kind === 'one') return choice.keep
      return choice.kind === 'song' || choice.kind === 'open' ? 'all' : ''
    },
    /** Whether an album is to be chosen. */
    forAlbum(): boolean {
      const { choice, found } = this
      if (choice.kind === 'one') return !withRightTags(choice.files)
      return !found?.elsewhere || this.keeps === 'all'
    },
    chosenKey(): string {
      const { choice } = this
      const option = choice.kind === 'song' || choice.kind === 'one' ? choice.option : undefined
      return option ? this.keyOf(option) : ''
    },
    shown(): SongAlbums | undefined {
      const chosen = ({ options }: SongAlbums) =>
        options.some((option) => this.keyOf(option) === this.chosenKey)
      return (
        this.songs.find(({ song }) => song === this.song) ??
        this.songs.find(chosen) ??
        this.songs[0]
      )
    },
    /** No doubt which song it is, and nobody wants another one. */
    settled(): boolean {
      const { songs, shown } = this
      if (this.searchOpen || !shown) return false
      return songs.length === 1 || (!!this.found?.one && !this.song && shown === songs[0])
    },
    /** Whether there is anything above to choose from. */
    offers(): boolean {
      return !!this.found?.elsewhere || !!this.songs.length
    },
    /** Said here too, as nothing above shows it as chosen. */
    decided(): string {
      const { kind } = this.choice
      if (kind === 'clear') return this.$t('tagging.single.clear')
      if (kind !== 'keep') return ''
      if (this.heard?.rival) return this.$t('tools.sound.rival.right')
      return this.$t(this.beside ? 'tools.sound.accept' : 'tagging.single.keep')
    },
    exceptions(): Exception[] {
      const there = !!this.found?.elsewhere
      const settle = (kind: 'keep' | 'clear') => () => this.$emit('choose', { kind }, true)
      const all: (Exception & { fits: boolean })[] = [
        {
          fits: this.choice.kind !== 'keep',
          text: this.heard?.rival
            ? this.$t('tools.sound.rival.right')
            : this.$t(`tagging.single.${this.beside ? 'tagsRight' : 'toKeep'}`),
          icon: 'mdi-check',
          run: settle('keep'),
        },
        {
          fits: there && this.keeps !== 'all',
          text: this.$t('tagging.single.keepAll', { file: fileName(this.file.path) }),
          icon: 'mdi-album',
          run: () => this.keep('all'),
        },
        {
          fits: this.forAlbum && !!this.songs.length && !this.searchOpen,
          text: this.$t('tagging.single.searchOther'),
          icon: 'mdi-magnify',
          run: () => (this.searchOpen = true),
        },
        {
          fits: this.choice.kind !== 'clear',
          text: this.$t('tagging.single.unknown'),
          icon: 'mdi-tag-off-outline',
          run: settle('clear'),
        },
        {
          fits: !there,
          text: this.$t('tagging.single.toTrash'),
          icon: 'mdi-delete-outline',
          run: () => this.$emit('trash'),
        },
        {
          fits: true,
          text: this.$t('tagging.report.title'),
          icon: 'mdi-bug-outline',
          run: this.report,
        },
      ]
      return all.filter(({ fits }) => fits)
    },
  },
  methods: {
    songsToHear,
    songToHear,
    valueText,
    keyOf({ release, track }: SongOption): string {
      return `${release}/${track}`
    },
    report(): void {
      void (this.$refs.report as InstanceType<typeof TagReportDialog>).show({
        about: 'song',
        history: { song: this.file.id },
        files: [this.file],
        sound: this.sound,
        check: this.heard,
        found: this.found,
        foundByName: this.named,
        choice: this.choice,
        otherWrongSongs: this.beside?.length,
        failure: this.failure,
      })
    },
    /** The choice with this album for it, or without one. */
    withAlbum(option?: SongOption): SongChoice {
      const { choice } = this
      if (choice.kind === 'one') return { ...choice, option }
      if (option) return { kind: 'song', option }
      return this.found?.elsewhere ? { kind: 'open', stays: true } : { kind: 'open' }
    },
    /** All can only stay with this one on another album. Where none has the
     * right tags, the album is still to be looked at. */
    keep(which: string): void {
      const { found, keeps } = this
      const files = found?.elsewhere?.files
      if (!files) return
      if (which !== 'all') {
        const { choice } = this
        const known = !!withRightTags(files)
        const option =
          (choice.kind === 'one' ? choice.option : undefined) ??
          (found.clear ? found.songs[0]?.options[0] : undefined)
        const one: SongChoice = { kind: 'one', keep: which, files }
        return void this.$emit('choose', known ? one : { ...one, option }, known)
      }
      if (keeps === 'all') return
      const options = this.songs.flatMap((song) => song.options)
      const option = options.find(({ there }) => !there?.double)
      const all: SongChoice = option ? { kind: 'song', option } : { kind: 'open', stays: true }
      this.$emit('choose', all, false)
    },
    /** With its likeliest album, unless something speaks against that. */
    pickSong(song: SongAlbums): void {
      this.song = song.song
      const [option] = song.options
      this.$emit('choose', this.withAlbum(song.fits ? option : undefined), false)
    },
    async search(): Promise<void> {
      if (this.searching || !this.searched.trim()) return
      this.searching = true
      this.said = ''
      try {
        const { songs, musicbrainz } = await searchSong({
          title: this.searched,
          artist: this.artist,
          duration: this.file.duration,
          file: this.file.id,
          beside: this.beside,
        })
        if (songs[0]) {
          this.$emit('update:named', songs)
          this.song = songs[0].song
          if (!musicbrainz) this.said = this.$t('tagging.single.onlyShops')
        } else this.said = this.$t('tagging.single.none')
      } catch (error) {
        this.said = describeTagError(error, this.$t)
      } finally {
        this.searching = false
      }
    },
  },
}
</script>

<style scoped>
.song-detail {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.song-detail__head {
  display: flex;
  align-items: center;
  gap: 12px;
}

.song-detail__names {
  min-width: 0;
  overflow-wrap: anywhere;
}

.song-detail__title--wrong {
  text-decoration: line-through;
  text-decoration-color: rgba(var(--v-theme-error), 0.7);
}

.song-detail__sounds {
  color: rgb(var(--v-theme-primary));
}

.song-detail__rival {
  display: flex;
  align-items: center;
  gap: 6px;
}

.song-detail__to-album {
  flex: none;
  margin-left: auto;
}

.song-detail__written {
  display: flex;
  align-items: center;
  gap: 6px;
}

.song-detail__step {
  margin-bottom: 8px;
}

.song-detail__album:not(:last-child) {
  border-bottom: 1px solid var(--beacon-hairline);
}

.song-detail__chosen {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 16px;
  margin-top: 10px;
}

.song-detail__search {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.song-detail__search > .v-text-field {
  flex: 1 1 180px;
}

.song-detail__others {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.song-detail__decided {
  display: flex;
  align-items: center;
  gap: 6px;
}

.song-detail__menu {
  margin-left: auto;
}
</style>
