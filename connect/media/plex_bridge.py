"""media/plex_bridge.py — translates Subsonic-shaped /rest/*.view requests
into real Plex API calls, for a session whose SessionState.media is a
PlexClient (see routes/proxy.py's proxy_subsonic).

Covers artists/albums/tracks, search, cover art, and playback (direct
play — see PlexClient.get_stream_url() for why the universal transcode
endpoint is left alone), plus ratings and playlist CRUD:
  - Personal ratings (setRating.view) map onto Plex's own `PUT /:/rate`
    (0-10 internally, 2 units per star) — the one personal-marking
    mechanism the core Plex Media Server REST API exposes for music at
    all. There is no separate boolean favorite in this API surface (the
    heart-shaped "Love" seen in Plexamp/mobile is backed by Plex Pass
    cloud sync, a different API this bridge doesn't talk to), so
    star.view/unstar.view/getStarred2.view ride on the rating: a favorite
    is five stars, the value Plexamp's own "like" sets. The frontend knows
    the two are one value (services/capabilities.ts's
    favoritesAreTopRating) and moves them together.
  - Playlist CRUD is bridged (create/get/list/update/delete) via Plex's
    URI-addressed playlist API — needs the *server's* machine identifier
    (see _playlist_item_uri()), not yet confirmed against a live server.
  - scrobble.view (play tracking, drives the Stats page's playCount
    numbers) maps onto Plex's own `PUT /:/scrobble` — confirmed live
    (2026-08-19); services/capabilities.ts's playHistoryStats is true for
    Plex accordingly.
  - getGenres.view — not bridged, same as Jellyfin: Beacon's Genres page
    already derives everything from the full track scan (see search3()
    below, and stores/library.ts), which works regardless of backend.
    Revisit only if /library/sections/{id}/genre turns out to carry real
    per-genre counts cheaply — worth checking against a live library, not
    yet done.
  - getSimilarSongs2.view (Song/Artist Radio, and Autoplay's frontend-side
    top-up — see stores/playback.ts's maybeAutoplay()) maps onto Plex's own
    Sonic Analysis (`/library/metadata/{id}/nearest`) — see
    get_similar_songs2()'s own comment and PlexClient.get_similar_songs2()'s
    (media/plex.py) identical one for the full story: confirmed live
    (2026-08-20) that the endpoint is real, but Sonic Analysis itself is a
    Plex Pass-gated feature server-side (confirmed against Plex's own
    support docs), not something this bridge can work around — a
    non-Pass account gets a 403, translated here into an empty result
    rather than an error. services/capabilities.ts's songRadio is true for
    Plex accordingly, same as Jellyfin, even though it silently does
    nothing for a listener without Plex Pass.
  - Every music section is a Subsonic music folder (getMusicFolders.view),
    and the list handlers narrow by musicFolderId the way Navidrome does
    (see _scoped_sections()). Lookups by id need no section at all.

Field names below are this module's best understanding of Plex's
Metadata/MediaContainer JSON shape, not yet fully confirmed against a live
library — expect a few live-iteration fixes, same as Phase A's auth flow
needed (three rounds: wrong endpoint version, DNS, then TLS).
"""

import asyncio
import heapq
import logging
import random
from collections.abc import Awaitable, Callable
from datetime import UTC, datetime
from typing import Any

import httpx
from fastapi import Request
from fastapi.responses import JSONResponse, StreamingResponse

from core import client_cert, redirects

from . import bridge
from .base import (
    artwork_id,
    create_internet_radio_station,
    delete_internet_radio_station,
    get_internet_radio_stations,
    update_internet_radio_station,
)
from .bridge import PlaylistEditor, map_all, quote_id, set_field, set_playlist_songs
from .plex import PlexClient, track_artist

logger = logging.getLogger("connect.plex_bridge")

# Shared across every bridged request — same reasoning as
# jellyfin_bridge.py's own _client.
_client: httpx.AsyncClient | None = None


def _get_client() -> httpx.AsyncClient:
    global _client
    if _client is None:
        _client = httpx.AsyncClient(
            follow_redirects=True,
            event_hooks={"response": [redirects.check_async]},
            timeout=60,
            verify=client_cert.ssl_context(),
        )
    return _client


async def close() -> None:
    """Closes the shared client — called once from main.py's lifespan on
    app shutdown, alongside jellyfin_bridge.py's/routes/proxy.py's own."""
    global _client
    if _client is not None:
        await _client.aclose()
        _client = None


async def _px_request(
    method: str, media: PlexClient, path: str, params: dict | None = None
) -> dict:
    client = _get_client()
    url = f"{media.internal_url}{path}"
    response = await client.request(
        method,
        url,
        headers=media.auth_headers(),
        params={k: v for k, v in (params or {}).items() if v is not None},
    )
    response.raise_for_status()
    return response.json() if response.content else {}


async def _px_get(media: PlexClient, path: str, **params: str) -> dict:
    return await _px_request("GET", media, path, params=params)


async def _music_sections(media: PlexClient, refresh: bool = False) -> list[tuple[str, str]]:
    """This server's music libraries as (section key, title), the ones the
    signed-in user can see - a server can hold several, next to films and
    series. Cached on `media`, since the set of sections rarely changes
    mid-session; `refresh` reads it again."""
    if media.music_sections and not refresh:
        return media.music_sections
    data = await _px_get(media, "/library/sections")
    sections = [
        (str(section["key"]), str(section.get("title") or section["key"]))
        for section in data.get("MediaContainer", {}).get("Directory", [])
        if section.get("type") == "artist"
    ]
    if not sections:
        raise ValueError("No music library section found on this Plex server")
    media.music_sections = sections
    return sections


async def _scoped_sections(params, media: PlexClient) -> list[str]:
    """The section keys a request covers: every music section, or only
    those its musicFolderId values name. An id that is not one of them
    fails the whole request, as Navidrome does."""
    keys = [key for key, _title in await _music_sections(media)]
    wanted = bridge.folder_ids(params)
    if not wanted:
        return keys
    if not set(wanted) <= set(keys):
        # A library added since the list was cached is not an unknown one.
        keys = [key for key, _title in await _music_sections(media, refresh=True)]
    for folder_id in wanted:
        if folder_id not in keys:
            raise bridge.SubsonicError(70, f"Library {folder_id} not found or not accessible")
    return [key for key in keys if key in wanted]


