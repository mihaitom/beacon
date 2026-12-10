# A station that goes quiet: when to wait and when to reconnect

**REFERENCE.** Why the stall handling in `services/audioEngine.ts` has the
numbers and branches it has. Moved here from the code's comments
2026-12-10; the constants named below are where the decisions live.

## A station fails without an error

The element's `error` event (`MEDIA_ERR_NETWORK`) fires when a fetch
*fails*. A station's usual failure is a connection that never fails: the
server, or anything between it and the device, keeps the TCP connection
open and stops writing. The element goes to `waiting`, buffers nothing,
fires nothing, and sits there. Waiting for the browser to give up took long
enough to look like the app had hung - hence the watchdog that compares the
playhead against the wall clock once a second.

`LIVE_STALL_SECONDS = 4`, not one or two: a live stream runs its buffer dry
now and again (a file is fetched ahead as fast as the link allows, a station
is not), and reconnecting a stream that was about to resume *guarantees* a
gap where there might have been none. `waiting` alone is not taken as a drop
for the same reason.

A transcode (`playFrom()`) fails the same quiet way - a held response fed by
ffmpeg, without a length the browser could find incomplete - but gets
`TRANSCODE_STALL_SECONDS = 15`. It is fetched ahead as fast as the link
allows, so a playhead that stood still that long already means the buffer
ran dry, and a reconnect costs a fresh ffmpeg.

## The held connection (`LIVE_HOLD_SECONDS`)

Played through Beacon's own relay (`/stream/radio-local`), the relay keeps
fetching the station whether or not the device can be reached, and queues
what it gets on the connection already open. Let that connection stand and
a phone back from a dead spot is handed exactly the seconds it missed and
carries on. Reconnecting at four seconds throws that queue away and starts
at the live edge with no buffer. So for a held stream the four-second mark
only *reports* the stall, and the connection is written off later.

- **60 s, the first value - ruled out 2026-09-24.** Observed from a work
  network: the held connection went quiet and the stall ended in the
  Reconnect button with no reconnect attempted at all. The hold only pays
  while the same TCP connection is alive, and the common way a remote
  listener loses it - a firewall dropping the NAT entry, a network change, a
  VPN reconnecting - leaves the socket open on this side with nothing ever
  arriving on it again.
- **20 s, since.** Past the gaps of up to ~10 s that network produced and
  recovered from by itself, short enough that a dead connection costs a
  pause rather than the station. A reconnect lands on the relay's burst
  (`core/radio_relay.py`'s `_BURST_SECONDS`), so a stall that was about to
  recover loses little by it.

## Coming back from sleep (`STALL_CHECK_LATE_MS`)

A watchdog tick that arrives long after it was due timed the process not
running - a machine asleep, a hidden window's timers throttled - not the
connection. Reported 2026-09-08: back at a machine that had slept, the
station was silent. It had first been declared lost on time nobody had
measured; with only that fixed, it would then have sat silent for another
full budget before reaching the same conclusion.

What a late tick does now (`handleTickAfterAbsence()`): the budget starts
again, and the one question that can be answered at once is asked - did the
playhead move meanwhile? If it did, the stream survived. If not, an unheld
connection did not survive being ignored and is reconnected right away. A
held one waits if the absence was shorter than `LIVE_HOLD_SECONDS`: on a
phone a throttled background tab makes short absences routine, and the
relay's queue still has the missing seconds.

The same report (2026-09-08) produced the rule that a moving playhead clears
the "reconnecting" state on its own: a station that had played cleanly for
hours kept the buffering bar until a reload, because `playing` only follows
a stall the element itself noticed, and the watchdog reports ones it never
does.

## Ruled out

- **`LIVE_HOLD_SECONDS = 60`** - see above; a dead socket on a remote
  network is the common case, not the exception.
- **Treating `waiting` as a drop** - reconnects streams that were about to
  resume.
