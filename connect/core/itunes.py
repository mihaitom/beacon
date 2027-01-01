"""core/itunes.py - 30-second previews from Apple's iTunes Search API, for
when Deezer has none any more: its public API may end in January
2027. core/previews.py decides which of the two is asked.

No key and no login. Apple asks for two things in return: a preview is only
streamed, never kept (nothing here or behind it writes one to disk), and the
app shows a link to the song in the iTunes Store beside it
(src/renderer/src/components/player/PreviewStatus.vue).

About 20 requests a minute are allowed, and playing one preview asks for its
audio several times over (the mix, the waveform, the loudness, the lights).
So answers are remembered for an hour; unlike Deezer's, the addresses in them
are not signed and do not run out.
"""

import logging
import re
import time
from collections import OrderedDict
from collections.abc import Iterable

import httpx

from core.deezer import bare_titles, pick_album, pick_preview, plain, telling_titles
from lyrics.shared import USER_AGENT

logger = logging.getLogger("connect.itunes")

_BASE_URL = "https://itunes.apple.com"
_TIMEOUT = 10.0

# "itunes:<store>:<track id>": a track is sold per country, and another
# store may not know its id.
PREVIEW_ID_PREFIX = "itunes:"
_PREVIEW_ID = re.compile(r"itunes:([a-z]{2}):(\d+)")
_COUNTRY = re.compile(r"[a-z]{2}")
# The store with the most in it, for a country Apple has none in.
_DEFAULT_COUNTRY = "us"

_SEARCH_LIMIT = 25
# Genres come in the store's language otherwise.
_ENGLISH = "en_us"
# Apple's ceiling for one answer.
_MAX_LIMIT = 200

_REMEMBERED = 3600.0
_MAX_ANSWERS = 256
_MAX_ADDRESSES = 4096
# How long previews are not offered after Apple failed.
_AWAY = 600.0

_client = httpx.AsyncClient(timeout=_TIMEOUT, headers={"User-Agent": USER_AGENT})
_answers: OrderedDict[tuple, tuple[float, list[dict]]] = OrderedDict()
_addresses: OrderedDict[str, tuple[float, str]] = OrderedDict()
_away_until = 0.0


class ItunesError(Exception):
    """Apple did not answer, which says nothing about whether it has it."""


class _NoSuchStore(Exception):
    pass


def available() -> bool:
    """Whether previews can be offered. Nothing is asked for this: Apple
    counts as there until a request fails."""
    return time.monotonic() >= _away_until


def is_preview_id(song_id: str | None) -> bool:
    return bool(song_id) and song_id.startswith(PREVIEW_ID_PREFIX)


def _country(country: str) -> str:
    country = country.strip().lower()
    return country if _COUNTRY.fullmatch(country) else _DEFAULT_COUNTRY


def _remember(kept: OrderedDict, key, value, ceiling: int) -> None:
    kept[key] = (time.monotonic() + _REMEMBERED, value)
    kept.move_to_end(key)
    while len(kept) > ceiling:
        kept.popitem(last=False)


def _remembered(kept: OrderedDict, key):
    until, value = kept.get(key, (0.0, None))
    return value if time.monotonic() < until else None


async def _get(path: str, country: str, **params) -> list[dict]:
    global _away_until
    key = (path, country, *sorted(params.items()))
    known = _remembered(_answers, key)
    if known is not None:
        return known
    try:
        resp = await _client.get(f"{_BASE_URL}{path}", params={**params, "country": country})
        if resp.status_code == 400 and country != _DEFAULT_COUNTRY:
            raise _NoSuchStore(country)
        resp.raise_for_status()
        results = resp.json()["results"]
    except (httpx.HTTPError, ValueError, KeyError, TypeError) as e:
        # 403 and 429 are the request limit, over within a minute.
        status = e.response.status_code if isinstance(e, httpx.HTTPStatusError) else 0
        if status not in (403, 429):
            _away_until = time.monotonic() + _AWAY
        logger.warning(f"[itunes] {path} failed: {e}")
        raise ItunesError(f"iTunes request failed: {e}") from e
    results = [r for r in results if isinstance(r, dict)]
    _remember(_answers, key, results, _MAX_ANSWERS)
    for entry in results:
        if entry.get("kind") == "song" and entry.get("previewUrl"):
            _remember(_addresses, _id(entry, country), entry["previewUrl"], _MAX_ADDRESSES)
    return results


async def _ask(path: str, country: str, **params) -> tuple[list[dict], str]:
    """The results, and the store they are from."""
    country = _country(country)
    try:
        return await _get(path, country, **params), country
    except _NoSuchStore:
        return await _get(path, _DEFAULT_COUNTRY, **params), _DEFAULT_COUNTRY


def _id(entry: dict, country: str) -> str:
    return f"{PREVIEW_ID_PREFIX}{country}:{entry.get('trackId')}"


def _short(title: str) -> str:
    """Without its version and guests, as Deezer's title_short has it."""
    return re.sub(r"\s*(\([^()]*\)|\[[^\[\]]*\])", "", title).strip() or title


def _songs(results: list[dict], country: str) -> list[dict]:
    """The songs with a preview, in the shape core/deezer.py's pick_preview()
    reads, Apple's order as their rank."""
    return [
        {
            "previewId": _id(entry, country),
            "preview": entry["previewUrl"],
            "title": entry["trackName"],
            "title_short": _short(entry["trackName"]),
            "artist": {"name": entry.get("artistName") or ""},
            "album": entry.get("collectionName") or "",
            "rank": -position,
        }
        for position, entry in enumerate(results)
        if entry.get("kind") == "song" and entry.get("previewUrl") and entry.get("trackName")
    ]