async def _per_section(sections: list[str], fetch: Callable[[str], Awaitable[Any]]) -> list:
    """`fetch` for every section at once, the results in section order.
    The sections' items never overlap - a ratingKey names one item on the
    whole server - so a union needs no de-duplicating beyond the sections
    themselves, which _scoped_sections() already lists once each."""
    return list(await asyncio.gather(*(fetch(section) for section in sections)))


# ── Plex field mapping ───────────────────────────────────────────────────────
# Subsonic-shaped dicts built from a Plex Metadata item — mirrors
# jellyfin_bridge.py's own _map_song/_map_album/_map_artist, same idea, just
# against Plex's field names instead of Jellyfin's.


def _tags(item: dict, field: str) -> list[str]:
    """Plex's tag-like fields (Genre, Style, Mood, Country, Collection, ...)
    are each a list of {"tag": "..."} objects, not plain strings."""
    return [t["tag"] for t in (item.get(field) or []) if t.get("tag")]


def _map_user_rating(item: dict) -> int | None:
    """Plex's userRating is 0-10 (2 units/star); Subsonic's userRating is a
    plain 1-5 int, mappers.ts reads it straight off `raw.userRating`. None
    (omitted) rather than 0 when unset — mirrors every other optional field
    in this module."""
    rating = item.get("userRating")
    if not rating:
        return None
    return round(rating / 2)


# Five stars on Plex's 0-10 scale: what a favorite is here (see the module
# docstring).
_FAVORITE_RATING = 10


def _set_starred(target: dict, item: dict) -> None:
    """Subsonic marks a favorite with the date it was starred; Plex's
    lastRatedAt is the nearest thing, and its absence must not unmark it."""
    if item.get("userRating") == _FAVORITE_RATING:
        target["starred"] = _epoch_to_iso(item.get("lastRatedAt")) or _epoch_to_iso(0)


def _cover_art_id(item: dict, rating_key) -> str:
    """`rating_key` with the version Plex puts in its own artwork path, so
    that replacing the art produces a different cover art id rather than the
    same one pointing at a new picture — see media/base.py's artwork_id for
    why every cache in the path depends on that.

    Plex writes the path as `/library/metadata/<key>/thumb/<changed-at>`,
    and hands it out as `thumb` on the item itself and as `parentThumb` on
    its children. Only a path that actually belongs to `rating_key` is used:
    a track carries both its own (empty, tracks essentially never have art)
    and its album's, and it is the album's key this ends up pointing at."""
    key = str(rating_key)
    for attribute in ("thumb", "parentThumb"):
        path = item.get(attribute) or ""
        if f"/metadata/{key}/" not in path:
            continue
        version = path.rsplit("/", 1)[-1]
        if version.isdigit():
            return artwork_id(key, version)
    return key


def _map_song(item: dict) -> dict:
    media_list = item.get("Media") or []
    media0 = media_list[0] if media_list else {}
    song = {
        "id": str(item["ratingKey"]),
        "title": item.get("title", "Unknown"),
        "artist": track_artist(item),
        "album": item.get("parentTitle", ""),
        "duration": int((item.get("duration") or 0) / 1000),
        # Tracks rarely carry their own art — the album's usually does,
        # same fallback as PlexClient.get_track().
        "coverArt": _cover_art_id(item, item.get("parentRatingKey") or item["ratingKey"]),
        "playCount": item.get("viewCount", 0),
    }
    if item.get("index") is not None:
        song["track"] = item["index"]
    if item.get("parentIndex") is not None:
        song["discNumber"] = item["parentIndex"]
    year = item.get("parentYear") or item.get("year")
    if year is not None:
        song["year"] = year
    genres = _tags(item, "Genre")
    if genres:
        song["genre"] = genres[0]
    set_field(song, "genres", [{"name": genre} for genre in genres])
    if item.get("parentRatingKey"):
        song["albumId"] = str(item["parentRatingKey"])
    # Plex has no id for a track's own performer, only the album artist's: under
    # another name it would link "Various Artists".
    if item.get("grandparentRatingKey") and song["artist"] == item.get("grandparentTitle"):
        song["artistId"] = str(item["grandparentRatingKey"])
    if media0.get("container"):
        song["suffix"] = media0["container"]
    if media0.get("bitrate"):
        song["bitRate"] = media0["bitrate"]
    # Three song-table columns (see services/library/songColumns.ts) that
    # cost nothing here: Plex puts addedAt/lastViewedAt on the track itself
    # and the file's size in the Part it already sends with every list
    # entry. The rest of what _map_song_detail reads (path, the audio
    # stream's own figures) stays where it is - those are bytes per entry
    # for fields only the track-info sheet shows.
    parts = media0.get("Part") or []
    set_field(song, "size", (parts[0] if parts else {}).get("size"))
    set_field(song, "created", _epoch_to_iso(item.get("addedAt")))
    set_field(song, "played", _epoch_to_iso(item.get("lastViewedAt")))
    user_rating = _map_user_rating(item)
    if user_rating is not None:
        song["userRating"] = user_rating
    _set_starred(song, item)
    return song


def _epoch_to_iso(seconds) -> str | None:
    """Plex reports timestamps as Unix seconds; the Subsonic shape (and the
    frontend that reads it) expects ISO 8601."""
    if not seconds:
        return None
    return datetime.fromtimestamp(seconds, tz=UTC).isoformat()


def _musicbrainz_id(item: dict) -> str | None:
    """Plex carries external ids as `mbid://<id>` entries in the item's Guid
    list. Only the plain track mbid is taken; the same list also holds
    Discogs/Last.fm-shaped entries for other providers."""
    for guid in item.get("Guid") or []:
        value = guid.get("id") or ""
        if value.startswith("mbid://"):
            return value[len("mbid://") :]
    return None


