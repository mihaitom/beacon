"""core/audiomuse.py - AudioMuse-AI as the source of "what sounds like this".

AudioMuse-AI analyses a library's audio itself and answers similarity
questions from that analysis. A Navidrome with its plugin already answers
getSimilarSongs2 that way; talking to it directly is what adds the rest:
several seeds at once with songs to steer away from (Autoplay), a method
per request (Discovery Radio), and Jellyfin and Plex, whose own similar-songs
endpoints know nothing of it. See docs/plans/audiomuse.md.

Optional throughout. Every caller treats AudioMuseError as "use what you
used before", so not configured, not reachable, too old and "has not
analysed this song" all end in today's behaviour.

Ids are the media server's own in both directions: AudioMuse translates to
its internal content ids and back. Which of its servers is the session's is
found by asking it for one song and looking that id up on the session's own
server (`_probe()`), because a URL comparison alone cannot tell a
reverse-proxied name from a different server.

Its results carry title and artist but no duration, cover or album id, so
every result is looked up on the media server before it leaves here
(`_hydrate()`), through the same Subsonic calls the proxy answers - which is
what makes the bridges work unchanged.
"""

import asyncio
import logging
import os
import random
import re
import time
from dataclasses import dataclass
from urllib.parse import urlsplit

import httpx

from core import api_keys, media_gate
from core.store import installation
from lyrics.shared import USER_AGENT
from media import server_ids, server_type_name
from media.base import UnknownServer, linked_client
from media.dispatch import subsonic_call
from media.linked_bridge import with_prefixes

logger = logging.getLogger("connect.audiomuse")

SERVICE = "audiomuse"
MIN_VERSION = (3, 7, 0)

# Every similarity call measured well under half a second against a real
# instance. The short connect timeout is for a desktop app away from home,
# where the address simply does not answer: Autoplay must fall back before
# the queue runs out, not after.
_TIMEOUT = httpx.Timeout(6.0, connect=2.0)

# Status and server mapping are asked on every login and every mix; neither
# changes from one minute to the next. A failure is kept shorter so a
# restarted AudioMuse is picked up again soon.
_STATUS_TTL = 300.0
_FAILURE_TTL = 30.0

# The most songs one mix, search, mood or theme returns: what the playlist
# builder offers. AudioMuse itself caps none of them.
MAX_SONGS = 200

# How many results to ask for beyond what the caller wants: songs already
# in the queue come back as candidates and are dropped here. Capped, since
# the queue a long session excludes grows without bound - at three times
# the longest list, the same headroom a theme's pool has.
_MAX_ASK = 3 * MAX_SONGS
_MAX_EXCLUDE = 1000

# Parallel getSong lookups. Enough to hydrate a batch in about one round
# trip, few enough not to be a burst against a small Navidrome.
_HYDRATE_CONCURRENCY = 8

# AudioMuse's server types that hold the ids a Beacon session of each kind
# uses.
_COMPATIBLE_TYPES = {
    "subsonic": {"navidrome"},
    "jellyfin": {"jellyfin"},
    "plex": {"plex"},
}


class AudioMuseError(Exception):
    """Anything that means "answer without AudioMuse". `reason` is what
    Settings shows: not-configured, unreachable, unauthorized, too-old,
    no-server, failed."""

    def __init__(self, reason: str, message: str = "") -> None:
        super().__init__(message or reason)
        self.reason = reason


# ── configuration ───────────────────────────────────────────────────────────
#
# The key lives in core/api_keys.py like every other one (so it is lent to a
# paired desktop the same way); the base URL is not a secret and has its own
# entry in beacon.json, with the same three sources in the same order.


_URL = "audiomuse_url"
_SHARED_URL = "shared_audiomuse_url"


def _read(name: str) -> str:
    url = installation().read().get(name)
    return url.strip() if isinstance(url, str) else ""


def _write(name: str, value: str, must_save: bool = False) -> None:
    def change(data: dict) -> None:
        if value:
            data[name] = value
        else:
            data.pop(name, None)

    installation().update(change, must_save=must_save)
    _forget_cached_state()


