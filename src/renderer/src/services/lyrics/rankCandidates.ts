import type { LyricSearchResult } from '@/services/connect/types'

/** How exactly a sheet is timed, the best first. `other` is whatever does not
 * fit the song, however it is timed. */
export type CandidateTier = 'words' | 'lines' | 'plain' | 'unknown' | 'other'

export interface RankedCandidate extends LyricSearchResult {
  /** Seconds longer (+) or shorter (-) than the song, null if unknown. */
  lengthOff: number | null
}

export interface CandidateGroup {
  tier: CandidateTier
  /** The best of every provider, filled up to one row. */
  front: RankedCandidate[]
  rest: RankedCandidate[]
}

// Both as connect has them for the automatic choice (DURATION_TOLERANCE_S in
// lyrics/shared.py, MATCH_THRESHOLD in lyrics/lookup.py), so that it takes
// nothing that is listed here as not fitting.
const LENGTH_TOLERANCE_S = 5
const MATCH_THRESHOLD = 0.55

const TIERS: CandidateTier[] = ['words', 'lines', 'plain', 'unknown', 'other']

const FRONT_SIZE = 4

export function lengthIsOff(candidate: RankedCandidate): boolean {
  return Math.abs(candidate.lengthOff ?? 0) > LENGTH_TOLERANCE_S
}

function tierOf(candidate: RankedCandidate): CandidateTier {
  if (lengthIsOff(candidate) || candidate.score > MATCH_THRESHOLD) return 'other'
  if (candidate.hasWords) return 'words'
  if (candidate.isSync == null) return 'unknown'
  return candidate.isSync ? 'lines' : 'plain'
}

/** Names first, then length. Names only roughly: an apostrophe written
 * another way is a few hundredths, and says less than a second of length. */
function byFit(a: RankedCandidate, b: RankedCandidate): number {
  return (
    Math.round(a.score * 5) - Math.round(b.score * 5) ||
    Math.abs(a.lengthOff ?? LENGTH_TOLERANCE_S) - Math.abs(b.lengthOff ?? LENGTH_TOLERANCE_S) ||
    a.score - b.score
  )
}

function group(tier: CandidateTier, candidates: RankedCandidate[]): CandidateGroup {
  const ranked = [...candidates].sort(byFit)
  const firstOfProvider = ranked.filter(
    (candidate, i) => ranked.findIndex((other) => other.source === candidate.source) === i,
  )
  const others = ranked.filter((candidate) => !firstOfProvider.includes(candidate))
  const front = [...firstOfProvider, ...others.slice(0, FRONT_SIZE - firstOfProvider.length)]
  return {
    tier,
    front: front.sort(byFit),
    rest: ranked.filter((candidate) => !front.includes(candidate)),
  }
}

/** Every provider's candidates as one list: by how they are timed, and
 * within that by how well they fit the song. */
export function rankCandidates(
  candidates: Record<string, LyricSearchResult[]>,
  songDuration: number | null | undefined,
): CandidateGroup[] {
  const all = Object.entries(candidates).flatMap(([source, results]) =>
    results.map((result) => ({
      ...result,
      source,
      lengthOff:
        result.duration == null || !songDuration
          ? null
          : Math.round(result.duration - songDuration),
    })),
  )
  return TIERS.map((tier) =>
    group(
      tier,
      all.filter((candidate) => tierOf(candidate) === tier),
    ),
  ).filter(({ front }) => front.length > 0)
}
