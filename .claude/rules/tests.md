---
paths:
  - '**/__tests__/**'
  - 'connect/tests/**'
  - 'library/**/*_test.go'
  - 'vitest*.config.ts'
---

# Testing

Three layers, and which one a test belongs in is a real decision:

- **jsdom** (`**/__tests__/*.test.ts`) - the default. Logic, stores, services,
  component behaviour.
- **Real browser** (`**/__tests__/*.browser.test.ts`, `pnpm test:layout`) -
  only for what jsdom cannot answer: computed layout (container queries,
  `clamp()`, flex-wrap resolution, 3D transforms) and IndexedDB. jsdom would
  "pass" these against a fake layout without checking anything.
- **pytest** (`connect/tests/`) - the backend, including the Jellyfin/Plex
  bridges and every delivery target.
- **go test** (`library/`) - the library, held to the backend's standard.
  Scanner and API tests run against real files ffmpeg writes
  (`internal/testmusic`). Every API route is in the access table of
  `server_test.go`: a new one fails the suite until its answer to an account
  without libraries is written down.

## Before adding a browser test

This suite grew by a file every other day, each one reasonable by itself, and
it is where the false alarms come from. So a new one needs both:

- **One sentence in the file on what jsdom cannot answer here.** Without it,
  the test belongs in jsdom, or nowhere if it is about how something looks.
- **No fixed waits.** Not `setTimeout` and then a check, but
  `expect.poll()`/`vi.waitFor()` on the state itself: on a busy machine a
  frame can come late, and the test fails without anything being broken.

A test that draws with WebGL goes into the list in `vitest.browser.config.ts`,
or it holds up every other page. One that fails without a real defect is
repaired or deleted, not run again.

## How much to test where

The two halves are deliberately not held to the same standard.

**The backend gets thorough coverage.** A fault there surfaces as silence in
another room, across three device classes, often on hardware that isn't on
the development machine - the suite is the only place it can be caught early.

**The frontend is tested on function, not on appearance.** Its
backend-shaped half - `stores/`, `services/`, everything that computes,
reconciles or holds state - counts as logic and gets the same thorough
coverage as `connect/`; that is where the real bugs have been. Components are
tested for behaviour: a click does what it should, an empty result shows the
empty state, an error path is reachable. Layout is the exception, not the
routine - and only what jsdom genuinely cannot answer (see the browser layer
above).

**Don't pin down what is meant to change.** Counts of rendered elements,
their order, class names, copy, sizes - a test over those never finds a bug
and turns every deliberate design change red. Before writing one, ask what a
failure would mean: a real defect, or someone having redesigned something on
purpose? Only the first is worth a test. This is the question the mutation
check below does _not_ answer - a skeleton-loader count passes it happily and
is still worth nothing. When a test like that goes red on an intentional
change, delete it rather than adjusting its numbers.

Coverage is reported over _every_ renderer source file, not only the imported
ones - a number that rises as coverage gets narrower is worse than none. But
a renderer coverage percentage is not a goal in itself, and neither half's
number is the measure: **check a test by breaking the code it covers.** If
the suite stays green, the test does not test.
