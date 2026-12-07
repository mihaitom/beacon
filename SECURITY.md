# Security policy

## Reporting a vulnerability

Please do not open a public issue for a security problem. [Report it privately](https://github.com/mihaitom/beacon/security/advisories/new) instead: only you and I can see it until a fix is out.

What helps:

- The Beacon version, and whether it is the desktop app or Docker / web
- What somebody could do with it, and what they need for that: the same network, a login, a party link
- How to reproduce it

Please leave real passwords, tokens and addresses out of it.

Beacon is a one-person project, so I cannot promise response times, but a security problem comes before everything else. Once it is fixed you are credited in the changelog, unless you would rather not be.

## Supported versions

Fixes go into the next release, so only the latest one is supported. Older versions do not get fixes of their own.

## What to know when running Beacon

Letting party guests in from the internet is the one part of Beacon made to be reachable without a login. [Party mode over the internet](docs/help/guides/party-over-the-internet.md) describes what that opens up and how to set up the reverse proxy for it.

Found the problem in a library Beacon uses? Please report it to that project, and here only if Beacon makes it worse or needs to do something about it.
