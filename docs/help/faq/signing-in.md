---
group: connecting
order: 0
---

# Signing in

## Who can sign in to my Beacon?

Everyone with an account on a media server this Beacon allows. Beacon has no accounts of its own: Navidrome, Jellyfin, Plex or [Beacon's own library](../guides/own-library.md) says who somebody is, and whether they are an administrator.

On a Beacon server (Docker), these servers are allowed:

- Beacon's own library, if you use it.
- The address in `SERVER_URL`, if you set it.
- Without `SERVER_URL`, the server of the first administrator who signs in. Until then any server works, and whoever comes first decides. Sign in right after setting Beacon up, or set `SERVER_URL` before the first start if others can already reach it.
- What an administrator allows under Settings > General > **Servers people sign in at**.

If you had Beacon before this rule existed, every server that was in use stays allowed. Have a look at the list once and remove what does not belong there.

The desktop app has no such list. It belongs to the person using it and signs in wherever you want.

## "This Beacon does not accept this server yet"

The server you signed in at is not on the list. Ask an administrator of this Beacon: your attempt shows up for them under Settings > General > **Servers people sign in at**, with an **Allow** button. Once they have allowed it, sign in again.

It also appears if the address differs from the usual one, for example the IP address instead of the domain. Try the address the others use. `http://` or `https://` makes no difference.

## Should I allow a server?

Only if you trust whoever runs it. Everybody with an account there can then use your Beacon and, unless you change [who may cast](casting.md), your speakers. Its administrators are administrators of your Beacon too: they see the log and can change the settings that apply to everyone.

If somebody only wants to hear the music of a second server, it does not have to be on the list. They sign in as usual and add it under Settings > Library, see [Several servers](../guides/several-servers.md).

## How do I add a server to the list?

Sign in at it once, or have somebody else do so. Beacon refuses and puts it on the list, where an administrator can allow it. There is no field for typing an address, so a typing mistake cannot let the wrong server in.

## My media server moved to a new address

Beacon takes it for another server. If you are still signed in somewhere, or the old address still works, try the new one, allow it in the settings and remove the old one afterwards.

If nobody gets in any more, set `SERVER_URL` to the new address in your `docker-compose.yml` and restart Beacon. That address is always allowed.

A Plex server is recognised by its identity instead of its address, so it can move freely.

## What happens when I remove a server?

Everybody signed in there is signed out, music they play on speakers stops, and apps and desktop apps connected to those accounts stop working. Their settings and history stay, in case you allow the server again. You cannot remove the server you are signed in at yourself.

## What does SERVER_LOCK do then?

`SERVER_LOCK` goes further: the login page only asks for a user name and password, for the one server in `SERVER_URL`. There is no list in the settings then.
