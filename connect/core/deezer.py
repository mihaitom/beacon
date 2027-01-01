"""core/deezer.py — Deezer charts, an artist's top tracks or radio, and
public Deezer playlists, for the playlist builder; an album's tracklist, for
the album page's missing tracks; and 30-second previews of either.

Deezer's public API needs no key and no login, and its charts are the most
current of the builder's sources: they follow what is being streamed right
now, where ListenBrainz follows what its own (much smaller) userbase
scrobbles. Like core/listenbrainz.py this only returns names; finding the
ones the library holds is the renderer's job
(services/library/trackMatcher.ts).

Deezer has no country parameter: a chart is the one for the country the
request comes from, which here is the connect server's. For a server at home
that is the listener's own country.
"""

import asyncio
import logging
import re
import time
import unicodedata
from collections.abc import Iterable
from urllib.parse import urlsplit

import httpx

from lyrics.shared import USER_AGENT

logger = logging.getLogger("connect.deezer")

_BASE_URL = "https://api.deezer.com"
_TIMEOUT = 15.0

# Deezer's own ceilings, measured 2026-11-01: a chart goes to 200 tracks,
# an artist's top tracks to 100. Asking for more is not an error, it just
# returns the ceiling.
_MAX_LIMIT = 200

# "Audiobooks" is one of Deezer's chart genres. Beacon has no audiobooks,
# so a chart of them could only ever match nothing.
_EXCLUDED_GENRES = {457}

# A playlist is matched against the library whole rather than cut to the
# builder's track count - a curated list cut in half is not that list. This
# only stops a 10,000-track user playlist from turning into 10,000 library
# searches.
_MAX_PLAYLIST_TRACKS = 500

# Deezer's "no data" error code: an id that does not exist.
_NO_DATA = 800
_QUOTA = 4

_PLAYLIST_PATH = re.compile(r"/playlist/(\d+)")
# Share links are short redirects to the real page. Only these hosts are
# followed - a pasted link is user input, and connect must not fetch
# whatever address it is handed.
_SHARE_HOSTS = {"link.deezer.com", "deezer.page.link"}
_DEEZER_HOSTS = {"deezer.com", "www.deezer.com"}

# What marks a song id as one of Deezer's previews (core/previews.py).
PREVIEW_ID_PREFIX = "deezer:"

_client = httpx.AsyncClient(timeout=_TIMEOUT, headers={"User-Agent": USER_AGENT})


class DeezerError(Exception):
    """Same split as core/listenbrainz.py's ListenbrainzError: `not_found`
    is something the listener can correct (an artist Deezer does not know),
    anything else is upstream. `busy` is the request quota spent, over in
    seconds."""

    def __init__(self, message: str, not_found: bool = False, busy: bool = False) -> None:
        super().__init__(message)
        self.not_found = not_found
        self.busy = busy


def _clamp(limit: int) -> int:
    return max(1, min(int(limit), _MAX_LIMIT))


async def _get(path: str, *, language: str = "", **params) -> dict:
    headers = {"Accept-Language": language} if language else {}
    try:
        resp = await _client.get(f"{_BASE_URL}{path}", params=params, headers=headers)
        resp.raise_for_status()
        data = resp.json()
    except (httpx.HTTPError, ValueError) as e:
        logger.warning(f"[deezer] {path} failed: {e}")
        raise DeezerError(f"Deezer request failed: {e}") from e
    if not isinstance(data, dict):
        raise DeezerError("Deezer returned an unreadable response")
    # Deezer answers a failure with HTTP 200 and an error object, the
    # common one being its request quota (50 per 5 seconds).
    error = data.get("error")
    if error:
        message = error.get("message") if isinstance(error, dict) else str(error)
        code = error.get("code") if isinstance(error, dict) else None
        logger.warning(f"[deezer] {path} -> {message}")
        raise DeezerError(f"Deezer: {message}", not_found=code == _NO_DATA, busy=code == _QUOTA)
    return data


# Whether Deezer still answers. Its public API may end in January
# 2027, and may lose its previews before its searches or the other way round.
# Asked with the search the previews need, which is the same in every country.
_STATUS_TTL = 3600.0
_STATUS_RETRY = 600.0
_STATUS_TIMEOUT = 5.0
_status: dict[str, bool] | None = None
_status_until = 0.0
_status_lock = asyncio.Lock()


