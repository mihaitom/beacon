# A cast stops while the library sorts songs (FIXED 2026-12-29)

**Symptom:** 75 minutes into a mix, a Sonos reported `ERROR_BUFFERING` and
stopped. Beacon went on showing it as playing. Every 8 seconds the log had an
"external position change", from a device that was `STOPPED` at 0:00.

Three faults, one after the other.

## 1. Sorting held the event loop

The own library had just had 6146 songs of 311 artists looked up and asked
connect where they all belong. The log shows five stalls of 1.8 to 6.1 s in
half a minute, and requests taking 1-2 s instead of 0.03 s until the speaker
gave up. The attribution is by timing and by the measurement below; the live
process was not profiled.

`look_up()` compared the songs on the loop itself. `sort()` and the reading of
the cache ran on threads, which does not help: plain Python holds the GIL
(the same as `streaming/waveform-blocks-event-loop.md`).

**Fix:** all of it runs in a process of its own with low priority
(`core/sort_worker.py`). Measured on a development machine with the real
MusicBrainz cache and 6146 of its recordings:

|        | took   | longest stall | stalls over 100 ms |
| ------ | ------ | ------------- | ------------------ |
| before | 13.3 s | 1343 ms       | 11 (6.8 s)         |
| after  | 13.9 s | 10 ms         | 0                  |

## 2. A device that stops reading was not noticed when it left

The drop detection (`core/stream_disconnect.py`) hung on the `CancelledError`
in the audio generator. That only arrives while the generator waits for audio.
A device that has stopped reading leaves it waiting at a `yield` instead, and
there nothing arrives at all when the connection ends: reproduced with a real
uvicorn, the generator lived on until the garbage collector closed it with a
`GeneratorExit`, which nobody handled. So the one case where the speaker gives
up by itself was the one not detected.

**Fix:** the response closes its generator (`_DeviceStream` in
`routes/stream.py`), and `GeneratorExit` counts as a disconnect.

## 3. The clock followed the stopped device to 0:00

A stopped Sonos reports 0:00, which looks like a rewind. Resuming would have
started the mix over from its first song.

**Fix:** on a jump the device is asked whether it has stopped. If so the clock
stays, and an interruption is resumed from where it was last seen playing.

## Why the suite did not catch it

The results of the sorting were right, only its running time was the bug, and
no test had thousands of songs. The disconnect tests raised `CancelledError`
from the audio source, which is the case that worked.
