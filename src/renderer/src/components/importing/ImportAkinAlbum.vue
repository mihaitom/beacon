<template>
  <section class="beacon-panel import-akin">
    <div class="import-akin__head">
      <div class="import-akin__text">
        <h2 class="text-title-medium">{{ $t('importing.parts.akin', { name: otherName }) }}</h2>
        <p class="text-body-medium text-medium-emphasis">{{ $t('importing.parts.akinWhy') }}</p>
      </div>
      <v-btn
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-call-merge"
        :aria-label="`${$t('importing.parts.join')}: ${otherName}`"
        :disabled="busy"
        @click="$emit('join')"
      >
        {{ $t('importing.parts.join') }}
      </v-btn>
    </div>

    <div class="import-akin__albums">
      <div v-for="side in sides" :key="side.key" class="import-akin__side">
        <span class="import-akin__dot" :class="`import-akin__dot--${side.key}`" />
        <div class="import-akin__text">
          <p class="text-body-medium import-akin__name">{{ side.name }}</p>
          <p class="text-body-small text-medium-emphasis">
            <template v-if="side.key === 'mine'">{{ $t('importing.parts.thisAlbum') }} · </template>
            <template v-if="side.songs">
              {{ $t('tagging.match.songCount', { n: $n(side.songs) }, side.songs) }} ·
            </template>
            {{ side.folder }}
          </p>
        </div>
      </div>
    </div>

    <template v-if="discs.length">
      <p v-if="fits" class="text-body-medium">{{ $t('importing.parts.fits') }}</p>
      <!-- The sentence above says it in words. -->
      <div class="import-akin__discs" aria-hidden="true">
        <div v-for="disc in discs" :key="disc.disc" class="import-akin__disc">
          <span v-if="discs.length > 1" class="text-body-small text-medium-emphasis">
            {{ $t('importing.parts.disc', { n: disc.disc }) }}
          </span>
          <span class="import-akin__numbers">
            <span
              v-for="number in disc.numbers"
              :key="number.track"
              class="text-body-small import-akin__number"
              :class="`import-akin__number--${number.of}`"
              :title="number.title"
            >
              {{ number.track }}
            </span>
          </span>
        </div>
      </div>
    </template>

    <template v-if="theirs.length">
      <v-btn
        variant="text"
        size="small"
        rounded="pill"
        :append-icon="open ? 'mdi-chevron-up' : 'mdi-chevron-down'"
        :aria-expanded="open"
        class="import-akin__more"
        @click="open = !open"
      >
        {{ $t(open ? 'importing.parts.hideSongs' : 'importing.parts.showSongs') }}
      </v-btn>
      <ol v-if="open" class="text-body-small import-akin__songs">
        <li v-for="song in theirs" :key="song.id">{{ lineOf(song) }}</li>
      </ol>
    </template>
  </section>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { ImportAkin } from '@/services/connect/importing'
import type { TagFile } from '@/services/connect/tagging'
import { fileName, inTrackOrder, placeOf, valueText } from '@/services/library/tagEditing'

type Song = Pick<TagFile, 'id' | 'path' | 'fields'>
type Side = 'mine' | 'theirs' | 'both'

interface Numbered {
  track: number
  of: Side
  title: string
}

/** An album in the import folder the open one may belong with. Both can
 * have the same name and folder, so what tells is which numbers each has. */
export default {
  name: 'ImportAkinAlbum',
  props: {
    akin: { type: Object as PropType<ImportAkin>, required: true },
    /** The open album: its name, folder and songs. */
    name: { type: String, required: true },
    folder: { type: String, required: true },
    files: { type: Array as PropType<Song[]>, required: true },
    busy: { type: Boolean, default: false },
  },
  emits: { join: () => true },
  data() {
    return { open: false }
  },
  computed: {
    otherName(): string {
      return this.akin.name || this.$t('tagging.unnamed')
    },
    theirs(): Song[] {
      return inTrackOrder(this.akin.songs ?? [])
    },
    sides() {
      const at = (folder: string) => folder || this.$t('importing.parts.top')
      return [
        {
          key: 'mine',
          name: this.name || this.$t('tagging.unnamed'),
          songs: this.files.length,
          folder: at(this.folder),
        },
        {
          key: 'theirs',
          name: this.otherName,
          songs: this.theirs.length,
          folder: at(this.akin.folder),
        },
      ]
    },
    /** Which album each number comes from; empty where one names none, as
     * then nothing can be said. */
    discs(): { disc: number; numbers: Numbered[] }[] {
      const discs = new Map<number, Map<number, Numbered>>()
      const albums: [Side, Song[]][] = [
        ['mine', this.files],
        ['theirs', this.theirs],
      ]
      for (const [of, songs] of albums) {
        const places = songs.map((song) => ({ song, place: placeOf(song) }))
        if (!places.length || places.some(({ place }) => !place)) return []
        for (const { song, place } of places) {
          const { disc, track } = place!
          const numbers = discs.get(disc) ?? new Map<number, Numbered>()
          discs.set(disc, numbers)
          const there = numbers.get(track)
          const title = this.titleOf(song)
          numbers.set(track, {
            track,
            of: there && there.of !== of ? 'both' : of,
            title: there ? `${there.title} / ${title}` : title,
          })
        }
      }
      return [...discs]
        .sort(([a], [b]) => a - b)
        .map(([disc, numbers]) => ({
          disc,
          numbers: [...numbers.values()].sort((a, b) => a.track - b.track),
        }))
    },
    fits(): boolean {
      return this.discs.every(({ numbers }) => numbers.every(({ of }) => of !== 'both'))
    },
  },
  methods: {
    titleOf(song: Song): string {
      return valueText(song.fields.title) || fileName(song.path)
    },
    lineOf(song: Song): string {
      const place = placeOf(song)
      if (!place) return this.titleOf(song)
      const number = this.discs.length > 1 ? `${place.disc}-${place.track}` : place.track
      return `${number} ${this.titleOf(song)}`
    },
  },
}
</script>

<style scoped>
.import-akin {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.import-akin__head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: 8px 24px;
}

.import-akin__text {
  flex: 1 1 240px;
  min-width: 0;
  overflow-wrap: anywhere;
}

.import-akin__albums {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 10px 24px;
}

.import-akin__side {
  display: flex;
  gap: 10px;
}

.import-akin__name {
  font-weight: 600;
}

.import-akin__dot {
  flex: none;
  width: 10px;
  height: 10px;
  margin-top: 6px;
  border-radius: 3px;
}

.import-akin__discs {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.import-akin__disc {
  display: flex;
  align-items: baseline;
  gap: 12px;
}

.import-akin__disc > :first-child:not(.import-akin__numbers) {
  flex: none;
  min-width: 3em;
}

.import-akin__numbers {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.import-akin__number {
  min-width: 26px;
  padding: 2px 4px;
  border-radius: 6px;
  font-variant-numeric: tabular-nums;
  text-align: center;
}

.import-akin__dot--mine,
.import-akin__number--mine {
  background: rgba(var(--v-theme-on-surface), 0.14);
}

.import-akin__dot--theirs,
.import-akin__number--theirs {
  background: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-on-primary));
}

.import-akin__number--both {
  background: rgb(var(--v-theme-warning));
  color: rgb(var(--v-theme-on-warning));
}

.import-akin__more {
  align-self: flex-start;
}

.import-akin__songs {
  columns: 260px;
  margin: 0;
  padding: 0;
  list-style: none;
}
</style>