def _map_song_detail(item: dict) -> dict:
    """Everything Plex holds about one track, on top of what the lists need.

    Built only by get_song(), for the same reason as the Jellyfin bridge's
    own _map_song_detail(): these fields cost real bytes per entry and only
    the track-info sheet reads them. Field names follow OpenSubsonic's Child
    schema so both bridges and a real Subsonic server answer in one shape."""
    song = _map_song(item)
    media_list = item.get("Media") or []
    media0 = media_list[0] if media_list else {}
    parts = media0.get("Part") or []
    part0 = parts[0] if parts else {}
    streams = part0.get("Stream") or []
    # streamType 2 is Plex's own marker for an audio stream.
    audio = next((stream for stream in streams if stream.get("streamType") == 2), {})

    # Size, added and last played are already on the list mapping above.
    set_field(song, "path", part0.get("file"))
    set_field(song, "bitDepth", audio.get("bitDepth"))
    set_field(song, "samplingRate", audio.get("samplingRate"))
    set_field(song, "channelCount", media0.get("audioChannels") or audio.get("channels"))
    set_field(song, "sortName", item.get("titleSort"))
    set_field(song, "musicBrainzId", _musicbrainz_id(item))
    set_field(song, "moods", _tags(item, "Mood"))
    # originalTitle is where Plex keeps a track's own artist when it differs
    # from the album's — a compilation's individual performers, say.
    set_field(song, "displayArtist", item.get("originalTitle") or item.get("grandparentTitle"))
    set_field(song, "displayAlbumArtist", item.get("grandparentTitle"))
    if item.get("grandparentRatingKey"):
        song["albumArtists"] = [
            {
                "id": str(item["grandparentRatingKey"]),
                "name": item.get("grandparentTitle", ""),
            }
        ]
    return song


def _map_album(item: dict) -> dict:
    album = {
        "id": str(item["ratingKey"]),
        "name": item.get("title", "Unknown"),
        "artist": item.get("parentTitle", "Unknown"),
        "coverArt": _cover_art_id(item, item["ratingKey"]),
        "songCount": item.get("leafCount") or 0,
        "duration": int((item.get("duration") or 0) / 1000),
    }
    # The key get_album_list2 sorts by, so the frontend's A-Z jump bar can
    # file the album where it actually sits (see indexLetterFor).
    set_field(album, "sortName", item.get("titleSort"))
    # When it entered the library, for the album list's "recently added"
    # order - the same field a song's `created` comes from.
    set_field(album, "created", _epoch_to_iso(item.get("addedAt")))
    if item.get("parentRatingKey"):
        album["artistId"] = str(item["parentRatingKey"])
    if item.get("year") is not None:
        album["year"] = item["year"]
    genres = _tags(item, "Genre")
    if genres:
        album["genre"] = genres[0]
    # OpenSubsonic's album extras, for the album page's header. Plex keeps
    # the record label as `studio`, the release type ("Album", "Single",
    # "EP") as a Format tag, and the MusicBrainz id among the item's Guids.
    set_field(album, "genres", [{"name": g} for g in genres])
    set_field(album, "recordLabels", [{"name": item["studio"]}] if item.get("studio") else [])
    set_field(album, "releaseTypes", [f.lower() for f in _tags(item, "Format")])
    set_field(album, "musicBrainzId", _mbid(item))
    user_rating = _map_user_rating(item)
    if user_rating is not None:
        album["userRating"] = user_rating
    _set_starred(album, item)
    return album


def _mbid(item: dict) -> str | None:
    """The MusicBrainz id among a Plex item's Guids ("mbid://<uuid>")."""
    for guid in item.get("Guid") or []:
        value = guid.get("id") or ""
        if value.startswith("mbid://"):
            return value.removeprefix("mbid://")
    return None


def _map_artist(item: dict) -> dict:
    artist = {
        "id": str(item["ratingKey"]),
        "name": item.get("title", "Unknown"),
        "coverArt": _cover_art_id(item, item["ratingKey"]),
        "albumCount": item.get("childCount") or 0,
    }
    user_rating = _map_user_rating(item)
    if user_rating is not None:
        artist["userRating"] = user_rating
    _set_starred(artist, item)
    return artist


def _map_all(mapper: Callable[[dict], dict], items: list[dict]) -> list[dict]:
    return map_all(mapper, items, id_field="ratingKey", log=logger, label="plex-bridge")


# ── JSON handlers ─────────────────────────────────────────────────────────────

_ALBUM_SORT_PARAMS: dict[str, str] = {
    "alphabeticalByName": "titleSort",
    "newest": "addedAt:desc",
    "random": "random",
    "recent": "lastViewedAt:desc",
    "frequent": "viewCount:desc",
}


def _sort_title(item: dict) -> str:
    return (item.get("titleSort") or item.get("title") or "").casefold()


# Puts lists from several sections back into the order a single section's
# list comes in, per Plex sort: (key, descending).
_MERGE_ORDER: dict[str, tuple[Callable[[dict], Any], bool]] = {
    "titleSort": (_sort_title, False),
    "addedAt:desc": (lambda item: item.get("addedAt") or 0, True),
    "lastViewedAt:desc": (lambda item: item.get("lastViewedAt") or 0, True),
    "viewCount:desc": (lambda item: item.get("viewCount") or 0, True),
}


def _merged(per_section: list[list[dict]], sort: str) -> list[dict]:
    """The sections' lists zipped together, each kept in Plex's own order.
    Not re-sorted: Plex's order is not quite the key's (it files some names
    by rules of its own), and a re-sort then moved the page boundaries from
    one page to the next - 146 albums of a live two-library server never
    turned up. Zipped, the first n of the result depend only on the first n
    of each section, so consecutive pages always join up."""
    key, descending = _MERGE_ORDER[sort]
    return list(heapq.merge(*per_section, key=key, reverse=descending))


async def get_music_folders(_params: dict, media: PlexClient) -> dict:
    # Read fresh: this is where a library added mid-session shows up.
    sections = await _music_sections(media, refresh=True)
    folders = [{"id": key, "name": title} for key, title in sections]
    return {"musicFolders": {"musicFolder": folders}}


async def get_album_list2(params: dict, media: PlexClient) -> dict:
    sections = await _scoped_sections(params, media)
    sort = _ALBUM_SORT_PARAMS.get(params.get("type", "alphabeticalByName"), "titleSort")
    offset = int(params.get("offset", "0"))
    size = int(params.get("size", "100"))

    async def fetch(section: str, start: int, count: int) -> list[dict]:
        data = await _px_get(
            media,
            f"/library/sections/{section}/all",
            type="9",
            sort=sort,
            **{"X-Plex-Container-Start": str(start), "X-Plex-Container-Size": str(count)},
        )
        return data.get("MediaContainer", {}).get("Metadata", [])

    if len(sections) == 1:
        items = await fetch(sections[0], offset, size)
    elif sort == "random":
        # A random list has no position to continue from, so the offset
        # means nothing here: a sample from each section, shuffled together.
        per_section = await _per_section(sections, lambda section: fetch(section, 0, size))
        items = [item for section_items in per_section for item in section_items]
        random.shuffle(items)
        items = items[:size]
    else:
        # Where the page starts in the merged order is only known once every
        # section has said what comes before it, so each one is asked for
        # everything up to the end of the page.
        per_section = await _per_section(
            sections,
            lambda section: bridge.listing_prefix(
                (id(media), section, sort),
                offset + size,
                lambda start, count: fetch(section, start, count),
            ),
        )
        items = _merged(per_section, sort)[offset : offset + size]
    return {"albumList2": {"album": _map_all(_map_album, items)}}