async def status() -> dict[str, bool]:
    """{available, previews}: whether Deezer answers, and with previews. Good
    for an hour, a "no" for ten minutes."""
    global _status, _status_until
    async with _status_lock:
        if _status is not None and time.monotonic() < _status_until:
            return _status
        try:
            async with asyncio.timeout(_STATUS_TIMEOUT):
                data = await _get("/search", q="love", limit=10)
            entries = [e for e in data.get("data") or [] if isinstance(e, dict)]
            found = {
                "available": bool(entries),
                "previews": any(e.get("preview") for e in entries),
            }
        except TimeoutError:
            found = {"available": False, "previews": False}
        except DeezerError as e:
            # Busy is not gone: whatever was known stays.
            known = _status or {"available": True, "previews": True}
            found = known if e.busy else {"available": False, "previews": False}
        if found != _status:
            logger.info(f"[deezer] {found}")
        _status = found
        _status_until = time.monotonic() + (_STATUS_TTL if all(found.values()) else _STATUS_RETRY)
        return found


def _tracks(data: dict) -> list[dict]:
    """Deezer's track objects in the shape every builder source returns.
    Deezer has no MBIDs, so that field stays empty; `previewId` is what lets
    a preview of this exact track be fetched later (get_preview())."""
    tracks = []
    for entry in data.get("data") or []:
        if not isinstance(entry, dict):
            continue
        # title_short drops Deezer's version suffix ("Get Lucky (Radio Edit -
        # feat. ...)" -> "Get Lucky"), which a library file rarely carries.
        title = (entry.get("title_short") or entry.get("title") or "").strip()
        artist = ((entry.get("artist") or {}).get("name") or "").strip()
        if not title or not artist:
            continue
        album = entry.get("album") or {}
        duration = entry.get("duration")
        track_id = entry.get("id")
        tracks.append(
            {
                "title": title,
                "artist": artist,
                "mbid": "",
                "album": (album.get("title") or "").strip(),
                "coverArtUrl": album.get("cover_medium") or "",
                "duration": duration if isinstance(duration, int) else 0,
                "previewId": f"{PREVIEW_ID_PREFIX}{track_id}" if isinstance(track_id, int) else "",
            }
        )
    return tracks


async def get_genres(language: str = "") -> list[dict]:
    """The genres Deezer keeps a chart for, named in `language` where Deezer
    has a translation. Id 0 is "All", the overall chart."""
    data = await _get("/genre", language=language)
    genres = []
    for entry in data.get("data") or []:
        if not isinstance(entry, dict):
            continue
        genre_id = entry.get("id")
        name = (entry.get("name") or "").strip()
        if not isinstance(genre_id, int) or not name or genre_id in _EXCLUDED_GENRES:
            continue
        genres.append({"id": genre_id, "name": name})
    return genres


async def get_chart(genre: int, limit: int) -> list[dict]:
    data = await _get(f"/chart/{int(genre)}/tracks", limit=_clamp(limit))
    return _tracks(data)


async def _find_artist(name: str) -> int:
    """The Deezer id for an artist name. Search order is not "the famous one
    first" (see core/recommendations.py's _fetch_deezer), so exact name
    matches are preferred and the one with the most fans wins; only when
    nothing matches exactly is the top hit trusted."""
    data = await _get("/search/artist", q=name)
    candidates = [entry for entry in data.get("data") or [] if isinstance(entry, dict)]
    if not candidates:
        raise DeezerError("Deezer has no such artist", not_found=True)
    key = name.strip().casefold()
    exact = [a for a in candidates if (a.get("name") or "").strip().casefold() == key]
    best = max(exact, key=lambda a: a.get("nb_fan") or 0) if exact else candidates[0]
    artist_id = best.get("id")
    if not isinstance(artist_id, int):
        raise DeezerError("Deezer has no such artist", not_found=True)
    return artist_id


# How many artists of one name find_by_titles() looks at, two requests each.
_NAMESAKES = 5
_ADDITION = re.compile(r"\s*[(\[{].*$|\s+[-–—]\s+.*$")


def bare_titles(titles: Iterable[str]) -> set[str]:
    """Titles without any addition, a remixer's name too: enough to say whose
    songs they are, not which recordings."""
    return {plain(_ADDITION.sub("", title)) for title in titles} - {""}


def telling_titles(titles: Iterable[str], artist: str) -> set[str]:
    """bare_titles() of an artist's own songs and albums, less one called like
    the artist, which any of that name may have."""
    return bare_titles(titles) - {plain(artist)}


# What find_by_titles() found: the artist page and its previews ask the same,
# and an answer costs up to eleven requests.
_FOUND_MAX = 512
_found: dict[tuple[str, frozenset[str]], dict | None] = {}


