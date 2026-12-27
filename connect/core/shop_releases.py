"""core/shop_releases.py - albums and singles as Deezer and the iTunes Store
list them, for songs MusicBrainz does not know: new ones above all.

They come in the shape MusicBrainz answers in, so that everything that reads
a release (mb_release, song_match, tag_match) reads these too. Their ids are
the shops' own ("deezer:<album>", "itunes:<store>:<album>"), which
tag_match.fields() keeps out of the tags.
"""

import asyncio
import logging
import re
import time
from collections import OrderedDict

from core import deezer, itunes, mb_release, song_names, song_sound

logger = logging.getLogger("connect.shop_releases")

_ID = re.compile(r"(deezer):()([0-9]{1,18})|(itunes):([a-z]{2}):([0-9]{1,18})")
# Of one search. Each costs Deezer two requests, of the fifty in five seconds
# it allows.
_MAX_ALBUMS = 6
# Of a whole album, each asked for by itself to learn everybody who made it.
# A sampler with more keeps the artists Deezer lists.
_MAX_TRACKS_ASKED = 40
# Both name them in the language of the country, folded by deezer.plain().
_VARIOUS = re.compile(
    r"various( artists)?|verschiedene interpret(en|innen| innen)|varios artistas"
    r"|artisti vari|(artistes|interpretes) divers|multi interpretes"
)
_DEEZER_TYPES = {"single": ["Single"], "ep": ["EP"], "compile": ["Album", "Compilation"]}
# The store has the kind of a release only in its name.
_ITUNES_TYPE = re.compile(r"\s+-\s+(Single|EP)$")

# Deezer's fifty requests in five seconds are spent by one long album.
_BUSY_PAUSES = (3.0, 6.0)

_KEPT_SECONDS = 10 * 60
_MAX_KEPT = 32
_MAX_COVERS = 500
_kept: OrderedDict[tuple, tuple[float, dict]] = OrderedDict()
# Of the albums a search found: a list shows all of their pictures at once.
_covers: OrderedDict[str, str] = OrderedDict()


class NotFound(Exception):
    """The shop has no such album (any more)."""


class Unavailable(Exception):
    """The shop did not answer."""


def shop_of(id: str) -> str:
    """ "deezer" or "itunes", '' for an id that is no shop's."""
    match = _ID.fullmatch(id)
    return (match.group(1) or match.group(4)) if match else ""


def _parts(id: str) -> tuple[str, int]:
    """(store, album), the store being '' at Deezer."""
    match = _ID.fullmatch(id)
    if not match:
        raise NotFound(id)
    return match.group(5) or "", int(match.group(3) or match.group(6))


def _is_various(artist: str) -> bool:
    return bool(_VARIOUS.fullmatch(deezer.plain(artist)))


def _credit(*names: str) -> list[dict]:
    if len(names) == 1 and _is_various(names[0]):
        about = {"id": mb_release.VARIOUS_ARTISTS, "name": "Various Artists"}
        return [{"name": about["name"], "artist": about, "joinphrase": ""}]
    listed = mb_release.once([name.strip() for name in names])
    joins = [", "] * (len(listed) - 2) + [" & "] * (len(listed) > 1) + [""]
    return [
        {"name": name, "artist": {"name": name}, "joinphrase": join}
        for name, join in zip(listed, joins, strict=False)
    ]


def _group(artist: str, *types: str) -> dict:
    more = ["Compilation"] if _is_various(artist) and "Compilation" not in types else []
    return {"primary-type": types[0], "secondary-types": [*types[1:], *more]}


def _genres(*names: str) -> list[dict]:
    """ "Techno/House" are two."""
    single = mb_release.once([part.strip() for name in names for part in name.split("/")])
    return [{"name": name, "count": 1} for name in single if name != "Music"]


def _remember_cover(id: str, url: str) -> str:
    if url:
        _covers[id] = url
        _covers.move_to_end(id)
        while len(_covers) > _MAX_COVERS:
            _covers.popitem(last=False)
    return url