async def get_album(params: dict, media: PlexClient) -> dict:
    album_id = params["id"]
    item_data = await _px_get(media, f"/library/metadata/{quote_id(album_id)}")
    items = item_data.get("MediaContainer", {}).get("Metadata", [])
    if not items:
        raise ValueError(f"Album {album_id} not found")
    album = _map_album(items[0])
    children = await _px_get(media, f"/library/metadata/{quote_id(album_id)}/children")
    songs = children.get("MediaContainer", {}).get("Metadata", [])
    mapped_songs = _map_all(_map_song, songs)
    # Confirmed live (2026-08-17): /children's per-track Metadata entries
    # don't reliably carry parentRatingKey the way a flat library-wide
    # listing does — _map_song()'s own fallback then lands on the track's
    # *own* ratingKey, which has no thumb of its own (tracks essentially
    # never do), so covers silently went missing for exactly this call
    # path. The album id is already known here regardless of what the
    # response included, so just use it directly rather than trusting
    # _map_song()'s guess.
    #
    # The album's own *versioned* cover art id (see _cover_art_id), not the
    # bare key: the two name the same picture, so using the bare one here
    # made an album page fetch and cache it twice — once for the header,
    # once for every track row — and, worse, left the track rows on an id
    # that doesn't change when the cover is replaced, so they kept showing
    # the old picture for the whole cache lifetime (30 days, see routes/
    # coverart.py's _CACHE_TTL) while the header updated immediately.
    for song in mapped_songs:
        song["coverArt"] = album["coverArt"]
        song.setdefault("albumId", str(album_id))
    album["song"] = mapped_songs
    return {"album": album}


async def get_song(params: dict, media: PlexClient) -> dict:
    data = await _px_get(media, f"/library/metadata/{quote_id(params['id'])}")
    items = data.get("MediaContainer", {}).get("Metadata", [])
    if not items:
        raise ValueError(f"Song {params['id']} not found")
    # The detailed mapping — this is the single-track lookup the track-info
    # sheet comes through, see _map_song_detail().
    return {"song": _map_song_detail(items[0])}


# ── Library scan + who is asking ─────────────────────────────────────────────


async def get_user(params: dict, media: PlexClient) -> dict:
    """Subsonic's getUser.view, bridged for what Beacon asks it: whether
    this account may run a library scan (see capabilities.ts's
    libraryScan), and whether it may download, which taking music into
    Beacon's own library needs (core/take_in.py).

    Plex has no role to read here — a server is owned by exactly one
    account, and everyone else reaches it as a shared user. What separates
    them is what the server lets them call: /:/prefs is the server's own
    settings, which only its owner may read. Asking is the test. A shared
    user downloads only where the owner allowed it ("Allow Downloads" in
    the share), which the server's root reports to that user as
    allowSync; the owner always may."""
    try:
        await _px_get(media, "/:/prefs")
        is_admin = True
    except httpx.HTTPStatusError:
        # 403 for a shared user. Any other status ends up here too, which
        # errs towards "not an admin" and so towards hiding a scan button
        # rather than offering one that cannot work.
        is_admin = False
    may_download = is_admin
    if not is_admin:
        try:
            root = (await _px_get(media, "/")).get("MediaContainer") or {}
            may_download = root.get("allowSync") in (True, 1, "1", "true")
        except httpx.HTTPError:
            may_download = False
    return {
        "user": {
            "username": params.get("username", ""),
            "adminRole": is_admin,
            "downloadRole": may_download,
        }
    }


async def machine_identifier(media: PlexClient) -> str:
    """The server's own clientIdentifier, asked of the server itself rather
    than taken from the login request. It names the server the same way
    whichever connection a client was handed (LAN address, plex.direct,
    relay), which the URL does not - see media/__init__.py's
    resolve_account()."""
    data = await _px_get(media, "/identity")
    return str(data.get("MediaContainer", {}).get("machineIdentifier") or "")


# What Plex calls a running library scan in /activities (seen live
# 2026-08-27 — unlike Jellyfin there is no task list to consult, and the
# section itself carries no "refreshing" flag in this server version).
_SCAN_ACTIVITY_TYPE = "library.update.section"


async def start_scan(params: dict, media: PlexClient) -> dict:
    """Kicks off a scan of every music section, or of the ones `target`
    names (bridge.scan_targets()), which are the musicFolderIds. Owner-only, same as
    Jellyfin's (see that bridge's start_scan) — the button leading here is
    hidden for a shared user rather than failing when pressed.

    Scoped to the music sections rather than the whole server: everything
    else in a Plex library (films, series) is none of Beacon's business."""
    sections = [key for key, _title in await _music_sections(media)]
    targets = bridge.scan_targets(params)
    for target in targets:
        if target not in sections:
            raise bridge.SubsonicError(70, f"Library {target} not found")
    for section in targets or sections:
        await _px_request("GET", media, f"/library/sections/{quote_id(section)}/refresh")
    bridge.forget_listings()
    return {"scanStatus": {"scanning": True}}


async def get_scan_status(_params: dict, media: PlexClient) -> dict:
    """Whether a scan of a *music* section is still running, and how far
    along it is, read from Plex's own list of background activities.

    Matched on the section as well as the activity type: a server that also
    holds films and series reports their scans here too, and someone else's
    film scan is neither this scan running nor this scan finishing (each
    activity carries a Context.librarySectionID, verified live
    2026-08-27).

    No count of processed items — Plex reports a percentage per activity
    instead, passed through as `progress` so the UI has something to show;
    `count` is left out rather than filled with a wrong number."""
    sections = {key for key, _title in await _music_sections(media)}
    data = await _px_get(media, "/activities")
    activities = data.get("MediaContainer", {}).get("Activity", [])

    def is_music_scan(activity: dict) -> bool:
        # An activity without a section context is taken as ours rather
        # than missed.
        section = (activity.get("Context") or {}).get("librarySectionID")
        return activity.get("type") == _SCAN_ACTIVITY_TYPE and (
            section is None or str(section) in sections
        )

    scan = next((a for a in activities if is_music_scan(a)), None)
    if scan is None:
        bridge.forget_listings()
    status: dict = {"scanning": scan is not None}
    progress = (scan or {}).get("progress")
    # Plex uses -1 for an activity that cannot say how far along it is.
    if progress is not None and progress >= 0:
        status["progress"] = round(float(progress))
    return {"scanStatus": status}


