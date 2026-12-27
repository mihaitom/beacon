"""core/listenbrainz.py — ListenBrainz track lists and personalized
recommendations, for the playlist builder and Home's recommendation shelf.

Three kinds of query live here, all read-only and none of them
needing more than a plain public ListenBrainz username:

1. **Track lists** — sitewide top recordings, one artist's most-listened
   recordings, and a person's own top recordings. Turning the returned names
   into songs this library owns happens in the renderer — see
   services/library/trackMatcher.ts, which neither knows nor cares which
   service a name came from.

2. **Collaborative-filtering recommendations** — the listener's own
   ListenBrainz history, fed through ListenBrainz's recommendation model.
   The endpoint returns only
   recording MBIDs, so a second call resolves them into something worth
   showing (title, artist, release, cover art) via /1/metadata/recording.

3. **Playlists** — public ones by name or link, and those ListenBrainz made
   for a listener or the listener made themselves.

No API key and no token are needed for any: the stats, popularity and
CF endpoints are public, and a username is passed as a plain parameter the
same way. A ListenBrainz *user token*
would be a different thing entirely — it is a write credential (it can
submit and delete listens), which is why it is deliberately not part of
this module.

ListenBrainz asks clients for at most one request per second and a real
User-Agent (lyrics.shared.USER_AGENT). _throttle() enforces the first; the
recommendation path is two calls, so the second waits its turn.
"""

import asyncio
import logging
import random
import re
import time
from collections import OrderedDict
from urllib.parse import quote

import httpx

from core.recommendations import MusicBrainzUnavailable, find_mbid
from lyrics.shared import USER_AGENT

logger = logging.getLogger("connect.listenbrainz")

_BASE_URL = "https://api.listenbrainz.org"
_TIMEOUT = 15.0
# LB Radio generates its list on the fly (Troi), which routinely takes
# 10-15s and can run longer — measured live 2026-09-20. The stats and
# metadata endpoints answer instantly, so only the LB Radio calls get this.
_RADIO_TIMEOUT = 45.0

# A playlist search took 18 to 21 s, measured 2026-12-27.
_SEARCH_TIMEOUT = 60.0
# Shorter searches ListenBrainz refuses.
_MIN_SEARCH = 3
_PLAYLISTS_FOUND = 50
_USER_PLAYLISTS = 100
# As in core/deezer.py: a playlist is matched against the library whole, and
# this only stops a gigantic one.
_MAX_PLAYLIST_TRACKS = 500
_PLAYLIST_LINK = re.compile(
    r"https?://(?:www\.)?listenbrainz\.org/playlist/([0-9a-f-]{36})(?![0-9a-f-])", re.IGNORECASE
)
_JSPF = "https://musicbrainz.org/doc/jspf"

# A page ceiling, not the builder's own limit: stops a hand-crafted request
# from asking for a page the API would reject.
_MAX_LIMIT = 1000

# How many recordings a sitewide chart may contribute per artist. Measured
# live (2026-09-20): the sitewide top 50 was 39 tracks by one act, because
# the chart is what the whole userbase is mass-listening to right now, not a
# balanced selection. A cap is the only thing that makes it usable as a
# playlist source; a larger pool is fetched and capped down to `limit`.
_MAX_PER_ARTIST = 2

# ListenBrainz's documented client etiquette: never more than one call per
# second. The recommendation path (CF, then the metadata resolve) is two,
# so the second is held back rather than fired immediately behind the first.
_MIN_INTERVAL = 1.1
_throttle_lock = asyncio.Lock()
_last_call = 0.0

_client = httpx.AsyncClient(timeout=_TIMEOUT, headers={"User-Agent": USER_AGENT})


class ListenbrainzError(Exception):
    """A failure the caller can report on. `not_found` separates "no such
    user or artist" (worth showing the listener) from an upstream problem
    they can do nothing about, as core/deezer.py splits them too."""

    def __init__(self, message: str, not_found: bool = False) -> None:
        super().__init__(message)
        self.not_found = not_found


def _clamp(limit: int) -> int:
    return max(1, min(int(limit), _MAX_LIMIT))


