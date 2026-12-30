# Contributing to Beacon

Thanks for wanting to help. This page says what is most useful, what to talk about first, and how to get a change from your machine into Beacon.

## Bug reports

Bug reports are genuinely welcome. If something is broken, or misbehaves against a server, speaker or phone I have no way to test here, please [open an issue](https://github.com/mihaitom/beacon/issues/new/choose) - that kind of report is the most useful thing anyone can send me. [Reporting a problem](docs/help/faq/reporting.md) explains which log helps and where to find it.

A security problem is the exception: please report it privately, as [SECURITY.md](SECURITY.md) describes.

## Fixes

Fixes are the easiest kind of pull request to merge, and a small one needs no issue first. One fix per pull request, please, with what went wrong and how to see it.

**Fixed something in your own fork?** I would love to have it back. If a pull request is too much work, an issue with a link to the commit is plenty. Either way you are credited in the changelog.

## Features

Features are a different matter, and it is only fair to say so up front: Beacon is deliberately opinionated. It is the player I want to use, and a good deal of what it deliberately does _not_ do is a decision rather than an oversight. So a feature PR may well get a friendly "thanks, but this one isn't for Beacon" - and if that happens it is almost never about the quality of the work, only about whether the feature belongs in this particular app.

A lot of that comes down to settings. Beacon does a lot by now, but it should not ask a lot: every setting is a question the app asks you instead of quietly answering itself, and every option is one more combination to build, test and live with for years. So the bar for adding one is deliberately high: a feature that simply does the right thing for most people is nearly always better than the same feature with a switch next to it, and "make it configurable" is usually the answer I am trying hardest to avoid.

Which is why, if you have an idea you would like to build, please open an issue and let's talk it through before you spend your evenings on it. I would much rather say "yes, and here is how it should fit" early than turn down something you have already finished. The same goes for changes to how something looks.

And if we simply want different things from a music player, that is fine too: GPL-3.0 exists precisely so you can take this in your own direction.

**Built an app that plays into Beacon as an external source?** It stays your own project, and [community/README.md](community/README.md) says how to get it listed.

## Setting up

You need:

- Node 22.18 or newer in the 22 line, or 24.12 and up, with [pnpm](https://pnpm.io/installation)
- [uv](https://docs.astral.sh/uv/), which also fetches the right Python
- `ffmpeg` on your `PATH` (only the packaged app brings its own)
- A Navidrome, Jellyfin or Plex server to log in to

```bash
git clone https://github.com/mihaitom/beacon.git
cd beacon
git switch development
pnpm install
pnpm dev        # the desktop app and its backend
pnpm dev:web    # or the same in a browser
```

The backend creates its access token on the very first start, which can be too late for the frontend. If you cannot log in then, stop it and start it once more.

The frontend is in `src/` (Vue 3, Vuetify, Pinia, TypeScript), the backend in `connect/` (Python, FastAPI). [CLAUDE.md](CLAUDE.md) is the tour of the code: what is where, the conventions, and the mistakes that have already been made once. It is written for AI assistants, but reads just as well for people. [docs/README.md](docs/README.md) lists the rest.

## Making the change

- **Branch off `development`** and open the pull request against it. `main` only holds what is released.
- **Frontend:** components use the Options API, and layout goes into scoped styles rather than Vuetify's utility classes. Read [docs/styleguide.md](docs/styleguide.md) before changing anything visual.
- **Text in the app** exists in five languages (`src/renderer/src/i18n/locales/`). A new string needs all of them.
- **Servers:** Jellyfin and Plex are translated to Subsonic in `connect/media/`. A change to what Beacon asks a server for has to work there too. Say which servers and speakers you tried it with; not having all of them is fine.
- **Streaming, casting or the playback clock:** look through [docs/investigations/](docs/investigations/README.md) first. Many obvious ideas have been tried there, with what came of them.
- **Tests:** a fix comes with a test that fails without it. Test what the code does, not how it looks.
- **Changelog:** if users will notice the change, add a line under `[Unreleased]` in [CHANGELOG.md](CHANGELOG.md), in their words rather than the code's.
- **Commit messages** follow [Conventional Commits](https://www.conventionalcommits.org/), like `fix(radio): ...`.

Leave version numbers and releases to me.

## Checks

The ones for the half you changed have to pass. CI runs them on every pull request, and the git hooks that `pnpm install` sets up run most of them when you commit and push.

```bash
# Frontend
pnpm lint
pnpm format
pnpm type-check
pnpm test:unit
pnpm test:layout    # once before: pnpm exec playwright install chromium

# Backend
cd connect
uv run --group dev ruff check .
uv run --group dev ruff format .
uv run --group dev pytest
```

## Using AI

Beacon is developed with AI assistance, so yours is welcome too. What counts is the same as for any other change: you have read it, tried it in the running app, and can say why it is right.

## Running your own fork

You are free to take Beacon in your own direction and publish it. If you do, please let it speak for itself rather than for this project. The services Beacon asks for lyrics, artwork and radio stations go by what it tells them: if a fork causes trouble under Beacon's name, it is Beacon that gets blocked, and the people behind the fork may never hear about it.

Before you publish a build, change:

- **The User-Agent** to your repository's address: `USER_AGENT` in `connect/lyrics/shared.py`, and `agent` in `library/internal/similar/similar.go` for what Beacon's own library asks.
- **The Fanart.tv project key** to your own, from [Fanart.tv](https://fanart.tv/get-an-api-key/): `_PROJECT_KEY` in `connect/core/fanart.py`.
- **The AcoustID application key** to your own, from [AcoustID](https://acoustid.org/new-application): `CLIENT_KEY` in `connect/core/acoustid.py`. Left empty, Beacon does not offer to recognise songs by their sound.
- **Where updates come from**, or your users are offered this project's releases in place of yours: `GITHUB_REPO` in `src/renderer/src/services/project.ts`, `RELEASE_DOWNLOADS` in `src/main/index.ts` and `publish` in `electron-builder.yml`.

The Fanart.tv and AcoustID keys are the only ones built into Beacon. They are public because they have to be, not because they are there to share. Every other key is entered by whoever runs Beacon.

A fork you only use to prepare a pull request needs none of this, and the pull request should leave these values as they are.

## License

Beacon is [GPL-3.0](LICENSE), and what you contribute is published under the same license.
