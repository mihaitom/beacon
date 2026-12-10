// Which visualization Now Playing shows and which frames it needs, shared by
// the app (views/NowPlayingView.vue) and the party guest page
// (party/guestSource.ts) so the two cannot drift apart.
import { prefersReducedMotion } from '@/services/reducedMotion'

/** What the visualizer feed has to carry: the bars' bands, or for Milkdrop
 * the waveform along with them. */
export type VisualizerFeed = 'none' | 'bands' | 'waveform'

/** Where the bars read from: 'local' taps this device's own audio graph
 * (services/audioEngine.ts), 'cast' gets frames from connect
 * (services/connect/visualizer.ts). 'idle' while hidden or paused. */
export type VisualizerMode = 'local' | 'cast' | 'idle'

/** Milkdrop shows wherever the bars have something to show, but not on a
 * phone - a full-screen WebGL canvas there costs battery and heat for a
 * small picture - nor for anyone who has asked for less motion: it is
 * nothing but motion. */
export function canShowMilkdrop(barsAvailable: boolean, compact: boolean): boolean {
  return barsAvailable && !compact && !prefersReducedMotion()
}

export function barsMode(barsActive: boolean, playing: boolean, casting: boolean): VisualizerMode {
  if (!barsActive || !playing) return 'idle'
  return casting ? 'cast' : 'local'
}

/** The feed to ask for. `needed` is whether frames are worth fetching at
 * all (playing, and for the app casting, for the guest page on screen);
 * Milkdrop takes the waveform even while the bars are switched off. */
export function visualizerFeed(
  needed: boolean,
  milkdropActive: boolean,
  barsActive: boolean,
): VisualizerFeed {
  if (!needed) return 'none'
  if (milkdropActive) return 'waveform'
  return barsActive ? 'bands' : 'none'
}
