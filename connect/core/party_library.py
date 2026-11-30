"""What party guests look up in the library while the host casts: search,
an album, a song's title for the queue. Asked of the host's media server
directly, so it works while the host's window sleeps (see
docs/plans/party-mode-server-side.md). Without a cast, the window answers
these itself, out of the library it has loaded (routes/party.py relays
them there).

Answers come back in the shape the window's own answers have (see
src/renderer/src/services/remoteControl/commands.ts's songs-request,
albums-request and album-request), so routes/party.py treats both alike.
"""

import asyncio
import time

from media import jellyfin_bridge, plex_bridge
from media.jellyfin import JellyfinClient
from media.plex import PlexClient


async def subsonic_call(media, endpoint: str, **params: str | list[str]) -> dict:
    """One Subsonic call to whichever server the session talks to: Navidrome
    directly, Jellyfin and Plex through their bridges."""
    if isinstance(media, JellyfinClient):
        return await jellyfin_bridge.call(endpoint, params, media)
    if isinstance(media, PlexClient):
        return await plex_bridge.call(endpoint, params, media)
    return await asyncio.to_thread(media._get, endpoint, **params)


def song_fields(song: dict) -> dict:
    return {
        "id": song.get("id"),
        "title": song.get("title"),
        "artist": song.get("artist"),
        "album": song.get("album"),
        "duration": song.get("duration"),
        "cover_art_id": song.get("coverArt"),
    }


def album_fields(album: dict) -> dict:
    return {
        "id": album.get("id"),
        "name": album.get("name"),
        "artist": album.get("artist"),
        "year": album.get("year"),
        "cover_art_id": album.get("coverArt"),
    }


def _folder_params(folders: list[str]) -> dict:
    """musicFolderId, repeated, for the libraries guests may use - left out
    for all of them. A list value: httpx repeats it for Navidrome, and the
    bridges read it back with media.bridge.folder_ids()."""
    return {"musicFolderId": list(folders)} if folders else {}


async def search_songs(
    media, search: str, offset: int, limit: int, folders: list[str] | None = None
) -> dict:
    data = await subsonic_call(
        media,
        "search3.view",
        query=search,
        songCount=str(limit),
        songOffset=str(offset),
        albumCount="0",
        artistCount="0",
        **_folder_params(folders or []),
    )
    songs = [song_fields(s) for s in (data.get("searchResult3") or {}).get("song") or []]
    # search3 does not say how many there are in all; the guest page only
    # reads the items anyway.
    return {"items": songs, "total": offset + len(songs)}


async def search_albums(
    media, search: str, offset: int, limit: int, folders: list[str] | None = None
) -> dict:
    data = await subsonic_call(
        media,
        "search3.view",
        query=search,
        albumCount=str(limit),
        albumOffset=str(offset),
        songCount="0",
        artistCount="0",
        **_folder_params(folders or []),
    )
    albums = [album_fields(a) for a in (data.get("searchResult3") or {}).get("album") or []]
    return {"items": albums, "total": offset + len(albums)}


async def get_album(media, album_id: str, folders: list[str] | None = None) -> dict:
    if folders and album_id not in await allowed_albums(media, folders):
        return {"album": None, "songs": []}
    data = await subsonic_call(media, "getAlbum.view", id=album_id)
    album = data.get("album")
    if not album:
        return {"album": None, "songs": []}
    return {
        "album": album_fields(album),
        "songs": [song_fields(s) for s in album.get("song") or []],
    }


async def get_song(media, song_id: str) -> dict:
    track = await asyncio.to_thread(media.get_track, song_id)
    return {
        "id": track.id,
        "title": track.title,
        "artist": track.artist,
        "album": track.album,
        "duration": track.duration,
        "cover_art_id": track.cover_art_id,
    }


# The albums of the libraries guests may use, per set of libraries. Search
# is narrowed by the server; an album or a song asked for by id is checked
# against this, since nothing in a Subsonic answer says which library it is
# from. Held for a while rather than for the party's lifetime, so an album
# scanned in during the evening becomes wishable.
_ALLOWED_TTL_SECONDS = 10 * 60
_ALBUM_PAGE = 500
_allowed: dict[tuple, tuple[float, set[str]]] = {}


async def allowed_albums(media, folders: list[str]) -> set[str]:
    key = (id(media), tuple(sorted(folders)))
    cached = _allowed.get(key)
    if cached and time.monotonic() - cached[0] < _ALLOWED_TTL_SECONDS:
        return cached[1]
    ids: set[str] = set()
    offset = 0
    while True:
        data = await subsonic_call(
            media,
            "getAlbumList2.view",
            type="alphabeticalByName",
            size=str(_ALBUM_PAGE),
            offset=str(offset),
            **_folder_params(folders),
        )
        page = (data.get("albumList2") or {}).get("album") or []
        ids.update(str(album.get("id")) for album in page)
        if len(page) < _ALBUM_PAGE:
            break
        offset += _ALBUM_PAGE
    _allowed[key] = (time.monotonic(), ids)
    return ids


async def song_allowed(media, song_id: str, folders: list[str]) -> bool:
    """Whether a guest may wish for this song: always with every library
    open, otherwise only from an album in one of the allowed ones."""
    if not folders:
        return True
    data = await subsonic_call(media, "getSong.view", id=song_id)
    album_id = (data.get("song") or {}).get("albumId")
    return bool(album_id) and str(album_id) in await allowed_albums(media, folders)


def forget_allowed() -> None:
    """After the host changed which libraries guests may use."""
    _allowed.clear()