async def find_by_titles(name: str, titles: Iterable[str]) -> dict | None:
    """The artist of a name several share who has most of `titles` on Deezer,
    None when nobody has one. The library's own lookup for pictures decides
    the same way (library/internal/similar/sources.go)."""
    ours = telling_titles(titles, name)
    if not ours:
        return None
    asked = (plain(name), frozenset(ours))
    if asked in _found:
        return _found[asked]
    hits = (await _get("/search/artist", q=name, limit=50)).get("data") or []
    named = [a for a in hits if plain(a.get("name") or "") == plain(name)]
    named.sort(key=lambda a: a.get("nb_fan") or 0, reverse=True)
    found, most = None, 0
    for artist in named[:_NAMESAKES]:
        theirs: list[str] = []
        for part in ("albums", "top"):
            data = await _get(f"/artist/{artist['id']}/{part}", limit=100)
            theirs += [entry.get("title") or "" for entry in data.get("data") or []]
        shared = len(ours & bare_titles(theirs))
        if shared > most:
            found, most = artist, shared
    if len(_found) >= _FOUND_MAX:
        _found.pop(next(iter(_found)))
    _found[asked] = found
    return found


async def artist_link(name: str, titles: Iterable[str]) -> str | None:
    """The page of the artist find_by_titles() finds."""
    artist = await find_by_titles(name, titles)
    return (artist or {}).get("link") or None


async def get_artist_top(artist: str, limit: int, titles: Iterable[str] = ()) -> list[dict]:
    """Each song once: Deezer ranks a song's other versions as tracks of
    their own ("Animals" and "Animals (Radio Edit)"), which title_short has
    already folded to the same title. The better-ranked one stays; twice
    the limit is asked for so the list still fills up. `titles` are the
    artist's own, for a name several share (find_by_titles())."""
    titles = list(titles)
    if titles:
        found = await find_by_titles(artist, titles)
        if found is None:
            return []
        artist_id = found["id"]
    else:
        artist_id = await _find_artist(artist)
    data = await _get(f"/artist/{artist_id}/top", limit=_clamp(limit * 2))
    unique, seen = [], set()
    for track in _tracks(data):
        key = plain(track["title"])
        if key not in seen:
            seen.add(key)
            unique.append(track)
    return unique[:limit]


async def get_artist_radio(artist: str, limit: int) -> list[dict]:
    """Deezer's mix of the artist and acts like them - newly shuffled on
    every call, so a second run gives a different playlist."""
    artist_id = await _find_artist(artist)
    data = await _get(f"/artist/{artist_id}/radio", limit=_clamp(limit))
    return _tracks(data)


def _playlist(entry: dict) -> dict | None:
    playlist_id = entry.get("id")
    title = (entry.get("title") or "").strip()
    if not isinstance(playlist_id, int) or not title:
        return None
    # A search result names its owner "user", a playlist fetched by id
    # "creator".
    owner = entry.get("user") or entry.get("creator") or {}
    track_count = entry.get("nb_tracks")
    return {
        "id": playlist_id,
        "title": title,
        "owner": (owner.get("name") or "").strip(),
        "trackCount": track_count if isinstance(track_count, int) else 0,
        "pictureUrl": entry.get("picture_medium") or "",
    }


async def _playlist_id_from_link(text: str) -> int | None:
    """The playlist id in a pasted Deezer link, following a share link's
    redirect to find it. None when the text is not a Deezer link at all."""
    url = text.strip()
    host = (urlsplit(url).hostname or "").lower()
    if host in _SHARE_HOSTS:
        for _ in range(3):
            try:
                resp = await _client.get(url, follow_redirects=False)
            except httpx.HTTPError as e:
                raise DeezerError(f"Deezer request failed: {e}") from e
            location = resp.headers.get("location")
            if not resp.is_redirect or not location:
                break
            url = location
            host = (urlsplit(url).hostname or "").lower()
            if host not in _SHARE_HOSTS:
                break
    if host not in _DEEZER_HOSTS:
        return None
    match = _PLAYLIST_PATH.search(urlsplit(url).path)
    if not match:
        raise DeezerError("That Deezer link is not a playlist", not_found=True)
    return int(match.group(1))


async def search_playlists(query: str, limit: int = 25) -> list[dict]:
    """Public Deezer playlists for the builder's picker: the most popular
    ones for an empty query, a search otherwise, and the one playlist when
    the query is a pasted Deezer link."""
    query = query.strip()
    if query.lower().startswith(("http://", "https://")):
        playlist_id = await _playlist_id_from_link(query)
        if playlist_id is None:
            return []
        found = _playlist(await _get(f"/playlist/{playlist_id}"))
        return [found] if found else []
    if query:
        data = await _get("/search/playlist", q=query, limit=limit)
    else:
        data = await _get("/chart/0/playlists", limit=limit)
    entries = (_playlist(e) for e in data.get("data") or [] if isinstance(e, dict))
    return [entry for entry in entries if entry]


