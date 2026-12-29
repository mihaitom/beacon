---
paths:
  - 'docs/**'
---

# What goes where in docs/

## docs/investigations/

Every case that cost more than an afternoon leaves a file behind -
**including the theories that were ruled out**, which is the most valuable
part of an entry. Read `docs/investigations/README.md` before investigating
anything about streaming, casting or the playback clock; most of the folder
is playback, and it is where the dead ends are recorded.

It is not restricted to playback, or to bugs: a measurement series, an
approach that was tried and dropped, a decision nobody will reconstruct from
the diff belongs there too. A bug that was found on first look does not need
an entry. Keep those docs anonymous: no IPs, no real speaker or room names
("room A", "room B").

Entries sit in one folder per area (`phone-and-browser/`, `casting/`,
`streaming/`, `radio/`, ...), named after what was seen, never after the
status - the README has the conventions. A change made for a case and taken
out again still gets a line under "Ruled out" in its entry.

## docs/backlog/

What is still to be built or decided, same layout as the investigations:
one folder per area, one file per item, `README.md` as the index. Remove an
item when it is done instead of ticking it off. A finding that is not worth
fixing right now goes here only when asked for - but then in enough detail
that nobody has to ask again.

## docs/todo/

What is up next, for the coming days only: gitignored, so it exists on the
maintainer's machine and not in a worktree or a fresh clone. One file per
topic, detailed enough to start from. It is temporary: take a point out as
soon as it is done, and delete the file with its last one. What is to be kept
for longer belongs in `docs/backlog/`.
