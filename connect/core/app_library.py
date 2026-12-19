"""core/app_library.py - the library an app with the library right browses.

Asked of the media server with the login the key carries (core/media_login.py),
never through a window: on a server nobody may be signed in. The same
Subsonic calls party guests' lookups make (core/party_library.py), through
the bridges for Jellyfin and Plex.

Lists span the account's linked servers (core/linked_servers.py) too; what
one of them holds is asked for by its id. Radio stations are the main
server's alone.

Field lists of their own, since these answers are part of /device-link/v1/.
"""

import asyncio
import time

from core.party_library import (
    album_fields,
    read_album,
    search_albums,
    search_songs,
    song_fields,
)
from media import server_ids
from media.dispatch import subsonic_call, subsonic_list, subsonic_part

# The most one getAlbumList2 gives out.
_ALBUM_PAGE = 500
# How long a listing can be paged through before it is put together anew.
_LISTING_TTL_SECONDS = 5 * 60
# How often a listing asks a linked server that does not answer, once per page
# an app asks for. Each time can cost the whole patience of subsonic_part().
_LISTING_ATTEMPTS = 3


def _servers(media) -> list[str]:
    return ["", *getattr(media, "linked", {})]


def _everything(media) -> list[str]:
    """Every library of every server, as party_library takes a choice."""
    return [server_ids.join(key, server_ids.WHOLE_SERVER) for key in _servers(media)]


def _playlist_fields(playlist: dict) -> dict:
    return {
        "id": playlist.get("id"),
        "name": playlist.get("name"),
        "song_count": playlist.get("songCount") or 0,
        "cover_art_id": playlist.get("coverArt"),
    }


async def playlists(media) -> dict:
    answers = await asyncio.gather(
        *(subsonic_list(media, server, "getPlaylists.view") for server in _servers(media))
    )
    found = [p for data in answers for p in (data.get("playlists") or {}).get("playlist") or []]
    return {"items": [_playlist_fields(p) for p in found]}


async def playlist(media, playlist_id: str) -> dict | None:
    data = await subsonic_call(media, "getPlaylist.view", id=playlist_id)
    found = data.get("playlist")
    if not found:
        return None
    return {
        "playlist": _playlist_fields(found),
        "songs": [song_fields(s) for s in found.get("entry") or []],
    }


async def _albums_by_name(media, server: str, offset: int, limit: int) -> list[dict] | None:
    """None for a linked server that did not answer."""
    data = await subsonic_part(
        media,
        server,
        "getAlbumList2.view",
        type="alphabeticalByName",
        size=str(limit),
        offset=str(offset),
    )
    return None if data is None else (data.get("albumList2") or {}).get("album") or []


class _Listing:
    """The albums of several servers as one list by name, read only as far as
    an app has paged. A page cannot be asked of the servers directly: how many
    of the albums before it are whose is only known by merging those."""

    def __init__(self, media):
        self.media = media
        self.servers = _servers(media)
        self.started = time.monotonic()
        self.albums: list[dict] = []
        self._lock = asyncio.Lock()
        self._waiting: dict[str, list[dict]] = {server: [] for server in self.servers}
        self._read = dict.fromkeys(self.servers, 0)
        self._unfinished = set(self.servers)
        self._failures = dict.fromkeys(self.servers, 0)

    def usable(self) -> bool:
        fresh = time.monotonic() - self.started < _LISTING_TTL_SECONDS
        return fresh and self.servers == _servers(self.media)

    async def _refill(self, server: str, silent: set[str]) -> None:
        page = await _albums_by_name(self.media, server, self._read[server], _ALBUM_PAGE)
        if page is None:
            silent.add(server)
            self._failures[server] += 1
            if self._failures[server] == _LISTING_ATTEMPTS:
                self._unfinished.discard(server)
            return
        self._failures[server] = 0
        self._read[server] += len(page)
        # Turned round, so that the next one is taken off the end.
        self._waiting[server] = page[::-1]
        if len(page) < _ALBUM_PAGE:
            self._unfinished.discard(server)

    async def up_to(self, count: int) -> list[dict]:
        """Goes on without a server that does not answer and asks it again for
        the next page. What it then brings comes late in the alphabet, but the
        pages an app already has stay as they were."""
        silent: set[str] = set()
        async with self._lock:
            while len(self.albums) < count:
                empty = [s for s in self._unfinished if not self._waiting[s] and s not in silent]
                await asyncio.gather(*(self._refill(server, silent) for server in empty))
                heads = [waiting for waiting in self._waiting.values() if waiting]
                if not heads:
                    break
                first = min(heads, key=lambda waiting: _sort_name(waiting[-1]))
                self.albums.append(album_fields(first.pop()))
        return self.albums


def _sort_name(album: dict) -> str:
    return str(album.get("sortName") or album.get("name") or "").casefold()


async def albums(media, search: str, offset: int, limit: int) -> dict:
    """By name without a search, so an app can page through all of them."""
    if search:
        found = await search_albums(media, search, offset, limit, _everything(media))
        return {"items": found["items"]}
    if len(_servers(media)) == 1:
        page = await _albums_by_name(media, "", offset, limit)
        return {"items": [album_fields(a) for a in page or []]}
    listing = getattr(media, "album_listing", None)
    if listing is None or not offset or not listing.usable():
        listing = media.album_listing = _Listing(media)
    try:
        listed = await listing.up_to(offset + limit)
    except Exception:
        # Another server's page may still be on its way into it.
        media.album_listing = None
        raise
    return {"items": listed[offset : offset + limit]}


async def album(media, album_id: str) -> dict | None:
    found = await read_album(media, album_id)
    return found if found["album"] else None


async def songs(media, search: str, offset: int, limit: int) -> dict:
    found = await search_songs(media, search, offset, limit, _everything(media))
    return {"items": found["items"]}


async def _stations(media) -> list[dict]:
    data = await subsonic_call(media, "getInternetRadioStations.view")
    return (data.get("internetRadioStations") or {}).get("internetRadioStation") or []


def _station(found: dict | None) -> dict | None:
    if found is None or not found.get("streamUrl"):
        return None
    return {
        "id": found["id"],
        "name": found.get("name") or "Radio",
        "stream_url": found["streamUrl"],
        "home_page_url": found.get("homePageUrl") or None,
    }


async def radio_station(media, station_id: str) -> dict | None:
    """With its stream address, which the list leaves out: that is only for
    playing it."""
    return _station(next((s for s in await _stations(media) if s.get("id") == station_id), None))


async def station_playing(media, stream_url: str, name: str) -> dict | None:
    """The station a cast plays, by its address, else by its name: a cast
    keeps only those two."""
    stations = await _stations(media)
    found = next((s for s in stations if s.get("streamUrl") == stream_url), None)
    found = found or next((s for s in stations if s.get("name") == name), None)
    return _station(found)


async def radio_stations(media) -> dict:
    found = await _stations(media)
    return {
        "items": [
            {
                "id": station.get("id"),
                "name": station.get("name"),
                "home_page_url": station.get("homePageUrl") or None,
            }
            for station in found
        ]
    }