def _cover_art_url(caa_id: object, caa_release_mbid: object) -> str:
    """The Cover Art Archive image for a release, or '' when ListenBrainz
    has no cover on file for it. The two fields together are what CAA keys
    on — the release MBID in the path, the image id in the filename."""
    if not caa_id or not caa_release_mbid:
        return ""
    return f"https://coverartarchive.org/release/{caa_release_mbid}/{caa_id}-250.jpg"


def _track(
    title: str,
    artist: str,
    mbid: str = "",
    album: str = "",
    cover_art_url: str = "",
    duration: int = 0,
) -> dict:
    """One normalized result. The playlist builder only ever reads
    title/artist/mbid (the same shape core/deezer.py returns); the display
    fields are what Home's recommendation shelf needs and are simply empty
    where a query has no way to know them."""
    return {
        "title": title,
        "artist": artist,
        "mbid": mbid,
        "album": album,
        "coverArtUrl": cover_art_url,
        "duration": duration,
    }


async def _throttle() -> None:
    global _last_call
    async with _throttle_lock:
        wait = _MIN_INTERVAL - (time.monotonic() - _last_call)
        if wait > 0:
            await asyncio.sleep(wait)
        _last_call = time.monotonic()


async def _request(method: str, path: str, *, timeout: float = _TIMEOUT, **kwargs) -> object:
    try:
        try:
            await _throttle()
            resp = await _client.request(method, f"{_BASE_URL}{path}", timeout=timeout, **kwargs)
        except httpx.ConnectError:
            # Its gateway drops some connections before the handshake is
            # done: 3 of 14 on 2026-12-27. Nothing was sent, so once more.
            await _throttle()
            resp = await _client.request(method, f"{_BASE_URL}{path}", timeout=timeout, **kwargs)
    except httpx.HTTPError as e:
        # repr: timeouts and dropped connections have no text of their own.
        logger.warning(f"[listenbrainz] {path} failed: {e!r}")
        raise ListenbrainzError("ListenBrainz did not answer") from e

    # 204 is a normal answer, not a failure: a user with no statistics yet,
    # or a profile the recommendation model has nothing for.
    if resp.status_code == 204:
        return None
    if resp.status_code == 404:
        logger.info(f"[listenbrainz] {path} -> 404")
        raise ListenbrainzError("ListenBrainz has no such user or artist", not_found=True)
    if resp.status_code == 401:
        # ListenBrainz keeps moving endpoints behind a login token to fend
        # off scrapers (the documented /1/explore/lb-radio and, measured
        # live 2026-09-20, /1/popularity/top-recordings-for-artist). Beacon
        # deliberately holds no token, so this is named for what it is
        # rather than shown as a generic unreachable.
        logger.warning(f"[listenbrainz] {path} -> 401 (endpoint now needs a token)")
        raise ListenbrainzError("ListenBrainz now requires a login for that request")
    if resp.status_code >= 400:
        logger.warning(f"[listenbrainz] {path} -> HTTP {resp.status_code}")
        raise ListenbrainzError(f"ListenBrainz returned HTTP {resp.status_code}")

    try:
        return resp.json()
    except ValueError as e:  # non-JSON body
        logger.warning(f"[listenbrainz] {path} returned an unparseable body: {e}")
        raise ListenbrainzError("ListenBrainz returned an unreadable response") from e


def _recordings_from_stats(data: object, max_per_artist: int | None = None) -> list[dict]:
    """The `recordings` array of a /1/stats/... response. Entries carry
    `track_name`, `artist_name`, and `recording_mbid` where known (the MBID
    is explicitly optional in the API), plus `release_name`.

    The same recording routinely appears more than once in the response —
    measured live at 16 of 50 sitewide entries — so duplicates are dropped
    here rather than left for the matcher to look up twice. `max_per_artist`
    caps how many entries one artist may contribute, which is what keeps a
    chart from being one act's album; None leaves it uncapped (a listener's
    own history is allowed to be one artist)."""
    if not isinstance(data, dict):
        return []
    recordings = (data.get("payload") or {}).get("recordings")
    if not isinstance(recordings, list):
        return []
    tracks: list[dict] = []
    seen: set[str] = set()
    per_artist: dict[str, int] = {}
    for entry in recordings:
        if not isinstance(entry, dict):
            continue
        title = (entry.get("track_name") or "").strip()
        artist = (entry.get("artist_name") or "").strip()
        if not title or not artist:
            continue
        mbid = entry.get("recording_mbid") or ""
        key = mbid or f"{title.lower()}\x00{artist.lower()}"
        if key in seen:
            continue
        if max_per_artist is not None and per_artist.get(artist, 0) >= max_per_artist:
            continue
        seen.add(key)
        per_artist[artist] = per_artist.get(artist, 0) + 1
        tracks.append(
            _track(
                title,
                artist,
                mbid=mbid,
                album=(entry.get("release_name") or "").strip(),
            )
        )
    return tracks