def normalise_url(value: str) -> str:
    """What Settings stores: scheme and host, no trailing slash. A bare host
    gets http://, since that is how AudioMuse is reached on a home network."""
    cleaned = value.strip().rstrip("/")
    if not cleaned:
        return ""
    if not re.match(r"^[a-z][a-z0-9+.-]*://", cleaned, re.IGNORECASE):
        cleaned = f"http://{cleaned}"
    parts = urlsplit(cleaned)
    if parts.scheme not in ("http", "https") or not parts.hostname:
        raise ValueError("Not an http(s) address")
    return cleaned


def stored_url() -> str:
    return _read(_URL)


def base_url() -> str:
    """Settings, else what a paired server lent."""
    return stored_url() or _shared_url()


def adopt_environment() -> None:
    """Moves an address still set as AUDIOMUSE_URL into Settings, once,
    like api_keys.adopt_environment() does with the token."""
    value = os.getenv("AUDIOMUSE_URL", "").strip()
    if not value:
        return
    if stored_url():
        logger.warning("[audiomuse] AUDIOMUSE_URL is no longer read, the variable can go")
        return
    try:
        set_url(value)
    except ValueError:
        logger.warning(f"[audiomuse] AUDIOMUSE_URL is not an http(s) address: {value!r}")
        return
    logger.warning("[audiomuse] AUDIOMUSE_URL moved into Settings, the variable can go")


def _shared_url() -> str:
    return _read(_SHARED_URL)


def set_url(value: str) -> None:
    _write(_URL, normalise_url(value), must_save=True)
    # What was checked at the old address says nothing about the new one.
    _forget_cached_state()


def key_would_move(value: str) -> bool:
    """Whether a new address would be sent the key entered for another."""
    current = base_url()
    if not value.strip() or not current or not api_keys.status(SERVICE)["configured"]:
        return False
    try:
        new, old = urlsplit(normalise_url(value)), urlsplit(current)
    except ValueError:
        return False  # refused by set_url()
    return (new.scheme, new.netloc) != (old.scheme, old.netloc)


def set_shared_url(value: str) -> None:
    """The address a paired Beacon server lent along with its key."""
    try:
        cleaned = normalise_url(value) if value else ""
    except ValueError:
        cleaned = ""
    if cleaned != _shared_url():
        _write(_SHARED_URL, cleaned)
        _forget_cached_state()


def is_configured() -> bool:
    return bool(base_url() and api_keys.get(SERVICE))


def settings_status() -> dict:
    url = base_url()
    return {
        "url": url,
        "urlFromServer": bool(url) and not stored_url(),
        "key": api_keys.status(SERVICE),
    }


# ── HTTP ────────────────────────────────────────────────────────────────────

_client = httpx.AsyncClient(timeout=_TIMEOUT, headers={"User-Agent": USER_AGENT})


async def _request(method: str, path: str, **kwargs) -> object:
    url, key = base_url(), api_keys.get(SERVICE)
    if not url or not key:
        raise AudioMuseError("not-configured")
    try:
        resp = await _client.request(
            method, f"{url}{path}", headers={"Authorization": f"Bearer {key}"}, **kwargs
        )
    except httpx.HTTPError as e:
        logger.info(f"[audiomuse] {path} unreachable: {e!r}")
        raise AudioMuseError("unreachable", str(e)) from e
    if resp.status_code in (401, 403):
        raise AudioMuseError("unauthorized")
    if resp.status_code >= 400:
        # 404 is AudioMuse's "this song is not in the index"; 400 its
        # "this index is not built" - both an answer about one request.
        logger.info(f"[audiomuse] {path} answered {resp.status_code}")
        raise AudioMuseError("failed", f"HTTP {resp.status_code}")
    try:
        return resp.json()
    except ValueError as e:
        raise AudioMuseError("failed", "unreadable response") from e


def _parse_version(value: object) -> tuple[int, ...] | None:
    match = re.match(r"^v?(\d+)\.(\d+)(?:\.(\d+))?", str(value or "").strip())
    if not match:
        return None
    return tuple(int(part or 0) for part in match.groups())


