"""core/move_in.py - an account's marks read from a server it has linked,
for moving them into Beacon's own library.

What the library takes (library/internal/store/movein.go): the songs,
albums and artists with a mark (favourite, rating, plays), every song a
playlist, bookmark or the queue names, the account's own playlists, its
bookmarks and queue, and the radio stations. Everything goes through
Subsonic, which connect speaks to Navidrome directly and to Jellyfin and
Plex through their bridges, so one reader serves them all. A call a server
does not answer (a bridge without bookmarks) leaves that part out.

The songs are described by what identifies them, never matched here: the
library holds the tags to match against.
"""

import asyncio
import logging
from datetime import UTC, datetime

from media import linked_bridge

logger = logging.getLogger("connect.move_in")

# search3 pages; the whole catalogue is walked once per kind.
PAGE = 500


def millis(value) -> int:
    """Unix milliseconds of a Subsonic date, 0 for none."""
    if not isinstance(value, str) or not value:
        return 0
    try:
        moment = datetime.fromisoformat(value.strip())
    except ValueError:
        return 0
    if moment.tzinfo is None:
        moment = moment.replace(tzinfo=UTC)
    return int(moment.timestamp() * 1000)


def _starred(value, now: int) -> int:
    """A favourite's date; a bridge that only says that it is one gets now."""
    if not value:
        return 0
    return millis(value) or now


def _int(value) -> int:
    try:
        return int(value or 0)
    except (TypeError, ValueError):
        return 0


def _marks(entry: dict, now: int) -> dict:
    return {
        "starredAt": _starred(entry.get("starred"), now),
        "rating": _int(entry.get("userRating")),
        "playCount": _int(entry.get("playCount")),
        "playedAt": millis(entry.get("played")),
    }


_MARKS = ("starredAt", "rating", "playCount", "playedAt")


def _marked(item: dict) -> bool:
    return any(item[k] for k in _MARKS)


def song_of(entry: dict, now: int) -> dict:
    """A song as the library matches it."""
    isrc = entry.get("isrc")
    if isinstance(isrc, str):
        isrc = [isrc]
    return {
        "ref": str(entry.get("id", "")),
        "title": entry.get("title") or "",
        "artist": entry.get("displayArtist") or entry.get("artist") or "",
        "album": entry.get("album") or "",
        "albumArtist": entry.get("displayAlbumArtist") or "",
        "disc": _int(entry.get("discNumber")),
        "track": _int(entry.get("track")),
        "duration": float(entry.get("duration") or 0),
        "musicBrainzId": entry.get("musicBrainzId") or "",
        "isrc": [c for c in (isrc or []) if isinstance(c, str)],
        "path": entry.get("path") or "",
        **_marks(entry, now),
    }


async def _pages(linked, kind: str) -> list[dict]:
    """Every song, album or artist search3 lists, a page at a time."""
    counts = {"songCount": "0", "albumCount": "0", "artistCount": "0"}
    found, offset = [], 0
    while True:
        params = [
            ("query", ""),
            *({**counts, f"{kind}Count": str(PAGE)}).items(),
            (f"{kind}Offset", str(offset)),
        ]
        answer = await linked_bridge.ask(linked, "search3", params)
        page = (answer.get("searchResult3") or {}).get(kind) or []
        found.extend(page)
        if len(page) < PAGE:
            return found
        offset += PAGE


async def _optional(linked, endpoint: str, params=None) -> dict:
    """An answer a server may not give: empty then."""
    try:
        return await linked_bridge.ask(linked, endpoint, params or [])
    except Exception as e:
        logger.info(f"[move-in] {endpoint} not read: {e}")
        return {}


