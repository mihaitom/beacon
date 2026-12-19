<template>
  <!-- One card per household, side by side; on a phone one below the
     - other. No lines: what each friend listens with and whose servers it
     - reaches is on its card, readable however the friends are connected. -->
  <div class="friends-figure">
    <div class="friends-figure__grid">
      <div v-for="friend in friends" :key="friend.id" class="friends-figure__card">
        <div class="friends-figure__head">
          <span class="friends-figure__avatar">
            <v-icon icon="mdi-account-outline" size="18" />
          </span>
          <span class="friends-figure__text">
            <span class="friends-figure__name">{{ friend.name }}</span>
            <span class="text-body-small text-medium-emphasis">{{ friend.sub }}</span>
          </span>
        </div>

        <div class="friends-figure__label">Shares</div>
        <div class="friends-figure__shares">
          <figure-icon :icon="friend.shares.icon" :size="16" />
          {{ friend.shares.name }}
        </div>

        <div class="friends-figure__label">Listens with</div>
        <div class="friends-figure__player">
          <figure-icon :icon="friend.listensWith.icon" :size="16" />
          <span class="friends-figure__text">
            <span class="friends-figure__player-name">{{ friend.listensWith.name }}</span>
            <span class="text-body-small text-medium-emphasis">{{ friend.listensWith.sub }}</span>
          </span>
        </div>

        <div class="friends-figure__label">{{ friend.reachesHead }}</div>
        <div class="friends-figure__chips">
          <span v-for="source in friend.reaches" :key="source.name" class="friends-figure__chip">
            <figure-icon :icon="source.icon" :size="14" />
            {{ source.name }}
          </span>
        </div>
      </div>
    </div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import FigureIcon from './FigureIcon.vue'
import type { FriendCard } from './figure'

/** Friends sharing their music between their servers, for the help
 * (docs/styleguide.md, Figures): where the setup figure's single box in the
 * middle does not exist. */
export default {
  name: 'FriendsFigure',
  components: { FigureIcon },
  props: {
    friends: { type: Array as PropType<FriendCard[]>, required: true },
  },
}
</script>

<style scoped>
.friends-figure {
  container-type: inline-size;
}

.friends-figure__grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
}

/* The cards share their rows, so that each section starts at the same
 * height on all three, whatever wraps in one of them. */
.friends-figure__card {
  display: grid;
  grid-row: span 7;
  grid-template-rows: subgrid;
  align-content: start;
  row-gap: 6px;
  min-width: 0;
  padding: 10px;
  border-radius: 12px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.08);
  background: rgba(var(--v-theme-on-surface), 0.035);
}

.friends-figure__head {
  display: flex;
  align-items: center;
  gap: 10px;
  align-self: start;
  margin-bottom: 4px;
}

.friends-figure__avatar {
  flex: none;
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  border-radius: 50%;
  background: rgba(var(--v-theme-primary), 0.14);
  color: rgb(var(--v-theme-primary));
}

.friends-figure__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.friends-figure__name {
  font-weight: 600;
  line-height: 1.25;
}

.friends-figure__label {
  margin-top: 4px;
  font-size: 0.72rem;
  font-weight: 600;
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: rgba(var(--v-theme-on-surface), 0.5);
}

.friends-figure__shares {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 8px;
  border-radius: 8px;
  border: 1px solid rgba(var(--v-theme-primary), 0.45);
  background: rgba(var(--v-theme-primary), 0.06);
  font-size: 0.8125rem;
  font-weight: 600;
}

.friends-figure__player {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 6px 8px;
  border-radius: 8px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
}

.friends-figure__player .figure-icon {
  margin-top: 2px;
}

.friends-figure__player-name {
  font-size: 0.8125rem;
  font-weight: 600;
  line-height: 1.3;
}

.friends-figure__chips {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 6px;
}

.friends-figure__chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 0.75rem;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.8);
}

@container (max-width: 560px) {
  .friends-figure__grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .friends-figure__card {
    grid-row: auto;
    grid-template-rows: none;
  }
}
</style>
