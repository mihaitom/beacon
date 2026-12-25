<template>
  <li class="song-assign">
    <div class="song-assign__file">
      <listen-button
        :song-id="file.id"
        :name="title"
        :load="() => songsToHear([file], false)"
        :disabled="file.locked === 'unreadable'"
      />
      <div class="song-assign__names">
        <p class="text-body-medium song-assign__cut" :title="title">{{ title }}</p>
        <p class="text-body-small text-medium-emphasis song-assign__cut" :title="file.path">
          {{ [formatDuration(file.duration || null), name].filter(Boolean).join(' · ') }}
        </p>
        <sound-says :sound="sound" :verdict="heardIn" :song="heardName" />
      </div>
    </div>

    <div class="song-assign__choice">
      <div class="song-assign__chosen">
        <song-option-card v-if="choice.kind === 'song'" :key="chosenKey" :option="choice.option" />
        <p v-else class="text-body-medium" :class="{ 'text-warning': choice.kind === 'open' }">
          {{ $t(`tagging.single.${choice.kind}`) }}
        </p>
        <v-btn
          v-if="!locked && !written"
          variant="tonal"
          size="small"
          rounded="pill"
          :append-icon="open ? 'mdi-chevron-up' : 'mdi-chevron-down'"
          :aria-expanded="open"
          :aria-label="`${$t('tagging.single.choose')}: ${title}`"
          :disabled="busy"
          @click="toggle"
        >
          {{ $t('tagging.single.choose') }}
        </v-btn>
      </div>
      <p v-if="locked" class="text-body-small text-error">
        {{ $t(`tagging.locked.${file.locked}`) }}
      </p>
      <p v-if="failure" class="text-body-small text-error" role="alert">
        {{ $t('tagging.single.notChanged', { why: failure }) }}
      </p>
      <p v-if="written" class="text-body-small song-assign__written">
        <v-icon icon="mdi-check-circle" size="16" color="success" />
        {{ $t('tagging.written') }}
      </p>

      <div v-if="open && !locked && !written" class="song-assign__open">
        <ul v-if="options.length" class="song-assign__options">
          <li v-for="option in options" :key="keyOf(option)">
            <song-option-card
              as-button
              :option="option"
              :picked="keyOf(option) === chosenKey"
              @click="choose({ kind: 'song', option })"
            />
          </li>
        </ul>
        <form class="song-assign__search" @submit.prevent="search">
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
        <div class="song-assign__others">
          <v-btn variant="text" size="small" rounded="pill" @click="choose({ kind: 'keep' })">
            {{ $t('tagging.single.toKeep') }}
          </v-btn>
          <v-btn variant="text" size="small" rounded="pill" @click="choose({ kind: 'clear' })">
            {{ $t('tagging.single.toClear') }}
          </v-btn>
          <v-btn variant="text" size="small" rounded="pill" @click="$emit('trash')">
            {{ $t('tagging.single.toTrash') }}
          </v-btn>
        </div>
      </div>
    </div>
  </li>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import {
  describeTagError,
  searchSong,
  type FoundSong,
  type HeardSound,
  type SongOption,
  type SoundVerdict,
  type TagFile,
} from '@/services/connect/tagging'
import { songsToHear } from '@/services/library/listening'
import type { SongChoice } from '@/services/library/songAssigning'
import { formatDuration } from '@/services/library/songFormat'
import { fileName, valueText } from '@/services/library/tagEditing'
import ListenButton from './ListenButton.vue'
import SongOptionCard from './SongOptionCard.vue'
import SoundSays from './SoundSays.vue'

/** One file that belongs to no album with the others, and what is to
 * become of it. */
export default {
  name: 'SongAssignRow',
  components: { ListenButton, SongOptionCard, SoundSays },
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    choice: { type: Object as PropType<SongChoice>, required: true },
    found: { type: Object as PropType<FoundSong>, default: undefined },
    sound: { type: Object as PropType<HeardSound>, default: undefined },
    verdict: { type: String as PropType<SoundVerdict>, default: undefined },
    locked: { type: Boolean, default: false },
    busy: { type: Boolean, default: false },
    written: { type: Boolean, default: false },
    failure: { type: String, default: '' },
  },
  emits: ['choose', 'trash'],
  data() {
    return {
      open: false,
      artist: '',
      searched: '',
      /** What the search by name found, in place of what was heard. */
      named: null as SongOption[] | null,
      searching: false,
      said: '',
    }
  },
  computed: {
    name(): string {
      return fileName(this.file.path)
    },
    title(): string {
      return valueText(this.file.fields.title) || this.name
    },
    /** The chosen song, if it is one the sound was heard as. */
    chosenHeard(): SongOption | undefined {
      return this.found?.options.find((option) => this.keyOf(option) === this.chosenKey)
    },
    /** By the name it has on the album chosen, else on the likeliest. */
    heardName(): string {
      const song = this.chosenHeard ?? this.found?.options[0]
      return song ? `${song.artist} - ${song.title}` : ''
    },
    /** The old tags no longer matter once a song is chosen. */
    heardIn(): SoundVerdict | undefined {
      if (this.choice.kind !== 'song') return this.verdict
      if (!this.sound?.sure) return undefined
      if (this.chosenHeard) return 'same'
      const plain = (title: string) => title.trim().toLowerCase()
      const { title } = this.choice.option
      return this.sound.songs.some((song) => plain(song.title) === plain(title)) ? 'same' : 'other'
    },
    options(): SongOption[] {
      return this.named ?? this.found?.options ?? []
    },
    chosenKey(): string {
      return this.choice.kind === 'song' ? this.keyOf(this.choice.option) : ''
    },
  },
  methods: {
    formatDuration,
    songsToHear,
    keyOf({ release, track }: SongOption): string {
      return `${release}/${track}`
    },
    toggle(): void {
      this.open = !this.open
      if (!this.open || this.artist || this.searched) return
      // What is heard, as the tags may be another song's.
      const heard = this.sound?.sure ? this.found?.options[0] : undefined
      this.artist = heard?.artist ?? valueText(this.file.fields.artist)
      this.searched = heard?.title ?? valueText(this.file.fields.title)
    },
    choose(choice: SongChoice): void {
      this.open = false
      this.$emit('choose', choice)
    },
    async search(): Promise<void> {
      if (this.searching || !this.searched.trim()) return
      this.searching = true
      this.said = ''
      try {
        this.named = await searchSong({
          title: this.searched,
          artist: this.artist,
          duration: this.file.duration,
        })
        if (!this.named.length) this.said = this.$t('tagging.single.none')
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
.song-assign {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 3fr);
  align-items: start;
  gap: 4px 24px;
  padding: 12px 16px;
  border-bottom: 1px solid var(--beacon-hairline);
}

.song-assign:last-child {
  border-bottom: 0;
}

.song-assign__file {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.song-assign__names {
  min-width: 0;
  overflow-wrap: anywhere;
}

.song-assign__cut {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.song-assign__choice {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 6px;
  min-width: 0;
}

.song-assign__chosen {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  min-height: 40px;
}

.song-assign__chosen > .v-btn {
  flex: none;
}

.song-assign__written {
  display: flex;
  align-items: center;
  gap: 6px;
}

.song-assign__open {
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: 100%;
  padding: 6px 0;
}

.song-assign__options {
  display: flex;
  flex-direction: column;
  gap: 2px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.song-assign__search {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.song-assign__search > .v-text-field {
  flex: 1 1 180px;
}

.song-assign__others {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

@container (max-width: 700px) {
  .song-assign {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