async def get_sitewide_top_recordings(period: str, limit: int) -> list[dict]:
    """A larger pool than `limit` is fetched because the per-artist cap
    (_MAX_PER_ARTIST) drops most of what a fandom-dominated chart returns:
    the sitewide list is what the whole userbase is mass-listening to right
    now, and a comeback week can be one act's whole album."""
    wanted = _clamp(limit)
    data = await _request(
        "GET",
        "/1/stats/sitewide/recordings",
        params={"range": period, "count": _clamp(wanted * 10)},
    )
    return _recordings_from_stats(data, max_per_artist=_MAX_PER_ARTIST)[:wanted]


async def get_sitewide_top_artists(limit: int) -> list[str]:
    """The most listened artists of all time: a week's or a month's are led
    by whichever fandom is busiest."""
    data = await _request(
        "GET",
        "/1/stats/sitewide/artists",
        params={"range": "all_time", "count": _clamp(limit)},
    )
    payload = data.get("payload") if isinstance(data, dict) else None
    entries = (payload or {}).get("artists") or []
    names = (e.get("artist_name") for e in entries if isinstance(e, dict))
    return [name for name in names if name]


def to_listen(entry: object) -> dict | None:
    """One listen as the API and the export archive both write it. The API
    dates it in whole seconds, the export as a float (1795962808.0)."""
    if not isinstance(entry, dict):
        return None
    listened_at = entry.get("listened_at")
    if isinstance(listened_at, bool) or not isinstance(listened_at, int | float):
        return None
    metadata = entry.get("track_metadata")
    if not isinstance(metadata, dict) or not metadata.get("track_name"):
        return None
    return {
        "ts": int(listened_at),
        "title": str(metadata["track_name"]).strip(),
        "artist": str(metadata.get("artist_name") or "").strip(),
        "album": str(metadata.get("release_name") or "").strip(),
    }


async def get_listens(username: str, since: int, until: int, on_page) -> list[dict]:
    """Every listen of a public profile between two UTC timestamps, newest
    first page first. `on_page` hears the running count. _request()'s throttle
    paces the pages."""
    listens: list[dict] = []
    max_ts = until
    while True:
        data = await _request(
            "GET",
            f"/1/user/{quote(username, safe='')}/listens",
            params={"max_ts": max_ts, "count": _MAX_LIMIT},
        )
        payload = data.get("payload") if isinstance(data, dict) else None
        raw = payload.get("listens") if isinstance(payload, dict) else None
        page = [listen for listen in map(to_listen, raw or []) if listen is not None]
        if not page:
            return listens
        listens += [listen for listen in page if listen["ts"] >= since]
        on_page(len(listens))
        oldest = min(listen["ts"] for listen in page)
        # max_ts is exclusive, so an oldest that did not move means a page of
        # listens all at one moment, and asking again would never end.
        if oldest <= since or oldest >= max_ts:
            return listens
        max_ts = oldest


async def get_user_top_recordings(username: str, period: str, limit: int) -> list[dict]:
    """A slightly larger pool than `limit` so dropping the API's duplicate
    entries still leaves `limit` tracks. No per-artist cap: this is the
    listener's own history, and if they really played one artist most, that
    is the honest answer."""
    wanted = _clamp(limit)
    data = await _request(
        "GET",
        f"/1/stats/user/{username}/recordings",
        params={"range": period, "count": _clamp(wanted * 2)},
    )
    if data is None:
        # A 204 here means ListenBrainz has not computed this account's
        # statistics yet — routine for a freshly created account, and worth
        # saying rather than showing as "returned nothing".
        raise ListenbrainzError("ListenBrainz has not computed statistics for that account yet")
    return _recordings_from_stats(data)[:wanted]