def _navidrome_rules(linked, password: str, ids: list[str]) -> dict[str, object]:
    """A Navidrome's smart playlists' rules by playlist id, through its own
    API, which wants the account password; {} without one or for any other
    server."""
    if not password or getattr(linked, "server_software", "") != "navidrome":
        return {}
    token = linked.navidrome_login(linked.username, password)
    if token is None:
        raise WrongPassword()
    rules = {}
    for playlist_id in ids:
        response = linked.navidrome_request("GET", f"playlist/{playlist_id}", token)
        token = response.headers.get("x-nd-authorization") or token
        if response.status_code == 200:
            found = response.json().get("rules")
            if found:
                rules[playlist_id] = found
    return rules


class WrongPassword(Exception):
    """The Navidrome refused the password given for its smart playlists."""


async def read(linked, username: str, password: str = "", now: int | None = None) -> dict:
    """What the account `username` has on the linked server, in the shape
    the library's POST /account/move-in takes."""
    now = now or int(datetime.now(UTC).timestamp() * 1000)
    songs: dict[str, dict] = {}

    def keep(entry: dict, always: bool) -> str:
        song = song_of(entry, now)
        ref = song["ref"]
        if ref and (always or _marked(song)):
            songs.setdefault(ref, song)
        return ref

    for entry in await _pages(linked, "song"):
        keep(entry, False)
    albums = [
        {
            "ref": str(a.get("id", "")),
            "name": a.get("name") or a.get("title") or "",
            "artist": a.get("artist") or "",
            "musicBrainzId": a.get("musicBrainzId") or "",
            **_marks(a, now),
        }
        for a in await _pages(linked, "album")
    ]
    artists = [
        {
            "ref": str(a.get("id", "")),
            "name": a.get("name") or "",
            "musicBrainzId": a.get("musicBrainzId") or "",
            **_marks(a, now),
        }
        for a in await _pages(linked, "artist")
    ]

    playlists = []
    listed = ((await _optional(linked, "getPlaylists")).get("playlists") or {}).get(
        "playlist"
    ) or []
    for p in listed:
        # Only its own: another account's public playlist stays theirs.
        owner = p.get("owner")
        if owner and username and owner.lower() != username.lower():
            continue
        full = (await linked_bridge.ask(linked, "getPlaylist", [("id", str(p["id"]))])).get(
            "playlist"
        ) or {}
        playlists.append(
            {
                "ref": str(p["id"]),
                "name": p.get("name") or "",
                "comment": p.get("comment") or "",
                "public": bool(p.get("public")),
                "rules": None,
                "songs": [keep(e, True) for e in full.get("entry") or []],
            }
        )
    rules = await asyncio.to_thread(
        _navidrome_rules, linked, password, [p["ref"] for p in playlists]
    )
    for p in playlists:
        p["rules"] = rules.get(p["ref"])

    bookmarks = [
        {
            "song": keep(b["entry"], True),
            "position": _int(b.get("position")),
            "comment": b.get("comment") or "",
            "createdAt": millis(b.get("created")),
            "changedAt": millis(b.get("changed")),
        }
        for b in ((await _optional(linked, "getBookmarks")).get("bookmarks") or {}).get("bookmark")
        or []
        if isinstance(b.get("entry"), dict)
    ]
    queue = None
    played = (await _optional(linked, "getPlayQueue")).get("playQueue")
    if isinstance(played, dict) and played.get("entry"):
        queue = {
            "songs": [keep(e, True) for e in played["entry"]],
            "current": str(played.get("current") or ""),
            "position": _int(played.get("position")),
        }
    stations = [
        {
            "name": r.get("name") or "",
            "streamUrl": r.get("streamUrl") or "",
            "homepageUrl": r.get("homePageUrl") or r.get("homepageUrl") or "",
        }
        for r in (
            (await _optional(linked, "getInternetRadioStations")).get("internetRadioStations") or {}
        ).get("internetRadioStation")
        or []
    ]

    return {
        "songs": list(songs.values()),
        "albums": [a for a in albums if _marked(a)],
        "artists": [a for a in artists if _marked(a)],
        "playlists": playlists,
        "bookmarks": bookmarks,
        "queue": queue,
        "radioStations": stations,
    }
