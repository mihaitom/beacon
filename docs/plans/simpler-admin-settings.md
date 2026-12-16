# Plan: simpler settings for administrators

Status: sections 1 to 4 built on `feature/simpler-admin-settings`
(sections 1, 3 and 4 in commits 3b0e0a7b and 651cde29, section 2 after
them), covered by the suites, not yet tried between two real Beacons.
Section 5 is open and has a preview. See "Handover" at the end.

## What it is for

A Beacon in Docker with its own library, a desktop app and an app like
Amperfy is set up through five kinds of access, each with a name and a place
of its own:

| What                                              | Made where                | Entered where                                         | Settings today                           |
| ------------------------------------------------- | ------------------------- | ----------------------------------------------------- | ---------------------------------------- |
| Account password                                  | Accounts                  | Login                                                 | General > Accounts                       |
| Sign-in password (made when signing in from afar) | by itself                 | by itself                                             | General > Where you are signed in        |
| App password                                      | the browser on the server | Amperfy, Symfonium, AudioMuse                         | Connections > Music apps                 |
| Device key                                        | the browser on the server | the desktop's Beacon server, Home Assistant, own apps | Connections > Beacon apps and automation |
| Logins to more media servers                      | each server               | More media servers                                    | General > More media servers             |

On top of that, "Beacon server" now means two things: the server signed in to
on the login page (another Beacon as a media server,
`beacon-as-media-server.md`), and the server the desktop app shares its
history and settings with (`ServerLinkSection`, `device-link.md`). A desktop
app that should do both today signs in with the password, then has a key
made in the browser on the server, copies it and pastes it into the desktop's
Settings.

This plan makes the common case one step, puts what belongs together in one
place, untangles the names and shows the setup as a picture. Nothing about
what is stored where changes.

## 1. Signing in and connecting in one step

When the desktop app signs in to another Beacon's library on the login page,
it has just proven the account's password to that Beacon. A checkbox under
the form, **"Also share listening history and settings with this server"**,
on by default, connects the two in the same step: no browser, no key to copy.

How:

1. The login goes on as today (`routes/own_library.py`, `_sign_in`): the
   desktop's connect gets a sign-in password from the other Beacon's
   `/library/v1/sign-in`.
2. With the box ticked, the desktop's connect then asks the other Beacon's
   connect for a key: a new `POST /device-link/pair` (private to the desktop app, not under `/v1/`) with the user name,
   that sign-in password and the device's name.
