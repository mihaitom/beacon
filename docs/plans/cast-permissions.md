# Plan: cast permissions

Status: done - built 2026-09-21, Plex added 2026-09-26, home network or
outside added 2026-12-09. Kept as the design
record for server admins deciding who may cast, so the decisions do not have
to be re-derived from the code later. The code is
`connect/core/cast_permissions.py`, `connect/routes/cast_permissions.py`, the
enforcement points in `/play`, `/play-url`, `/join` and `/claim`, and
`src/renderer/src/components/settings/CastPermissionsSection.vue`. What users
are told is in [help/features.md](../help/features.md).

The goal, as the maintainer put it: an admin shares their Beacon with other
people, but household outsiders should not be able to grab the speakers.
That is a **server-wide policy**, not a per-device matrix: an account that
may not cast can still browse, play locally and use everything else, it
just cannot cast to any device. The policy has three parts, all
server-wide:

- a **mode** - `allowlist` (the listed accounts may cast) or `blocklist`
  (the listed accounts may not);
- a **default for accounts not on the list** (`default_allow`), which is
  also what a brand-new account gets, since a new account is simply one
  that is not on the list yet;
- the **list** itself.

Per-device granularity is deliberately deferred; the storage below is
shaped so it can be added later without a migration.

The feature only makes sense in the Docker/web build. The desktop build
spawns its own connect per start with a fresh token and exactly one user
(see `src/main/index.ts`), so there is nobody to restrict and the settings
surface must not appear there at all.

## The honest framing: this is a policy, not a security boundary

Everything below enforces an administrative rule among the people sharing
one deployment. It is not a wall against someone who holds the shared
token, and the plan should not pretend otherwise. Two facts from the code
decide that:

- `require_token` (`core/auth.py`) checks **one instance-wide**
  `CONNECT_TOKEN`, which nginx injects on every same-origin request (see
  `ng.conf.template`). On the HTTP level every user is the same caller.
- The session id is **client-asserted and not a secret**. The renderer
  computes it as a plain FNV-1a hash of
  `normalizedServerUrl::serverType::(userId|username)`
  (`services/connect/session-id.ts`) and sends it as `X-Connect-Session`.
  Anyone who knows a target account's server URL, type and username can
  compute that id and send it. The backend has no other way to tell who is
  asking.

Device claims (`core/claims.py`) already rest on exactly this trust: a
session is whoever it says it is. Cast permissions inherit it. Making this
a real boundary would mean per-account credentials or per-account tokens
instead of the instance-wide one - a separate, much larger change, and one
that would touch every route. Recorded here so nobody reads the rules file
as stronger than it is.

