# Plan: the account password in other apps

Status: planned 2026-12-16, not built. Chosen app passwords
(`feature/own-app-passwords`) come first and are a prerequisite: the rule
"an app password is never the account password" is already enforced there.

## What it is for

Other apps reach Beacon's own library through Subsonic, and today only with
an app password (`docs/help/guides/own-library.md`, "Other apps"). Chosen app
passwords make those easy to type, but someone coming from Navidrome still
expects the account password to work in their app, as it did there. A Beacon
linked to another one with the Navidrome tile hits the same wall.

So: a switch per account that lets the account password open `/rest/` too.
Off by default.

## Why it is not simply allowed

Most Subsonic apps sign in with a token: `md5(password + salt)`. The server
can only check that if it can read the password. Beacon keeps the account
password as a scrypt hash only (`store/users.go`), which cannot be turned
back. The plain `p=` sign-in could be checked against the hash, but few apps
use it, and scrypt on every request would be slow.

Turning the switch on therefore means keeping a second, readable copy of the
account password, sealed with the same key as the app passwords (AES-GCM,
`store/passwords.go`, `sealSecret`). That is what Navidrome does for every
account.

## What it costs, and what the switch says

- Whoever gets both `library.db` and its key file has the real password.
  Used elsewhere too, that is more than the music.
- Some apps put the password in the address (`p=` or `t`/`s` with `u=`), and
  a proxy log keeps it. An app password found there opens the music; the
  account password opens the account and its settings.
- It cannot be revoked per app: only switching it off or a new password
  stops all apps at once.
- No format and bit rate per app; those belong to an app password.

The hint beside the switch says this in one sentence, and points to app
passwords as the recommended way.

## Design

**The readable copy is an app password row of its own kind.**
`app_password.kind = 'account'`, the sealed account password in `sealed`,
`key_hash` NULL (never an apiKey, as chosen ones), at most one per account.
That way:

- `MatchAppPassword` (Subsonic's `authenticate`) finds it like any other, by
  `p` or by token, with no second code path. `/rest/`'s limit of wrong
  passwords per address and per account applies unchanged.
- It is listed under Settings > Connections > Apps and devices as
  "Account password in apps", with its last use, like any app.
- Revoking that entry is the same as switching it off.
- `forApps` keeps it out of `/library/v1/` like an app password: the
  account password opens Beacon itself through `/library/v1/sign-in` as
  today, not through this copy.

**Switching on asks for the account password.** Beacon has only the hash,
so the user types the password once; the library checks it against the hash
(with `pastLimit`/`wrongPassword`, as `changeAccount` does) and seals it.
`POST /library/v1/account/account-password` with `{password}`, `DELETE` to
switch off. Both only for the account itself, never an administrator for
someone else.

**A new password must never leave the old one working.** This is the part
that is easy to get wrong:

- `changeAccount` (the user's own change): reseal the row with the new
  password in the same transaction as the hash, so the switch stays on.
- An administrator setting someone's password (`ChangeUser` from
  `/users/{id}`): delete the row. The administrator must not end up holding
  a readable copy they chose; the user switches it on again after their own
  change.
- The first-start setup and a reset (`WithSetup`): delete the row too.
- Test for each path that the old password no longer opens `/rest/`.

**Chosen app passwords stay apart.** `CreateChosenAppPassword` already
refuses the account password and `changeAccount` refuses a password an app
has (`HasAppPassword`). With the switch on, both checks stay as they are:
the account row is not an app the user chose.

**Where the switch lives.** Settings > Connections, in the browser on the
server only, like app passwords (player-or-server rule: the desktop app is a
player). One switch with its hint above the "Apps and devices" list.

## Migration

`app_password.kind` has a CHECK (`'sign_in', 'app'`, migration 0005), which
SQLite cannot widen in place: the migration rebuilds the table with
`'account'` added, keeping every row, index (`app_password_key`) and the
`chosen` column from 0027. Next free number at the time of writing is 0028;
check every worktree before taking it.

## Not part of it

- The account password as an OpenSubsonic apiKey.
- An administrator switch that allows or forbids it for all accounts. Can
  come later if someone asks; each account carries its own risk.
- Navidrome's web API (`/api/`), which Beacon does not offer.

## Tests

- Library, store: the row is sealed, has no key_hash, survives `HashKeys`,
  is one per account, is gone after an admin change and a reset, resealed
  after the user's own change.
- Library, API: switching on with a wrong password is refused and counted;
  `/rest/` with the account password by `p`, `enc:` and token works only
  while the switch is on; the old password stops working after every kind
  of change; the entry is listed and revoking it switches off; an
  administrator cannot switch it on for another account. Add the two routes
  to the access table in `server_test.go`.
- Frontend: the switch asks for the password, says why a wrong one failed,
  and is hidden in the desktop app.
- Mutation check: drop the reseal or the delete in `ChangeUser`, and the
  suite has to go red.

## Help and changelog

`own-library.md`, "Other apps": the paragraph that says Beacon does not take
the account password becomes "only if you switch it on", with the costs
above in two sentences. Changelog: one Added line.
