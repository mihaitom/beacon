"""core/move_in.py - an account's marks read from a server it has linked,
for moving them into Beacon's own library.

What the library takes (library/internal/store/movein.go): the songs,
albums and artists with a mark (favourite, rating, plays), every song a
playlist, bookmark or the queue names, the account's own playlists, its
bookmarks and queue, and the radio stations. Everything goes through
Subsonic, which connect speaks to Navidrome directly and to Jellyfin and
Plex through their bridges, so one reader serves them all. A call a server
does not answer (a bridge without bookmarks) leaves that part out; so does a
playlist that cannot be read. What a server does not know is not sent:
Jellyfin has no star ratings and gives favourites no date (they get the day
of the move).

The songs are described by what identifies them, never matched here: the
library holds the tags to match against.
"""

import asyncio
import logging
from collections.abc import Collection
from datetime import UTC, datetime
from urllib.parse import quote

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
        "disc": _int(entry.get("discNumber")),
        "track": _int(entry.get("track")),
        "duration": float(entry.get("duration") or 0),
        "musicBrainzId": entry.get("musicBrainzId") or "",
        "isrc": [c for c in (isrc or []) if isinstance(c, str)],
        "path": entry.get("path") or "",
        **_marks(entry, now),
    }


async def _pages(linked, kind: str) -> list[dict]:
    """Every song, album or artist search3 lists, a page at a time: until
    an empty page, since a server may answer fewer than asked for on every
    page, and until a page brings nothing new, for one that ignores the
    offset."""
    counts = {"songCount": "0", "albumCount": "0", "artistCount": "0"}
    found, seen, offset = [], set(), 0
    while True:
        params = [
            ("query", ""),
            *({**counts, f"{kind}Count": str(PAGE)}).items(),
            (f"{kind}Offset", str(offset)),
        ]
        answer = await linked_bridge.ask(linked, "search3", params)
        page = (answer.get("searchResult3") or {}).get(kind) or []
        new = [e for e in page if str(e.get("id", "")) not in seen]
        if not new:
            return found
        seen.update(str(e.get("id", "")) for e in new)
        found.extend(new)
        offset += len(page)


async def _optional(linked, endpoint: str, params=None) -> dict:
    """An answer a server may not give: empty then."""
    try:
        return await linked_bridge.ask(linked, endpoint, params or [])
    except Exception as e:
        logger.info(f"[move-in] {endpoint} not read: {e}")
        return {}


def _smart_rules(linked, password: str, ids: list[str]) -> dict[str, object]:
    """Smart playlists' rules by playlist id; {} for a server without them."""
    software = getattr(linked, "server_software", "")
    if software == "beacon":
        return _beacon_rules(linked, ids)
    if software == "navidrome":
        return _navidrome_rules(linked, password, ids)
    return {}


def _beacon_rules(linked, ids: list[str]) -> dict[str, object]:
    """Another Beacon's library hands them out in Navidrome's JSON, to the
    sign-in password the link holds: no password to ask for."""
    rules = {}
    for playlist_id in ids:
        try:
            # The id comes from that server: kept to one path segment.
            path = f"playlists/{quote(str(playlist_id), safe='')}"
            response = linked.own_library_request("GET", path)
            found = response.json().get("rules") if response.status_code == 200 else None
        except Exception as e:
            logger.info(f"[move-in] the rules of playlist {playlist_id} not read: {e}")
            continue
        if found:
            rules[playlist_id] = found
    return rules


def _navidrome_rules(linked, password: str, ids: list[str]) -> dict[str, object]:
    """A Navidrome's, through its own API, which wants the account
    password; {} without one."""
    if not password:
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


def _own(playlist: dict, username: str) -> bool:
    """Only the account's own playlists move: another's shared or public
    one stays theirs. Subsonic names the owner; Jellyfin's bridge names
    none and says whether the account may delete it (which an
    administrator may, so for one a shared playlist counts as its own)."""
    if playlist.get("readonly") or playlist.get("owned") is False:
        return False
    owner = playlist.get("owner")
    return not (owner and username and owner.lower() != username.lower())


class WrongPassword(Exception):
    """The Navidrome refused the password given for its smart playlists."""


async def read(
    linked,
    username: str,
    password: str = "",
    now: int | None = None,
    also: Collection[str] = (),
) -> dict:
    """What the account `username` has on the linked server, in the shape
    the library's POST /account/move-in takes. `also` are songs to send
    without a mark: those Beacon's own play history names
    (core/move_in_beacon.py)."""
    now = now or int(datetime.now(UTC).timestamp() * 1000)
    songs: dict[str, dict] = {}

    def keep(entry: dict, always: bool) -> str:
        song = song_of(entry, now)
        ref = song["ref"]
        if ref and (always or _marked(song)):
            songs.setdefault(ref, song)
        return ref

    for entry in await _pages(linked, "song"):
        keep(entry, str(entry.get("id", "")) in also)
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
        if not _own(p, username):
            continue
        full = (await _optional(linked, "getPlaylist", [("id", str(p["id"]))])).get("playlist")
        if not isinstance(full, dict):
            continue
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
    rules = await asyncio.to_thread(_smart_rules, linked, password, [p["ref"] for p in playlists])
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
