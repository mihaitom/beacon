# A list of what Beacon is working on

Status: steps 1 and 2 built 2026-12-27, still to be tried live
([backlog/live-checks.md](../backlog/live-checks.md)). Step 3 is open.

Beacon's own library has many long jobs by now, and each shows its progress on
its own page only. Whoever leaves the page no longer sees how far it is, or
that it stands still. An icon in the top bar should say that something is under
way, and open a list of it from everywhere in the app.

## What there is today

| Job                                     | Knows how far it is                  | Can be stopped | Kept over a restart |
| --------------------------------------- | ------------------------------------ | -------------- | ------------------- |
| Scan                                    | songs read, no total                 | no             | no                  |
| Measuring                               | albums                               | pause, stop    | no                  |
| Duplicate search                        | phase, songs                         | stop           | no                  |
| Checking tags by sound                  | songs                                | stop           | yes                 |
| Many albums: search, write, undo        | albums                               | stop           | yes                 |
| Sorting an artist: look-up, write, undo | songs                                | stop           | yes                 |
| Import: adding albums                   | albums, and songs of the current one | stop           | no                  |
| One change: save, rename, undo          | songs                                | no             | no                  |
| Songs downloaded from a linked server   | songs                                | no             | no                  |

All of these are in the library service (`library/internal/`). Two more run in
connect: importing a listening history, and moving in from another server.

Found while looking, and it decides the design: **the status calls there are
cannot simply be asked every few seconds from everywhere.**

- `importing.Job.Status` counts as somebody watching: the import folder is then
  walked every 30 seconds instead of every five minutes.
- `soundcheck.Job.Status` counts over the whole song table, and judges changed
  tags on the side.
- `tagbulk` and `sorting` look into the change history and copy their albums or
  songs, which can be thousands.

## What the user sees

- **An icon at the right end of the top bar**, only while there is something to
  show. Who just listens to music never sees it. A badge gives the number.
- **A click opens the list.** A line per job: its name, what it is about (the
  artist, the album), how far it is with a bar, and "Stop" or "Pause" where the
  job has it. The line leads to the tool's page.
- **Time decides, not the kind of job.** A job appears once it has run for two
  seconds. Saving one song never shows, saving 374 does.
- **A scan shows after ten seconds,** or once something waits for it. One runs
  after every new file, and the icon would come and go (decided 2026-12-27).
- **A job that waits says for what:** "Waiting for the scan", "Waiting for an
  answer from MusicBrainz".
- **A paused measuring stays in the list**, since it is easily forgotten. A
  search that was stopped does not: it is over until somebody goes on with it.
- **What failed stays until it is ticked off**, also when the job was shorter
  than two seconds: "3 of 374 songs were not written", with the way to the page
  that names them.
- **What got through stays as well, until it is ticked off or its page is
  opened** (decided 2026-12-27). Not for a set time: many jobs run overnight, and
  the result is looked at in the morning. It does not count on the badge.
- **Left out of that:** a scan, a single change and a download. They have
  nothing to come back to, and every save would have to be ticked off.
- **A notice when a job ends,** with "Show result". Not on the job's own page,
  not while the list is open, and not for those whose store tells of it already
  (writing tags, importing, downloads).
- The hint on the tools' pages then says where to look: "You can leave this
  page, the progress is at the top."

## Who sees it

Administrators signed in beside the library (`administersOwnLibrary`), in the
desktop layout: exactly those who have the Tools page. Two administrators see
the same list. It is not in the phone layout and not in the Remote, which have
no tools.

**Paired desktop app, app API, Home Assistant:** nothing to do. The library lets
its tools in only through the connect beside it, so the desktop app has no such
jobs, and there is no data of an account to sync. Progress as a sensor for Home
Assistant would be possible later, and is not planned.

## In the library (Go)

`GET /library/v1/tasks`, administrators only, one answer for all jobs:

```json
{
  "tasks": [
    {
      "id": "sorting:3f2a",
      "kind": "sorting",
      "phase": "writing",
      "name": "Some Artist",
      "done": 157,
      "total": 374,
      "unit": "songs",
      "state": "running",
      "waitingFor": "",
      "can": ["stop"],
      "since": "2026-12-27T14:03:00Z"
    }
  ],
  "failed": [
    {
      "id": "sorting:1766844480123456789",
      "kind": "sorting",
      "phase": "writing",
      "name": "Some Artist",
      "failed": 3,
      "total": 374,
      "unit": "songs",
      "error": "",
      "at": "2026-12-27T14:08:00Z"
    }
  ],
  "finished": [
    {
      "id": "sorting:done:1766844480123456789",
      "kind": "sorting",
      "phase": "looking",
      "name": "Some Artist",
      "total": 374,
      "unit": "songs",
      "at": "2026-12-27T14:01:00Z"
    }
  ],
  "waiting": 2,
  "inTheWay": "sorting:3f2a"
}
```

