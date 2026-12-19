# Plan: connection options on the login page

Status: planned 2026-12-08. The internal address and the login page are built
(the latter not yet tried against a real Authentik), the certificate is not. Read against the code and the
documentation of Authentik, Authelia and Cloudflare Access. Authentik is
measured, the other two are not.

## What it is for

How Beacon reaches a media server is set with environment variables today: an
internal address, a client certificate. They hold one value for the whole
installation, need a restart, and are no help to somebody who changes between
servers. A server behind a login page (Authentik, Authelia, Cloudflare Access)
cannot be reached at all.

The login page gets a collapsed **Advanced** section:

| Option                      | For                                             | Phase |
| --------------------------- | ----------------------------------------------- | ----- |
| Internal address            | audio without the detour through a public proxy | 1     |
| Client certificate and key  | a proxy that requires mTLS                      | 3     |
| Access through a login page | Authentik, Authelia, Cloudflare Access, others  | 2     |

In Docker and in the desktop app, for Navidrome/Subsonic and Jellyfin. Plex
finds its address itself and gets none of it at first.

**`SERVER_LOCK` switches all of it off**, in connect and not just on the page.
Then only the operator's variables count. Without the lock a variable that is
set still wins, and the field says so. Nothing changes for existing
installations.

Since 2026-12-13 `NAVIDROME_INTERNAL_URL` and `JELLYFIN_INTERNAL_URL` are
gone (connect names them in its log at start): the internal address is the
account's own. An installation that signed in at the internal address
because of a login page at the normal one now gets past it with an access,
or signs in at the internal address directly.

## The internal address

### Who you are and where the music comes from

With the operator's variables connect verifies a login at the internal address and files the account
under the normal one. That is fine while only the operator can set it. Typed in
by anyone, a server of their own could answer "this is Alice", and they would
be in that account's history and cast permissions.

So the two are separated: **the normal address says who somebody is, the
internal one only supplies the music.**

- `/config` runs `ping()` and `resolve_account()` against the normal address,
  and a `ping()` with the same login against the internal one. A newly entered address that fails is an error on the form, where it can be corrected. One that worked before gives way to the normal address until the next sign-in, for a laptop away from home.
- The internal address belongs to the account and is stored in connect once the
  login is confirmed. All devices of an account share one session, so a phone
  without the setting would otherwise switch a running cast back to the detour.
- Normal address down later: connect remembers confirmed logins as a hash, as
  `remember_plex_account()` does. Such a login is accepted for 90 days if the internal address accepts it too, and forgotten as soon as the normal one refuses it (`core/login_addresses.py`).
- The operator's variables keep today's behaviour, verifying at the internal
  address. Many of those installations have a login page at the normal one.

If connect can never reach the normal address, the internal one is simply the
address to sign in with. The browser gets everything through connect anyway.

### What must not come from it

Somebody's own server behind the internal address reaches only their own
session:

- The cover cache (`_scope()` in `routes/coverart.py`) and AudioMuse's server
  mapping are shared, so both are keyed by the address the data came from.
- The admin role is asked for at the normal address, for app keys too
  (`at_login_address()`), and the app takes it from `/health` instead of asking
  through `/rest`.

Beacon asks whatever address is entered, its own network included, and the error
says roughly what is there. The address to sign in with always allowed that, to
anybody who can open the login page. `SERVER_LOCK` with `SERVER_URL` closes both.

### Known limit

The address is checked at sign-in and at every start, not in between. A laptop
that leaves the network with the app open needs a restart. Switching over while
running would have to happen in the middle of a song, so it waits until somebody
misses it.

## The client certificate

### Not by user name alone

The certificate is needed before the login, so connect has to find it before it
knows who is asking. Looking it up by address and user name looks harmless,
since the password is still missing. It is not: a proxy can turn the certificate, or the access described below, into a user name for the server behind it. Navidrome
with `ND_EXTAUTH_TRUSTEDSOURCES` then **does not check the password at all**
(`fromInternalOrProxyAuth()` in its Subsonic middleware). Knowing a name would
be enough to get into the account.

### Sealed with the password

- What was entered is encrypted with a random key and stored in connect, per
  address and user name, only after a successful login.
- That key is stored only wrapped with a key derived from the password (scrypt).
  On a new device the normal login with a password opens it, nothing has to be
  uploaded again. With a wrong password connect does not even contact the server.
- A device that has signed in keeps the key next to its login and sends it with
  `/config`.