async def get_playlist_tracks(playlist_id: int) -> list[dict]:
    data = await _get(f"/playlist/{int(playlist_id)}/tracks", limit=_MAX_PLAYLIST_TRACKS)
    return _tracks(data)


# How many search hits to look through for a preview. Deezer ranks remixes
# and covers above the original often enough (measured: "Massive Attack
# Teardrop" put three other versions first) that the top few are not enough.
_PREVIEW_CANDIDATES = 25


def plain(text: str) -> str:
    """Case, accents and punctuation folded away, for comparing a name the
    way the renderer's own matcher does (services/stringMatch.ts)."""
    folded = unicodedata.normalize("NFKD", text.casefold())
    folded = "".join(c for c in folded if not unicodedata.combining(c))
    folded = re.sub(r"['’`´]", "", folded)
    return " ".join(re.sub(r"[^\w]+", " ", folded).split())


def pick_preview(entries: list, artist: str, title: str) -> dict | None:
    """The hit that really is this artist's song: the artist has to match,
    and the title in order of preference exactly as asked, then the same
    title in another version (title_short drops "(Radio Edit)", "(Remix)"),
    then as the start of a longer title. Deezer ranks a popular remix above
    the plain version, so the plain one is preferred whatever its rank; the
    most popular only decides within a tier. No hit rather than a wrong one
    - a preview of a different song is worse than none."""
    want_artist, want_title = plain(artist), plain(title)
    as_asked, other_version, prefixed = [], [], []
    for entry in entries:
        if not isinstance(entry, dict) or not entry.get("preview"):
            continue
        if plain((entry.get("artist") or {}).get("name") or "") != want_artist:
            continue
        full = plain(entry.get("title") or "")
        short = plain(entry.get("title_short") or "") or full
        if full == want_title:
            as_asked.append(entry)
        elif short == want_title:
            other_version.append(entry)
        elif short.startswith(want_title + " "):
            prefixed.append(entry)
    pool = as_asked or other_version or prefixed
    return max(pool, key=lambda e: e.get("rank") or 0) if pool else None


def is_preview_id(song_id: str | None) -> bool:
    return bool(song_id) and song_id.startswith(PREVIEW_ID_PREFIX)


async def get_preview(artist: str, title: str, preview_id: str = "") -> str | None:
    """The preview id of a track from any of the builder's services, or
    None when Deezer has no preview of it. A Deezer track is checked by its
    id; anything else is
    looked up by name. The audio URL itself is not handed out - it expires
    (about 15 minutes, measured), so preview_stream_url() asks for a fresh
    one whenever the preview is played."""
    track_id = preview_id.removeprefix(PREVIEW_ID_PREFIX)
    if track_id.isdecimal():
        entry = await _get(f"/track/{track_id}")
    else:
        data = await _get("/search", q=f"{artist} {title}", limit=_PREVIEW_CANDIDATES)
        entry = pick_preview(data.get("data") or [], artist, title)
    if not entry or not entry.get("preview") or not isinstance(entry.get("id"), int):
        return None
    return f"{PREVIEW_ID_PREFIX}{entry['id']}"


async def preview_stream_url(song_id: str) -> str | None:
    """The audio of a preview id (PREVIEW_ID_PREFIX), freshly signed."""
    try:
        track_id = int(song_id.removeprefix(PREVIEW_ID_PREFIX))
        entry = await _get(f"/track/{track_id}")
    except (ValueError, DeezerError) as e:
        logger.warning(f"[deezer] No preview audio for {song_id}: {e}")
        return None
    return entry.get("preview") or None


# An album's tracklist, for the album page's "missing tracks": the songs of
# it the library does not hold. Deezer usually carries a standard and a
# deluxe edition side by side; the largest edition of the same album is the
# one compared against, so bonus tracks count as missing too.

_ALBUM_CANDIDATES = 25
# Deezer's ceiling for one page of an album's tracks is far above any album.
_MAX_ALBUM_TRACKS = 500
# A trailing "(...)", "[...]" or " - ..." that names an edition of the same
# album rather than a different one. "Version" is not on the list on
# purpose: "1989 (Taylor's Version)" is a re-recording, not a bigger 1989,
# and neither is "Special" alone - "1989 (Big Machine Radio Release
# Special)" is a radio promo full of interviews.
_EDITION_SUFFIX = re.compile(
    r"\s*(?:\(([^()]*)\)|\[([^\[\]]*)\]|\s-\s([^-]*))\s*$",
)
_EDITION_WORDS = re.compile(
    r"\b(deluxe|expanded|edition|remaster(ed)?|anniversary|bonus)\b", re.IGNORECASE
)


