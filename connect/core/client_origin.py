"""Where the request being handled comes from: the home network or outside.

Cast permissions can treat the two differently (core/cast_permissions.py).
The client address is resolved once per request by ClientOriginMiddleware,
through the same TRUSTED_PROXIES rule party mode uses, and kept in a context
variable so a check deep inside a route needs no request object handed down.
"""

import ipaddress
from contextvars import ContextVar

from core.trusted_proxies import client_ip

#: The client address of the request being handled. None outside a request
#: (a background task), which counts as home: nobody is asking from outside.
_current: ContextVar[str | None] = ContextVar("client_origin", default=None)


def current() -> str | None:
    return _current.get()


def parse_networks(raw: list[str]) -> list[ipaddress.IPv4Network | ipaddress.IPv6Network]:
    """The admin's extra home networks; unparseable entries are skipped
    (the route rejects them before they are ever stored)."""
    networks = []
    for entry in raw:
        try:
            networks.append(ipaddress.ip_network(entry.strip(), strict=False))
        except ValueError:
            continue
    return networks


def is_home(address: str | None, extra_networks: list[str] = ()) -> bool:
    """Whether `address` is on the home network: anything the internet does
    not route to (private ranges, loopback, link-local, IPv6 ULA, and
    100.64.0.0/10, which is where Tailscale puts its devices), plus the
    networks the admin added. The extra list exists for IPv6, where a device
    at home usually talks from a global address.

    An address that cannot be read counts as outside: an unknown origin must
    not get the more generous rule."""
    if address is None:
        return True
    try:
        ip = ipaddress.ip_address(address.strip("[]"))
    except ValueError:
        return False
    if isinstance(ip, ipaddress.IPv6Address) and ip.ipv4_mapped:
        ip = ip.ipv4_mapped
    if not ip.is_global:
        return True
    return any(ip in network for network in parse_networks(list(extra_networks)))


class ClientOriginMiddleware:
    """Plain ASGI rather than @app.middleware("http"): it only has to set a
    context variable, and that one wraps streaming responses in a task of
    its own."""

    def __init__(self, app):
        self.app = app

    async def __call__(self, scope, receive, send):
        if scope["type"] not in ("http", "websocket"):
            await self.app(scope, receive, send)
            return
        peer = (scope.get("client") or ("", 0))[0]
        forwarded = None
        for name, value in scope.get("headers") or []:
            if name == b"x-forwarded-for":
                forwarded = value.decode("latin-1")
                break
        token = _current.set(client_ip(peer, forwarded))
        try:
            await self.app(scope, receive, send)
        finally:
            _current.reset(token)
