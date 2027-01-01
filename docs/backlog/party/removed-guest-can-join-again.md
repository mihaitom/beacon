# A guest removed from the party can join again with the same link

**Status:** open, noticed by the maintainer on 2027-01-01 and confirmed in the
code. Not for the version after 2.1.0. The way below is a proposal, not
decided.

Removing a guest (`PartyState.kick()` in `connect/core/party.py`) ends their
session and nothing else. The invitation stays valid, so whoever still has the
link is back in with any free name. What works today is "Renew link", but
`rotate()` signs every guest out.

## Proposal: a new link, and the others stay

Removing a guest issues a new invite token and keeps the other sessions.
Guests who joined carry their own cookie and no longer need the link.

- The token has to change only when the host removes someone. `/party/api/leave`
  calls `kick()` too, and a guest leaving must not renew the link.
- `DELETE /party-host/guests/{guest_id}` has to return the new token, as
  `/rotate` does, so that the host's dialog shows the new QR code.
- Ask before removing, and say what it does: the old link stops working, the
  other guests stay.
- Update "Security model" in `docs/help/guides/party-over-the-internet.md`.

What it does not solve:

- People invited who have not joined yet need the new link. So do guests who
  left or whose browser lost the cookie.
- Another guest can pass the new link on, and someone in the room can scan the
  new QR code.

## Set aside: a ban

Guests have no account, so there is nothing reliable to ban:

- **Name:** they enter another one.
- **Cookie:** a private window has none.
- **Address:** mobile data gives a new one, and a ban would hit everybody in
  the same Wi-Fi.

Only letting the host confirm every guest would keep someone out for good,
which seems too much for a party. It could be an option for parties over the
internet.