async def get_tag_recordings(tag: str, limit: int) -> list[dict]:
    """Recordings the community tagged with `tag`, via ListenBrainz's own LB
    Radio (Troi). The sitewide chart takes no genre filter and is
    fandom-dominated, so this is the genre equivalent.

    LB Radio's own /1/lb-radio/tags endpoint is public; the documented
    /1/explore/lb-radio wrapper around it now demands a token ("bad actors
    and AI scrapers"), which Beacon deliberately does not hold. pop_begin and
    pop_end are required, and the full 0-100 range is what a genre playlist
    wants; mode "easy" leans familiar rather than adventurous, which suits
    filling a playlist from a genre rather than a discovery dig. The result
    is recording MBIDs, resolved through the same metadata call the
    recommendations use."""
    wanted = _clamp(limit)
    # MusicBrainz tags are lower-case, and LB Radio matches them literally:
    # measured live, "Rock" returns nothing where "rock" returns a full
    # list. The builder's suggestions are capitalised, so the case has to go.
    tag = tag.strip().lower()
    data = await _request(
        "GET",
        "/1/lb-radio/tags",
        params={
            "tag": tag,
            "mode": "easy",
            "pop_begin": 0,
            "pop_end": 100,
            "count": wanted,
        },
        timeout=_RADIO_TIMEOUT,
    )
    if not isinstance(data, list):
        return []
    mbids: list[str] = []
    seen: set[str] = set()
    for entry in data:
        mbid = entry.get("recording_mbid") if isinstance(entry, dict) else None
        if mbid and mbid not in seen:
            seen.add(mbid)
            mbids.append(mbid)
    return await resolve_recordings(mbids)


async def get_artist_top_recordings(artist: str, limit: int) -> list[dict]:
    """One artist's most-listened recordings, by *name*. The name is resolved
    through the same MusicBrainz lookup core/recommendations.py already uses
    for artist pages; a name that resolves to nothing is reported as
    not-found rather than searched for as an empty string.

    The obvious endpoint, /1/popularity/top-recordings-for-artist, wanted a
    token on 2026-09-20 and answered with a page that verifies a browser on
    2026-12-21, so this uses LB Radio's /1/lb-radio/artist instead. That
    draws `count` recordings at random (two requests for 20 had none in
    common), so the most listened tenth is asked for whole and sorted here.
    An artist with too few recordings for that is asked for whole."""
    wanted = _clamp(limit)
    mbid = await _artist_mbid(artist)
    entries = await _radio(mbid, begin=_TOP_TENTH, count=_WHOLE, each=_WHOLE)
    if len(entries) < wanted:
        entries = await _radio(mbid, begin=0, count=_WHOLE, each=_WHOLE)
    entries.sort(key=lambda entry: entry.get("total_listen_count") or 0, reverse=True)
    return await resolve_recordings(_recording_mbids(entries)[:wanted])


# Where LB Radio's popularity range starts, in percent of an artist's
# recordings: the most listened tenth, and for a mix the fifth, so it is not
# made of B-sides.
_TOP_TENTH = 90
_TOP_FIFTH = 80
# More than the tenth of any artist: Radiohead's are 217.
_WHOLE = 5000
# How many acts besides the artist a radio draws on.
_RADIO_ARTISTS = 15


