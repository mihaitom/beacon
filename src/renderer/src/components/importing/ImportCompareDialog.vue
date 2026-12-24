<template>
  <v-dialog v-model="shown" max-width="1100" scrollable>
    <v-card class="beacon-dialog">
      <v-card-title>{{ $t('importing.parts.title') }}</v-card-title>
      <v-card-text class="import-compare">
        <p class="text-body-medium text-medium-emphasis">{{ $t('importing.parts.how') }}</p>
        <p v-if="failure || unread" class="text-body-medium text-error" role="alert">
          {{ failure || unread }}
        </p>
        <div v-if="loading" class="import-compare__waiting" role="status">
          <v-progress-circular indeterminate color="primary" :aria-label="$t('common.loading')" />
        </div>
        <table v-else-if="parts.length" class="import-compare__table">
          <thead>
            <tr>
              <th scope="col" class="text-body-small import-compare__number">
                {{ $t('importing.parts.number') }}
              </th>
              <th
                v-for="part in parts"
                :key="part.id"
                scope="col"
                class="import-compare__album"
                :class="{ 'import-compare__out': !picked.includes(part.id) }"
              >
                <div class="import-compare__head">
                  <span class="import-compare__cover"
                    ><edition-image :release="part.release"
                  /></span>
                  <div class="import-compare__text">
                    <p class="text-body-medium import-compare__name">{{ part.name }}</p>
                    <p class="text-body-small text-medium-emphasis">{{ part.line }}</p>
                    <p class="text-body-small text-medium-emphasis">{{ part.folder }}</p>
                  </div>
                </div>
                <!-- Of two, both are meant. -->
                <v-checkbox-btn
                  v-if="parts.length > 2"
                  v-model="picked"
                  :value="part.id"
                  :label="$t('importing.parts.pick')"
                  :aria-label="`${$t('importing.parts.pick')}: ${part.name}`"
                  :disabled="busy"
                  color="primary"
                  density="compact"
                />
              </th>
            </tr>
          </thead>
          <tbody v-for="disc in discs" :key="disc.disc">
            <tr v-if="disc.disc && discs.length > 1">
              <th
                :colspan="parts.length + 1"
                scope="rowgroup"
                class="eyebrow-label import-compare__disc"
              >
                {{ $t('importing.parts.disc', { n: disc.disc }) }}
              </th>
            </tr>
            <tr v-for="row in disc.rows" :key="row.track">
              <th scope="row" class="text-body-small text-medium-emphasis import-compare__number">
                {{ row.track || '' }}
              </th>
              <td
                v-for="(titles, i) in row.titles"
                :key="i"
                class="text-body-medium"
                :class="{
                  'import-compare__has': titles.length,
                  'import-compare__out': !picked.includes(parts[i]!.id),
                }"
              >
                <p v-for="(title, n) in titles" :key="n">{{ title }}</p>
              </td>
            </tr>
          </tbody>
        </table>
      </v-card-text>
      <v-card-actions>
        <v-btn variant="text" @click="shown = false">{{ $t('common.close') }}</v-btn>
        <v-spacer />
        <v-btn variant="text" :disabled="!decidable" @click="apart">
          {{ $t('importing.parts.apart') }}
        </v-btn>
        <v-btn
          variant="text"
          color="primary"
          :disabled="!decidable"
          :loading="busy"
          @click="$emit('join', picked)"
        >
          {{ $t('importing.parts.join') }}
        </v-btn>
      </v-card-actions>
    </v-card>
    <ask-dialog ref="ask" />
  </v-dialog>
</template>

<script lang="ts">
import AskDialog from '@/components/AskDialog.vue'
import EditionImage from './EditionImage.vue'
import { describeImportError, getImportAlbum, type ImportAlbum } from '@/services/connect/importing'
import type { TagFile } from '@/services/connect/tagging'
import { fileName, inTrackOrder, placeOf, valueText } from '@/services/library/tagEditing'
import { useImportingStore } from '@/stores/importing'

type Song = Pick<TagFile, 'id' | 'path' | 'fields'>

interface Part {
  id: string
  name: string
  line: string
  folder: string
  release: string
  songs: Song[]
}

interface Disc {
  /** 0 for songs that name no number. */
  disc: number
  rows: { track: number; titles: string[][] }[]
}

/** Albums of the import folder that may be one, side by side and song by
 * song: what one lacks and the other has is what tells. Its user does what
 * is decided, and closes it. */
