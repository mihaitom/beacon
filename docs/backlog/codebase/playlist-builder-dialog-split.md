# PlaylistBuilderDialog.vue holds the builder's logic, not just its UI

**Status:** open, refactoring only, no visible change intended. Found
2026-12-09 in a sweep for technical debt; the other findings of that sweep
are done (queue logic and mix casting in `connect/core/`, the library store
split, the Stats page's computation in services, shared helpers).

## What is there

`src/renderer/src/components/library/PlaylistBuilderDialog.vue`, 1765 lines:
about 470 of template, about 1000 of script, about 290 of style. The script
does three different jobs:

- **The form:** which source (Last.fm, ListenBrainz, Deezer, AudioMuse's
  sonic lists, the own most-played), period, country, chart scope, limit,
  user name. Mostly computed option lists (`sourceOptions`,
  `periodOptions`, `countryItems`, `providerOptions`, ...) and the labels
  that change with the source.
- **The search:** `search()` (about 100 lines) dispatches to the source,
  `fetchSonicSongs()`, `loadSonicLists()`, `loadDeezerGenres()`, and the
  matching of the found tracks against the library with the progress
  figures (`progressPercent`, `foundCount`).
- **What happens with the result:** `create()`, `appendToPlaylist()`,
  `play()`, `appendQueue()`, the 30-second previews (`togglePreview`,
  `isPreviewing`), `defaultName()`/`sonicName()`.

## Suggested cut

1. The search per source as plain functions in
   `services/library/playlistBuilder.ts` (or one file per source if it gets
   long): in "what to ask", out "the songs found, and how many were
   asked". That is the part with real logic and it is only reachable today
   by mounting the dialog. It gets thorough unit tests, like the Stats
   services did.
2. The default name (`defaultName`, `sonicName`) next to it, also pure.
3. Only if the template is still hard to read afterwards: the form as its
   own component (`PlaylistBuilderForm.vue`), the result list as another.
   Not before - splitting the template first moves props around without
   making anything testable.

`components/library/__tests__/PlaylistBuilderDialog.test.ts` stays for the
wiring; cases that only test search logic move to the service tests.