# ── Deezer ──────────────────────────────────────────────────────────────────


async def _patiently(ask, id: int):
    for pause in (*_BUSY_PAUSES, None):
        try:
            return await ask(id)
        except deezer.DeezerError as e:
            if not e.busy or pause is None:
                raise
        await asyncio.sleep(pause)


def _makers(entry: dict) -> list[str]:
    """Everybody it is by. Only an album or a track asked for by itself lists
    more than one."""
    artist = (entry.get("artist") or {}).get("name") or ""
    if _is_various(artist):
        return [artist]
    more = [c.get("name") or "" for c in entry.get("contributors") or [] if c.get("role") == "Main"]
    return [artist, *more]


def _deezer_release(album: dict) -> dict:
    artist = (album.get("artist") or {}).get("name") or ""
    id = f"deezer:{album['id']}"
    cover = album.get("cover_xl") or ""
    kind = album.get("record_type") or ""
    types = _DEEZER_TYPES.get(kind, ["Album"])
    genres = [g.get("name") or "" for g in (album.get("genres") or {}).get("data") or []]
    return {
        "id": id,
        "title": (album.get("title") or "").strip(),
        "date": album.get("release_date") or "",
        "artist-credit": _credit(*_makers(album)),
        "release-group": _group(artist, *types),
        "track-count": album.get("nb_tracks") or 0,
        "label-info": [{"label": {"name": album.get("label") or ""}}],
        "barcode": album.get("upc") or "",
        "genres": _genres(*genres),
        # An album without a picture has an address without its hash.
        "cover": _remember_cover(id, "" if "/cover//" in cover else cover),
    }


def _deezer_track(entry: dict) -> dict:
    # Guests are in the title.
    return {
        "id": f"deezer:{entry['id']}",
        "title": (entry.get("title") or "").strip(),
        "position": entry.get("track_position") or 0,
        "disc": entry.get("disk_number") or 1,
        "length": (entry.get("duration") or 0) * 1000,
        "artist-credit": _credit(*_makers(entry)),
        "isrcs": mb_release.once([entry.get("isrc") or ""]),
    }


async def _search_deezer(title: str, artist: str, duration: float, _: str) -> list[dict]:
    if not (await deezer.status())["available"]:
        return []
    entries = await deezer.search_tracks(artist, title)
    hits = _wanted(
        [
            (e, e["title"], (e.get("artist") or {}).get("name") or "", e.get("duration") or 0)
            for e in entries
            if e.get("id") and e.get("title") and (e.get("album") or {}).get("id")
        ],
        title,
        artist,
        duration,
        lambda e: e["album"]["id"],
    )

    async def whole(entry: dict) -> dict:
        track, album = await asyncio.gather(
            deezer.get_track(entry["id"]), deezer.get_release(entry["album"]["id"])
        )
        return _recording(_deezer_track(track), _deezer_release(album))

    found = await asyncio.gather(*map(whole, hits), return_exceptions=True)
    known = [one for one in found if isinstance(one, dict)]
    failed = [one for one in found if isinstance(one, BaseException)]
    for error in failed:
        if not isinstance(error, deezer.DeezerError):
            raise error
    if failed and not known:
        raise failed[0]
    return known


async def _fetch_deezer(album_id: int, _: str, chosen: list[str], whole: bool) -> dict:
    album, entries = await asyncio.gather(
        _patiently(deezer.get_release, album_id),
        _patiently(deezer.get_release_tracks, album_id),
    )
    own = {f"deezer:{e['id']}": e for e in entries if e.get("id")}
    wanted = [id for id in own if whole or id in chosen]
    if len(wanted) <= _MAX_TRACKS_ASKED:
        # One after the other, not to burden Deezer more than somebody
        # browsing it would.
        for id in wanted:
            try:
                own[id] = await _patiently(deezer.get_track, own[id]["id"])
            except deezer.DeezerError as e:
                if not e.not_found:
                    raise  # else its other artists would be missing unnoticed
    return _with_tracks(_deezer_release(album), [_deezer_track(e) for e in own.values()])