export default {
  name: 'ImportCompareDialog',
  components: { AskDialog, EditionImage },
  props: {
    /** What was decided is being done. */
    busy: { type: Boolean, default: false },
    /** Why that came to nothing. */
    failure: { type: String, default: '' },
  },
  emits: {
    join: (ids: string[]) => ids.length > 1,
    apart: (ids: string[]) => ids.length > 1,
  },
  data() {
    return {
      shown: false,
      loading: false,
      unread: '',
      parts: [] as Part[],
      picked: [] as string[],
      asked: 0,
    }
  },
  computed: {
    decidable(): boolean {
      return !this.busy && !this.loading && this.picked.length > 1
    },
    discs(): Disc[] {
      const discs = new Map<number, Map<number, string[][]>>()
      this.parts.forEach(({ songs }, i) => {
        for (const song of inTrackOrder(songs)) {
          const { disc, track } = placeOf(song) ?? { disc: 0, track: 0 }
          const rows = discs.get(disc) ?? new Map<number, string[][]>()
          discs.set(disc, rows)
          const titles = rows.get(track) ?? this.parts.map(() => [])
          rows.set(track, titles)
          titles[i]!.push(valueText(song.fields.title) || fileName(song.path))
        }
      })
      return [...discs]
        .sort(([a], [b]) => (a || Infinity) - (b || Infinity))
        .map(([disc, rows]) => ({
          disc,
          rows: [...rows].sort(([a], [b]) => a - b).map(([track, titles]) => ({ track, titles })),
        }))
    },
  },
  methods: {
    /** With the albums that may belong to this one. */
    async open(id: string): Promise<void> {
      const mine = ++this.asked
      Object.assign(this, { shown: true, loading: true, unread: '', parts: [], picked: [] })
      try {
        const { album, files } = await getImportAlbum(id)
        if (mine !== this.asked) return
        const others = new Map(useImportingStore().folder?.albums.map((a) => [a.id, a]))
        this.parts = [
          this.partOf(album, files, album),
          ...(album.akin ?? []).map((other) =>
            this.partOf(other, other.songs ?? [], others.get(other.id)),
          ),
        ]
        // What the others may be missing from comes first.
        this.parts.sort((a, b) => b.songs.length - a.songs.length)
        this.picked = this.parts.map((part) => part.id)
      } catch (error) {
        if (mine === this.asked) this.unread = describeImportError(error, this.$t)
      } finally {
        if (mine === this.asked) this.loading = false
      }
    },
    close(): void {
      this.shown = false
    },
    partOf(
      { id, name, folder }: { id: string; name: string; folder: string },
      songs: Song[],
      album?: ImportAlbum,
    ): Part {
      const n = songs.length
      return {
        id,
        songs,
        name: name || this.$t('tagging.unnamed'),
        line: [album?.artist, album?.year, this.$t('tagging.match.songCount', { n: this.$n(n) }, n)]
          .filter(Boolean)
          .join(' · '),
        folder: folder || this.$t('importing.parts.top'),
        release: album?.match?.release ?? '',
      }
    },
    /** Asked first: there is no way back to the question. */
    async apart(): Promise<void> {
      const { picked } = this
      const agreed = await (this.$refs.ask as InstanceType<typeof AskDialog>).ask({
        title: this.$t('importing.parts.apartTitle'),
        lines: [this.$t('importing.parts.apartText')],
        confirm: this.$t('importing.parts.apart'),
        cancel: this.$t('common.cancel'),
      })
      if (agreed) this.$emit('apart', picked)
    },
  },
}
</script>

<style scoped>
.import-compare {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.import-compare__waiting {
  display: grid;
  place-items: center;
  padding: 48px;
}

.import-compare__table {
  width: 100%;
  table-layout: fixed;
  border-collapse: separate;
  border-spacing: 6px 3px;
}

.import-compare__number {
  width: 40px;
  font-weight: inherit;
  font-variant-numeric: tabular-nums;
  text-align: end;
  vertical-align: middle;
}

thead .import-compare__number {
  vertical-align: bottom;
}

.import-compare__album {
  padding-block-end: 8px;
  font-weight: inherit;
  text-align: start;
  vertical-align: top;
}

.import-compare__head {
  display: flex;
  gap: 12px;
}

.import-compare__cover {
  display: grid;
  flex: none;
  place-items: center;
  width: 64px;
  height: 64px;
  overflow: hidden;
  border-radius: 6px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.35);
}

.import-compare__text {
  min-width: 0;
  overflow-wrap: anywhere;
}

.import-compare__name {
  font-weight: 600;
}

.import-compare__disc {
  padding-block: 10px 2px;
  text-align: start;
}

/* A gap is drawn as one: what fills it stands out beside it. */
.import-compare__table td {
  height: 30px;
  padding: 4px 10px;
  border: 1px dashed var(--beacon-hairline);
  border-radius: 6px;
  overflow-wrap: anywhere;
}

.import-compare__table .import-compare__has {
  border: 1px solid transparent;
  background: rgba(var(--v-theme-primary), 0.16);
}

.import-compare__out {
  opacity: 0.45;
}
</style>