# ── Lyrics ───────────────────────────────────────────────────────────────────


async def get_lyrics_by_song_id(params: dict, media: PlexClient) -> dict:
    """The lyrics belonging to this exact file. Plex attaches them to a
    track as a stream of its own (streamType 4), built from a .lrc file
    sitting next to the audio — verified against a live server
    (2026-08-27), including that lyrics embedded in the file's own tags are
    ignored entirely, unlike on Navidrome and Jellyfin.

    Fetching that stream returns the lines already parsed, in
    milliseconds, rather than the raw LRC text — Plex serves the file
    verbatim only to a caller that doesn't ask for JSON, and every call
    from here does (see media/plex.py's _headers()).

    Empty for a track with no such stream, which is the extension's own way
    of saying "nothing tagged here" — the frontend then falls back to
    connect's third-party providers (see stores/lyrics.ts). Also empty for
    a stream Plex still lists after its .lrc is gone: it keeps the entry
    until something makes it re-examine the track, and serves nothing for
    it in the meantime."""
    item_id = params.get("id", "")
    if not item_id:
        raise ValueError("getLyricsBySongId.view requires id")
    data = await _px_get(media, f"/library/metadata/{quote_id(item_id)}")
    stream_key = next(
        (
            stream["key"]
            for track in data.get("MediaContainer", {}).get("Metadata", [])
            for medium in track.get("Media", [])
            for part in medium.get("Part", [])
            for stream in part.get("Stream", [])
            if stream.get("streamType") == 4 and stream.get("key")
        ),
        None,
    )
    if not stream_key:
        return {"lyricsList": {}}

    stream = await _px_get(media, stream_key)
    lyrics = next(iter(stream.get("MediaContainer", {}).get("Lyrics", [])), None)
    if not lyrics:
        return {"lyricsList": {}}

    lines = []
    for line in lyrics.get("Line", []):
        # Plex splits a line into spans, its own unit for per-word timing,
        # which the Subsonic extension has no place for — joined back into
        # the single string per line that it does.
        value = "".join(span.get("text", "") for span in line.get("Span", []))
        start = line.get("startOffset")
        # Already milliseconds, so nothing to convert. Left out entirely
        # when absent rather than defaulted to 0, which would read as "this
        # line begins at the top of the track".
        lines.append({"start": start, "value": value} if start is not None else {"value": value})
    if not lines:
        return {"lyricsList": {}}

    return {
        "lyricsList": {
            # Plex records no language for a lyric stream, and the
            # extension's own placeholder for that is "xxx".
            "structuredLyrics": [
                {"lang": "xxx", "synced": bool(lyrics.get("timed")), "line": lines}
            ]
        }
    }


async def get_similar_songs2(params: dict, media: PlexClient) -> dict:
    """Song/Artist Radio + Autoplay's frontend-facing counterpart to
    PlexClient.get_similar_songs2() (media/plex.py) — same endpoint, same
    Plex-Pass caveat and unverified-response-shape note, see that method's
    own comment for the full explanation. Duplicated rather than shared
    because that one's synchronous (for connect's own internal Autoplay
    fallback, see routes/stream.py) and this one's async (this module's
    handlers all are, see _HANDLERS below) — same split as get_song() above
    vs. PlexClient.get_track().

    Unlike that one, a 403 here surfaces as `plexPassRequired: true` in the
    response rather than silently coming back empty — this is the path an
    actual listener's own request takes (a Song/Artist Radio click, or
    stores/playback.ts's maybeAutoplay() running for a client that's
    actually online), so there's someone to actually tell. PlexClient's own
    version has no equivalent because it's connect's own background
    fallback for when nobody's around to tell in the first place (see
    core/queue_advance.py's maybe_autoplay_topup())."""
    item_id = params.get("id", "")
    if not item_id:
        raise ValueError("getSimilarSongs2.view requires id")
    count = params.get("count", "50")
    try:
        data = await _px_get(
            media,
            f"/library/metadata/{quote_id(item_id)}/nearest",
            excludeFields="summary",
            limit=count,
            maxDistance="0.25",
        )
    except httpx.HTTPStatusError as e:
        if e.response.status_code == 403:
            logger.debug(f"[Plex] Sonic Analysis unavailable (no Plex Pass?) for {item_id}: {e}")
            return {"similarSongs2": {"song": [], "plexPassRequired": True}}
        raise
    songs = data.get("MediaContainer", {}).get("Metadata", [])
    return {"similarSongs2": {"song": _map_all(_map_song, songs)}}


async def get_artists(params: dict, media: PlexClient) -> dict:
    sections = await _scoped_sections(params, media)

    async def artists_and_albums(section: str) -> tuple[list[dict], list[dict]]:
        data = await _px_get(media, f"/library/sections/{section}/all", type="8", sort="titleSort")
        # childCount turned out unreliable on this server's artist Directory
        # items (see get_artist()'s identical fix, confirmed live 2026-08-17 —
        # every artist card showed "0 albums"). One extra bulk album listing
        # here (not one call per artist — that wouldn't be affordable across
        # an entire library's worth of artists) gives a real per-artist album
        # tally instead, at a fixed cost regardless of how many artists there
        # are.
        album_data = await _px_get(media, f"/library/sections/{section}/all", type="9")
        return (
            data.get("MediaContainer", {}).get("Metadata", []),
            album_data.get("MediaContainer", {}).get("Metadata", []),
        )

    per_section = await _per_section(sections, artists_and_albums)
    if len(per_section) == 1:
        items = per_section[0][0]
    else:
        items = _merged([artists for artists, _albums in per_section], "titleSort")
    album_counts: dict[str, int] = {}
    for album in (album for _artists, albums in per_section for album in albums):
        artist_id = str(album.get("parentRatingKey") or "")
        if artist_id:
            album_counts[artist_id] = album_counts.get(artist_id, 0) + 1
    # Plex has no native indexed-by-letter grouping either (same situation
    # as Jellyfin) — bucket client(python)-side.
    buckets: dict[str, list[dict]] = {}
    for item in items:
        artist = _map_artist(item)
        artist["albumCount"] = album_counts.get(artist["id"], 0)
        name = item.get("title") or ""
        letter = name[0].upper() if name else "#"
        buckets.setdefault(letter, []).append(artist)
    index = [{"name": letter, "artist": artists} for letter, artists in sorted(buckets.items())]
    return {"artists": {"index": index}}