# ── the iTunes Store ────────────────────────────────────────────────────────


def _itunes_release(album: dict, store: str) -> dict:
    name = (album.get("collectionName") or "").strip()
    kind = _ITUNES_TYPE.search(name)
    artist = album.get("artistName") or ""
    id = f"itunes:{store}:{album['collectionId']}"
    return {
        "id": id,
        "title": name[: kind.start()] if kind else name,
        "date": (album.get("releaseDate") or "")[:10],
        "artist-credit": _credit(artist),
        "release-group": _group(artist, kind.group(1) if kind else "Album"),
        "track-count": album.get("trackCount") or 0,
        "genres": _genres(album.get("primaryGenreName") or ""),
        "cover": _remember_cover(id, album.get("artworkUrl100") or ""),
    }


def _itunes_track(entry: dict, store: str) -> dict:
    return {
        "id": f"itunes:{store}:{entry['trackId']}",
        "title": entry["trackName"].strip(),
        "position": entry.get("trackNumber") or 0,
        "disc": entry.get("discNumber") or 1,
        "length": entry.get("trackTimeMillis") or 0,
        "artist-credit": _credit(entry.get("artistName") or ""),
        "isrcs": [],
    }


def _is_song(entry: dict) -> bool:
    return bool(
        entry.get("kind") == "song"
        and entry.get("trackId")
        and entry.get("trackName")
        and entry.get("collectionId")
    )


async def _search_itunes(title: str, artist: str, duration: float, country: str) -> list[dict]:
    if not itunes.available():
        return []
    entries, store = await itunes.search_songs(artist, title, country)
    hits = _wanted(
        [
            (
                e,
                e["trackName"],
                e.get("artistName") or "",
                (e.get("trackTimeMillis") or 0) / 1000,
            )
            for e in entries
            if _is_song(e)
        ],
        title,
        artist,
        duration,
        lambda e: e["collectionId"],
    )
    if not hits:
        return []
    # A song names neither the artist nor the date of its album.
    listed, store = await itunes.lookup([e["collectionId"] for e in hits], store)
    albums = {a["collectionId"]: a for a in listed if a.get("collectionId")}
    return [
        _recording(_itunes_track(e, store), _itunes_release(albums[e["collectionId"]], store))
        for e in hits
        if e["collectionId"] in albums
    ]


async def _fetch_itunes(album_id: int, store: str, _: list[str], __: bool) -> dict:
    results, store = await itunes.lookup([album_id], store, songs=True)
    album = next((r for r in results if r.get("wrapperType") == "collection"), None)
    if not album or not album.get("collectionId"):
        raise NotFound(f"itunes:{store}:{album_id}")
    tracks = [_itunes_track(e, store) for e in results if _is_song(e)]
    return _with_tracks(_itunes_release(album, store), tracks)


# ── both ────────────────────────────────────────────────────────────────────


def _wanted(hits: list[tuple], title: str, artist: str, duration: float, album_of) -> list[dict]:
    """The hits that are the song, one for each album. `hits` are (entry,
    title, artist, seconds), best first. A shop is full of other cuts and
    remixes, so those as long as the file are enough if there are any."""
    own = [
        (entry, abs(length - duration) if length and duration else 0)
        for entry, name, by, length in hits
        if song_names.same_song(title, name) and song_names.is_by(artist, by)
    ]
    own = [hit for hit in own if hit[1] <= song_sound.LENGTH_TOLERANCE] or own
    albums: dict = {}
    for entry, _ in sorted(own, key=lambda hit: hit[1]):
        albums.setdefault(album_of(entry), entry)
    # The shop's order says more than half a second does.
    return [entry for entry, _ in own if albums.get(album_of(entry)) is entry][:_MAX_ALBUMS]


