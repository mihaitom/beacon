# Beacon - repository guide

A self-hosted music client: an Electron desktop app (and a Docker/web build
of the same frontend) for Navidrome/Subsonic, Jellyfin and Plex, with casting
to Sonos, AirPlay, Chromecast and DLNA. The user-facing description lives in
`README.md`; this file is the working context - how the pieces fit, what the
conventions are, and which mistakes have already been made once.

## The parts

- **`src/` - the frontend** (Vue 3 **Options API**, Vuetify 4, Pinia,
  TypeScript): `src/main/` the Electron main process, `src/preload/` the
  context bridge, `src/renderer/src/` the whole app.
- **`connect/` - the backend** (Python 3.13, FastAPI, `uv`): the proxy to the
  media server, the Jellyfin and Plex bridges, casting, radio, accounts, the
  phone Remote.
- **`library/` - Beacon's own library** (Go): a Subsonic server over a
  mounted music folder, in the Docker image only.

The frontend never talks to the media server directly: every call goes
through connect's proxy, which is also what makes Jellyfin and Plex look like
Subsonic to everything above it. Casting is entirely connect's job - the
speaker fetches from connect, not from the app.

The details are loaded where they are needed. Read the file yourself if your
tool does not do that:

| Working on                       | Read                         |
| -------------------------------- | ---------------------------- |
| `src/`                           | `.claude/rules/frontend.md`  |
| `connect/`                       | `connect/CLAUDE.md`          |
| `library/`                       | `library/CLAUDE.md`          |
| any test, **before** writing one | `.claude/rules/tests.md`     |
| `.github/workflows/`             | `.claude/rules/workflows.md` |
| `docs/`                          | `.claude/rules/docs.md`      |

## Commands

```bash
pnpm dev                 # frontend + backend together (this is the one you want)
node scripts/dev-inspect.mjs eval|requests|console   # look into the running dev window (see the script's header)
pnpm test:unit           # frontend unit suite (jsdom)
pnpm test:layout         # the *.browser.test.ts suite, real Chromium via Playwright
pnpm type-check          # vue-tsc
pnpm lint                # oxlint + eslint, both with --fix
pnpm check:lint          # the same without --fix, as CI runs it
pnpm format:check        # prettier
pnpm screenshots         # README screenshots as WebP, set up in scripts/screenshots/shots.mjs

cd connect && uv run pytest                        # backend suite
cd connect && uv run pytest -n 8 --dist worksteal  # the same in a minute instead of five, as the push hook runs it
cd connect && uv run --group dev ruff check .      # backend lint
cd connect && uv run --group dev ruff format .     # backend format (line length 100)
cd library && go test ./...                        # library suite (needs ffmpeg for its test files)
```

`pnpm dev` opens the Electron window with the Chrome DevTools Protocol on
localhost:9222, and development builds put a handle on the app at
`window.__beacon` (`src/renderer/src/devHandle.ts`). Together they let a
problem be looked at in the session it shows up in, instead of a fresh one
that has lost the cast, the song and the open view.

CI runs exactly these (`.github/workflows/test-frontend.yml`,
`test-python.yml`, `test-library.yml`), so a green local run means a green
CI run.

## Testing

- The backend, the library and the frontend's logic (`stores/`, `services/`)
  are tested thoroughly, components for what they do and never for how they
  look.
- **jsdom is the default.** A browser test (`*.browser.test.ts`) is for what
  jsdom cannot answer, says what that is, and has no fixed waits.
- **Check a test by breaking the code it covers.** If the suite stays green,
  the test does not test.

## Conventions

- **UI:** read `docs/styleguide.md` before building or reshaping any. No
  Vuetify utility classes in templates, Options API only.
- **Investigations:** read `docs/investigations/README.md` before looking into
  streaming, casting or the playback clock. A case that cost more than an
  afternoon leaves an entry there, with the theories that were ruled out.
- **`docs/backlog/`** is what is still to be built or decided, **`docs/todo/`**
  (gitignored) the coming days. Done means removed.

### Comments

Comment the _why_, and keep it short. A comment that has to get long is
usually a sign the code itself is unclear - clarify the code first (a named
helper, a named constant) and see what is left to say.

At length only for hard problems: browser and device quirks, measured
numbers, and places that look wrong but are deliberate. A number with no
explanation is still a number nobody dares change later. The story of an
investigation belongs in `docs/investigations/`, not in the code.

Existing comments are load-bearing - when you rewrite the code around one,
rewrite the comment too rather than leaving it describing what used to
happen.

### CHANGELOG.md

The changelog documents the gap between the **last release** and the next
one, not the development history in between:

- New work goes in an `[Unreleased]` section above the released ones. A
  section with a version number and a date is published and is not edited.
- A bug introduced _and_ fixed within the same unreleased cycle gets **no**
  "Fixed" entry - nobody outside ever saw it. Correct the existing
  Added/Changed entry instead so it describes the end state.
- Entries are non-technical: what a user can see, not which function changed.

### A desktop app paired with a server

Easily forgotten: a desktop app can be paired with a Beacon server
(device-link, `docs/plans/device-link.md`), and other apps and Home Assistant
use its API. Ask of every new feature, while planning it:

- **A setting that follows the account:** shared with the paired server? It
  goes into `LINKED_FIELDS` or `NOT_LINKED_FIELDS` (`core/account_settings.py`);
  a test fails until it is in one of them.
- **Data connect keeps per account** (a history, uploads, corrections): the
  desktop app has a connect of its own and sees none of the server's unless it
  is synced (`core/server_link.py`, `routes/device_link.py`).
- **Something that plays or steers:** does it belong in the API for apps
  (`/device-link/v1/`, which may only grow) and in `home-assistant/`?
- **Versions differ:** app and server are updated apart, so either has to do
  without what the other does not know yet.

What is deliberately not synced goes into the table in the plan, with the
reason.

## Working agreements

- Work happens on the **`development`** branch and is merged to `main`. Check
  which branch you are on before making changes.
- **Commits, tagged releases, and Docker image builds/pushes are the
  maintainer's own step.** Staging changes, showing a diff and drafting a
  commit message is the useful part; running `git commit`, `build.sh` or
  `docker push` is not.
- A dev session may be running while you work. `pnpm build` writes to the
  same `out/` the running app uses, and connect holds port 9181 - don't
  build over a live session, and don't kill ports blindly.
- Other agents may be working in this repo at the same time. Uncommitted
  changes or failing tests that are not yours: report them, don't fix them.

## Things that have already bitten someone

- **Artwork caching has three layers already** (in-memory, IndexedDB, and
  connect's server cache). Do not add a fourth. Batching once quietly killed
  HTTP caching here.
- **Waveforms are deliberately never cached** - decoding takes under a
  second, and a cache would be a new thing that can go stale.
- **The bundled ffmpeg is built from a hand-written component list**, and
  `./configure` ignores a name it doesn't know as long as something else in
  the same comma list matched - so a forgotten format produces a build that
  succeeds and a track that won't play. Adding a format to the app means
  adding it to `build/ffmpeg/required-components` first; the backend suite
  and `scripts/verify-ffmpeg.sh` then fail until the recipe catches up. Read
  `build/ffmpeg/README.md` before touching anything in there.
- **Navidrome sends Subsonic clients a synthesised file path**
  (`Artist/Album/01-03 - Title.mp3`), not the real one, unless that player
  has "Report Real Path" enabled. Beacon shows what the server sent; that is
  not a bug in the path row.
