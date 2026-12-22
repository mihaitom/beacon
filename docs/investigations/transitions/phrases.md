# Where a transition falls in the songs' sections

**Status:** FIXED 2026-12-21, by measurement; not heard.

The planner lines up beats and bars but knew nothing of verses and choruses.
Measured against the sections people marked in well-known songs (the Harmonix
set, lined up with the test library as in
[finding the one](finding-the-one.md)), at 8 bars, for songs whose bars were
found right:

- **The outgoing song is mostly fine already.** 61 % of the overlaps end
  exactly on a section boundary (70 songs), since songs end with one.
- **The incoming song was not.** The bass swap, where it takes over, fell on a
  boundary in 41 % of 76 songs, and on a phrase line (a whole number of fours
  of bars from the nearest boundary) in 59 %.

## What was built

`find_phrase()` in `core/downbeat.py`: which bar of every four differs most
from the one before. The swap moves by up to two bars onto the nearest phrase
of the incoming song, by letting it come in for 3 to 6 bars instead of 4. The
old song still ends where it did, and still goes within two bars of the swap.
Where the incoming singing is known and in reach, that decides, as before.

|                       | before | after |
| --------------------- | ------ | ----- |
| swap on a phrase line | 59 %   | 83 %  |
| swap on a boundary    | 41 %   | 54 %  |

18 songs better, none worse, two thirds unchanged. The songs' offsets were
found by the changes in sound at their boundaries, so songs whose sections
are hard to hear are missing here and the real gain may be smaller.

## Ruled out

- **Finding single boundaries.** The largest change in the stretch is a
  boundary in 70 % of the incoming and 51 % of the outgoing songs. Which bar
  of every four they start on is right in 93 % and 78 %.
- **The same for the outgoing song's end**: 3 better, 3 worse with the same
  threshold, 6 and 8 without one. It ends right too often to gain anything.
- **Comparing longer stretches** (two or four bars either side), and fills or
  crashes on the bar line: all worse than one bar against the last.
