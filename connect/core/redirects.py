"""core/redirects.py - which redirects of a media server are followed where
its answer goes back to whoever asked.

Within a host any, http to https included. To another host only where a
login's own answer has come from there: what is in the home network is not
the media server's to point at.
"""

from itertools import pairwise

import httpx

# (asked, led to), hosts only. In memory: every session signs in again after
# a restart.
_known: set[tuple[str, str]] = set()
_MOST = 1000


class RedirectRefused(httpx.RequestError):
    """The server sent the request on to a host that is not known as its own."""


def remember(response: httpx.Response) -> None:
    """`response` is a media server's own answer, checked by the caller: the
    hosts it came by belong together."""
    asked = [r.request.url.host for r in response.history]
    if not asked or len(_known) >= _MOST:
        return
    hosts = [*asked, response.request.url.host]
    _known.update((a, b) for a, b in pairwise(hosts) if a != b)


def check(response: httpx.Response) -> None:
    """An httpx response hook. Raises RedirectRefused."""
    if not response.has_redirect_location:
        return
    asked = response.request.url
    target = asked.join(response.headers["location"])
    if target.host != asked.host and (asked.host, target.host) not in _known:
        raise RedirectRefused(f"{asked.host} redirects to {target.host}", request=response.request)


async def check_async(response: httpx.Response) -> None:
    check(response)
