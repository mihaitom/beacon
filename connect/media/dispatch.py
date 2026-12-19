"""media/dispatch.py - which code answers a Subsonic call for a media client.

The one place that maps a server type to its bridge. A type missing from
_BRIDGES raises instead of being treated as a Subsonic server.
"""

import asyncio
import logging
from types import ModuleType

from . import jellyfin_bridge, linked_bridge, plex_bridge, server_type_name
from .base import MediaClient

logger = logging.getLogger("connect.dispatch")

# How long a list waits for a linked server before it goes without.
LINKED_PATIENCE_SECONDS = 10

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


async def subsonic_part(
    media, server: str, endpoint: str, **params: str | list[str]
) -> dict | None:
    """subsonic_call() for one server's part of a list over several, `server`
    being "" for the main one. None for a linked server that fails or takes
    too long; the main one's error is the list's."""
    if not server:
        return await subsonic_call(media, endpoint, **params)
    params[linked_bridge.SERVER_PARAM] = server
    try:
        async with asyncio.timeout(LINKED_PATIENCE_SECONDS):
            return await subsonic_call(media, endpoint, **params)
    except Exception as e:
        logger.warning(f"[dispatch] {endpoint} without the linked server {server}: {e!r}")
        return None


async def subsonic_list(media, server: str, endpoint: str, **params: str | list[str]) -> dict:
    """subsonic_part() where a missing part is simply empty."""
    return await subsonic_part(media, server, endpoint, **params) or {}