# ── status and server mapping ───────────────────────────────────────────────


@dataclass
class _Cached:
    value: object
    expires: float


_status_cache: _Cached | None = None
_mapping_cache: dict[tuple, _Cached] = {}
_moods_cache: _Cached | None = None
_axes_cache: _Cached | None = None


def _forget_cached_state() -> None:
    global _status_cache, _moods_cache, _axes_cache
    _status_cache = None
    _moods_cache = None
    _axes_cache = None
    _mapping_cache.clear()


def forget_cached_state() -> None:
    """After the key changed: what was checked with the old one is void."""
    _forget_cached_state()


async def check() -> dict:
    """Whether this installation can use AudioMuse at all: reachable, the
    key accepted, new enough. Raises AudioMuseError otherwise."""
    global _status_cache
    now = time.monotonic()
    cached = _status_cache
    if cached and cached.expires > now:
        if isinstance(cached.value, AudioMuseError):
            raise cached.value
        return cached.value  # type: ignore[return-value]
    try:
        version_body = await _request("GET", "/api/version")
        version = _parse_version(
            version_body.get("app_version") if isinstance(version_body, dict) else None
        )
        if version is None or version < MIN_VERSION:
            raise AudioMuseError("too-old", f"AudioMuse-AI {version_body!r}")
        servers = await _servers()
        result = {
            "version": ".".join(str(part) for part in version),
            "servers": servers,
        }
        _status_cache = _Cached(result, now + _STATUS_TTL)
        return result
    except AudioMuseError as e:
        if e.reason != "not-configured":
            _status_cache = _Cached(e, now + _FAILURE_TTL)
        raise


async def _servers() -> list[dict]:
    body = await _request("GET", "/api/servers")
    rows = body.get("servers") if isinstance(body, dict) else None
    servers = []
    for row in rows or []:
        if not isinstance(row, dict) or not row.get("server_id"):
            continue
        creds = row.get("creds") if isinstance(row.get("creds"), dict) else {}
        servers.append(
            {
                "id": str(row["server_id"]),
                "name": str(row.get("name") or ""),
                "type": str(row.get("server_type") or "").lower(),
                "url": str(creds.get("url") or ""),
                "default": bool(row.get("is_default")),
            }
        )
    return servers


def _host_port(url: str) -> tuple[str, int | None] | None:
    try:
        parts = urlsplit(url if "://" in url else f"http://{url}")
        if not parts.hostname:
            return None
        port = parts.port or {"http": 80, "https": 443}.get(parts.scheme)
        return parts.hostname.lower(), port
    except ValueError:
        return None


def _media_addresses(media) -> set[tuple[str, int | None]]:
    addresses = set()
    for value in (getattr(media, "base_url", ""), media_gate.source_address(media)):
        address = _host_port(value) if isinstance(value, str) and value else None
        if address:
            addresses.add(address)
    return addresses


def candidates(media, servers: list[dict]) -> list[dict]:
    """AudioMuse's servers that could be the session's, most likely first:
    the right type, those reached under the same address before the rest,
    the default before others."""
    kinds = _COMPATIBLE_TYPES.get(server_type_name(media), set())
    addresses = _media_addresses(media)
    matching = [s for s in servers if s["type"] in kinds]
    return sorted(
        matching,
        key=lambda s: (_host_port(s["url"]) not in addresses, not s["default"]),
    )


def _same_title(a: object, b: object) -> bool:
    return str(a or "").strip().casefold() == str(b or "").strip().casefold()


async def _probe(media, server: dict) -> bool:
    """Whether a song AudioMuse lists for `server` is the same song under the
    same id on the session's media server."""
    try:
        rows = await _request(
            "GET",
            "/api/search_tracks",
            params={"search_query": "e", "end": 3, "server": server["id"]},
        )
    except AudioMuseError as e:
        if e.reason in ("unreachable", "unauthorized"):
            raise
        return False
    for row in rows if isinstance(rows, list) else []:
        if not isinstance(row, dict) or not row.get("item_id"):
            continue
        song = await _get_song(media, str(row["item_id"]))
        return song is not None and _same_title(song.get("title"), row.get("title"))
    return False