- Failed attempts are rate limited, as for device keys.

So a copy of the data directory does not give the certificate away, except to
somebody who guesses the password.

Limits: after a password change a new device has to enter it again. Quick
Connect has no password, so there it is entered on each device. App keys with
the library right carry the login themselves (`core/media_login.py`) and get
this data sealed along with it.

### HTTPS

The fields for certificate and access are only usable when the page was opened
over HTTPS (`window.isSecureContext`, which includes localhost and the desktop
app), and say why otherwise. Behind a reverse proxy the last stretch to the
container is usually plain HTTP; that is the operator's own network.

### Using it

One certificate for the process, loaded at start, becomes one per login:

- **HTTP clients per login.** The pools are shared by everyone today. A
  connection opened with one user's certificate must not carry another's
  request. Logins without options keep the shared pools.
- **ffmpeg reads through connect.** It opens the server's URL itself now and
  needs the certificate as a readable file. For a login with options
  `get_stream_url()` returns a signed loopback address instead, where connect
  fetches the audio with Range support. The key never has to be written to
  disk in the clear. The own library needs the same endpoint
  (`own-library.md`).
- **Covers for speakers** go through a signed address in connect as well.
  Speakers can present neither a certificate nor an access.

`MEDIA_SERVER_CLIENT_CERT` stays as it is for the operator.

## A login page in front of the media server

connect cannot fill in a login page with two factors, and should not try. All of
these products have a way in for programs instead:

| Product           | Way in                                                                  | Sent as                                             |
| ----------------- | ----------------------------------------------------------------------- | --------------------------------------------------- |
| Authentik         | user name and an _app password_, for proxy and forward auth             | `Authorization: Basic`                              |
| Authelia          | user name and password; on by default for forward auth, one factor only | `Authorization: Basic`, or `Proxy-Authorization`    |
| Cloudflare Access | service token, needs a _Service Auth_ policy                            | `CF-Access-Client-Id` and `CF-Access-Client-Secret` |
| Others            | whatever they document                                                  | headers of one's own                                |

The form therefore offers three kinds: **user name and app password**,
**Cloudflare service token**, **own headers**. Not a list of products, which
would be out of date soon. Stored and sealed like the certificate.

### Jellyfin

Jellyfin needs `Authorization` for its own token, and there is only one such
header.

- **Cloudflare** uses other headers, no conflict.
- **Authelia** can read `Proxy-Authorization`, but has to be configured for it.
- **Authentik** keeps a session in a cookie and looks at that before the header.
  So connect signs in once with Basic and then sends the cookie next to
  Jellyfin's own header. See below.

Navidrome has no conflict, the Subsonic login is in the query. It gets Basic with
every request and needs no cookie.

### Measured with Authentik

2026-12-08, Authentik 2026.5.0 with forward auth in Traefik, through Cloudflare,
with `connect/scripts/login_page_probe.py`:

| Request                              | Jellyfin   | Navidrome                                    |
| ------------------------------------ | ---------- | -------------------------------------------- |
| no access, or a wrong app password   | login page | login page                                   |
| app password                         | answered   | answered, **signed in by the proxy**         |
| only the cookie                      | answered   | answered, login page right after another run |
| the cookie and Jellyfin's own header | answered   | -                                            |

- **The cookie has to be fetched first.** Traefik does not pass on the cookie of
  a successful check (`addAuthCookiesToResponse` is empty by default), only the
  one that comes with the redirect to the login page. Signing in with that one
  makes its session valid. Nothing has to be changed in Traefik.
- **An app password opens a session at most once a minute.** The outpost
  remembers the header for 60 seconds and lets requests through meanwhile
  without signing in their session. Navidrome's cookie failed in a run right after Jellyfin's with the same app password, and worked in a later one. So connect keeps one
  session per login, checks that the cookie works by itself, and signs in again
  after a minute if it does not. The help recommends an app password per server.
- **Navidrome did not ask for a password at all.** This is the case "Not by user
  name alone" is about, and a common setup. A mistyped Navidrome password is
  accepted there too and would become the one the access is sealed with. So
  connect also pings without the Subsonic login; if that is accepted, it has to check
  the password another way (see "As built").
- Not measured: Jellyfin signed in and playing (the probe asks a public route),
  how long a session lasts, and the time without the 60 second cache. With it, cookie and password took about the same, 64 to 110 ms per request.

### Rules

