---
group: connecting
order: 0
---

# Signing in

## Who can sign in to my Beacon?

You decide which media servers people can sign in with. The ones you already use are on the list. If somebody tries another one, you see it in the settings and click **Allow**.

The list is under Settings > General > **Servers people sign in at**, for administrators. The desktop app has none: it belongs to the person using it.

## Why does it matter?

Beacon has no accounts of its own. It asks your media server who somebody is and whether they are an administrator. But anybody can set up a media server and be the administrator there. So Beacon only believes the servers you have chosen. That keeps strangers away from your speakers and your settings.

## Beacon says it does not accept my server yet

Ask an administrator of this Beacon to allow it, then sign in again. They already see your attempt in the settings.

If it worked before, check the address: use the same one as the others, not the IP address instead of the domain, for example. `http://` or `https://` makes no difference.

## Beacon says too many wrong passwords came in

After ten wrong passwords in five minutes, Beacon checks none from that address or for that account for a few minutes. Yours may be right: wait five minutes and try again. Devices that are signed in go on working.

If this hits people who did nothing wrong, Beacon may see everybody under the address of your reverse proxy. Set `TRUSTED_PROXIES`, see [Client addresses](../guides/party-over-the-internet.md#client-addresses).

## Should I allow a server?

Only if you trust whoever runs it. Everybody with an account there can then use your Beacon and, unless you change [who may cast](casting.md), your speakers. Its administrators can also manage your Beacon.

If you only want to add the music of a second server, you do not need this. Add it under Settings > Library, see [Several servers](../guides/several-servers.md).

## How do I add a server to the list?

Try to sign in with it once. Beacon refuses, and the server appears in the list with an **Allow** button.

## What happens when I remove a server?

Everybody signed in there is signed out, their music on speakers stops, and apps connected to those accounts stop working. Settings and history stay, in case you allow the server again. You cannot remove the server you are signed in at yourself.

## My media server has a new address

Try to sign in with the new address, allow it from a device that is still signed in, and remove the old one.

If nobody gets in any more, set `SERVER_URL` to the new address in your `docker-compose.yml` and restart Beacon. That address is always allowed.

With Plex there is nothing to do: Beacon recognises the server at any address.

## I am setting up a new Beacon. Who gets in first?

The first administrator who signs in: their server goes on the list, and from then on every other one has to be allowed. So sign in right after the setup. If others can already reach your Beacon by then, set `SERVER_URL` to your media server's address before the first start. Then only that one works.

[Beacon's own library](../guides/own-library.md) always works, if you use it.

## What is the difference to SERVER_LOCK?

With `SERVER_LOCK` there is only the one server in `SERVER_URL`. The login page just asks for a user name and password, and there is no list.