def _mapping_key(media) -> tuple:
    # Where the ids come from, not where the login went: an account can
    # choose its own internal address (core/login_addresses.py).
    return (server_type_name(media), media_gate.source_address(media))


async def server_for(media) -> dict:
    """The AudioMuse server holding this session's ids. Raises
    AudioMuseError("no-server") when none of them does."""
    status = await check()
    key = _mapping_key(media)
    now = time.monotonic()
    cached = _mapping_cache.get(key)
    if cached and cached.expires > now:
        if cached.value is None:
            raise AudioMuseError("no-server")
        return cached.value  # type: ignore[return-value]
    for server in candidates(media, status["servers"])[:3]:
        if await _probe(media, server):
            _mapping_cache[key] = _Cached(server, now + _STATUS_TTL)
            logger.info(f"[audiomuse] Session server matched AudioMuse server {server['name']!r}")
            return server
    _mapping_cache[key] = _Cached(None, now + _FAILURE_TTL)
    logger.info("[audiomuse] None of AudioMuse's servers holds this session's song ids")
    raise AudioMuseError("no-server")


async def session_status(media) -> dict:
    """What the renderer needs: whether the extra features are on, and if
    not, why (for Settings)."""
    if not is_configured():
        return {"available": False, "reason": "not-configured"}
    try:
        status = await check()
        server = await server_for(media)
    except AudioMuseError as e:
        return {"available": False, "reason": e.reason}
    return {"available": True, "version": status["version"], "server": server["name"]}


# ── songs ───────────────────────────────────────────────────────────────────


async def _get_song(media, song_id: str) -> dict | None:
    try:
        data = await subsonic_call(media, "getSong.view", id=song_id)
    except Exception as e:
        # Analysed once, since removed from the library, or not on this
        # server at all: not a failure of the mix, one song fewer in it.
        logger.debug(f"[audiomuse] getSong {song_id} failed: {e!r}")
        return None
    song = data.get("song") if isinstance(data, dict) else None
    return song if isinstance(song, dict) and song.get("id") else None


def _identity(song: dict) -> tuple[str, str]:
    return (
        str(song.get("title") or "").strip().casefold(),
        str(song.get("artist") or "").strip().casefold(),
    )