What _is_ verified: `/config` runs `media.ping()` and only sets
`session.authenticated` afterwards (`routes/devices.py`), and the bridges
resolve the real user from the credential, ignoring a passed-in name
(`test_jellyfin_reports_the_accounts_admin_rights` calls `get_user` with
`"whoever"` and still gets the token's user back). That verified identity
is what the rules attach to - not `session.display_name`, which comes from
the request body's `username` field and is pure display text.

## What "who" means

The allow-list holds **verified usernames of the casting session**:

- `server_type` and `server_url` - which media server the session
  authenticated against.
- `username` - resolved from the credential, never from the request body.

`/config` is the only place a session becomes authenticated, so that is
where this is resolved once and kept on `SessionState`:

- `account_server_type`, `account_server_url`, `account_username` and
  `account_is_admin` on `SessionState`, set in `/config`
  (`routes/devices.py`) **after** `media.ping()` succeeds.
- Resolved by `resolve_account()` in `media/__init__.py`, which dispatches
  like `routes/proxy.py` does: Jellyfin -> `jellyfin_bridge.get_user`, Plex
  -> `plex_bridge.get_user`, Subsonic -> `media.call("getUser.view", ...)`.
  For Subsonic the client-supplied username has to go in as the query
  parameter (the endpoint needs one, and Navidrome only answers about the
  caller's own account), but only the **returned** username is trusted.
- If the lookup fails, the account stays unverified and gets the default
  for accounts not on the list (see `is_allowed()` below). No guessing.

`session.display_name` is the verified username too where there is one, so
"in use by" shows the real account instead of whatever the client typed;
the request body's name is only the fallback.

## Where the account list comes from

The picker offers every account that has ever authenticated against this
server through this Beacon, plus the server's own list where it will
actually answer. There is no free-text entry: an account this Beacon has
never seen cannot be picked.

That is not a gap for the stated goal. The allow-list means "these may
cast, everyone else may not", so the admin lists the household, and every
other account - including one this Beacon has never seen - is blocked once
the list is non-empty.

- **Every server type**: the accounts recorded at `/config` from the
  verified username (`core/cast_permissions.py`'s `known_accounts`, kept in
  the rules file under `known`). This is the one list that works uniformly,
  since no provider Beacon speaks to can be enumerated the same way. It
  persists across restarts and outlives a session being reaped.
- **Jellyfin**: additionally `GET /Users` (RequiresElevation), which
  returns accounts that have never signed in here too. The bridge maps
  `getUsers.view` -> `/Users` (`media/jellyfin_bridge.py`), and
  `GET /cast-permissions` calls it.
- **Subsonic / Navidrome**: the OpenSubsonic spec says an admin's
  `getUsers.view` returns every user, so it is asked. **Navidrome does not
  implement that**: verified in its own source (`server/subsonic/users.go`)
  from v0.50 through master, `GetUsers` returns
  `[]responses.User{buildUserResponse(loggedUser)}` — the calling user
  alone, for admins too. A one-entry answer is therefore indistinguishable
  from a genuine one-account server, and `GET /cast-permissions` treats it
  as "no usable list". A spec-compliant server that answers with more than
  one user gets `lists_users: true` and its real list.
- **Plex**: the media server has no user list of its own - that lives at
  plex.tv and needs the account token - so the picker offers only the
  accounts that have signed in here (`lists_users: false`). How a Plex
  account gets a verified name at all is its own section below.

A later change could get Navidrome's real list by logging in to its native
API with the account password (which the renderer holds for silent restore)
and reading `/api/user`; that adds a second auth path, sends the password
to connect, and would only help one server type, so it is not done here.

The list is a convenience for the admin UI. The rule still matches the
username resolved from the casting session's own credential, not whatever
the list says.

## The rules store

`core/cast_permissions.py`, one JSON file (`cast_permissions.json`) under
`CONNECT_DATA_DIR` next to `radio_stations.json` and
`account_settings.json`.

**It does not live in `account_settings.json`, on purpose.** That route
(`routes/account_settings.py`) takes `server_type`, `server_url` and
`username` as query parameters and is gated only by `require_token`, so any
client can read and write **any account's** settings. Authorization data
there would let every user grant themselves permission. The cast-permission
routes derive the server from the session and verify the writer is an
admin, and the file is written only server-side.

Shape, per server:

```json
{
  "servers": {
    "jellyfin|media.example": {
      "mode": "allowlist",
      "default_allow": false,
      "accounts": ["alice", "bob"]
    }
  },
  "known": {
    "jellyfin|media.example": ["alice", "bob", "rita"]
  }
}
```

- Outer key: `server_type|normalized_server_url`.
- `servers[key].mode`: `allowlist` (listed may cast) or `blocklist`
  (listed may not). An unknown value falls back to `allowlist`.
- `servers[key].default_allow`: what accounts not on the list get, and so
  what a brand-new account gets.
- `servers[key].accounts`: the list. A nested `devices` key can be added
  later for per-device exceptions without touching the outer shape.
- `known[key]`: every account seen at this Beacon for that server, written
  by `/config` (see "Where the account list comes from"). Observation, not
  configuration — `set_policy` preserves it, and `record_account` leaves an
  unreadable file alone rather than moving it aside, so recording can never
  be the write that loses the rules.
- **No server entry means the server was never configured and everyone may
  cast.** This is the update migration: an existing instance has no file,
  and reading "nothing configured" as "nobody may cast" would silently
  switch casting off for the whole deployment on update. Same reasoning as
  [the radio stations migration](../backlog/radio/stations-per-account.md). An **empty list is not the
  same thing**: it is a real configuration (allowlist + empty blocks
  everyone but admins, a lockdown; blocklist + empty blocks nobody). That
  is why the entry is written even when the list is empty, and only its
  absence means "open".
- Admins of that server are always allowed, listed or not. Rationale: an
  admin cannot lock themselves out of the deployment they manage, and there
  is no separate break-glass path otherwise. Decision point - if admins
  should be subject to the policy too, this is the line to change.

URL normalization: the rule key is the _same_ for `http://host` and
`https://host` (the frontend adopts `resolved_url` after `/config`, but a
second session logging in over the other scheme would otherwise hash to a
different server and miss the rules). `normalize_server_url()` follows the
frontend's rule from `services/connect/session-id.ts`'s
`normalizeServerUrl` (strip scheme and trailing slash, lowercase the
authority, drop a default port). `core/account_settings.py` does not
normalize; that is a separate inconsistency.

Reads and writes take the same care `account_settings.py` does: a
`threading.Lock` around read-modify-write, and write-to-temp +
`os.replace()` so an interrupted write cannot take the whole file down.

## Enforcement

Backend-side, in the cast routes, not in the frontend - filtering the
picker is cosmetic, and `/play` and `/play-url` are reachable with the same
shared token directly.

The check sits next to the claim check, where the target has just been
resolved:

- `routes/playback.py`'s `/play`
- `routes/playback.py`'s `/play-url`
- `routes/join.py`'s `/join` (both the dispatch and the paused-reservation
  path)
- `routes/join.py`'s `/claim`

`authorize()` (called as `authorize_async()` from the routes, since the
rules are a file read under a lock) answers a single question - "may this
account cast at all on its server" - and refuses the whole dispatch when it
may not. It runs before claiming, so a refused dispatch never claims a
device and then has to release it. Since the policy is server-wide, no
per-target walk is needed; `list_target_pairs()` stays out of this.

The answer is `is_allowed()`: admins always pass; an unconfigured server
passes everyone; otherwise a listed account gets the mode's answer and an
unlisted one (including an account whose username could not be verified)
gets `default_allow`.

Not in scope for this check:

- `/pause`, `/resume`, `/seek`, `/stop`, `/device-stop` operate on the
  already-resolved target set. A rule change mid-session does not
  retroactively stop playback; it is re-checked on the next dispatch.
- The remote control (phone) drives the desktop session through the same
  session, so it is governed by the desktop account's rules - correct, it
  is the desktop that casts.

Response shape, mirroring `device_in_use` (`core/session.py`) and
`delivery_failed` (`delivery/errors.py`) so the frontend can tell it apart:

```json
{ "error": "cast_forbidden", "account": "guest" }
```

Frontend: `cast_forbidden` is in the error union in
`services/connect/types.ts`, with a `castForbidden` message in all five
locales ("This account may not cast to speakers on this server.").

## Display filtering

`/discover` (`routes/discovery.py`, `may_cast()`) hides every cast target
from an account that may not cast at all, so the picker does not offer a
choice that will be refused. The Remote Control's `/devices` asks the
desktop for its list, so it gets the same filtering. One exception:

- A device currently claimed **by this session** stays visible, so a rules
  change cannot hide a device that is still playing for you.

The filter is presentation only; the enforcement above is what actually
matters.

## Admin surface

Two routes, admin-only:

- `GET /cast-permissions` - the session's own server's `accounts`, `mode`
  and `default_allow`, plus `suggested_accounts` and `lists_users` for the
  picker (see "Where the account list comes from").
- `PUT /cast-permissions` - replace that server's `accounts`, `mode` and
  `default_allow`.

Both derive the server from the session, never from query parameters, and
both check `session.account_is_admin`. `is_admin` is cached on the session
from `/config`; a media server changing the flag takes effect at the next
login, which is acceptable.

"Admin" is always admin _of one server_. Sessions of different servers can
live on one connect instance, and a Navidrome admin must not govern
Jellyfin users. Rules are therefore scoped per `(server_type, server_url)`,
and the write route refuses when the session's server has no matching
scope.

## Frontend

A Settings section (`CastPermissionsSection.vue`), shown only when all of
these hold:

- there is no `window.api` (Docker/web build - same test
  `composables/useIsMobileWeb.ts` uses),
- the session's server type is one Beacon can name the account for (all
  three, since Plex was added - see below), and