- **Never to another host.** These proxies answer with redirects to their login
  page. httpx drops `Authorization` on the way to another host, but not headers
  of one's own. With options set, connect only follows redirects to the same
  scheme, host and port.
- **The cookie is for one host only**, even if it names a whole domain. With
  Authentik's domain-level forward auth it opens every service behind it.
- **No reserved headers** among one's own: `Host`, `Cookie`, `Content-Length`,
  hop-by-hop headers, and no identity headers such as `Remote-User` or
  `X-authentik-*`. Those are for the proxy to set.
- **The proxy's user counts.** If Navidrome trusts the proxy, it signs in the
  owner of the app password, whatever name was typed. Beacon already takes the
  name from the server's answer. If it differs from the typed one the login is
  refused with that reason, instead of ending up in a different account.
- **Recognising it.** A redirect to another host or an HTML page now ends in
  "answered, but not like a media server". It becomes a reason of its own that
  names the login page and opens Advanced.

### As built

- **One gate instead of a client per place** (`core/media_gate.py`). For a login
  with an access connect opens a loopback address to itself that adds it, and
  that is the media client's internal address. The proxy, the bridges and every
  ffmpeg use it without knowing. Each access has its own connections and session.
  The certificate can go the same way.
- **The password is only sent when it is needed.** A Subsonic login has no
  password in it. The app repeats `/config` with it only after a login page
  answered, so connect never sees that of anybody without one in the way.
- **Once there is a session, only its cookie is sent**, to Navidrome too. The app
  password next to an expired cookie would get in by itself and keep the next
  session from opening for a minute.
- **No button to remove an access.** It is only used where a login page answers or
  a device already signed in with it, and a new one replaces it.

- **Navidrome's web login checks the password** (`/auth/login`) even where its
  Subsonic API trusts the proxy. Refused there, the login fails like any other with a
  wrong password. If it cannot be asked, the access is kept for this device only and
  not sealed with a password nobody checked. Typing the password twice was built
  first and dropped: it looked like an error and proved nothing.
- **The certificate is part of the access**, alone or next to a login. connect turns
  the chosen files into one PEM and seals that. Python can only load a certificate
  from a file, so it is written encrypted with a throwaway password and removed
  right after.
- **A refused certificate is only sometimes named.** With TLS 1.3 the server says it
  after the handshake and hangs up; measured with httpx's async client, a quarter of
  the requests ended in a broken pipe instead. The gate then opens a connection that
  only listens. Up to TLS 1.2 a missing certificate is a plain "handshake failure", so
  the message says "probably".
- **Whose access it is has to be known.** If the server checks no password and does
  not say who is signed in (`getUser.view` missing or failing), the login is
  refused as another user's, even if the name was right: nothing would confirm it.

Tried live on 2026-12-08: Navidrome and Jellyfin, each behind Authentik and behind
Traefik with `RequireAndVerifyClientCert`. Still open: how long an Authentik
session lasts, and that it is renewed without a gap.

### The other ways stay

Where Beacon is in the same network, an internal address past the proxy is
simpler. For Navidrome, letting `/rest/` past the login page is what every
Subsonic app needs. Both stay in `docs/help/guides/networking.md`, before this.

## Not part of this: a login page in front of Beacon itself

That works today, with the exceptions for `/party/` and `/device-link/`. One
then signs in twice, to the login page and to the media server. Using the first
for both needs accounts of Beacon's own, or a media server that trusts the proxy
to name the user. A question of its own.

## Testing

- An internal server that claims another name or admin rights: neither reaches
  the account, history, cast permissions or cover cache.
- `SERVER_LOCK`: `/config` refuses every option, whatever the page sends.
- Wrong password with stored options: no request leaves connect.
- Two accounts with different certificates on one server: never the same
  connection.
- Redirect to another host: no certificate, header or cookie goes there.
- Local playback, cast, transitions, waveform, visualizer, lights and party
  listening with a login that has options, since each reaches the audio its own
  way.
- Live: nginx with `ssl_verify_client`, Authentik with forward auth in front of
  Navidrome and of Jellyfin. Cloudflare Access only if somebody can try it.

## Order

Decided 2026-12-08: **the internal address, then the login page, then the
certificate.** Authentik is there to test against, mTLS would have to be set up
first. The login page brings the groundwork both need, described under the
certificate: the sealed storage, HTTP clients per login and the
loopback address. The certificate is small after that.

With several servers (`multi-server.md`) the same options belong to each linked
server.

Signing in to Beacon itself through Authentik is not wanted for now.
