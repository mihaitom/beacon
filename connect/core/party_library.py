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
from itertools import chain, zip_longest

import httpx

from media import server_ids
from media.dispatch import subsonic_call, subsonic_list
from media.login_errors import SubsonicError

# What the host's window sends when none of the guests' libraries is one it
# shows itself: guests get nothing, where an empty list would open all of
# the main server's.
NO_LIBRARY = "-"

# Subsonic's code for "the requested data was not found".
_NOT_FOUND = 70


def _released(folders: list[str] | None) -> dict[str, list[str]]:
    """The libraries guests may use, by server. None chosen means all of the
    main server's, and never a linked one: linking a private server must not
    open it to everybody with the invite."""
    if not folders:
        return {"": []}
    if NO_LIBRARY in folders:
        return {}
    by_server: dict[str, list[str]] = {}
    for folder in folders:
        by_server.setdefault(server_ids.server_of(folder), []).append(folder)
    # The main server has no id to put in the marker's place, so nothing
    # further down would take it off.
    if server_ids.WHOLE_SERVER in by_server.get("", []):
        by_server[""] = []
    return by_server


def server_released(item_id, folders: list[str] | None) -> bool:
    """Whether an item is on a server guests may use at all. All that can be
    told from an id alone, for what the host's window answers."""
    return server_ids.server_of(item_id) in _released(folders)


async def _search(media, folders, offset: int, limit: int, kind: str, search: str) -> list[dict]:
    """search3 for one kind over every released server. With several, each
    is asked for everything up to the end of the page and they take turns."""
    released = _released(folders)
    single = len(released) == 1
    counts = {"songCount": "0", "albumCount": "0", "artistCount": "0"}
    counts[f"{kind}Count"] = str(limit if single else offset + limit)
    counts[f"{kind}Offset"] = str(offset if single else 0)

    async def one(server: str, chosen: list[str]) -> list[dict]:
        data = await subsonic_list(
            media, server, "search3.view", query=search, **counts, **_folder_params(chosen)
        )
        return (data.get("searchResult3") or {}).get(kind) or []

    answers = await asyncio.gather(*(one(*entry) for entry in released.items()))
    if single:
        return answers[0]
    merged = [item for item in chain.from_iterable(zip_longest(*answers)) if item is not None]
    return merged[offset : offset + limit]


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
    found = await _search(media, folders, offset, limit, "song", search)
    songs = [song_fields(s) for s in found]
    # search3 does not say how many there are in all; the guest page only
    # reads the items anyway.
    return {"items": songs, "total": offset + len(songs)}


async def search_albums(
    media, search: str, offset: int, limit: int, folders: list[str] | None = None
) -> dict:
    found = await _search(media, folders, offset, limit, "album", search)
    albums = [album_fields(a) for a in found]
    return {"items": albums, "total": offset + len(albums)}


async def get_album(media, album_id: str, folders: list[str] | None = None) -> dict:
    if not await album_allowed(media, album_id, folders or []):
        return {"album": None, "songs": []}
    return await read_album(media, album_id)


async def read_album(media, album_id: str) -> dict:
    """Whoever asks may see all of it: get_album() is for guests."""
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


async def album_allowed(media, album_id: str, folders: list[str]) -> bool:
    if not server_released(album_id, folders):
        return False
    chosen = _released(folders)[server_ids.server_of(album_id)]
    return not chosen or album_id in await allowed_albums(media, chosen)


async def _find_song(media, song_id: str) -> dict | None:
    """None for a song the server does not have; raises where it does not
    answer."""
    try:
        data = await subsonic_call(media, "getSong.view", id=song_id)
    except SubsonicError as e:
        if e.code != _NOT_FOUND:
            raise
        return None
    except httpx.HTTPStatusError as e:
        # Jellyfin and Plex: 400 for an id that is none of theirs at all.
        if e.response.status_code not in (400, 404):
            raise
        return None
    except ValueError:  # media/plex_bridge.py's get_song()
        return None
    return data.get("song") or None


async def song_allowed(media, song_id: str, folders: list[str]) -> bool:
    """Whether a guest may wish for this song: one the server has - a cast
    ends at a song that cannot be found - and, unless every library is open,
    from an album in one of the allowed ones."""
    if not server_released(song_id, folders):
        return False
    song = await _find_song(media, song_id)
    if song is None:
        return False
    if not folders:
        return True
    album_id = song.get("albumId")
    return bool(album_id) and await album_allowed(media, str(album_id), folders)


def forget_allowed() -> None:
    """After the host changed which libraries guests may use."""
    _allowed.clear()
