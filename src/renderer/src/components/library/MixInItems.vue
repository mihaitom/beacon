<template>
  <!-- The two ways to mix a song in by hand, for the playback section of a
   - song's menu, each with how long it takes to be heard. Only there while
   - something plays with Crossfade on. A right-click menu has them one level
   - down, in MixInSubmenu.vue. -->
  <template v-if="playbackStore.mixInAvailable">
    <v-list-item
      v-for="kind in kinds"
      :key="kind"
      :disabled="!playbackStore.mixInReady(kind, queueIndex)"
      @click="$emit('mix-in', kind)"
    >
      <template #prepend><v-icon :icon="icons[kind]" :size="iconSize" /></template>
      <v-list-item-title>{{ $t(`player.mixIn.${kind}`) }}</v-list-item-title>
      <v-list-item-subtitle class="mix-in__note">{{
        $t(`player.mixIn.wait.${playbackStore.mixInWait(kind)}`)
      }}</v-list-item-subtitle>
      <v-list-item-subtitle v-if="kind === 'beatmix'" class="mix-in__note">{{
        $t('player.mixIn.beatmixNote')
      }}</v-list-item-subtitle>
    </v-list-item>
  </template>
</template>

<script lang="ts">
import { usePlaybackStore } from '@/stores/playback'
import { MIX_IN_KINDS } from '@/stores/transitions'

export default {
  name: 'MixInItems',
  props: {
    /** The song's place in the queue, in the queue's own menu. */
    queueIndex: { type: Number, default: -1 },
    iconSize: { type: String, default: 'small' },
  },
  emits: ['mix-in'],
  computed: {
    playbackStore() {
      return usePlaybackStore()
    },
    kinds: () => MIX_IN_KINDS,
    icons: () => ({ crossfade: 'mdi-vector-intersection', beatmix: 'mdi-metronome' }),
  },
}
</script>

<style scoped>
/* Vuetify cuts a subtitle off after one line. */
.mix-in__note {
  -webkit-line-clamp: unset;
  white-space: normal;
}
</style>
