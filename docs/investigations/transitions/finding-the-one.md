# The bars of a beatmix do not line up

**Status:** FIXED 2026-12-21, on the strength of the measurement; the
listening round leans the same way but is too small to prove anything.

A beatmix lines the two songs up on their downbeats and swaps the basses on
one. The notes to [the pop and rock case](beatmix-pop-rock-hip-hop.md) already
said the downbeat's confidence is low almost everywhere and that nobody had
checked whether it is right.

## Measured against bars people marked

The Harmonix set has beats, bars and sections marked by hand for 912
well-known songs, without the audio. 274 of them were in the test library,
165 at nearly the same length. Its times start with the recording it was made
from, so each song's offset had to be found: beat by beat around where the
sound starts, taking the one where the marked section boundaries fall on the
largest changes in the sound. Songs where no offset stood out were dropped;
115 were left. The kick was not used for this, since it is what was tested.

The old rule took the beat with the most kick as the one. Over the stretches a
transition looks at (60 s at either end, and two more from the middle):

|                                                       | old  | new  |
| ----------------------------------------------------- | ---- | ---- |
| the one is right (349 stretches)                      | 58 % | 87 % |
| ... at the start of a song                            | 62 % | 87 % |
| ... at the end                                        | 58 % | 83 % |
| both songs right, over 2473 pairs that make a beatmix | 23 % | 49 % |
| the lights' bars right (49 whole songs)               | 39 % | 69 % |

The pairs' numbers are low for both because a grid at double or half the
marked tempo counts as wrong there, though it can mix well.

Tempo and beat are not the problem: 96 of 109 trusted grids at the start of a
song were on the marked beats. Refused grids are rare here too, 11 of 229.

## What tells the one

Alone, each of these picks the right beat of four in so many stretches: the
kick 57 %, the jump of the bass level 67 %, a change of chords 67-68 %, of the
whole sound 70 %, **of the bass note 77 %**. Snare and full onsets say nothing
(11-13 %): they sit on two and four.

`core/downbeat.py` adds up five of them. All count the same: weights fitted on
the songs came out no better on songs they were not fitted on (87 %).

## Ruled out

- **All twelve features at all four positions of the bar**, fitted: 85 %.
- **More weight on the kick**: no gain at 1.5 or 2, and 85 % at 3.
- **Counting only a note that arrives, not one that dies away**, and a floor
  under quiet bass: no difference beyond a stretch or two.

A song that is drums alone gives the bass and chords nothing to say; their
noise is kept from being scaled up to a full vote (`_LEAST_SPREAD`).

## Listening (2026-12-21)

Eight pairs, blind, the same transition with the old and the new downbeat, all
picked where the marks say old wrong and new right. **New 4, old 2, even 2**:
no more than chance could give, and the listener says they do not trust their
ear with this. So what carries the change is the marked bars, not this round.
Lost: Suspicious Minds into Poker Face, and Realize into Halfway Gone.
Not looked into why.

## Next

Sections: the marks could also show whether the overlap ends at the end of a
section, which nothing looks at so far.
