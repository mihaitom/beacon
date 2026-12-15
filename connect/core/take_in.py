"""core/take_in.py - songs on a linked server, read for downloading them
into Beacon's own library as files (docs/plans/own-library.md, "Downloading
from other servers").

What the account asked for (artists, albums, songs) is read here through
Subsonic, which connect speaks to Navidrome directly and to Jellyfin and
Plex through their bridges, and handed to the library as the songs it
downloads. The library fetches each file back through connect
(routes/library_take_in.py): connect holds the linked server's login, the
library alone writes into the music.
"""

import asyncio
import logging

from core import move_in
from media import linked_bridge, server_ids

logger = logging.getLogger("connect.take_in")

#: The most songs one request takes in: an artist's whole work, but not a
#: whole server.
MAX_SONGS = 5000


class TooMany(Exception):
    """More songs than one request takes."""


async def may_download(linked) -> bool:
    """Whether the server hands this account its files, as it says itself:
    Subsonic's downloadRole, which a Navidrome with downloads switched off
    gives no one; the bridges answer it from Jellyfin's user policy and
    Plex's allowSync."""
    answer = await linked_bridge.ask(
        linked, "getUser", [("username", getattr(linked, "username", "") or "")]
    )
    user = answer.get("user")
    return isinstance(user, dict) and bool(user.get("downloadRole"))


def _own_ids(key: str, ids: list[str]) -> list[str]:
    own = []
    for item_id in ids:
        server, plain = server_ids.split(item_id)
        # One without a key is the main server's, whose ids could name
        # something else entirely on this one.
        if server != key or not plain:
            raise ValueError(f"{item_id!r} is not of {key}")
        own.append(plain)
    return own


def ids_of(
    key: str, artists: list[str], albums: list[str], songs: list[str]
) -> tuple[list[str], list[str], list[str]]:
    """The server's own ids of what was asked for, as the app names them
    (srv:<key>:<id>). ValueError for one of another server: asked for from
    one server at a time, nothing is left out unsaid."""
    return _own_ids(key, artists), _own_ids(key, albums), _own_ids(key, songs)


def song_of(entry: dict, album: dict | None = None) -> dict:
    """A song as the library's POST /take-in takes it."""
    song = move_in.song_of(entry, 0)
    for mark in move_in._MARKS:
        song.pop(mark, None)
    album = album or {}
    return {
        **song,
        "albumArtist": entry.get("displayAlbumArtist")
        or _first_name(entry.get("albumArtists"))
        or album.get("displayArtist")
        or album.get("artist")
        or "",
        "year": move_in._int(entry.get("year") or album.get("year")),
        "suffix": entry.get("suffix") or "",
        "size": move_in._int(entry.get("size")),
        "coverArt": str(entry.get("coverArt") or album.get("coverArt") or ""),
    }


def _first_name(artists) -> str:
    if isinstance(artists, list) and artists and isinstance(artists[0], dict):
        return str(artists[0].get("name") or "")
    return ""


async def _album_songs(linked, album_id: str) -> list[dict]:
    album = (await linked_bridge.ask(linked, "getAlbum", [("id", album_id)])).get("album") or {}
    return [song_of(e, album) for e in album.get("song") or [] if isinstance(e, dict)]


async def read(linked, artists: list[str], albums: list[str], songs: list[str]) -> list[dict]:
    """Every song of the artists and albums, and the songs (the server's
    own ids, ids_of), each once, in the order asked for."""
    found: dict[str, dict] = {}

    def add(items: list[dict]) -> None:
        for item in items:
            if item["ref"]:
                found.setdefault(item["ref"], item)
        if len(found) > MAX_SONGS:
            raise TooMany()

    for artist_id in artists:
        artist = (await linked_bridge.ask(linked, "getArtist", [("id", artist_id)])).get(
            "artist"
        ) or {}
        for album in artist.get("album") or []:
            if isinstance(album, dict) and album.get("id"):
                add(await _album_songs(linked, str(album["id"])))
    for album_id in albums:
        add(await _album_songs(linked, album_id))
    for song_id in songs:
        if song_id in found:
            continue
        entry = (await linked_bridge.ask(linked, "getSong", [("id", song_id)])).get("song")
        if isinstance(entry, dict):
            add([song_of(entry)])
    return list(found.values())


async def sources(media, seconds: float = 5) -> dict[str, bool]:
    """Which of the session's servers hand out their files, the main one
    under "", asked of each at once. One that does not answer in time counts
    as no."""

    async def one(linked) -> bool:
        try:
            async with asyncio.timeout(seconds):
                return await may_download(linked)
        except Exception as e:
            logger.debug(f"[take-in] downloads not known: {e}")
            return False

    servers = {"": media, **getattr(media, "linked", {})}
    answers = await asyncio.gather(*(one(client) for client in servers.values()))
    return dict(zip(servers, answers, strict=True))
