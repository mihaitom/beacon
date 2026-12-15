"""media/login_target.py - where a login page may send connect.

A login names any server, this machine and the home network included: that
is what an unlocked deployment is for (SERVER_LOCK closes it). Never the
link-local range or a cloud's metadata service, though, which hand out the
host's own keys to whoever asks from it. Checked on the addresses a name
resolves to now; a name that resolves elsewhere a moment later still only
gets a blind request with a fixed path.
"""

import ipaddress
import socket
from urllib.parse import urlsplit

from media.login_errors import REASON_INVALID_URL, LoginFailed

_METADATA = {ipaddress.ip_address("fd00:ec2::254"), ipaddress.ip_address("100.100.100.200")}


def _refused(address: ipaddress.IPv4Address | ipaddress.IPv6Address) -> bool:
    if isinstance(address, ipaddress.IPv6Address) and address.ipv4_mapped:
        address = address.ipv4_mapped
    return (
        address.is_link_local
        or address.is_multicast
        or address.is_unspecified
        or address in _METADATA
    )


def check(url: str, internal: bool = False) -> None:
    """Raises LoginFailed(invalid_url) for an address connect never asks.
    Blocks on the name lookup: call it in a thread."""
    try:
        host = urlsplit(url).hostname
    except ValueError:
        return  # the syntax is checked, and refused, where it is parsed
    if not host:
        return
    try:
        infos = socket.getaddrinfo(host, None, proto=socket.IPPROTO_TCP)
    except OSError:
        return  # nothing to reach: the login says so itself
    for info in infos:
        address = ipaddress.ip_address(str(info[4][0]).split("%")[0])
        if _refused(address):
            raise LoginFailed(REASON_INVALID_URL, url, internal=internal)
