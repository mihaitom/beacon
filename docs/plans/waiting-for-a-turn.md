# Actions that wait instead of being refused

Status: part 1 built 2026-12-26 (`library/internal/api/turns.go`,
`stores/turns.ts`, `components/WaitingNotice.vue`), with runs letting clicks
through from part 3. Parts 2 and 3 are open.

Saving tags while a scan runs answers "please try again in a moment", and only
after the click. The action should wait for its turn, say so at once, and then
run by itself.

## How it is today

A scan, a measuring, a duplicate search and every change to songs or files
exclude each other, so that no two work on the same files. That stays. What
comes second is refused with `busy`:

| Action | Refused while |
| --- | --- |
| Save tags, undo, rename files | scan, measuring, duplicate search, another change |
| Delete songs, restore from the trash, resolve duplicates, hand over a missing song | the same |
| Empty the trash | scan, duplicate search, another change |
| Remove missing songs | scan |
| Remove a library | scan, measuring |
| Start measuring | tags being written |

Tagging in bulk, sorting an artist and the import already wait: they ask again
until they get through.

## What the user sees

- **At once:** "Waiting for the scan" with "Cancel", in one notice that stays
  above dialogs and pages alike. The dialog says the same in place of its
  progress. Under half a second of waiting nothing is shown.
- **What it waits for, and how far that is**, where it is known: "Waiting for
  the duplicate search, 1,200 of 35,000". Behind other clicks: "2 changes
  before this one".
- **They can go on.** Closing the dialog does not call the action off.
- **Then it runs as always**, with the same word on how it went and the same
  undo.
- **A question that comes up meanwhile is asked, never answered for them:** a
  save that would now split an album waits for a yes, in the dialog or, when
  that is closed, in the notice.
- **Leaving Beacon calls it off.** What has not begun is dropped about a minute
  and a half after the app was closed or lost its connection, and at once when
  the server restarts. Nothing has been changed by then. What has begun is
  finished, as today.

## Rules

1. **In the order of the clicks**, across all administrators. A run (bulk
   tagging, sorting, import) goes behind them: it lets waiting clicks through
   between two albums.
2. **Nothing is decided before its turn.** What an action is about is looked up
   again when it begins:
   - Tags and renaming do that already: they are planned with the lock held,
     and a rename whose preview no longer fits is refused with `changed`.
   - Duplicates do it too: the group and its files are read again.
   - **Deleting does not.** The songs and their paths are read before the lock.
     It has to keep the ids it was asked for and read their paths again when it
     begins. Never the album again: a song that arrived meanwhile was not in the
     question, and must not go into the trash with it.
3. **Cancelling only works until it begins.** From then on a change is finished
   whatever becomes of the call, or files would lie half moved.
4. **Waiting is not kept on disk.** A deletion that runs after a restart, when
   nobody remembers it, is worse than one that has to be clicked again.

## Measuring

Measuring a large library can take hours, too long to wait for. It works album
by album and already waits for a scan before each. So:

- It takes a turn for each album instead of being "running" from start to end,
  and lets go between two. A click waits for one album at most.
- The turn covers reading, measuring and writing the album. Its songs are read
  at the beginning of the turn, so one renamed or deleted in between is seen as
  it is now. An album that is gone is passed over.
- Clearing up unfinished copies at the start takes a turn as well: it must not
  run beside a change that is making some.
- Starting a measuring while tags are written is no longer refused. Its first
  album waits.
- A scan still starts beside a measured album, as today.

A paused measuring has to let go too, or everything waits until it is resumed.
Whether pausing within an album can wait for its end is to be looked at when
building; if not, the turn is given back and the album begun again.

The duplicate search cannot let go: a change halfway would leave it with groups
from before. There the notice shows how far it is, and links to the page where
it can be stopped.

## In the library (Go)

- **`api/turns.go`:** a queue in memory. A call lines up, and when first tries
  the whole action again until it is not refused as busy any more, its checks
  before the lock included. The locks themselves stay as they are, so a mistake in
  the queue costs waiting time, not files.
- Only what is over by itself is tried again (`isInTheWay`). Every other error
  is the answer. Whoever joins part 2 has to be refused as busy before it
  changes anything.
- **The answer while waiting** is the one there is for long calls
  (`patient.go`): `{"pending": id}`, now with
  `"waiting": {"for": "scan", "done": 0, "total": 0, "ahead": 2}`. While waiting
  it is given after 0.4 seconds and then every second instead of every twenty,
  so the page can show it.
- All actions of the table go through `patiently`, with the call named by the
  caller. A repeated request then never deletes twice.
- Work that has begun runs in the service's context, not the request's.
- Runs ask the queue whether somebody waits before each album (`runGuard`).
  The import does not yet.
- `busy` stays as an answer for a caller that does not name its call. Nothing
  else that uses the API has to change.

## In connect

Resolving a duplicate and handing over a missing song carry the play history
afterwards. That must happen on the real answer, not on each `pending`. It is
safe either way, since the library keeps the decisions until they are carried,
but would be a look-up every second.

## In the app

- `postPatiently` moves out of `tagging.ts`, learns `DELETE` and reports
  `waiting` to its caller.
- A store `turns` holds what waits: name, what for, how far, cancel. It belongs
  there and not in a dialog, since closing that must not lose it.
- `WaitingNotice.vue`, mounted once, shows all that waits.
- Songs assigned to albums one after another (`songAssigning.ts`) keep trying
  again by themselves: they are one action, not many in line.
- Accepting all duplicates stops today at the first `busy`. It waits instead.
- The "please try again" texts go where they cannot be reached any more, in all
  five languages.

## Order of work

1. **Queue, tags, renaming, undo**, with the display. The most frequent case,
   and the one whose planning is ready for it.
2. **Deleting, trash, missing songs, duplicates, removing a library.** Deleting
   first gets rule 2.
3. **Measuring lets go between albums**, and runs let clicks through. Until then
   a click during a measuring waits with its progress shown.

Each part can be released on its own.

## Tests

- Two clicks run in their order; a cancelled one never runs; one nobody asks
  for any more never runs.
- Cancelling at the moment it begins: it either runs whole or not at all.
- The same call sent twice deletes once.
- Delete an album, a song is added to it while waiting: that song stays. A song
  renamed while waiting: the file at its new place goes into the trash.
- A save that needs a yes only because of the scan asks for it.
- Measuring: a change gets in between two albums and never during one; an album
  renamed or deleted in between; a paused measuring holds nobody up.
- A panic in an action frees the queue.
- With `-race`, since all of this is about two things at once.
- Live, on a copy and over SMB: a scan running, then save, rename and delete.

## Left out

- A queue kept over a restart, and a page to manage it.
- Letting two changes run side by side when they concern different albums. It
  would need locks per file, for a wait of seconds.
- Scans making way for a click. A changed library is read in seconds; a first
  scan of a large one takes long, and there is little to tidy up before it.