- **`kind`** and its `phase`: `scan`, `measure`, `sound` and `download` have
  none; `import` has `replacing` once the albums are in and old songs still have
  to make room for new ones; `duplicates` has `read` and `compare`, `bulk` has
  `searching`, `writing` and `undoing`, `sorting` has `looking`, `writing` and
  `undoing`, `change` has `tags`, `paths` and `undo`. `unit` is `songs`,
  `albums` or `files`: one change writes and moves pictures and lyrics as well.
- **Each job gets a small method of its own** (`Tasks()`) that answers from
  memory: no database, no files, no side effects. That is most of the work. The
  sound check keeps its two counts while it runs instead of counting anew.
- **`total` 0** is "not known", as with a scan: a number without a bar.
- **`state`** is `running`, `waiting` or `paused`. `waitingFor` uses the words of
  `turns.go` (`scan`, `measure`, `duplicates`, `change`) and adds `answer` for
  MusicBrainz and AcoustID, `folder` for a share that is away, and `download`
  for the download before it. The app says "Waiting" to a word it does not know.
- **A job that is held up for no reason anybody could wait for** (a database or
  file error that lasts) does not wait: sorting ends after three such tries and
  counts as failed.
- **`failed`** holds the last ends with an error, 20 at most, in memory. A
  restart forgets them; the tools' own pages still have what is kept.
- **`finished`** holds those that got through with nothing left out, after two
  seconds at least, in memory as well. One per kind, phase and name: the page
  shows only the last. Being stopped is not getting through.
- **What does not count as failed:** being stopped, and a scan. What went wrong
  before somebody stopped a job is told. A
  library whose share is away would add one every hour, and the settings name it.
  An album MusicBrainz has no answer about is a result of the search, on its page.
- **`waiting`** is how many clicks are in line (`turns.go`), and **`inTheWay`**
  the `id` of the job they wait for. The library says it, since the app cannot
  tell: an import looks things up most of the time and is at the files only now
  and then. It is empty where that job is none of the list.
- Stopping uses the calls each job has already. There is no new general one:
  they differ in what stopping means.
- The two seconds are counted by the app from `since` and the answer's `Date`
  header, so a wrong clock on one side does not matter.

connect passes `/own-library/*` on as it is, and needs no change for this.

## In the app

- **`stores/tasks.ts`** asks: every 2 seconds while something runs, a
  click waits or the list is open with something in it, every 30 seconds
  otherwise (a paused measuring can stay for days), at once after something was started here, and not at all
  while the window is hidden or connect is backing off (`pollGate.ts`).
- **An older library** answers 404: then there is no icon, and it is not asked
  again until the next sign-in.
- **`components/tasks/TaskButton.vue` and `TaskList.vue`.** A line looks like
  `ToolProgress.vue` in small; no new kind of element.
- **What was ticked off** is remembered per account and device, by its id.
- The stores of the tools keep asking for themselves while their page is open.
  They need every album, not a sum.
- `docs/styleguide.md` says that the top bar holds one thing, the search. That
  has to be changed with it: the icon is only there while something runs.

## Beside the waiting notice

`WaitingNotice.vue` shows a click that waits for its turn, with "Cancel". It has
to stay above dialogs, since the click was often made in one, and the top bar
lies beneath them. It also belongs to the one who clicked: the library does not
know a name for it.

So both stay, with different jobs, and nothing is said twice:

- **The notice** tells me what my click waits for.
- **The list** shows the job that is in the way, with "2 changes are waiting for
  this" from `waiting`.

## Order of work

1. **The library's answer** for all jobs of the table, with tests. Nothing to
   see yet.
2. **Icon and list**, with stopping, waiting, failures, the hint on the pages
   and the styleguide.
3. **The two jobs in connect.** They belong to an account, not to the library,
   so the app adds them to the list itself, from the status they have. This
   shows the icon to people who are no administrators as well, and only for
   their own job.

Steps 1 and 2 belong together in one branch. Step 3 can wait for how the list
proves itself.

## Tests

- Go: every job in every state gives the task expected; asking for the tasks
  does not wake the import folder and does not reach the database; an account
  without administration is refused (the access table of `api_test.go`).
- Go, with `-race`: asking while jobs start and end.
- App: nothing before two seconds; what ended stays until ticked off and does not
  come back after a reload; an older library is asked once; the asking slows down
  when nothing runs.
- Live: a measuring, an import and a save at once, then a restart of the server
  in the middle.

## Left out

- A history of what ran. Tags have one already, and the list says what is now.
- Changing the order of jobs, or starting them from the list.
- Pushing the state instead of asking for it. Two seconds are enough, and
  the library has no connection of that kind to the app.
- What runs by itself in the background: fetching artist pictures, sending
  plays, backups, looking through the import folder. Nobody waits for it.
- A scan of Navidrome, Jellyfin or Plex. Settings shows it, and it holds up
  nothing in Beacon.