async def get_artist(params: dict, media: PlexClient) -> dict:
    artist_id = params["id"]
    item_data = await _px_get(media, f"/library/metadata/{quote_id(artist_id)}")
    items = item_data.get("MediaContainer", {}).get("Metadata", [])
    if not items:
        raise ValueError(f"Artist {artist_id} not found")
    artist = _map_artist(items[0])
    children = await _px_get(media, f"/library/metadata/{quote_id(artist_id)}/children")
    albums = _map_all(_map_album, children.get("MediaContainer", {}).get("Metadata", []))
    # childCount (artist["albumCount"], from _map_artist above) and
    # leafCount (each album's songCount, from _map_album above) turned out
    # unreliable on this server's Directory items in practice — every
    # artist showed "0 albums · 0 tracks" on ArtistDetailView despite a
    # real library (confirmed live 2026-08-17). Neither is trusted here:
    # album count comes from the children list actually fetched above, and
    # each album's song count is a real per-parentRatingKey tally over
    # allLeaves (every track under this artist, in one call) — sidesteps
    # needing either summary field to be populated at all.
    artist["albumCount"] = len(albums)
    leaves_data = await _px_get(media, f"/library/metadata/{quote_id(artist_id)}/allLeaves")
    leaves = leaves_data.get("MediaContainer", {}).get("Metadata", [])
    track_counts: dict[str, int] = {}
    for leaf in leaves:
        album_id = str(leaf.get("parentRatingKey") or "")
        if album_id:
            track_counts[album_id] = track_counts.get(album_id, 0) + 1
    for album in albums:
        if album["id"] in track_counts:
            album["songCount"] = track_counts[album["id"]]
    artist["album"] = albums
    return {"artist": artist}


async def _walk_sections(
    sections: list[str],
    offset: int,
    count: int,
    page: Callable[[str, int, int], Awaitable[tuple[list[dict], Any]]],
) -> list[dict]:
    """Items [offset:offset+count] of the sections' lists laid end to end.
    `page(section, start, size)` answers (items, the section's total size);
    a section wholly before the offset is skipped by that size."""
    items: list[dict] = []
    for section in sections:
        if len(items) >= count:
            break
        page_items, total = await page(section, offset, count - len(items))
        items += page_items
        if page_items:
            offset = 0
            continue
        if total is None:
            # Without a reported size, the section's own list up to the
            # offset says it: this section ends before it.
            total = len((await page(section, 0, offset))[0]) if offset else 0
        offset = max(offset - int(total), 0)
    return items


async def search3(params: dict, media: PlexClient) -> dict:
    # An empty query means "match everything" here for free — unlike
    # Jellyfin, which needed a special case (see jellyfin_bridge.py's
    # search3() comment): Plex's /all endpoint already returns the whole
    # type when no `title` filter is given, which is exactly
    # stores/library.ts's fetchAllTracks() bulk-load trick.
    #
    # Uses the section-scoped /all + `title` filter rather than Plex's
    # /hubs/search — that endpoint groups results into type-keyed "Hub"
    # objects whose exact shape has never been checked against a live
    # server; /all already has a known, predictable Metadata-list shape
    # (used by every other handler here too), so reusing it avoids taking
    # on a second unverified response format.
    #
    # Across several sections, a search with a query merges every section's
    # matches by title, which needs each section's matches up to the end of
    # the page - cheap at the sizes a search box asks for. The empty query
    # is the bulk catalog load instead, paged through the whole library, so
    # it walks the sections one after the other rather than re-fetching
    # everything before each page: same items, each exactly once, in
    # section order.
    query = params.get("query", "")
    sections = await _scoped_sections(params, media)

    async def fetch_page(section: str, item_type: str, start: int, count: int, **extra: str):
        px_params = {
            "type": item_type,
            "X-Plex-Container-Size": str(count),
            "X-Plex-Container-Start": str(start),
            **extra,
        }
        if query:
            px_params["title"] = query
        data = await _px_get(media, f"/library/sections/{section}/all", **px_params)
        container = data.get("MediaContainer", {})
        return container.get("Metadata", []), container.get("totalSize")

    async def fetch(item_type: str, kind: str) -> list[dict]:
        count = int(params.get(f"{kind}Count", 25))
        offset = int(params.get(f"{kind}Offset", 0))
        if count <= 0:
            return []
        if len(sections) == 1:
            items, _total = await fetch_page(sections[0], item_type, offset, count)
            return items
        if query:
            pages = await _per_section(
                sections,
                lambda section: fetch_page(section, item_type, 0, offset + count, sort="titleSort"),
            )
            return _merged([items for items, _total in pages], "titleSort")[offset : offset + count]
        return await _walk_sections(
            sections,
            offset,
            count,
            lambda section, start, size: fetch_page(section, item_type, start, size),
        )

    songs = await fetch("10", "song")
    albums = await fetch("9", "album")
    artists = await fetch("8", "artist")
    logger.info(
        f"[plex-bridge] search3 query={query!r} -> {len(songs)} song(s), "
        f"{len(albums)} album(s), {len(artists)} artist(s)"
    )
    return {
        "searchResult3": {
            "song": _map_all(_map_song, songs),
            "album": _map_all(_map_album, albums),
            "artist": _map_all(_map_artist, artists),
        }
    }


# ── Ratings ───────────────────────────────────────────────────────────────────


async def _rate(media: PlexClient, item_id: str, plex_rating: int) -> None:
    await _px_request(
        "PUT",
        media,
        "/:/rate",
        params={
            "key": item_id,
            "identifier": "com.plexapp.plugins.library",
            "rating": str(plex_rating),
        },
    )


# 0 means "clear the rating" on both sides of this bridge, but Plex's own
# clear value is -1, not 0 (0 there means "explicitly rated zero stars", a
# distinct state Beacon's UI has no way to set anyway).
_CLEARED_RATING = -1


async def set_rating(params: dict, media: PlexClient) -> dict:
    item_id = params.get("id", "")
    if not item_id:
        raise ValueError("setRating.view requires id")
    rating = int(params.get("rating", "0"))
    if not 0 <= rating <= 5:
        raise ValueError("rating must be between 0 and 5")
    await _rate(media, item_id, rating * 2 if rating > 0 else _CLEARED_RATING)
    return {}