def without_edition(title: str) -> str:
    """The album's name with its edition suffixes taken off."""
    while True:
        match = _EDITION_SUFFIX.search(title)
        # Empty brackets ("Song ()") hold no words at all.
        if not match or not _EDITION_WORDS.search(next((g for g in match.groups() if g), "")):
            break
        title = title[: match.start()]
    return title


def album_base(title: str) -> str:
    """without_edition(), folded the way plain() folds: "Random Access
    Memories (10th Anniversary Edition)" and "Random Access Memories" are the
    same album. "÷" is one of nothing else plain() keeps nothing of."""
    base = without_edition(title)
    return plain(base) or base.strip().casefold()


def pick_album(entries: list, artist: str, title: str) -> dict | None:
    """The edition with the most tracks among the hits that are this
    artist's album, the exact title winning a tie. None rather than a
    different album: everything on it would show up as missing."""
    want_artist, want_base, want_exact = plain(artist), album_base(title), plain(title)
    pool = [
        entry
        for entry in entries
        if isinstance(entry, dict)
        and isinstance(entry.get("id"), int)
        and plain((entry.get("artist") or {}).get("name") or "") == want_artist
        and album_base(entry.get("title") or "") == want_base
    ]
    if not pool:
        return None
    return max(
        pool,
        key=lambda e: (e.get("nb_tracks") or 0, plain(e.get("title") or "") == want_exact),
    )


def _album_tracks(data: dict) -> list[dict]:
    """The full title, not title_short as elsewhere: on an album's own
    tracklist "Song" and "Song (Reprise)" are two tracks. `previewId` is ""
    where Deezer has no preview of the track."""
    tracks = []
    for entry in data.get("data") or []:
        if not isinstance(entry, dict):
            continue
        title = (entry.get("title") or "").strip()
        if not title:
            continue
        track_id = entry.get("id")
        duration = entry.get("duration")
        disc = entry.get("disk_number")
        position = entry.get("track_position")
        tracks.append(
            {
                "title": title,
                "titleShort": (entry.get("title_short") or title).strip(),
                "artist": ((entry.get("artist") or {}).get("name") or "").strip(),
                "duration": duration if isinstance(duration, int) else 0,
                "discNumber": disc if isinstance(disc, int) and disc > 0 else 1,
                "trackNumber": position if isinstance(position, int) else 0,
                "previewId": f"{PREVIEW_ID_PREFIX}{track_id}"
                if isinstance(track_id, int) and entry.get("preview")
                else "",
            }
        )
    return tracks


async def search_albums(artist: str, title: str) -> list[dict]:
    """Deezer's own entries, best hit first."""
    data = await _get("/search/album", q=f"{artist} {title}", limit=_ALBUM_CANDIDATES)
    return [entry for entry in data.get("data") or [] if isinstance(entry, dict)]


async def search_tracks(artist: str, title: str) -> list[dict]:
    """Deezer's own entries, best hit first."""
    data = await _get("/search", q=f"{artist} {title}", limit=_PREVIEW_CANDIDATES)
    return [entry for entry in data.get("data") or [] if isinstance(entry, dict)]


async def get_track(track_id: int) -> dict:
    """Deezer's own entry, which says more than one in a list."""
    return await _get(f"/track/{int(track_id)}")


async def get_release(album_id: int) -> dict:
    return await _get(f"/album/{int(album_id)}")


async def get_release_tracks(album_id: int) -> list[dict]:
    data = await _get(f"/album/{int(album_id)}/tracks", limit=_MAX_ALBUM_TRACKS)
    return [entry for entry in data.get("data") or [] if isinstance(entry, dict)]


async def get_album(artist: str, title: str) -> dict | None:
    """The largest Deezer edition of an album and its tracklist:
    {id, title, link, tracks}, or None when Deezer does not carry it."""
    album = pick_album(await search_albums(artist, title), artist, title)
    if not album:
        return None
    title = (album.get("title") or "").strip()
    data = await _get(f"/album/{album['id']}/tracks", limit=_MAX_ALBUM_TRACKS)
    # The edition's own title, which the player shows while a preview plays.
    tracks = [{**track, "album": title} for track in _album_tracks(data)]
    return {"id": album["id"], "title": title, "link": album.get("link") or "", "tracks": tracks}