3. The other connect checks the sign-in password against the library beside
   it (a sign-in password is an app password of `KindSignIn`, so the
   library's own check answers) and makes a key as `create_device_key` does
   for a browser: the sync right, the sources right for an administrator,
   neither the Fanart/AudioMuse keys nor the sources' tokens. The key is
   filed under the account a browser signed in to that library gets
   (`session_account`, `settings_identity`): the two must come out the same,
   or the settings do not meet. Its name is the one the sign-in carries.
4. The desktop's `server_link` pairs with the key it got back, exactly as
   if it had been pasted.

Only for a library beside that connect: a Beacon in front of a Navidrome,
Jellyfin or Plex does not get this. There the desktop signs in to the media
server itself, and taking a media server's password at `/device-link/`
would let password guessing past a forward-auth that guards everything
else (`/device-link/` is let through it, see `desktop-and-server.md`). For
the own library nothing new is opened: `/library/v1/` is let through already
and takes the same password.

The endpoint counts wrong passwords per address and per account, with the
same budgets as the sign-in (`_FAILURES_PER_ADDRESS`,
`_FAILURES_PER_ACCOUNT`), and answers 404 on a Beacon without a library
beside it. A server too old for it answers 404 as well: the login then
succeeds without the connection and Settings > Beacon server says how to
connect by key, as today.

What stays as it is: the key shows in the server's list and is revoked
there; disconnecting in the desktop keeps what it keeps today; signing out
on the desktop does not disconnect. The key-and-address form in the desktop
stays for every other case. The Fanart/AudioMuse keys and the sources'
tokens still need a key made in the browser, since they are a decision the
server's user makes there.

## 2. One list of everything that reaches the account

On the server, "Music apps" (`AppPasswordsSection`), "Beacon apps and
automation" (`DeviceKeysSection`) and "Where you are signed in"
(`SignInsSection`) answer one question: what has access to my account, and
how do I take it away. They become one section, **Apps and devices**, on the
Connections tab (the name it had in 1.15.0, before it was renamed in this
cycle):

- One list, most recently used first, an icon per kind (browser, music app,
  Beacon desktop app, automation or own app), when last used, Revoke.
- One **Add** button. It asks what is to be connected - a music app like
  Amperfy, the Beacon desktop app, Home Assistant or an app of your own - and
  then opens the dialog there is today (`AppPasswordDialog`,
  `DeviceKeyDialog`). Whether that makes an app password or a device key is
  the dialog's detail, not a heading.
- Browsers and Beacons signed in with the password sit in the same list. The
  current one is marked and cannot be revoked from itself.

Only the page changes: app passwords and sign-ins stay in the library
(Go), device keys in connect, and each row is revoked where it lives. On a
Beacon in front of a Navidrome, Jellyfin or Plex the list holds the device
keys only, since the rest is that server's.

In the desktop app the Connections tab keeps the connection to the Beacon
server and the desktop's own keys for automation, which is what is there
today.

## 3. Names

- The desktop's "Beacon server" section becomes **"Sync with a Beacon
  server"** (de: "Abgleich mit Beacon-Server"), so it is not taken for the
  server signed in to. `serverLinkWhat` already says what it does.
- **More media servers** moves from General to the Library tab, next to the
  libraries. The Library tab is then offered to every account that sees
  that section, not only to an administrator or someone who may set up
  external sources (`libraryVisible` in `SettingsView.vue`).
- Help and section texts use one word per thing: "account password",
  "app password", "device key", "sign-in". A check of all five locales for
  other words in use (Zugangsschlüssel, Token, ...) is part of the work.

## 4. Saying why something is missing

A desktop app, or a Beacon signed in to another Beacon, is a player of that
library: the account's password, app passwords, scrobbling, users, moving
in and the tools stay with the library, and their sections are left out
(the commits before this plan). Today nothing says so, and an
administrator looking for the users finds nothing.

A line in the Account panel, under the server and the name, only when the session's server is a Beacon
library that is not the one beside this connect:

> This library belongs to **beacon.example.com**. Accounts, passwords,
> scrobbling and the tools are set there in the browser. [Open]

Open goes through `window.api` in the desktop app, a plain link otherwise.
Nothing like it for a Navidrome, Jellyfin or Plex: that their accounts are
theirs is already clear from the name.

## 5. Pictures

Two kinds, built in this order, with a preview first since it is a design
question of its own:

**How this Beacon is set up**, in Settings, drawn from the real state rather
than an example: this device, the server it is signed in to (own library
beside, another Beacon, Navidrome, Jellyfin, Plex), more media servers, the
connection to a Beacon server and the devices and apps of section 2. It
grows out of the figure `ServerLinkSection` already has (laptop, wire,
server, a break when interrupted). Each box leads to its section. Where it
sits (top of General or of Connections) the preview decides.

**Fixed pictures in the help**, one per setup, in the guides that describe
it:

| Setup                                                                                   | Guide                   |
| --------------------------------------------------------------------------------------- | ----------------------- |
| Beacon in Docker in front of Navidrome, Jellyfin or Plex                                | `networking.md`         |
| Beacon in Docker with its own library, Amperfy, the desktop app                         | `own-library.md`        |
| A Beacon signed in to another Beacon's library: where accounts, plays and settings live | `own-library.md`        |
| Desktop app connected to a Beacon server: what is shared, what stays                    | `desktop-and-server.md` |
| Several media servers                                                                   | `several-servers.md`    |

The help renders Markdown with HTML off (`HelpDialog.vue`, markdown-it), and
no page has a picture yet. The pictures are SVG drawn by Vue components
rather than image files, so they follow the theme and the five languages; a
Markdown placeholder (for example a container `::: figure own-library`) marks
where one goes, and the help mounts the component there. Both kinds of
picture share the same boxes and arrows.

## Order

1. Section 1 - it removes most of what needs explaining.
2. Sections 3 and 4 - small, and they make the rest read right.
3. Section 2.
4. Section 5, after the preview.

## Not part of it

- **Finding Beacons on the network (mDNS) on the login page.** connect
  announces `_beacon._tcp` already (`core/mdns.py`), but the announcement
  can only give an address on the local network, IP and port over http. A
  desktop app that keeps that address loses the server as soon as it leaves
  home, if the server is normally reached at an https address behind a
  reverse proxy, and Beacon has no setting for that address. Worth taking up
  again if Beacon gets one (a `PUBLIC_URL` the announcement could carry).
  Until then a server would also have to announce itself whether or not a
  key with the control right exists, which it does not today.
- Connecting in one step to a Beacon in front of a Navidrome, Jellyfin or
  Plex (section 1).
- Changing where anything is stored, or which device may change what.

## Work

| Where                                                    | What                                                                                                                              |
| -------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------- |
| `connect/routes/device_link.py`                          | `POST /device-link/pair` (private to the desktop app, not under `/v1/`): sign-in password checked by the library beside, key made |
| `connect/core/server_link.py`, `routes/own_library.py`   | pairing with the returned key after a sign-in with the box ticked                                                                 |
| `ServerLoginView.vue`                                    | the checkbox, for the Beacon tile with "another Beacon" in the desktop app                                                        |
| `components/settings/` (new `DevicesAndAppsSection.vue`) | one list and one Add over the three sections it replaces                                                                          |
| `SettingsView.vue`                                       | the sections' new places, the player line at the top, the Library tab's condition                                                 |
| `i18n/locales/*`                                         | the new names, in all five languages                                                                                              |
| `HelpDialog.vue`, new figure components                  | the placeholder and the pictures                                                                                                  |
| `docs/help/guides/*.md`                                  | one step instead of three in `desktop-and-server.md`, the pictures, the new names                                                 |
| `docs/styleguide.md`                                     | the figure's boxes and arrows, once the preview is decided                                                                        |

Tests:

- pytest: pairing with a sign-in password, a wrong one counted and limited,
  404 without a library beside, the key filed under the same account and
  settings identity a browser's sign-in gets, the sources right for an
  administrator only.
- jsdom: the login connecting with the box ticked and not without it, a
  failed pairing not failing the login; the list revoking each kind where it
  lives; the player line shown for another Beacon's library and not for the
  one beside or for a Navidrome.

## Handover (2026-12-16)

### What is built

- **Section 1.** `POST /device-link/pair` (`routes/device_link.py`, private
  to the desktop app, not under `/v1/`) takes the token login of a sign-in
  to the library beside it (`SubsonicClient.token_login`), has the library's
  `/library/v1/account` check it (sign-in passwords only, an app password
  gets 403) and makes a sync key, with `sources` for an administrator. The
  limits are connect's alone: the library counts nothing asked from
  loopback. The body is read after the address limit, at most 4 KB. The
  desktop side is `PUT /server-link/by-sign-in` (`routes/server_link.py`),
  under a lock from the "not paired yet" check to the write; a key it
  cannot use goes back through `DELETE /device-link/self`. 429 and 409
  (too many keys) have states of their own. The login waits for the
  pairing and for `syncWithAccount()` before the app opens.
- **Section 3.** "Sync with a Beacon server" in all five languages; More
  media servers on the Library tab, which is offered to whoever may add a
  server or has one (`libraryVisible`).
- **Section 4.** Not a card above the tabs (tried and dropped: it belongs
  to the account) but a line in the Account panel, `.account-elsewhere` in
  `AccountSection.vue`, from `libraryElsewhere` in the auth store, which
  needs `session_library_beside === false` (an older connect says nothing).

### To try live

A desktop app signing in to a Docker Beacon with its own library, the box
ticked: the key appears under Beacon apps and automation named after the
computer, Settings shows the pairing, the server's settings arrive before
the app opens. Then once with the box cleared, and once behind Authentik
(`/device-link/` is let through already).

### Section 2, built

`DevicesAndAppsSection.vue` replaces `AppPasswordsSection`,
`SignInsSection` and `DeviceKeysSection`, under the title 1.15.0 had,
"Apps and devices" (`deviceKeysTitle`), so the changelog's rename entry
went and only the desktop's "Sync with a Beacon server" stays in it. One
list: this sign-in first and without a button, then a live key, then by
last use (the time made for one never used, so a new one is at the top),
folded past seven. The kind is in the icon and the status line; the stream
choice of a music app and the rights of a key sit under the name. Add is a
menu of the kinds (music app only with the library beside); the desktop
app has one kind, so its Add opens the key dialog directly, and keeps the
port setting. `DeviceKeyDialog` takes the kind as a prop and lost its own
choice. Help pages and the Home Assistant integration's texts say
"Apps and devices" and "Add".

### Section 5, next

`docs/plans/admin-settings-figures-preview.html` is the agreed direction.
Open it from the repository root with
`python3 -m http.server -b 127.0.0.1 8765` and
`http://127.0.0.1:8765/docs/plans/admin-settings-figures-preview.html`
(it takes the icons and Inter from `node_modules`). Decided:

- Each side a stack of rows whose lines run into a rail, the rail meeting
  the centre box at its middle; the box at its natural height; sides
  centred on their own; no arrowheads, the column heads give the direction.
- The kind of access as an icon on the line, as text in the box, and in a
  legend of the kinds the figure uses.
- Flat fills, no gradients. Warnings in the warning colour, line and dot.
- On a phone (container query, about 560px) one column: the centre box
  first, then each side as a list along a vertical line, dashed for sync.
- Motion: the server link card's travelling dot (`link-pulse`) on live
  lines, the move-in dialog's marching dashes (`move-in-travel`) on sync,
  nothing on a line with a problem, none with reduced motion. **Not
  settled**: the owner wants to see it in the app first, so keep it easy to
  turn down or off.
- Hovering or focusing a row lights it and its line and dims the rest a
  little.

Build it as shared components (say `components/figures/`), one for the
rows-and-rails figure and one for the "stays where" lists, with every text
through i18n. The live figure goes at the top of the Connections tab, fed
by the auth, linked-servers and server-link stores and the lists of section
2, each box leading to its section. In the help, a Markdown container
(`::: figure own-library`) renders a placeholder that `HelpDialog.vue`
mounts the component into; markdown-it has HTML off and stays so. The
narrow layout is computed layout, so it belongs in a `*.browser.test.ts`,
behaviour (which boxes for which state, where a click goes) in jsdom. The
styleguide gets a section for the figures once they are built.