def _star_targets(params) -> list[str]:
    """star.view/unstar.view name songs as `id`, albums as `albumId` and
    artists as `artistId` - all one kind of key on Plex."""
    ids = [*params.getlist("id"), *params.getlist("albumId"), *params.getlist("artistId")]
    if not ids:
        raise ValueError("star.view/unstar.view requires id, albumId or artistId")
    return ids


async def star(params, media: PlexClient) -> dict:
    for item_id in _star_targets(params):
        await _rate(media, item_id, _FAVORITE_RATING)
    return {}


async def unstar(params, media: PlexClient) -> dict:
    """Clears the rating outright: a favorite *was* the five stars, and
    taking it back to four would be a rating nobody gave."""
    for item_id in _star_targets(params):
        await _rate(media, item_id, _CLEARED_RATING)
    return {}


async def get_starred2(params: dict, media: PlexClient) -> dict:
    sections = await _scoped_sections(params, media)

    async def section_favorites(section: str, item_type: str) -> list[dict]:
        data = await _px_get(
            media,
            f"/library/sections/{section}/all",
            type=item_type,
            userRating=str(_FAVORITE_RATING),
        )
        items = data.get("MediaContainer", {}).get("Metadata", [])
        # Checked again here: the filter has not been tried against a live
        # server, and one that ignored it would otherwise hand back the
        # whole library as favorites.
        return [item for item in items if item.get("userRating") == _FAVORITE_RATING]

    async def favorites(item_type: str) -> list[dict]:
        per_section = await _per_section(
            sections, lambda section: section_favorites(section, item_type)
        )
        return [item for items in per_section for item in items]

    return {
        "starred2": {
            "song": _map_all(_map_song, await favorites("10")),
            "album": _map_all(_map_album, await favorites("9")),
            "artist": _map_all(_map_artist, await favorites("8")),
        }
    }


# ── Play tracking ────────────────────────────────────────────────────────────


async def scrobble(params: dict, media: PlexClient) -> dict:
    track_id = params.get("id", "")
    if not track_id:
        raise ValueError("scrobble.view requires id")
    if params.get("submission", "false").lower() != "true":
        # submission=false: Subsonic's "now playing" notification. Unlike
        # Jellyfin (see jellyfin_bridge.py's scrobble() — its /:/rate
        # equivalent needs a preceding "now playing" call to seed session
        # state before a later "stopped" call registers), Plex's own
        # /:/scrobble is a standalone "mark as played" call with nothing to
        # seed first — there's no Plex-side equivalent action needed here.
        return {}
    # submission=true: fired once the scrobble threshold has been crossed
    # (checkScrobbleThreshold() in stores/playback/transport.ts, or
    # core/cast_plays.py for a cast).
    # /:/scrobble increments the track's viewCount and updates
    # lastViewedAt — the same mechanism Plex's own official clients use to
    # mark an item played. Confirmed live (2026-08-19).
    await _px_request(
        "PUT",
        media,
        "/:/scrobble",
        params={
            "key": track_id,
            "identifier": "com.plexapp.plugins.library",
        },
    )
    return {}


# ── Playlists ─────────────────────────────────────────────────────────────────


def _map_playlist(item: dict) -> dict:
    playlist = {
        "id": str(item["ratingKey"]),
        "name": item.get("title", "Unknown"),
        "songCount": item.get("leafCount") or 0,
        "duration": int((item.get("duration") or 0) / 1000),
        "coverArt": _cover_art_id(item, item["ratingKey"]),
        "public": False,
        # /playlists only ever lists the account's own. Not an owner name:
        # the one Beacon compares against can differ from Plex's, or be
        # missing altogether.
        "owned": True,
    }
    set_field(playlist, "changed", _epoch_to_iso(item.get("updatedAt") or item.get("addedAt")))
    # The OpenSubsonic fields Navidrome sends for its own smart playlists.
    # Plex works the songs out from the filter on every request, so they are
    # valid as of now; and the filter, not the user, decides what is in it.
    if item.get("smart"):
        playlist["readonly"] = True
        playlist["validUntil"] = datetime.now(UTC).isoformat()
    return playlist


async def get_playlists(_params: dict, media: PlexClient) -> dict:
    data = await _px_get(media, "/playlists", playlistType="audio")
    items = data.get("MediaContainer", {}).get("Metadata", [])
    return {"playlists": {"playlist": _map_all(_map_playlist, items)}}


async def get_playlist(params: dict, media: PlexClient) -> dict:
    playlist_id = params["id"]
    item_data = await _px_get(media, f"/playlists/{quote_id(playlist_id)}")
    items = item_data.get("MediaContainer", {}).get("Metadata", [])
    if not items:
        raise ValueError(f"Playlist {playlist_id} not found")
    playlist = _map_playlist(items[0])
    songs = await _px_get(media, f"/playlists/{quote_id(playlist_id)}/items")
    playlist["entry"] = _map_all(_map_song, songs.get("MediaContainer", {}).get("Metadata", []))
    return {"playlist": playlist}


def _playlist_item_uri(media: PlexClient, song_ids: list[str]) -> str:
    """Plex addresses playlist items via a `server://{machineIdentifier}/...`
    URI listing one or more metadata ids, not a plain id array like
    Jellyfin's `{"Ids": [...]}` body — needs the *server's* machine
    identifier (distinct from PlexClient's own client_identifier(), which
    identifies Beacon as an app), plumbed through from the server picker at
    login since nothing else on this call path knows it (see
    routes/devices.py's ConfigRequest.machine_identifier)."""
    if not media.machine_identifier:
        raise ValueError("Plex server identifier missing — try logging in again")
    ids = ",".join(str(i) for i in song_ids)
    return f"server://{media.machine_identifier}/com.plexapp.plugins.library/library/metadata/{ids}"


async def create_playlist(params, media: PlexClient) -> dict:
    song_ids = params.getlist("songId")
    # With a playlistId this is Subsonic's own "update" form of the call —
    # the playlist's songs become exactly this list, in this order (see
    # client.ts's setPlaylistSongs).
    playlist_id = params.get("playlistId")
    if playlist_id:
        await _set_playlist_songs(playlist_id, song_ids, media)
        return {}
    if not song_ids:
        # Unlike Jellyfin, Plex's playlist-creation endpoint has no
        # "empty playlist" form — it always needs a starting uri of at
        # least one item.
        raise ValueError("Plex requires at least one song to create a playlist")
    await _px_request(
        "POST",
        media,
        "/playlists",
        params={
            "type": "audio",
            "title": params.get("name", "New Playlist"),
            "smart": "0",
            "uri": _playlist_item_uri(media, song_ids),
        },
    )
    return {}


