<template>
  <ul class="beacon-panel beacon-panel--flush move-in-list">
    <li v-for="row in rows" :key="row.key" class="move-in-list__item">
      <!-- A label only where there is something to tick. -->
      <component :is="choice ? 'label' : 'div'" class="move-in-list__row">
        <v-checkbox-btn
          v-if="choice"
          :model-value="isOn(row.key)"
          :indeterminate="isPartly(row.key)"
          color="primary"
          density="compact"
          class="move-in-list__check"
          @update:model-value="toggle(row.key, $event)"
        />
        <v-icon :icon="row.icon" size="18" class="move-in-list__icon" />
        <div class="move-in-list__text">
          <span class="text-body-medium">{{ $t(`settings.moveIn.kinds.${row.key}`) }}</span>
          <span v-if="row.what" class="text-body-small text-medium-emphasis">{{ row.what }}</span>
        </div>
        <span v-if="row.value" class="text-body-large move-in-list__figure">
          {{ $n(row.value) }}
        </span>
        <v-btn
          v-if="row.key === 'playlists'"
          :icon="listsOpen ? 'mdi-chevron-up' : 'mdi-chevron-down'"
          :aria-label="$t('settings.moveIn.showPlaylists')"
          :aria-expanded="listsOpen"
          variant="text"
          size="small"
          density="comfortable"
          @click.prevent="listsOpen = !listsOpen"
        />
      </component>
      <ul v-if="row.key === 'playlists' && listsOpen" class="move-in-list__playlists">
        <li v-for="list in report.playlists" :key="list.ref">
          <component
            :is="choice ? 'label' : 'div'"
            class="move-in-list__row move-in-list__row--sub"
          >
            <v-checkbox-btn
              v-if="choice"
              :model-value="choice.playlists.includes(list.ref)"
              color="primary"
              density="compact"
              class="move-in-list__check"
              @update:model-value="togglePlaylist(list.ref, $event)"
            />
            <div class="move-in-list__text">
              <span class="text-body-medium move-in-list__name">{{ list.name }}</span>
              <span v-if="list.asSongs" class="text-body-small text-medium-emphasis">
                {{ $t('settings.moveIn.asSongs') }}
              </span>
            </div>
            <span class="text-body-small text-medium-emphasis">
              {{ $t('settings.moveIn.songCount', { count: $n(list.songs) }, list.songs) }}
            </span>
          </component>
        </li>
      </ul>
    </li>
  </ul>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { MoveInChoice, MoveInReport } from '@/services/connect/ownLibrary'

type Key = keyof MoveInChoice

interface Row {
  key: Key
  icon: string
  /** 0 for what has no count. */
  value: number
  what?: string
}

/** What moving in brings, kind by kind: to choose from with `choice` (after
 * a check), only to read without it (once done). */
export default {
  name: 'MoveInList',
  props: {
    report: { type: Object as PropType<MoveInReport>, required: true },
    choice: { type: Object as PropType<MoveInChoice | null>, default: null },
  },
  emits: {
    'update:choice': (choice: MoveInChoice) => typeof choice === 'object',
  },
  data() {
    return { listsOpen: false }
  },
  computed: {
    rows(): Row[] {
      const r = this.report
      const b = r.beacon
      const rows: Row[] = [
        { key: 'favourites', icon: 'mdi-heart-outline', value: r.favourites },
        { key: 'ratings', icon: 'mdi-star-outline', value: r.ratings },
        { key: 'plays', icon: 'mdi-history', value: r.plays || b?.plays || 0, what: this.plays },
        {
          key: 'playlists',
          icon: 'mdi-playlist-music',
          value: r.playlists.length,
          what: this.asSongs,
        },
        { key: 'bookmarks', icon: 'mdi-bookmark-outline', value: r.bookmarks },
        {
          key: 'queue',
          icon: 'mdi-playlist-play',
          value: r.queue,
          what: this.$t('settings.moveIn.queueHint'),
        },
        { key: 'radioStations', icon: 'mdi-radio', value: r.radioStations },
      ]
      const found = rows.filter((row) => row.value > 0)
      if (this.settings) {
        found.push({ key: 'settings', icon: 'mdi-tune', value: 0, what: this.settings })
      }
      if (b?.castRules) {
        found.push({
          key: 'castRules',
          icon: 'mdi-cast',
          value: 0,
          what: this.$t('settings.moveIn.castRulesHint'),
        })
      }
      return found
    },
    plays(): string {
      const { plays, playedSongs, beacon } = this.report
      const parts: string[] = []
      if (plays) {
        const count = this.$n(playedSongs)
        parts.push(this.$t('settings.moveIn.playsOfSongs', { count }, playedSongs))
      }
      if (beacon?.plays) {
        const count = this.$n(beacon.plays)
        parts.push(this.$t('settings.moveIn.playsDated', { count }, beacon.plays))
      }
      return parts.join(', ')
    },
    asSongs(): string {
      const count = this.report.playlists.filter((list) => list.asSongs).length
      if (!count) return ''
      return this.$t('settings.moveIn.playlistsAsSongs', { count: this.$n(count) }, count)
    },
    /** What goes with the settings' tick, '' when there is nothing. */
    settings(): string {
      const b = this.report.beacon
      if (!b) return ''
      const parts: string[] = []
      if (b.settings) parts.push(this.$t('settings.moveIn.settingsParts.settings'))
      if (b.lyrics) {
        const count = this.$n(b.lyrics)
        parts.push(this.$t('settings.moveIn.settingsParts.lyrics', { count }, b.lyrics))
      }
      if (b.presets) {
        const count = this.$n(b.presets)
        parts.push(this.$t('settings.moveIn.settingsParts.presets', { count }, b.presets))
      }
      return parts.join(', ')
    },
  },
  methods: {
    isOn(key: Key): boolean {
      const value = this.choice?.[key]
      return Array.isArray(value) ? value.length === this.report.playlists.length : !!value
    },
    isPartly(key: Key): boolean {
      return key === 'playlists' && !this.isOn(key) && !!this.choice?.playlists.length
    },
    change(part: Partial<MoveInChoice>) {
      if (this.choice) this.$emit('update:choice', { ...this.choice, ...part })
    },
    toggle(key: Key, on: boolean) {
      if (key === 'playlists') {
        this.change({ playlists: on ? this.report.playlists.map((list) => list.ref) : [] })
      } else {
        this.change({ [key]: on })
      }
    },
    togglePlaylist(ref: string, on: boolean) {
      const others = (this.choice?.playlists ?? []).filter((other) => other !== ref)
      this.change({ playlists: on ? [...others, ref] : others })
    },
  },
}
</script>

<style scoped>
.move-in-list,
.move-in-list__playlists {
  margin: 0;
  padding: 0;
  list-style: none;
}

.move-in-list__item + .move-in-list__item {
  border-top: 1px solid var(--beacon-hairline);
}

.move-in-list__row {
  display: flex;
  align-items: center;
  gap: 12px;
  min-height: 48px;
  padding: 6px 14px;
}

.move-in-list label.move-in-list__row {
  cursor: pointer;
}

.move-in-list__row--sub {
  min-height: 36px;
  padding-block: 2px;
  padding-left: 30px;
}

.move-in-list__playlists {
  max-height: 260px;
  padding-bottom: 8px;
  overflow-y: auto;
}

.move-in-list__check {
  flex: none;
}

.move-in-list__icon {
  flex: none;
  opacity: 0.6;
}

.move-in-list__text {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
}

.move-in-list__name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.move-in-list__figure {
  flex: none;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
</style>
