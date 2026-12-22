# A cast stops about a minute before the song ends (FIXED 2026-12-22)

**Symptom:** with crossfade on, a Sonos stopped in the middle of a song, twice
within three minutes; resuming stopped again in the next song. The log had
the usual "Cast device dropped its connection and did not come back within
10s", with `blocked_for=10.02s` and `10.03s`. No event-loop lag.

**The device was not at fault.** `blocked_for` is the time since the last
chunk was handed over, so ten seconds of it can just as well mean that
connect had nothing to hand over. A Sonos gives a stream up after ten
seconds without data, and reports `STOPPED` with status `OK`.

Two faults together:

1. **The analysis of the next transition never came back.** A py-spy dump of
   the running process showed one thread spinning in `core/downbeat.py`'s
   matrix product (`@`) since the first stop, and two more waiting behind
   it. numpy's OpenBLAS runs such a product on threads of its own and tears
   them down in every `fork`; uvloop forks for every ffmpeg. A fork in the
   middle of a product leaves it waiting for threads that are gone, holding
   the lock every later product needs. The first `@` in connect came with
   the new downbeat search on 2026-12-21, so no release has this.
2. **Waiting for the analysis used up the lead.** From 60 s before the end of
   a song the mix waits for the plan, and let its 15 s lead run down to 3 s:
   up to 12 s without data, more than a Sonos takes. This is older (since
   the mix waits, 2026-10-13) and needed only a slow answer. Drops with the
   same ten seconds in November fit it, one of them right after a lyrics
   lookup that timed out; they were not proven.

**Reproduced** in the Docker image: three threads in `_spectrogram()` and a
loop starting `true` through uvloop. Without the forks it ran for 25 s; with
them the process stopped entirely; with `OPENBLAS_NUM_THREADS=1` it went
through 976 forks, and six times as many products as before.

**Fix:** OpenBLAS runs on the calling thread alone (`connect/main.py`, before
numpy is imported), and the wait keeps 8 s of lead, so at most 7 s pass
without data.

**Why the suite did not catch it:** every analysis in it runs without
anything forking beside it, and the test for the waiting only checked that
no silence was rendered, not how long nothing was. Both have a test now.

**Ruled out:** the song (its analysis alone takes 1.5 s), two analyses at once
without forks, four at once without forks for 35 s.