async def _playlist_entries(playlist_id: str, media: PlexClient) -> list[tuple[str, str]]:
    """(playlistItemID, song id) per entry, in playlist order — the same
    two-id shape jellyfin_bridge.py's own _playlist_entries returns, and for
    the same reason: only the per-entry id addresses one specific copy of a
    song that appears twice."""
    items = await _px_get(media, f"/playlists/{quote_id(playlist_id)}/items")
    entries = items.get("MediaContainer", {}).get("Metadata", [])
    return [
        (str(entry["playlistItemID"]), str(entry.get("ratingKey", "")))
        for entry in entries
        if entry.get("playlistItemID") is not None
    ]


async def _set_playlist_songs(playlist_id: str, song_ids: list[str], media: PlexClient) -> None:
    """See bridge.py's set_playlist_songs(). Plex has no bulk delete — one
    request per entry — and moves an entry by naming the entry it should
    follow, so a move to the front sends no `after` at all."""
    items_path = f"/playlists/{quote_id(playlist_id)}/items"

    async def remove(entry_ids: list[str]) -> None:
        for entry_id in entry_ids:
            await _px_request("DELETE", media, f"{items_path}/{quote_id(entry_id)}")

    async def add(ids: list[str]) -> None:
        await _add_to_playlist(playlist_id, ids, media)

    async def move(entry_id: str, _index: int, after: str | None) -> None:
        params = {} if after is None else {"after": after}
        await _px_request("PUT", media, f"{items_path}/{quote_id(entry_id)}/move", params=params)

    editor = PlaylistEditor(
        entries=lambda: _playlist_entries(playlist_id, media), remove=remove, add=add, move=move
    )
    await set_playlist_songs(editor, song_ids)


async def _add_to_playlist(playlist_id: str, song_ids: list[str], media: PlexClient) -> None:
    # Plex answers ok and adds nothing for a song the playlist already holds,
    # so this cannot produce a second copy — see
    # docs/investigations/media-servers/playlist-duplicate-not-addressable.md.
    await _px_request(
        "PUT",
        media,
        f"/playlists/{quote_id(playlist_id)}/items",
        params={"uri": _playlist_item_uri(media, song_ids)},
    )


async def _remove_from_playlist(playlist_id: str, indexes: list[int], media: PlexClient) -> None:
    # Same position -> id resolution problem as jellyfin_bridge.py's own
    # _remove_from_playlist: Subsonic addresses playlist entries by
    # position, Plex needs each entry's own playlistItemID, obtainable only
    # by listing the playlist first. Unlike Jellyfin, Plex has no
    # bulk-delete-by-ids call, so this is one DELETE per removed entry.
    items = await _px_get(media, f"/playlists/{quote_id(playlist_id)}/items")
    entries = items.get("MediaContainer", {}).get("Metadata", [])
    entry_ids = [
        entries[i]["playlistItemID"]
        for i in indexes
        if 0 <= i < len(entries) and entries[i].get("playlistItemID") is not None
    ]
    for entry_id in entry_ids:
        await _px_request(
            "DELETE",
            media,
            f"/playlists/{quote_id(playlist_id)}/items/{quote_id(str(entry_id))}",
        )


async def update_playlist(params, media: PlexClient) -> dict:
    async def rename(playlist_id: str, name: str) -> None:
        # Visibility (Subsonic's `public`) has no Plex equivalent and is
        # left alone, same as on Jellyfin.
        await _px_request(
            "PUT", media, f"/playlists/{quote_id(playlist_id)}", params={"title": name}
        )

    return await bridge.update_playlist(
        params,
        add=lambda playlist_id, ids: _add_to_playlist(playlist_id, ids, media),
        remove=lambda playlist_id, indexes: _remove_from_playlist(playlist_id, indexes, media),
        rename=rename,
    )


async def delete_playlist(params: dict, media: PlexClient) -> dict:
    await _px_request("DELETE", media, f"/playlists/{quote_id(params['id'])}")
    return {}


_HANDLERS: dict[str, Callable[[dict, PlexClient], Awaitable[dict]]] = {
    "getMusicFolders.view": get_music_folders,
    "getAlbumList2.view": get_album_list2,
    "getAlbum.view": get_album,
    "getSong.view": get_song,
    "getSimilarSongs2.view": get_similar_songs2,
    "getArtists.view": get_artists,
    "getArtist.view": get_artist,
    "search3.view": search3,
    "setRating.view": set_rating,
    "star.view": star,
    "unstar.view": unstar,
    "getStarred2.view": get_starred2,
    "scrobble.view": scrobble,
    "getPlaylists.view": get_playlists,
    "getPlaylist.view": get_playlist,
    "getLyricsBySongId.view": get_lyrics_by_song_id,
    "getUser.view": get_user,
    "startScan.view": start_scan,
    "getScanStatus.view": get_scan_status,
    "createPlaylist.view": create_playlist,
    "updatePlaylist.view": update_playlist,
    "deletePlaylist.view": delete_playlist,
    "getInternetRadioStations.view": get_internet_radio_stations,
    "createInternetRadioStation.view": create_internet_radio_station,
    "updateInternetRadioStation.view": update_internet_radio_station,
    "deleteInternetRadioStation.view": delete_internet_radio_station,
}


# ── Entry point ────────────────────────────────────────────────────────────


async def _cover_url(cover_id: str, _params: dict, media: PlexClient) -> str | None:
    return media.get_cover_art_url(cover_id, internal=True)


async def _stream_url(track_id: str, media: PlexClient) -> str:
    # to_thread: get_stream_url() needs a real network lookup for Plex
    # (see media/plex.py's docstring) — without this it would block
    # the whole event loop, not just this one request.
    return await asyncio.to_thread(media.get_stream_url, track_id)


_BRIDGE = bridge.Bridge(
    label="plex-bridge",
    unsupported="is not supported on Plex yet",
    handlers=_HANDLERS,
    log=logger,
    client=lambda: _get_client(),
    cover_url=_cover_url,
    stream_url=_stream_url,
)


async def call(endpoint: str, params: dict, media: PlexClient) -> dict:
    """See bridge.py's call()."""
    return await bridge.call(_BRIDGE, endpoint, params, media)


async def handle(
    path: str, request: Request, media: PlexClient
) -> JSONResponse | StreamingResponse:
    return await bridge.handle(_BRIDGE, path, request, media)