async def get_artist_radio(artist: str, limit: int) -> list[dict]:
    """A mix of the artist and acts like it, drawn anew on every call as
    Deezer's is."""
    wanted = _clamp(limit)
    entries = await _radio(
        await _artist_mbid(artist),
        begin=_TOP_FIFTH,
        count=wanted * 2,
        each=max(5, wanted // 5),
        similar=_RADIO_ARTISTS,
    )
    mbids = _recording_mbids(entries)
    # They come artist by artist.
    return await resolve_recordings(random.sample(mbids, min(wanted, len(mbids))))


async def _artist_mbid(artist: str) -> str:
    try:
        mbid = await find_mbid(artist)
    except MusicBrainzUnavailable as e:
        raise ListenbrainzError("MusicBrainz did not answer") from e
    if not mbid:
        raise ListenbrainzError(f"No ListenBrainz artist matches {artist!r}", not_found=True)
    return mbid


async def _radio(mbid: str, *, begin: int, count: int, each: int, similar: int = 0) -> list[dict]:
    """LB Radio's recordings of an artist and up to `similar` like it, `each`
    of every one at most, drawn at random from the most listened ones."""
    data = await _request(
        "GET",
        f"/1/lb-radio/artist/{mbid}",
        params={
            "mode": "easy",
            "pop_begin": begin,
            "pop_end": 100,
            "count": count,
            "max_similar_artists": similar,
            "max_recordings_per_artist": each,
        },
        timeout=_RADIO_TIMEOUT,
    )
    if not isinstance(data, dict):
        return []
    return [
        entry
        for recordings in data.values()
        if isinstance(recordings, list)
        for entry in recordings
        if isinstance(entry, dict)
    ]


def _recording_mbids(entries: list[dict]) -> list[str]:
    """Each once, in the order given."""
    return list(dict.fromkeys(e["recording_mbid"] for e in entries if e.get("recording_mbid")))


async def get_recommendation_mbids(username: str, limit: int) -> list[str]:
    """The listener's collaborative-filtering recommendation MBIDs, in the
    model's own order. The payload carries scores too, but the order already
    reflects them and the raw score is not comparable across listeners."""
    data = await _request(
        "GET",
        f"/1/cf/recommendation/user/{username}/recording",
        params={"count": _clamp(limit)},
    )
    if not isinstance(data, dict):
        return []
    mbids = (data.get("payload") or {}).get("mbids")
    if not isinstance(mbids, list):
        return []
    result = []
    seen: set[str] = set()
    for entry in mbids:
        mbid = entry.get("recording_mbid") if isinstance(entry, dict) else None
        if mbid and mbid not in seen:
            seen.add(mbid)
            result.append(mbid)
    return result


async def resolve_recordings(mbids: list[str]) -> list[dict]:
    """Recording MBIDs -> displayable tracks, in the order given. One
    batched metadata call, not one per MBID. MBIDs ListenBrainz cannot
    resolve are dropped rather than returned as nameless rows — a
    recommendation with no title is nothing to show."""
    if not mbids:
        return []
    data = await _request(
        "POST",
        "/1/metadata/recording/",
        json={"recording_mbids": mbids, "inc": "artist release"},
    )
    if not isinstance(data, dict):
        return []

    tracks = []
    for mbid in mbids:
        entry = data.get(mbid)
        if not isinstance(entry, dict):
            continue
        recording = entry.get("recording") or {}
        artist = (entry.get("artist") or {}).get("name") or ""
        release = entry.get("release") or {}
        title = (recording.get("name") or "").strip()
        if not title or not artist:
            continue
        length = recording.get("length")
        tracks.append(
            _track(
                title,
                artist.strip(),
                mbid=mbid,
                album=(release.get("name") or "").strip(),
                cover_art_url=_cover_art_url(
                    release.get("caa_id"), release.get("caa_release_mbid")
                ),
                duration=round(length / 1000) if isinstance(length, (int, float)) else 0,
            )
        )
    return tracks


async def get_recommendations(username: str, limit: int) -> list[dict]:
    """Personalized recommendations as displayable tracks: the CF feed, then
    one metadata call to resolve its MBIDs."""
    mbids = await get_recommendation_mbids(username, limit)
    return await resolve_recordings(mbids)


def _dict(value: object) -> dict:
    return value if isinstance(value, dict) else {}


def _playlist(entry: object) -> dict | None:
    """What the builder's picker shows of a playlist. A list of playlists
    comes without their tracks, so there is no count to show."""
    playlist = _dict(_dict(entry).get("playlist"))
    mbid = str(playlist.get("identifier") or "").rstrip("/").rsplit("/", 1)[-1]
    title = (playlist.get("title") or "").strip()
    if not mbid or not title:
        return None
    extension = _dict(_dict(playlist.get("extension")).get(f"{_JSPF}#playlist"))
    return {
        "id": mbid,
        "title": title,
        "owner": playlist.get("creator") or "",
        "changed": extension.get("last_modified_at") or playlist.get("date") or "",
    }


def _playlists(data: object) -> list[dict]:
    entries = _dict(data).get("playlists") or []
    return [playlist for playlist in map(_playlist, entries) if playlist]


async def _fetch_playlist(mbid: str) -> dict:
    try:
        return _dict(await _request("GET", f"/1/playlist/{quote(mbid, safe='')}"))
    except ListenbrainzError as e:
        if e.not_found:
            raise ListenbrainzError("ListenBrainz has no such playlist", not_found=True) from e
        raise


async def search_playlists(query: str) -> list[dict]:
    """Public playlists by name, or the one behind a pasted link."""
    query = query.strip()
    link = _PLAYLIST_LINK.match(query)
    if link:
        playlist = _playlist(await _fetch_playlist(link[1]))
        return [playlist] if playlist else []
    if len(query) < _MIN_SEARCH:
        return []
    return _playlists(
        await _request(
            "GET",
            "/1/playlist/search",
            params={"query": query, "count": _PLAYLISTS_FOUND},
            timeout=_SEARCH_TIMEOUT,
        )
    )


async def get_user_playlists(username: str) -> list[dict]:
    """What ListenBrainz made for a listener (Weekly Jams, Weekly Exploration,
    the year in review), then their own public playlists."""
    path = f"/1/user/{quote(username, safe='')}/playlists"
    params = {"count": _USER_PLAYLISTS}
    made_for = await _request("GET", f"{path}/createdfor", params=params)
    own = await _request("GET", path, params=params)
    return _playlists(made_for) + _playlists(own)


# The picker asks for a playlist's covers, and the builder for the same
# playlist's tracks once it is picked.
_PLAYLIST_TTL = 600.0
_MAX_PLAYLISTS_KEPT = 200
_playlists_kept: OrderedDict[str, tuple[float, list[dict]]] = OrderedDict()

# A tile of four, and as many names as fit a line.
_SUMMARY_COVERS = 4
_SUMMARY_ARTISTS = 5


async def get_playlist_summary(mbid: str) -> dict:
    """What tells one playlist from the next of the same name: how many tracks,
    whose, and the first covers. Only the tracks themselves say, so this reads
    the whole playlist."""
    tracks = await get_playlist_tracks(mbid)
    covers = dict.fromkeys(t["coverArtUrl"] for t in tracks if t["coverArtUrl"])
    return {
        "trackCount": len(tracks),
        "coverArtUrls": list(covers)[:_SUMMARY_COVERS],
        "artists": list(dict.fromkeys(t["artist"] for t in tracks))[:_SUMMARY_ARTISTS],
    }


async def get_playlist_tracks(mbid: str) -> list[dict]:
    """A playlist's tracks, in its order. Remembered for _PLAYLIST_TTL."""
    until, tracks = _playlists_kept.get(mbid, (0.0, []))
    if time.monotonic() < until:
        return tracks
    tracks = await _fetch_playlist_tracks(mbid)
    _playlists_kept[mbid] = (time.monotonic() + _PLAYLIST_TTL, tracks)
    _playlists_kept.move_to_end(mbid)
    while len(_playlists_kept) > _MAX_PLAYLISTS_KEPT:
        _playlists_kept.popitem(last=False)
    return tracks


async def _fetch_playlist_tracks(mbid: str) -> list[dict]:
    entries = _dict((await _fetch_playlist(mbid)).get("playlist")).get("track") or []
    tracks = []
    for entry in entries[:_MAX_PLAYLIST_TRACKS]:
        entry = _dict(entry)
        title = (entry.get("title") or "").strip()
        artist = (entry.get("creator") or "").strip()
        if not title or not artist:
            continue
        # A list, though JSPF's other writers use a plain string.
        identifier = entry.get("identifier") or ""
        if isinstance(identifier, list):
            identifier = identifier[0] if identifier else ""
        extension = _dict(_dict(entry.get("extension")).get(f"{_JSPF}#track"))
        cover = _dict(extension.get("additional_metadata"))
        duration = entry.get("duration")
        tracks.append(
            _track(
                title,
                artist,
                mbid=str(identifier).rstrip("/").rsplit("/", 1)[-1],
                album=(entry.get("album") or "").strip(),
                cover_art_url=_cover_art_url(cover.get("caa_id"), cover.get("caa_release_mbid")),
                duration=round(duration / 1000) if isinstance(duration, int | float) else 0,
            )
        )
    return tracks


# Home asks for these on every visit, and while the app starts once more for
# each library that arrives. Uncached, every ask is two calls queueing behind
# all the others at _MIN_INTERVAL: six at once took 8-13 s each (measured
# 2026-12-09). The model behind them is recomputed on ListenBrainz's side in
# batches, not per listen, so an answer stays good for hours.
_RECOMMENDED_TTL = 6 * 3600.0
_recommended: dict[tuple[str, int], tuple[float, list[dict]]] = {}
_recommended_inflight: dict[tuple[str, int], asyncio.Task[list[dict]]] = {}


async def get_recommended_artists(username: str, limit: int) -> list[dict]:
    """The artists behind the listener's recommended recordings, cached for
    _RECOMMENDED_TTL; concurrent asks for the same list share one lookup. A
    failure is not cached."""
    key = (username, limit)
    cached = _recommended.get(key)
    if cached and time.monotonic() - cached[0] < _RECOMMENDED_TTL:
        return cached[1]
    task = _recommended_inflight.get(key)
    if task is None:
        task = asyncio.ensure_future(_fetch_recommended_artists(username, limit))
        _recommended_inflight[key] = task
        task.add_done_callback(lambda _: _recommended_inflight.pop(key, None))
    # Shielded: one caller giving up must not cancel the lookup others wait on.
    artists = await asyncio.shield(task)
    _recommended[key] = (time.monotonic(), artists)
    return artists


async def _fetch_recommended_artists(username: str, limit: int) -> list[dict]:
    """The artists behind the listener's recommended recordings, most
    recommended first.

    The CF feed is recordings, and Home's shelf shows artists, so each
    recording's credited artist is counted and the artists are ranked by how
    many recommended recordings they account for — an act with several
    tracks in the feed is a stronger signal than one with a single track.
    The metadata response credits the artist both by name and, where known,
    by MBID; the MBID is preferred as the identity so a name spelled two
    ways does not become two entries, falling back to the lowercased name
    when ListenBrainz has no MBID for it.

    A wider recording pool than `limit` is pulled, since one artist can
    account for many of the top recordings and the shelf wants `limit`
    *distinct* artists out of it."""
    pool = _clamp(limit * 5)
    mbids = await get_recommendation_mbids(username, pool)
    if not mbids:
        return []
    data = await _request(
        "POST",
        "/1/metadata/recording/",
        json={"recording_mbids": mbids, "inc": "artist"},
    )
    if not isinstance(data, dict):
        return []

    counts: dict[str, dict] = {}
    for mbid in mbids:
        entry = data.get(mbid)
        if not isinstance(entry, dict):
            continue
        artist = entry.get("artist") or {}
        # ListenBrainz credits a collaboration as one string ("David Guetta &
        # Bebe Rexha", "Post Malone feat. Morgan Wallen") *and* lists the
        # artists actually on it. The individuals are what everything
        # downstream wants - each has its own photo, its own MusicBrainz
        # page, and matches a library artist by the name it is filed under -
        # where the combined string has none of that. So they are counted,
        # not the string; a recording with no artist list falls back to it.
        credited = artist.get("artists")
        credits = credited if isinstance(credited, list) and credited else [artist]
        for credit in credits:
            if not isinstance(credit, dict):
                continue
            name = (credit.get("name") or "").strip()
            if not name:
                continue
            artist_mbid = credit.get("artist_mbid") or ""
            key = artist_mbid or name.lower()
            item = counts.setdefault(key, {"name": name, "mbid": artist_mbid, "score": 0})
            item["score"] += 1

    ranked = sorted(counts.values(), key=lambda artist: artist["score"], reverse=True)
    return ranked[: max(1, int(limit))]