async def get_preview(artist: str, title: str, country: str) -> str | None:
    """The preview id of a song, or None when the store has none of it."""
    results, country = await _ask(
        "/search", country, term=f"{artist} {title}", entity="song", limit=_SEARCH_LIMIT
    )
    found = pick_preview(_songs(results, country), artist, title)
    return found["previewId"] if found else None


# How many artists of one name are looked at, a request each.
_NAMESAKES = 4


async def get_artist_top(
    artist: str, limit: int, country: str, titles: Iterable[str] = ()
) -> list[dict]:
    """An artist's most popular songs, each once whatever versions there are.
    None of a similar name's: only the artist called just that. `titles` are
    the artist's own, for a name several share: the one who has most of them."""
    results, country = await _ask(
        "/search", country, term=artist, entity="musicArtist", limit=_SEARCH_LIMIT
    )
    wanted = plain(artist)
    named = [
        r["artistId"]
        for r in results
        if r.get("artistId") and plain(r.get("artistName") or "") == wanted
    ]
    if not named:
        return []
    ours = telling_titles(titles := list(titles), artist)
    if titles:
        results, most = [], 0
        for artist_id in named[:_NAMESAKES]:
            songs, country = await _ask(
                "/lookup", country, id=artist_id, entity="song", limit=_MAX_LIMIT
            )
            theirs = bare_titles(
                song.get(key) or "" for song in songs for key in ("trackName", "collectionName")
            )
            if len(ours & theirs) > most:
                results, most = songs, len(ours & theirs)
    else:
        results, country = await _ask(
            "/lookup", country, id=named[0], entity="song", limit=min(limit * 4, _MAX_LIMIT)
        )
    unique: dict[str, dict] = {}
    for song in _songs(results, country):
        unique.setdefault(plain(song["title_short"]), song)
    return [
        {
            "title": song["title_short"],
            "artist": song["artist"]["name"],
            "album": song["album"],
            "previewId": song["previewId"],
        }
        for song in list(unique.values())[:limit]
    ]


async def search_songs(artist: str, title: str, country: str) -> tuple[list[dict], str]:
    """Apple's own entries, best hit first, and the store they are from."""
    return await _ask(
        "/search",
        country,
        term=f"{artist} {title}",
        entity="song",
        limit=_SEARCH_LIMIT,
        lang=_ENGLISH,
    )


async def lookup(albums: list[int], country: str, songs: bool = False) -> tuple[list[dict], str]:
    """Albums by their ids, with all their songs if asked."""
    more = {"entity": "song", "limit": _MAX_LIMIT} if songs else {}
    ids = ",".join(map(str, albums))
    return await _ask("/lookup", country, id=ids, lang=_ENGLISH, **more)


async def find_albums(artist: str, title: str, country: str) -> tuple[list[dict], str]:
    """search_albums() in English, and the store they are from."""
    term = f"{artist} {title}".strip()
    return await _ask(
        "/search", country, term=term, entity="album", limit=_SEARCH_LIMIT, lang=_ENGLISH
    )


async def search_albums(artist: str, title: str, country: str) -> list[dict]:
    """Apple's own entries, best hit first."""
    results, _ = await _ask(
        "/search", country, term=f"{artist} {title}", entity="album", limit=_SEARCH_LIMIT
    )
    return results


async def get_album(artist: str, title: str, country: str) -> dict | None:
    """The largest edition of an album and its tracklist, in the shape of
    core/deezer.py's get_album()."""
    results, country = await _ask(
        "/search", country, term=f"{artist} {title}", entity="album", limit=_SEARCH_LIMIT
    )
    album = pick_album(
        [
            {
                "id": r.get("collectionId"),
                "title": r.get("collectionName") or "",
                "artist": {"name": r.get("artistName") or ""},
                "nb_tracks": r.get("trackCount"),
                "link": r.get("collectionViewUrl") or "",
            }
            for r in results
        ],
        artist,
        title,
    )
    if not album:
        return None
    results, country = await _ask(
        "/lookup", country, id=album["id"], entity="song", limit=_MAX_LIMIT
    )
    tracks = [
        {
            "title": r["trackName"],
            "titleShort": _short(r["trackName"]),
            "artist": r.get("artistName") or "",
            "duration": round((r.get("trackTimeMillis") or 0) / 1000),
            "discNumber": r.get("discNumber") or 1,
            "trackNumber": r.get("trackNumber") or 0,
            "previewId": _id(r, country) if r.get("previewUrl") else "",
            "album": album["title"],
        }
        for r in results
        if r.get("kind") == "song" and r.get("trackName")
    ]
    if not tracks:
        return None
    return {"id": album["id"], "title": album["title"], "link": album["link"], "tracks": tracks}


async def preview_stream_url(song_id: str) -> str | None:
    """The audio of a preview id."""
    match = _PREVIEW_ID.fullmatch(song_id)
    if not match:
        return None
    known = _remembered(_addresses, song_id)
    if known:
        return known
    country, track_id = match.groups()
    try:
        await _ask("/lookup", country, id=int(track_id))
    except ItunesError:
        return None
    return _remembered(_addresses, song_id)
