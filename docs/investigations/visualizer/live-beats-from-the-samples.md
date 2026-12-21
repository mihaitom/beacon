# Milkdrop flashes beside the beat where there is no song analysis

**Status:** OPEN - built 2026-12-21, not yet watched in the running app with music.

## What was seen

Beacon's own presets flash on the beats of connect's song analysis. Radio, the
party guest page and a song still being analysed have none, and the presets
then went by the bass: a flash whenever it is 1.3 times its own average and
rising.

Measured on 64 songs picked at random from a large library (75 s each, from
0:45), against the beats connect's analysis hears in them: the bass rule
catches 86-88 % of the beats, but only 43-47 % of its flashes are on one.

## What was done

`services/milkdrop/liveBeats.ts` finds the beat in the samples Milkdrop draws:
onsets, a tempo by autocorrelation over the last six seconds, then a grid the
flashes fall on. Without a clear tempo the strong onsets flash.

The numbers were tuned on the first 29 songs only; the other 35 are the test.
F1 weighs flashes on a beat against beats caught.

|                   | F1, tuning songs | F1, new songs | flashes on a beat, new songs |
| ----------------- | ---------------- | ------------- | ---------------------------- |
| Bass rule         | 0.56             | 0.60          | 47 %                         |
| Live, local       | 0.75             | 0.69          | 68 %                         |
| Live, cast (43/s) | 0.73             | 0.67          | 65 %                         |

It is no free win: it catches fewer beats (73 % instead of 86 % of the new
songs'), and 8 of the 35 new songs come out worse than before, 9 with a cast's
samples. The reference is itself an analysis, not a person tapping along, so
the numbers compare the two rules and say little about either alone.

Cost: about 0.04 ms a frame, 0.5 ms twice a second for the tempo.

## Ruled out

- **A Hann window for Butterchurn's own spectrum.** It has none, and a pure
  55 Hz tone does leak into its mids and highs. On real songs its bands follow
  the loudness of the same band slightly better without the window (bass 0.90
  against 0.86), and the bass rule got worse with it.
- **Finer samples than 8 bit.** No difference in any band.
- **A pause after each flash.** 0.59 instead of 0.56 on the tuning songs.
- **Onsets without a grid.** 0.62 on the half of the tuning songs they were
  tuned on.
