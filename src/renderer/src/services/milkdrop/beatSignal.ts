/** The beat a preset can follow instead of guessing at one from the bass
 * itself: connect's analysis of the song, the one the room lights play
 * along with (services/milkdrop/songBeats.ts), or the beat found in the
 * samples while there is none (liveBeats.ts). Store-free, so the party
 * guest page can carry the visualizer without it. */

export interface BeatNow {
  /** The number of the last beat by now; a new number is a new beat. */
  index: number
  /** 0-1: how strongly that beat is heard - 0 through a breakdown. */
  strength: number
  /** While the drums break in after a long hush: how many of their hits
   * have been heard. They are off the beat, so they are counted apart. */
  entry?: number
  /** During that hush: the seconds since it began, and until it is over. */
  hush?: { since: number; left: number }
  /** In a pause of the beat known to be a long one, whatever single beats
   * are heard in it. Only from a song's analysis. */
  rest?: boolean
}

/** Handed to the preset's frame equations as `globalThis.beaconBeat`,
 * read the way the jumps hand theirs (fractalZoomJumps.ts). Null leaves a
 * preset to its own beat detection. */
export function showBeat(beat: BeatNow | null): void {
  ;(globalThis as { beaconBeat?: BeatNow | null }).beaconBeat = beat
}