def _recording(track: dict, release: dict) -> dict:
    """A track as MusicBrainz lists a recording: with the release it is on."""
    own = {"id": track["id"], "title": track["title"], "length": track["length"]}
    medium = {"position": track["disc"], "track-offset": track["position"] - 1, "track": [own]}
    return {
        **own,
        "artist-credit": track["artist-credit"],
        "releases": [release | {"media": [medium]}],
    }


def _with_tracks(release: dict, tracks: list[dict]) -> dict:
    if not tracks:
        raise NotFound(release["id"])
    discs: dict[int, list[dict]] = {}
    for track in tracks:
        shown = {k: v for k, v in track.items() if k not in ("disc", "isrcs")}
        discs.setdefault(track["disc"], []).append(shown | {"recording": {"isrcs": track["isrcs"]}})
    media = [
        {"position": disc, "tracks": sorted(listed, key=lambda t: t["position"])}
        for disc, listed in sorted(discs.items())
    ]
    return release | {"media": media}


_SEARCHES = {"deezer": _search_deezer, "itunes": _search_itunes}
SHOPS = tuple(_SEARCHES)
_FETCHES = {"deezer": _fetch_deezer, "itunes": _fetch_itunes}


async def search(title: str, artist: str, duration: float, country: str) -> list[dict]:
    """The song as recordings with their releases, from every shop that
    answers. Not without an artist: a title alone finds karaoke."""
    if not deezer.plain(title) or not deezer.plain(artist):
        return []

    async def ask(shop: str) -> list[dict]:
        try:
            return await _SEARCHES[shop](title, artist, duration, country)
        except (deezer.DeezerError, itunes.ItunesError) as e:
            logger.warning(f"[shop-releases] {shop} is left out: {e}")
            return []

    return [one for found in await asyncio.gather(*map(ask, _SEARCHES)) for one in found]


async def _albums_at_deezer(artist: str, title: str, _: str) -> list[dict]:
    if not (await deezer.status())["available"]:
        raise Unavailable("Deezer is away")
    found = await deezer.search_albums(artist, title)
    return [_deezer_release(album) for album in found if album.get("id")]


async def _albums_at_itunes(artist: str, title: str, country: str) -> list[dict]:
    if not itunes.available():
        raise Unavailable("the iTunes Store is away")
    found, store = await itunes.find_albums(artist, title, country)
    return [_itunes_release(album, store) for album in found if album.get("collectionId")]


async def search_albums(shop: str, artist: str, title: str, country: str) -> list[dict]:
    """What a shop finds for the words, without the tracks. Raises
    Unavailable."""
    ask = {"deezer": _albums_at_deezer, "itunes": _albums_at_itunes}[shop]
    try:
        return await ask(artist, title, country)
    except (deezer.DeezerError, itunes.ItunesError) as e:
        raise Unavailable(str(e)) from e


async def fetch(id: str, chosen: list[str] | None = None, whole: bool = False) -> dict:
    """The album with all its tracks. `chosen` are those somebody takes the
    tags of, `whole` says all of them."""
    store, album = _parts(id)
    key = (id, whole, *sorted(set(chosen or [])))
    at, release = _kept.get(key, (0.0, None))
    if release and time.monotonic() - at < _KEPT_SECONDS:
        return release
    try:
        release = await _FETCHES[shop_of(id)](album, store, chosen or [], whole)
    except deezer.DeezerError as e:
        raise (NotFound if e.not_found else Unavailable)(str(e)) from e
    except itunes.ItunesError as e:
        raise Unavailable(str(e)) from e
    _kept[key] = (time.monotonic(), release)
    _kept.move_to_end(key)
    while len(_kept) > _MAX_KEPT:
        _kept.popitem(last=False)
    return release


async def cover_url(id: str) -> str:
    """Where the shop has its picture, '' when it has none."""
    return _covers.get(id) or (await fetch(id))["cover"]
