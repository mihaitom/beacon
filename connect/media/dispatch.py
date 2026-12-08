"""media/dispatch.py - which code answers a Subsonic call for a media client.

The one place that maps a server type to its bridge. A type missing from
_BRIDGES raises instead of being treated as a Subsonic server.
"""

import asyncio
from types import ModuleType

from . import jellyfin_bridge, linked_bridge, plex_bridge, server_type_name
from .base import MediaClient

# None: the server speaks Subsonic itself.
_BRIDGES: dict[str, ModuleType | None] = {
    "subsonic": None,
    "jellyfin": jellyfin_bridge,
    "plex": plex_bridge,
}


def bridge_for(media: MediaClient) -> ModuleType | None:
    """The bridge module speaking Subsonic on this server's behalf, or None
    for a server that needs none."""
    return _BRIDGES[server_type_name(media)]


async def subsonic_call(media, endpoint: str, **params: str | list[str]) -> dict:
    """One Subsonic call made by connect itself, to the server its ids
    belong to."""
    items = [
        (name, str(item))
        for name, value in params.items()
        for item in (value if isinstance(value, list) else [value])
    ]
    key = linked_bridge.server_for(items)
    if key:
        return await linked_bridge.call(media, key, endpoint, items)
    bridge = bridge_for(media)
    if bridge is not None:
        return await bridge.call(endpoint, params, media)
    return await asyncio.to_thread(media._get, endpoint, **params)
