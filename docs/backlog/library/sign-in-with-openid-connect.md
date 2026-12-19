# Own library: sign in with OpenID Connect

**Status:** open, not for the next version (decided 2026-12-15). Wanted as
OpenID Connect, the way Audiobookshelf has it, rather than by a header from a
forward auth. Nothing is built; the design below is a draft, not a decision.

## What it is for

An account of Beacon's own library signs in with Authentik, Authelia,
Keycloak or another provider instead of a user name and password. Only the
own library: Navidrome, Jellyfin and Plex want their own login, and an
identity from the provider means nothing to them.

The gain is small as long as Beacon remembers a sign-in: one password less
per device. It matters more where many people share a server and accounts are
kept in one place.

## How it would look

- The login page keeps its tiles, since the provider says who someone is,
  not which music server they want. The Beacon tile gets a button "Sign in
  with ...", with the provider's name, beside user name and password.
- No automatic sign-in: after signing out one would be back in at once and
  never reach the other tiles.
- The password stays possible, so a provider that is down or set up wrongly
  locks nobody out.

## Where it docks on

A sign-in ends in a generated password of the kind `store.KindSignIn`
(`newSignIn` in `library/internal/api/accounts.go`), which the renderer uses
from then on. OpenID Connect only replaces the check before it. What follows
(sessions, "Where you are signed in", signing out) stays as it is.

The flow is the authorization code flow with PKCE, `state` and `nonce`, the
provider read from its discovery document. The generated password must not
come back in the address: the callback hands the page a short-lived code that
works once, and the page exchanges it.

Other apps keep needing an app password, since Subsonic knows no OpenID
Connect.

## To be decided

- **Which account it is.** Matching by user name alone lets whoever can pick
  a name at the provider into that account. Safer: an account is linked once
  (by its owner while signed in, or by an administrator) and then recognised
  by the provider's issuer and `sub`, which needs a migration.
- **An unknown person:** refused, or given an account made on the spot. Such
  an account needs its libraries from somewhere, and has no password.
- **Where it is set up:** Beacon's settings (administrators, client secret
  sealed like the app passwords) fits "nothing about the library in the
  environment".
- **Beacon's public address**, which the provider needs for the redirect:
  entered, or taken from a trusted proxy's headers.
- **Who runs the flow**, the library or connect. The callback has to be
  reachable without a login.
- **Desktop app:** through the system browser and back, or left with the
  password at first.
- **iOS home-screen app:** whether the way to the provider and back stays
  inside the app has to be tried on a device.

## Set aside

**A header from a forward auth (`Remote-User`)**, as Navidrome has it.
Smaller to build, but it only helps where a forward auth sits in front of
Beacon, and a proxy set up wrongly lets anyone sign in as anyone by sending
the header.
