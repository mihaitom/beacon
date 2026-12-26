<template>
  <section class="beacon-panel sound-sum">
    <div class="sound-sum__bar" aria-hidden="true">
      <span
        v-for="{ key, count } in parts"
        :key="key"
        :class="`sound-sum__part sound-sum__part--${key}`"
        :style="{ flexGrow: count }"
      />
    </div>
    <ul class="sound-sum__legend">
      <li v-for="{ key, text } in parts" :key="key" class="text-body-small">
        <span :class="`sound-sum__dot sound-sum__part--${key}`" />
        {{ text }}
      </li>
    </ul>
    <div v-if="status.other" class="sound-sum__act">
      <div class="sound-sum__text">
        <h2 class="text-title-medium">{{ $t('tools.sound.assign') }}</h2>
        <p class="text-body-medium text-medium-emphasis">{{ $t('tools.sound.assignText') }}</p>
      </div>
      <v-btn
        color="primary"
        variant="flat"
        rounded="pill"
        prepend-icon="mdi-auto-fix"
        :to="{ name: 'sound-songs' }"
      >
        {{ $t('tools.sound.assignGo') }}
      </v-btn>
    </div>
  </section>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { SoundCheckStatus } from '@/services/connect/soundCheck'

type Part = 'fine' | 'different' | 'unknown' | 'unreadable'

/** What the check by sound made of the library, as one bar, and the way to
 * put it all right at once. */
export default {
  name: 'SoundCheckSummary',
  props: {
    status: { type: Object as PropType<SoundCheckStatus>, required: true },
  },
  computed: {
    parts(): { key: Part; count: number; text: string }[] {
      const { checked, other, unknown, unreadable } = this.status
      const counts: Record<Part, number> = {
        fine: Math.max(0, checked - other - unknown - unreadable),
        different: other,
        unknown,
        unreadable,
      }
      return (Object.entries(counts) as [Part, number][])
        .filter(([, count]) => count)
        .map(([key, count]) => ({
          key,
          count,
          text: this.$t(`tools.sound.${key}`, { n: this.$n(count) }, count),
        }))
    },
  },
}
</script>

<style scoped>
.sound-sum {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.sound-sum__bar {
  display: flex;
  gap: 3px;
  height: 12px;
}

/* A few among tens of thousands still have to be seen. */
.sound-sum__part {
  flex: 1 1 0;
  min-width: 6px;
  border-radius: 3px;
}

.sound-sum__part:first-child {
  border-radius: 6px 3px 3px 6px;
}

.sound-sum__part:last-child {
  border-radius: 3px 6px 6px 3px;
}

.sound-sum__part--fine {
  background: rgb(var(--v-theme-success));
}

.sound-sum__part--different {
  background: rgb(var(--v-theme-error));
}

.sound-sum__part--unknown {
  background: rgba(var(--v-theme-on-surface), 0.3);
}

.sound-sum__part--unreadable {
  background: rgb(var(--v-theme-warning));
}

.sound-sum__legend {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 20px;
  margin: 0;
  padding: 0;
  list-style: none;
  font-variant-numeric: tabular-nums;
}

.sound-sum__dot {
  display: inline-block;
  width: 8px;
  height: 8px;
  margin-right: 4px;
  border-radius: 50%;
}

.sound-sum__act {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 20px;
  margin-top: 4px;
  padding-top: 16px;
  border-top: 1px solid var(--beacon-hairline);
}

.sound-sum__text {
  flex: 1 1 320px;
}

.sound-sum__text > p {
  max-width: 80ch;
}
</style>