async def _hydrate(media, ids: list[str], limit: int, exclude: set[str]) -> list[dict]:
    """Full songs for `ids`, in order, without excluded ones, without a
    second copy of a recording (the same song on a compilation comes back
    as its own result), at most `limit` of them."""
    wanted = []
    for song_id in ids:
        if song_id and song_id not in exclude and song_id not in wanted:
            wanted.append(song_id)
    semaphore = asyncio.Semaphore(_HYDRATE_CONCURRENCY)

    async def one(song_id: str) -> dict | None:
        async with semaphore:
            return await _get_song(media, song_id)

    songs: list[dict] = []
    seen: set[tuple[str, str]] = set()
    # In slices of a little more than needed: most results survive, and a
    # whole over-fetched list would cost a lookup per song nobody hears.
    step = max(limit + limit // 2, 4)
    for start in range(0, len(wanted), step):
        for song in await asyncio.gather(*(one(i) for i in wanted[start : start + step])):
            if song is None:
                continue
            identity = _identity(song)
            if identity[0] and identity in seen:
                continue
            seen.add(identity)
            songs.append(song)
            if len(songs) >= limit:
                return songs
    return songs


def _result_ids(body: object) -> list[str]:
    rows = body.get("results") if isinstance(body, dict) else body
    if not isinstance(rows, list):
        return []
    return [str(row["item_id"]) for row in rows if isinstance(row, dict) and row.get("item_id")]


METHODS = ("similar", "discovery", "blend")


def _seed_server(media, seed_id: str):
    """(key, client) of the server a seed is on, the only one whose songs can
    be compared with it. AudioMuse has to know that server too, which
    server_for() finds out."""
    key = server_ids.server_of(seed_id)
    try:
        return key, linked_client(media, key)
    except UnknownServer as e:
        raise AudioMuseError("no-server") from e


def _own_ids(key: str, ids: list[str]) -> list[str]:
    """The ids that are on that server, as the server writes them."""
    split = [server_ids.split(item_id) for item_id in ids]
    return [own_id for server, own_id in split if server == key]


def _own_items(key: str, items: list[dict]) -> list[dict]:
    split = [(*server_ids.split(item["id"]), item) for item in items]
    return [{**item, "id": own_id} for server, own_id, item in split if server == key]


async def mix(
    media,
    method: str,
    add: list[dict],
    subtract: list[dict],
    n: int,
    exclude: list[str],
) -> list[dict]:
    """Songs for one of the three ways Beacon asks:

    - similar: neighbours of one song (Song Radio)
    - discovery: songs that sound related but sit further from the
      mainstream of the library, AudioMuse's hyperbolic "niche" (Discovery
      Radio)
    - blend: Song Alchemy over several songs or artists, minus others
      (Autoplay, Artist Radio)

    `add`/`subtract` items are {"id", "type": "song" | "artist"}. Results
    are full Subsonic songs, never one of the seeds or `exclude`."""
    if method not in METHODS:
        raise ValueError(f"Unknown method {method!r}")
    if not add:
        raise ValueError("At least one seed is needed")
    key, media = _seed_server(media, add[0]["id"])
    add, subtract, exclude = _own_items(key, add), _own_items(key, subtract), _own_ids(key, exclude)
    server = await server_for(media)
    excluded = set(exclude[:_MAX_EXCLUDE]) | {item["id"] for item in add + subtract}
    ask = min(n + len(excluded), _MAX_ASK)

    if method == "similar":
        body = await _request(
            "GET",
            "/api/similar_tracks",
            params={"item_id": add[0]["id"], "n": ask, "server": server["id"]},
        )
    elif method == "discovery":
        body = await _request(
            "POST",
            "/api/hyperbolic/similar",
            json={"item_id": add[0]["id"], "mode": "niche", "limit": ask, "server": server["id"]},
        )
    else:
        items = [{"id": i["id"], "op": "ADD", "type": i["type"]} for i in add] + [
            {"id": i["id"], "op": "SUBTRACT", "type": i["type"]} for i in subtract
        ]
        body = await _request(
            "POST", "/api/alchemy", json={"items": items, "n": ask, "server": server["id"]}
        )
    return with_prefixes(key, await _hydrate(media, _result_ids(body), n, excluded))


# How long a path from a song menu is, at most, both ends counted (AudioMuse's
# `max_steps` is the whole path, not the songs in between): about half an
# hour of getting there. AudioMuse's own default (25) is an evening's worth,
# more than "take me over to that song" means.
PATH_STEPS = 8
# AudioMuse's own ceiling for `max_steps` (its PATH_MAX_LENGTH).
PATH_MAX_LENGTH = 200

# The text searches run a model over the query (about 3 s for sound and 1.6 s
# for lyrics, measured), well past what a similarity lookup takes.
_SEARCH_TIMEOUT = httpx.Timeout(20.0, connect=2.0)

SEARCH_KINDS = ("sound", "lyrics")


async def path(media, start_id: str, end_id: str, length: int | None = None) -> list[dict]:
    """The songs leading from `start_id` to `end_id`, `end_id` last and
    `start_id` left out (it is the one already playing).

    `length` asks for a path of that many songs, both ends counted, for a
    playlist of a chosen size. Without `path_fix_size` AudioMuse skips every
    step it finds nothing for and the path comes out shorter; with it, it
    widens the search instead. Still best effort - it never pads."""
    key, media = _seed_server(media, start_id)
    if server_ids.server_of(end_id) != key:
        raise AudioMuseError("failed", "the two songs are on different media servers")
    start_id, end_id = server_ids.split(start_id)[1], server_ids.split(end_id)[1]
    server = await server_for(media)
    params: dict[str, object] = {
        "start_song_id": start_id,
        "end_song_id": end_id,
        "max_steps": length or PATH_STEPS,
        "server": server["id"],
    }
    if length:
        params["path_fix_size"] = "true"
    body = await _request("GET", "/api/find_path", params=params)
    rows = body.get("path") if isinstance(body, dict) else None
    ids = _result_ids(rows)
    songs = await _hydrate(media, ids, length or PATH_STEPS, {start_id})
    # The path ends on the chosen song even where the lookup dropped or
    # merged songs on the way.
    if not songs or songs[-1].get("id") != end_id:
        end = await _get_song(media, end_id)
        if end is None:
            raise AudioMuseError("failed", "the chosen song is not on the media server")
        songs = [song for song in songs if song.get("id") != end_id] + [end]
    return with_prefixes(key, songs)


async def search(media, kind: str, query: str, n: int) -> list[dict]:
    """Songs found by describing their sound ("calm piano") or what their
    lyrics are about ("leaving home")."""
    if kind not in SEARCH_KINDS:
        raise ValueError(f"Unknown search kind {kind!r}")
    server = await server_for(media)
    endpoint = "/api/clap/search" if kind == "sound" else "/api/lyrics/search/text"
    body = await _request(
        "POST",
        endpoint,
        json={"query": query, "limit": n, "server": server["id"]},
        timeout=_SEARCH_TIMEOUT,
    )
    return await _hydrate(media, _result_ids(body), n, set())


# The moods AudioMuse sorts songs into, each with a few dozen clusters
# ("centroids") of the songs that carry it. They only change when the
# library is analysed again, which takes days, not minutes.
_MOODS_TTL = 3600.0


async def _mood_centroids() -> dict[str, list[dict]]:
    global _moods_cache
    now = time.monotonic()
    if _moods_cache is not None and now < _moods_cache.expires:
        return _moods_cache.value
    body = await _request("GET", "/api/mood_centroids")
    moods: dict[str, list[dict]] = {}
    if isinstance(body, dict):
        for name, centroids in body.items():
            usable = [
                c
                for c in centroids or []
                if isinstance(c, dict) and isinstance(c.get("index"), int)
            ]
            if usable:
                moods[str(name)] = usable
    _moods_cache = _Cached(moods, now + _MOODS_TTL)
    return moods


async def moods() -> list[str]:
    return sorted(await _mood_centroids())


async def mood_mix(media, mood: str, n: int, exclude: list[str]) -> list[dict]:
    """Songs around one of the mood's clusters. A mood spans very different
    music (happy rock and happy hip-hop are both happy), so each mix starts
    from another cluster, bigger ones more often: asked again, the same mood
    sounds different."""
    centroids = (await _mood_centroids()).get(mood)
    if not centroids:
        raise AudioMuseError("failed", f"unknown mood {mood!r}")
    weights = [max(int(c.get("n_songs") or 0), 1) for c in centroids]
    centroid = random.choices(centroids, weights=weights)[0]
    server = await server_for(media)
    excluded = set(_own_ids("", exclude)[:_MAX_EXCLUDE])
    body = await _request(
        "GET",
        "/api/similar_tracks",
        params={
            "mood": mood,
            "centroid_index": centroid["index"],
            "n": min(n + len(excluded), _MAX_ASK),
            "server": server["id"],
        },
    )
    return await _hydrate(media, _result_ids(body), n, excluded)


async def _get_artist(media, artist_id: str) -> dict | None:
    try:
        data = await subsonic_call(media, "getArtist.view", id=artist_id)
    except Exception as e:
        logger.debug(f"[audiomuse] getArtist {artist_id} failed: {e!r}")
        return None
    artist = data.get("artist") if isinstance(data, dict) else None
    if not isinstance(artist, dict) or not artist.get("id"):
        return None
    # The card needs the artist, not its discography.
    return {key: value for key, value in artist.items() if key != "album"}


async def similar_artists(media, artist_id: str, n: int) -> list[dict]:
    """Artists of the library that sound like `artist_id`, closest first.
    AudioMuse also names artists it has no id for on this server (a credit
    on someone else's song); those have no page to open and are left out."""
    key, media = _seed_server(media, artist_id)
    artist_id = server_ids.split(artist_id)[1]
    server = await server_for(media)
    body = await _request(
        "GET",
        "/api/similar_artists",
        params={"artist_id": artist_id, "n": min(n * 2, _MAX_ASK), "server": server["id"]},
    )
    ids: list[str] = []
    for row in body if isinstance(body, list) else []:
        other = str(row.get("artist_id") or "") if isinstance(row, dict) else ""
        if other and other != artist_id and other not in ids:
            ids.append(other)
    semaphore = asyncio.Semaphore(_HYDRATE_CONCURRENCY)

    async def one(other: str) -> dict | None:
        async with semaphore:
            return await _get_artist(media, other)

    artists = await asyncio.gather(*(one(other) for other in ids[: n + n // 2]))
    return with_prefixes(key, [artist for artist in artists if artist is not None][:n])


# Themes are what a song's lyrics are about, from the five axes AudioMuse
# files every analysed lyric under (setting, relationship, feeling, way of
# telling, weight). Each is one or two of those labels - Beacon's own
# choice of the combinations a person would pick from.
THEMES: dict[str, dict[str, str]] = {
    "onTheRoad": {"AXIS_1_SETTING": "TRANSIT"},
    "city": {"AXIS_1_SETTING": "URBAN"},
    "nature": {"AXIS_1_SETTING": "WILDERNESS"},
    "inLove": {"AXIS_2_SOCIAL_DYNAMIC": "ROMANTIC", "AXIS_3_EMOTIONAL_VALENCE": "RADIANT"},
    "heartbreak": {
        "AXIS_2_SOCIAL_DYNAMIC": "ROMANTIC",
        "AXIS_3_EMOTIONAL_VALENCE": "MELANCHOLIC",
    },
    "lookingBack": {"AXIS_4_NARRATIVE_TEMPORALITY": "RETROSPECTIVE"},
}

# The axis search ranks the same songs the same way every time, so a theme
# draws its mix from the best this many (or three times the songs wanted,
# for a long one): asked again, it sounds different.
_THEME_POOL = 150


async def _lyric_axes() -> dict[str, set[str]]:
    global _axes_cache
    now = time.monotonic()
    if _axes_cache is not None and now < _axes_cache.expires:
        return _axes_cache.value
    body = await _request("GET", "/api/lyrics/axes")
    axes: dict[str, set[str]] = {}
    raw = body.get("axes") if isinstance(body, dict) else None
    for name, axis in (raw or {}).items():
        labels = axis.get("labels") if isinstance(axis, dict) else None
        if isinstance(labels, dict):
            axes[str(name)] = set(labels)
    _axes_cache = _Cached(axes, now + _MOODS_TTL)
    return axes


async def themes() -> list[str]:
    """The themes this AudioMuse can answer: its lyrics analysis is on, and
    it knows every label the theme is made of."""
    axes = await _lyric_axes()
    return [
        theme
        for theme, targets in THEMES.items()
        if all(label in axes.get(axis, ()) for axis, label in targets.items())
    ]


async def theme_mix(media, theme: str, n: int, exclude: list[str]) -> list[dict]:
    targets = THEMES.get(theme)
    if targets is None:
        raise AudioMuseError("failed", f"unknown theme {theme!r}")
    server = await server_for(media)
    excluded = set(_own_ids("", exclude)[:_MAX_EXCLUDE])
    body = await _request(
        "POST",
        "/api/lyrics/search/axes",
        json={
            "targets": targets,
            "limit": min(max(_THEME_POOL, 3 * n) + len(excluded), _MAX_ASK),
            "server": server["id"],
        },
    )
    ids = _result_ids(body)
    random.shuffle(ids)
    return await _hydrate(media, ids, n, excluded)
