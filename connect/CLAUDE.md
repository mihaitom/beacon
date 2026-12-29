# connect/ - working context

Loaded when working in here; the root `CLAUDE.md` holds what applies everywhere.

**`connect/` - the backend** (Python 3.13, FastAPI, `uv`)

| Path                     | What it is                                                                                                                                                                                                                                          |
| ------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `connect/main.py`        | App bootstrap. `load_dotenv()` runs _before_ the `core.*`/`routes.*` imports on purpose - several of them read their config at module import time                                                                                                   |
| `connect/routes/`        | HTTP surface. `proxy.py` is the important one: `/rest/*` is a transparent passthrough to the media server, or to `media/jellyfin_bridge.py` / `media/plex_bridge.py`, which speak Subsonic on their behalf                                          |
| `connect/core/`          | What is kept on disk goes through `store.py` (JSON files) and `accounts.py` (a folder per server and user), see `docs/plans/data-directory.md`. Sessions, auth, the playback clock, radio (relay, ICY metadata, history), waveform, recommendations |
| `connect/delivery/`      | One module per cast target: `sonos.py`, `airplay.py`, `chromecast.py`, `dlna.py`, coordinated by `manager.py`                                                                                                                                       |
| `connect/static/remote/` | The phone Remote Control UI - plain JS, no build step, served by connect itself                                                                                                                                                                     |
| `connect/static/party/`  | Build output (gitignored) of the party-mode guest page, `src/renderer/src/party/` via `pnpm build:party`. Reachable without a login, so `routes/party.py` serves only it and checks everything (see `docs/help/guides/party-over-the-internet.md`)  |
