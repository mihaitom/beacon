# Own library: sign a desktop app in with a code (Quick Connect)

**Status:** open, wanted for the version after 2.2.0 (noted 2026-12-30). Nothing
is built, the design below is a proposal.

The desktop app signs in to a Beacon server with user name and password, and
that pairs the two as well (`POST /device-link/pair`). With a code nobody types
a password, and whoever approves it sees what the device gets.

## How it would look

1. In the app: the server's address, then "Quick Connect". It shows a short
   code and waits.
2. In a browser signed in to the server, Settings > Connections > Apps and
   devices: enter the code, see which device asks, choose what it gets (the
   Fanart and AudioMuse keys, which pairing by sign-in never hands over) and
   approve.
3. The app is signed in and paired.

## What is there already

- The code and the waiting on the login page, from Jellyfin
  (`QuickConnectCode.vue`, `ServerLoginView.vue`).
- The list of devices with revoking, and the keys (`core/device_keys.py`).
- A sign-in ends in a generated password (`store.KindSignIn`, `newSignIn` in
  `library/internal/api/accounts.go`). An approved code would end in one too,
  as in [OpenID Connect](sign-in-with-openid-connect.md).

## To watch out for

- The routes answer without a sign-in, from outside too: codes that expire
  after a few minutes and work once, a limit on tries per address, and a secret
  only the asking app holds, so that knowing the code alone gets nobody in.
- Approving somebody else's code lets them in: the page has to say so, with
  the device's name and address.

## To be decided

- **Servers with a Navidrome, Jellyfin or Plex behind them:** a code could only
  replace the key copied over for pairing, not the login there.
- **An invitation link instead, or first:** a code only helps people who are
  signed in somewhere already. For new listeners, a link where they choose
  their own password would do more.