- `authStore.isAdmin === true` (already resolved through
  `/rest/getUser.view`, see `stores/auth.ts`'s `resolveAdminRole()`).

It follows the capability pattern rather than one-off checks: a
`castPermissions` capability in `services/capabilities.ts`, with the
component's own web-build check handling the `window.api` half. Unlike the
other admin-gated capabilities, this one requires a _definite_ admin:
`isAdmin === null` leaves it off, because the save route 403s for a session
whose admin flag was never resolved and a section that cannot work should
not be offered.

The section shows one "Who may cast?" select with the four states the
(mode, default_allow) pair can be in — everyone / only the listed accounts /
everyone except the listed accounts / nobody except administrators — plus a
multi-select of account chips offered from `GET /cast-permissions`'s
`suggested_accounts` (see "Where the account list comes from"; there is no
typing). The list is hidden for "everyone"/"nobody", where it has no
effect. A line under the select spells out the resulting rule, since not
every choice is obvious at a glance, and `lists_users: false` adds a note
that only accounts that have signed in here are listed. Saving does a
`PUT /cast-permissions` with the pair behind the chosen state.

i18n: new keys in all five locales.

## Plex (added 2026-09-26)

The server token a Plex session runs on cannot name its account:
`plex_bridge.get_user` only learns owner-or-not from `/:/prefs`, and the
account lives at plex.tv. What can name it is the **account token** the PIN
login produces (`routes/plex_auth.py`), which the renderer used to drop
after listing the servers.

- Right after a PIN login, `/config` carries `plex_account_token` once.
  `routes/devices.py`'s `_resolve_plex_name()` asks plex.tv for that
  account's servers and accepts the name only if the submitted server token
  is one of them - otherwise a client could pair its own server token with
  somebody else's account token and borrow the name.
- The confirmed pair is remembered in `cast_permissions.json` under
  `plex_tokens`, keyed by the SHA-256 of the server token (the file never
  holds a working credential). A later `/config` with only the server token
  - a reload, a restart - finds the name there. The account token itself is
    stored nowhere: it grants the whole Plex account, not one server.
- A session that logged in before this existed has no entry and counts as
  "not listed" until its next PIN login. That is the safe direction.
- **Rules are keyed by the server, not the URL.** `list_resources()` hands
  each client whichever connection suits it (LAN address, plex.direct,
  relay), so a listener away from home would reach the same server under a
  different URL than the admin and slip past a URL-keyed rule. Plex rules
  use `plex://{machineIdentifier}`, asked of the server's own `/identity`
  rather than taken from the request; only if that fails does the
  identifier the login sent stand in.

## Home network or outside (added 2026-12-09)

The policy above is what applies on the home network. On top of it, a
server entry can carry a rule for requests from anywhere else:

```json
"outside": { "mode": "listed", "accounts": ["alice"] },
"home_networks": ["2001:db8:1::/64"]
```

- `outside.mode`: `same` (as at home), `listed` (only `outside.accounts`,
  plus admins), `admins`, or `nobody` - admins included there, since an
  admin can still change the rule from anywhere, so there is no lock-out.
- The outside rule can only **narrow** the home rule. An account blocked at
  home stays blocked outside even when it is on the outside list; anything
  else would make the outside list a second way in.
- No `outside` key means `same`, so existing files need no migration.

**What counts as home** (`core/client_origin.py`): every address the
internet does not route to (`not ip.is_global`: private ranges, loopback,
link-local, IPv6 ULA, and 100.64.0.0/10, where Tailscale puts its
devices), plus the admin's `home_networks`. The extra list exists for IPv6:
a device at home usually talks from a global address, which the first test
would call outside. An address that cannot be parsed counts as outside; a
check outside any request (a background task) counts as home.

**Whose address.** `ClientOriginMiddleware` resolves it once per request
through `trusted_proxies.client_ip()`, the same rule party mode and the
device-key limit use, and keeps it in a context variable, so `authorize()`
reads it without the cast routes having to hand a request down. The address
is therefore whatever device sent the cast request: the browser tab calling
`/play`, or the app behind a device key. The Remote Control is left out on
purpose: it exists for the desktop app, which has no cast permissions, and
the desktop always discovers and casts from where it stands.

**Failure direction.** A proxy missing from `TRUSTED_PROXIES` makes every
request look like it comes from that proxy, which is on the home network,
so the outside rule silently never applies. The Docker image always has its
own nginx in front, which appends a hop, so an untrusted proxy before it
shows up as two `X-Forwarded-For` hops: `GET /cast-permissions` reports
that as `proxy_untrusted` (`party_probe.forwarded_untrusted()`) and the
settings warn. It also reports the admin's own address and whether it
counts as home, which is the one check an admin can make from there.

Known limit: a device at home that reaches Beacon through its public domain
and a tunnel or hairpin NAT arrives with the household's public address
and counts as outside. With a fixed public address that address can be
added as a home network; with a changing one only split DNS (the domain
resolving to the LAN address at home) helps.

The refusal carries `outside: true` when the account could cast from home,
so the app says "not from outside the home network" instead of the plain
refusal. `/discover` uses the same check, so the picker is empty from
outside where the rule says so.

## Testing

What the suites cover (`connect/tests/test_cast_permissions.py` and the
route tests, `CastPermissionsSection.test.ts`):

- `core/cast_permissions.py`: unconfigured means open; allowlist blocks
  unlisted and lets listed through; blocklist the reverse; an empty
  allowlist locks down; an unverified username lands on the default; admin
  bypass; normalization collapsing http/https; atomic write; and the
  "unreadable file must not be overwritten" path that
  `account_settings.py` already covers.
- Enforcement: one test per route (`/play`, `/play-url`, `/join`,
  `/claim`) that a forbidden account is refused and **not** claimed, and
  that a listed account passes.
- Admin route: a non-admin session is refused; a session of a different
  server cannot edit another server's rules.
- `jellyfin_bridge.getUsers.view` maps `/Users` and a non-admin gets the
  server's own refusal through.
- Frontend: the section is hidden without `window.api` and for
  `isAdmin === false`; each of the four choices maps to the right
  (mode, default_allow) pair on load and on save; a save sends the expected
  payload. Per `CLAUDE.md`, do not pin down copy or element counts.

## Not in scope

- A real security boundary (per-account credentials/tokens). This is a
  policy among cooperative users, as stated at the top.
- Per-device allow-lists (the matrix). The `accounts` key leaves room for a
  nested `devices` map later.
- Per-user volume limits or scheduling.
