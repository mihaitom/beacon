---
paths:
  - 'src/**'
---

# Frontend

**`src/` - the frontend** (Vue 3 **Options API**, Vuetify 4, Pinia, TypeScript)

| Path                   | What it is                                                                                                                                                                                                                                                                                                       |
| ---------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `src/main/index.ts`    | Electron main process (~700 lines): the window (one instance, size and position remembered), the Windows taskbar buttons, auto-update, and spawning the bundled connect binary. Media keys are the renderer's (`services/mediaSession.ts`)                                                                       |
| `src/preload/index.ts` | The context bridge. Thin, and it has to stay that way                                                                                                                                                                                                                                                            |
| `src/renderer/src/`    | The whole app. `views/` (routed pages, `views/mobile/` for the phone shell), `components/`, `stores/` (Pinia), `services/` (everything that is not a component: `subsonic/` the API client, `connect/` the backend client, `playback/`, `lyrics/`, `library/`), `layouts/`, `i18n/locales/` (en, de, es, fr, it) |

## Style and UI

`docs/styleguide.md` is the design system - **read it before building or
reshaping any UI**, and update it when a decision in it changes. Its
enforceable half lives as shared classes in
`src/renderer/src/assets/base.css` (`.beacon-panel`, `.panel-title`,
`.section-title`, `.eyebrow-label`, `.beacon-dialog`, `.beacon-markdown`,
`.mobile-row`);
`docs/styleguide.html` is
the same thing rendered, for looking at rather than reading.

Two rules that come up on every frontend change:

- **No Vuetify utility classes in templates.** No `d-flex`, `align-center`,
  `w-100`, `mb-4`. Layout goes in a scoped `<style>` block with named
  classes. Vuetify's _type_ classes (`text-body-small`,
  `text-medium-emphasis`) are fine - they are the app's type scale.
- **Options API, not Composition API.** The whole frontend is written this
  way; a `setup()` in the middle of it is the odd one out.

## Things that have already bitten someone

- **Electron preload:** `window.api` is silently `undefined` unless the
  window is created with `sandbox: false` _and_ the preload is ESM. The
  symptom was a login that 404'd, nowhere near the actual cause.
- **Vuetify 4 ships its CSS in cascade layers.** An unlayered rule beats a
  layered one however specific the layered one is - `base.css` declares the
  layer order for exactly this reason, and only the reset lives in a layer.
- **Now Playing is shared with party guests:** the guest page renders the
  same `components/now-playing/` components as the app, fed through
  `source.ts` instead of the app's stores. A component there that imports a
  store directly works in the app and breaks on the guest page, which has
  none - see `docs/plans/now-playing-shared-with-party.md`.
- **The playback store's actions live in `stores/playback/*.ts`,** one file
  per concern, typed through the hand-written `PlaybackContext`
  (`stores/playback/context.ts`). A new action needs its signature in its
  group's interface too. Deriving the type from the store instead
  (`ReturnType<typeof usePlaybackStore>`) is circular and does not fail:
  TypeScript quietly turns the whole store into `unknown` for every
  component. `StoreMatchesContext` in `stores/playback.ts` fails type-check
  when the two drift apart. The library store is split the same way
  (`stores/library/*.ts`, `LibraryContext`, its own `StoreMatchesContext`).
