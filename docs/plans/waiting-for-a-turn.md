# Actions that wait instead of being refused

Status: all three parts built 2026-12-26, not released yet
(`library/internal/api/turns.go`, `library/internal/measure`,
`stores/turns.ts`, `components/WaitingNotice.vue`). Not tried yet: a real scan
of a large library, and music on a network share
([backlog/live-checks.md](../backlog/live-checks.md)).

Saving tags while a scan runs answers "please try again in a moment", and only
after the click. The action should wait for its turn, say so at once, and then
run by itself.

## How it was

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
   - Deleting keeps the ids it was asked for and reads their paths again when it
     begins. Never the album again: a song that arrived meanwhile was not in the
     question, and must not go into the trash with it.
   - "All" is all there were at the click. Removing every missing song must not
     take those the scan it waited for finds gone (a share that dropped off),
     and emptying the trash not what was deleted since.
   - What was agreed to is what the dialog showed. Deleting and "all" send the
     `state` of that list back, and are refused (`list_changed`) when there are
     other songs by then.
3. **Cancelling only works until it begins.** From then on a change is finished
   whatever becomes of the call, or files would lie half moved.
4. **Waiting is not kept on disk.** A deletion that runs after a restart, when
   nobody remembers it, is worse than one that has to be clicked again.

## Measuring

Measuring a large library can take hours, too long to wait for. It works album
by album and already waits for a scan before each. So:

- It takes a turn for each album instead of being "running" from start to end,
  and lets go between two. Refused beside an album, a click has it let go
  sooner, after the songs being measured (`Job.Aside`). The album is begun again
  afterwards, without measuring again what is still the same file.
- Then it leaves the files alone until the one refused got in, three seconds at
  most, or it would always be first. Whoever is refused has to try again within
  that time: a click does every quarter of a second, the import every second.
- The turn covers reading, measuring and writing the album. Its songs are read
  at the beginning of the turn, so one renamed or deleted in between is seen as
  it is now. An album that is gone is passed over.
- Clearing up unfinished copies at the start takes a turn as well: it must not
  run beside a change that is making some.
- Starting a measuring while tags are written is no longer refused. Its first
  album waits.
- A scan still starts beside a measured album, as today.

A paused measuring lets go the same way, or everything would wait until it is
resumed. It holds up no automatic scan either.

Scans asked for after a deletion still wait for the end of a measuring, as they
did after other changes: until then an album's number of songs can be out of
date.

The duplicate search cannot let go: a change halfway would leave it with groups
from before. There the notice shows how far it is, and links to the page where
it can be stopped.

## In the library (Go)

- **`api/turns.go`:** a queue in memory. A call lines up, and when first tries
  the whole action again until it is not refused as busy any more. The locks themselves stay as they are, so a mistake in
  the queue costs waiting time, not files.
- Only what is over by itself is tried again (`isInTheWay`). Every other error
  is the answer. An action has to be refused as busy before it changes
  anything.
- **The answer while waiting** is the one there is for long calls
  (`patient.go`): `{"pending": id}`, now with
  `"waiting": {"for": "scan", "done": 0, "total": 0, "ahead": 2}`. While waiting
  it is given after 0.4 seconds and then every second instead of every twenty,
  so the page can show it.
- All actions of the table go through `patiently`, with the call named by the
  caller. A repeated request then never deletes twice.
- A computer that slept asks on for a call given up long ago, and a restart
  forgets them all. Begun anew it would be about what is there now. So a
  repeated request says how long ago the first was (`age`), and one that may
  have been known here is refused (`call_lost`): the app says that it does not
  know what became of it.
- Work that has begun runs in the service's context, not the request's.
- Runs ask the queue whether somebody waits before each album (`runGuard`), and
  the import before it replaces a song (`ImportGuard`).
- `busy` stays as an answer for a caller that does not name its call. Nothing
  else that uses the API has to change.

## In connect

Resolving a duplicate and handing over a missing song carry the play history
afterwards. That must happen on the real answer, not on each `pending`. It is
safe either way, since the library keeps the decisions until they are carried,
but would be a look-up every second.

## In the app

- `postPatiently` (`services/connect/patiently.ts`) reports `waiting` to its
  caller. When it gives up on a broken connection it calls the action off, and
  the caller says that it may have been done all the same, never that it failed.
- A store `turns` holds what waits: name, what for, how far, cancel. It belongs
  there and not in a dialog, since closing that must not lose it.
- `WaitingNotice.vue`, mounted once, shows all that waits.
- Songs assigned to albums one after another (`songAssigning.ts`) keep trying
  again by themselves: they are one action, not many in line.
- Accepting all duplicates waits instead of stopping at the first `busy`.
- Signing out calls off what waits, before the sign-in is given back.

## Order of work

1. **Queue, tags, renaming, undo**, with the display. The most frequent case,
   and the one whose planning is ready for it.
2. **Deleting, trash, missing songs, duplicates, removing a library.** Deleting
   first gets rule 2.
3. **Measuring lets go between albums**, and runs let clicks through.

## Tests

- Two clicks run in their order; a cancelled one never runs; one nobody asks
  for any more never runs.
- Cancelling at the moment it begins: it either runs whole or not at all.
- The same call sent twice deletes once.
- Delete an album, a song is added to it while waiting: that song stays. A song
  renamed while waiting: the file at its new place goes into the trash.
- A save that needs a yes only because of the scan asks for it.
- Measuring: a change gets in between two songs and never beside one; an album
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
