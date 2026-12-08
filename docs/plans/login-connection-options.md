# Plan: connection options on the login page

Status: planned 2026-12-08, nothing built. Read against the code and the
documentation of Authentik, Authelia and Cloudflare Access; none of it tried
against a real one yet.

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
| Client certificate and key  | a proxy that requires mTLS                      | 2     |
| Access through a login page | Authentik, Authelia, Cloudflare Access, others  | 3     |

In Docker and in the desktop app, for Navidrome/Subsonic and Jellyfin. Plex
finds its address itself and gets none of it at first.

**`SERVER_LOCK` switches all of it off**, in connect and not just on the page.
Then only the operator's variables count. Without the lock a variable that is
set still wins, and the field says so. Nothing changes for existing
installations.

## Phase 1: the internal address

### Who you are and where the music comes from

connect verifies a login at the internal address today and files the account
under the normal one. That is fine while only the operator can set it. Typed in
by anyone, a server of their own could answer "this is Thomas", and they would
be in that account's history and cast permissions.

So the two are separated: **the normal address says who somebody is, the
internal one only supplies the music.**

- `/config` runs `ping()` and `resolve_account()` against the normal address,
  and a `ping()` with the same login against the internal one. If the second
  fails, the login works without the internal address and says so.
- The internal address belongs to the account and is stored in connect once the
  login is confirmed. All devices of an account share one session, so a phone
  without the setting would otherwise switch a running cast back to the detour.
- Normal address down later: connect remembers confirmed logins as a hash, as
  `remember_plex_account()` does. Such a login is accepted if the internal
  address accepts it too.
- The operator's variables keep today's behaviour, verifying at the internal
  address. Many of those installations have a login page at the normal one.

If connect can never reach the normal address, the internal one is simply the
address to sign in with. The browser gets everything through connect anyway.

### Shared caches

The cover cache (`_scope()` in `routes/coverart.py`) and AudioMuse's server
mapping are keyed by the normal address. Somebody's own internal server could
put wrong covers into it for everyone. Both have to be keyed by the address the
data came from.

## Phase 2: the client certificate

### Not by user name alone

The certificate is needed before the login, so connect has to find it before it
knows who is asking. Looking it up by address and user name looks harmless,
since the password is still missing. It is not: a proxy can turn the certificate
or the access from phase 3 into a user name for the server behind it. Navidrome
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

## Phase 3: a login page in front of the media server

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
- **Authentik** returns a session cookie after Basic. Its outpost (2025.10)
  looks at the cookie before the header, so connect can sign in once with Basic
  and then send the cookie next to Jellyfin's own header. To be tried, also with
  the newer outpost and with _Intercept header authentication_ on.

Navidrome has no conflict, the Subsonic login is in the query.

### Rules

- **Never to another host.** These proxies answer with redirects to their login
  page. httpx drops `Authorization` on the way to another host, but not headers
  of one's own. With options set, connect only follows redirects to the same
  scheme, host and port.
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

### The other ways stay

Where Beacon is in the same network, an internal address past the proxy is
simpler. For Navidrome, letting `/rest/` past the login page is what every
Subsonic app needs. Both stay in `docs/help/guides/networking.md`, before this.

## Not part of this: a login page in front of Beacon itself

That works today, with the exceptions for `/party/` and `/device-link/`. One
then signs in twice, to the login page and to the media server. Using the first
for both needs accounts of Beacon's own, or a media server that trusts the proxy
to name the user. A question of its own, see below.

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

Phase 1 stands alone and is the smallest. Phase 2 builds the sealed storage, the
clients per login and the loopback address; phase 3 then mostly adds a form and
headers. With several servers (`multi-server.md`) the same options belong to
each linked server.

## Open questions

1. **Which comes after phase 1**, certificate or login page? They share the
   groundwork, so whichever is second is small.
2. **Beacon itself behind Authentik:** should that replace signing in to the
   media server? Would be planned separately.
