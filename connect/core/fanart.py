"""core/fanart.py — artist banners and backgrounds from Fanart.tv.

Fanart.tv is keyed on MusicBrainz artist ids, which Beacon already resolves
by name (core/recommendations.py's resolve_mbid()), so a lookup is that
search plus one request. A collaboration credit ("Cardi B & Bruno Mars") has
no MusicBrainz artist of its own, so it falls back to its first performer -
who is who the track gets dressed with. Its images fill the gap the Deezer
artist photo leaves: a wide banner and a background, up to ten candidates
of each (see top_urls() for which), 4K backgrounds first where an
artist has them.

Two keys, as Fanart.tv's terms require of a publicly available program: a
project ("client") key that identifies Beacon, set once for the project (see
_PROJECT_KEY), and a personal API key each installation enters for itself
(core/api_keys.py's "fanart" entry). Both are sent together, and the project
key is never something a user is asked for. Without the personal key every
lookup is a quiet None.

Both caches are on disk under CONNECT_DATA_DIR, unlike the rest of the app's
artwork caches: Fanart.tv is a third party on the far side of the internet,
so an in-memory cache lost on every restart means re-asking it (and
MusicBrainz) for the same artists again. The metadata (which images an
artist has, keyed by MBID) is a small JSON file; the image bytes are files
in a folder of their own, stored as WebP (see image()). The list is asked for again after _REFRESH; an image
is deleted only once no cached artist lists it any more, and an artist is
dropped once unused for _UNUSED - bar the _KEEP_RECENT latest, so an
occasional user still has something to show - so neither grows without
bound. Only the
shown image is fetched before the page gets its answer; the other
backgrounds and the banners follow slowly in the background
(_prefetch_images()), for the cycle button and the list pages' headers.

A failure here is never surfaced to the caller. This only ever enriches an
artist page that works without it, so "no art" and "Fanart.tv is down" both
come back as None rather than an error nobody could act on.
"""

import asyncio
import hashlib
import io
import json
import logging
import os
import random
import time
from collections.abc import Callable, Iterable

import httpx
from PIL import Image

from core import api_keys
from core.paths import cache_dir
from core.recommendations import cached_mbids, first_artist, names_by_mbid, resolve_mbid
from lyrics.shared import USER_AGENT

logger = logging.getLogger("connect.fanart")

_BASE_URL = "https://webservice.fanart.tv/v3/music/{mbid}"
_TIMEOUT = 15.0
_client = httpx.AsyncClient(timeout=_TIMEOUT, headers={"User-Agent": USER_AGENT})

# Beacon's own Fanart.tv project ("client") key, sent as `client_key`
# alongside the installation's personal `api_key` - Fanart.tv's terms require
# a publicly available program to identify itself this way. Public by
# design, not a secret: it names the app, not a person, and every Fanart.tv
# client ships it (there is no way to send it from the app and keep it
# hidden). It does work on its own, so if it ever gets abused, rotate it in
# Fanart.tv's dashboard and update this constant.
_PROJECT_KEY = "eb67b9a1286ff6d2f5598f3b2c63889c"

_CACHE_PATH = os.path.join(cache_dir(), "fanart.json")
_IMAGE_DIR = os.path.join(cache_dir(), "fanart")

# Which images an artist has barely changes, and a miss (an artist Fanart.tv
# does not have) is worth remembering too - unlike a MusicBrainz name miss,
# this is the directory's own answer, not a hiccup. A failed *request* is
# not cached at all, so it is retried on the next visit. After a month the
# list is asked for again, to pick up new uploads; images still on it keep
# their bytes, since a Fanart.tv image URL never changes content.
_REFRESH = 30 * 86400.0

# An artist not opened for this long is dropped from the cache, and its
# images with it - the only thing that bounds the image folder by age.
_UNUSED = 30 * 86400.0

# ...except the most recently opened artists with images, kept however
# old: pruning runs on the first lookup after a break, so someone who opens
# the app once a month would otherwise lose every other artist at that
# moment and find the list pages' headers with next to nothing to show. At
# up to ten backgrounds each, about 1 MB apiece as 4K WebP, this stays a few
# hundred MB at worst.
_KEEP_RECENT = 30

# How stale an entry's "used" stamp may get before it is written to disk:
# precise enough for a month-long _UNUSED, without a file write on every
# page open.
_USED_RESOLUTION = 86400.0

# How many of an artist's images to keep per kind, and how they are chosen.
# Fanart.tv's `likes` are few (most images have under ten) and accumulate
# with age, so ranking by likes alone would never surface a newer upload.
# Most slots go to the most liked, the rest to the newest of what is left -
# a nudge towards fresh images, not a replacement of the community's pick.
_KEEP_BY_LIKES = 7
_KEEP_NEWEST = 3
_KEEP = _KEEP_BY_LIKES + _KEEP_NEWEST

# Bumped whenever _pick() chooses differently, so metadata cached by an
# older version is asked for again right away rather than after _REFRESH.
_CACHE_VERSION = 3

# The candidates beyond the one shown are downloaded one at a time with this
# pause between them: they are only needed once someone cycles or a list
# page shows them, and Fanart.tv's CDN does not need a burst of ten images
# of up to 4 MB each.
_PREFETCH_GAP = 2.0

# The in-memory half, filled from disk on a miss and written through on a
# fetch: it saves the file read on every artist page open within a session.
# {mbid: entry}, the same {fetched, used, version, art} records as on disk;
# wall-clock, since they are written to disk.
_cache: dict[str, dict] = {}


# Images stored here for somebody else than the cached artists.
_kept_for_others: list[Callable[[], Iterable[str]]] = []


def also_keep(urls: Callable[[], Iterable[str]]) -> None:
    """Keeps _save_cache() from deleting the images `urls` names by then."""
    _kept_for_others.append(urls)


def _load_cache() -> dict:
    try:
        with open(_CACHE_PATH, encoding="utf-8") as f:
            data = json.load(f)
    except FileNotFoundError:
        return {}
    except Exception as e:
        logger.warning(f"[fanart] Could not read the metadata cache: {e}")
        return {}
    if not isinstance(data, dict):
        return {}
    for entry in data.values():
        # Entries written before the fetched/used split carried only an
        # expiry; they count as fetched, and last used, a _REFRESH earlier.
        if isinstance(entry, dict) and "fetched" not in entry:
            entry["fetched"] = entry["used"] = entry.get("expires", 0) - _REFRESH
    return data


def _urls(art: dict | None) -> set[str]:
    return {url for urls in (art or {}).values() for url in urls or []}


def _has_images(entry: dict) -> bool:
    art = entry.get("art") or {}
    return bool(art.get("background") or art.get("banner"))


def _save_cache(cache: dict) -> None:
    """Writes the whole cache back, dropping the artists unused for _UNUSED
    (all but the _KEEP_RECENT latest with images) and every stored
    image no remaining artist lists - the only pruning either cache gets,
    and what keeps both bounded."""
    now = time.time()
    entries = {k: v for k, v in cache.items() if isinstance(v, dict)}
    with_images = sorted(
        (k for k, v in entries.items() if _has_images(v)),
        key=lambda k: entries[k].get("used", 0),
        reverse=True,
    )
    kept = set(with_images[:_KEEP_RECENT])
    live = {k: v for k, v in entries.items() if k in kept or now - v.get("used", 0) < _UNUSED}
    try:
        os.makedirs(os.path.dirname(_CACHE_PATH), exist_ok=True)
        with open(_CACHE_PATH, "w", encoding="utf-8") as f:
            json.dump(live, f)
    except Exception as e:
        logger.error(f"[fanart] Could not write the metadata cache: {e}")
        return
    listed = {url for v in live.values() for url in _urls(v["art"])}
    listed.update(url for urls in _kept_for_others for url in urls())
    wanted = {os.path.basename(_image_path(url)) for url in listed}
    try:
        for name in os.listdir(_IMAGE_DIR):
            # A scaled copy ("<hash>.w1280") goes with its image.
            if name.split(".")[0] not in wanted:
                os.unlink(os.path.join(_IMAGE_DIR, name))
    except FileNotFoundError:
        pass
    except Exception as e:
        logger.warning(f"[fanart] Could not prune the image cache: {e}")


def _is_fresh(entry: dict, now: float) -> bool:
    return entry.get("version") == _CACHE_VERSION and now - entry.get("fetched", 0) < _REFRESH


def _mark_used(mbid: str, entry: dict, now: float) -> None:
    """Moves the artist's "used" stamp forward, so _save_cache() keeps it and
    its images. Written at _USED_RESOLUTION, not on every call."""
    if now - entry.get("used", 0) < _USED_RESOLUTION:
        return
    entry["used"] = now
    cache = _load_cache()
    cache[mbid] = entry
    _save_cache(cache)


def _number(value: object) -> int:
    """Fanart.tv sends `likes` and `id` as strings ("15"); compared as
    strings, "9" outranks "15"."""
    try:
        return int(value)
    except (TypeError, ValueError):
        return 0


def top_urls(entries: object) -> list[str]:
    """The images worth keeping from one Fanart.tv array, best first: the
    most liked, then the newest of the rest (see _KEEP_BY_LIKES). Fanart.tv's
    own ordering is neither, and an entry without a url is nothing to show.
    `id` grows with every upload, so it stands in for the upload date the
    API does not send."""
    if not isinstance(entries, list):
        return []
    usable = [e for e in entries if isinstance(e, dict) and e.get("url")]
    usable.sort(key=lambda e: (_number(e.get("likes")), _number(e.get("id"))), reverse=True)
    liked = usable[:_KEEP_BY_LIKES]
    rest = sorted(usable[_KEEP_BY_LIKES:], key=lambda e: _number(e.get("id")), reverse=True)
    return [e["url"] for e in liked + rest[:_KEEP_NEWEST]]


def _backgrounds(data: dict) -> list[str]:
    """The 4K backgrounds (`artist4kbackground`, 3840x2160) ahead of the
    regular 1920x1080 ones, which only fill the slots the 4K ones leave -
    few artists have ten 4K images yet, and many have none."""
    uhd = top_urls(data.get("artist4kbackground"))
    regular = top_urls(data.get("artistbackground"))
    return (uhd + regular)[:_KEEP]


def _pick(data: dict) -> dict | None:
    """The candidate images the artist page can use, each from whichever of
    its Fanart.tv names is present - a banner is `artistbanner` on most
    mirrors and `musicbanner` on some, and a logo is `hdmusiclogo` where a
    high-resolution one exists. Lists of URLs, best first; _choose() makes
    the actual pick."""
    banner = top_urls(data.get("artistbanner") or data.get("musicbanner"))
    background = _backgrounds(data)
    logo = top_urls(data.get("hdmusiclogo") or data.get("musiclogo"))
    if not (banner or background or logo):
        return None
    return {"banner": banner, "background": background, "logo": logo}


def _first(urls: list[str]) -> str | None:
    """The image to show: a random one of those already on disk, so a
    returning artist varies without waiting on a download, else the best
    one - the only download the page then waits for."""
    if not urls:
        return None
    cached = [url for url in urls if is_image_cached(url)]
    return random.choice(cached) if cached else urls[0]


def _choose(art: dict | None) -> dict | None:
    """One image of each kind - what actually gets shown - plus the full
    background and banner candidate lists, so a client can offer another one
    without asking Fanart.tv again. Kept out of the cache on purpose: caching the
    choice would freeze one image for the whole _REFRESH."""
    if not art:
        return None
    backgrounds = art.get("background") or []
    banners = art.get("banner") or []
    return {
        "banner": _first(banners),
        "banners": list(banners),
        "background": _first(backgrounds),
        "backgrounds": list(backgrounds),
        "logo": _first(art.get("logo") or []),
    }


# The image downloads under way, by artist: opening the same artist
# again mid-way does not start a second run, and holding the task here keeps
# it from being garbage-collected before it finishes.
_prefetching: dict[str, asyncio.Task] = {}


async def _prefetch_images(mbid: str, urls: list[str]) -> None:
    """Downloads the candidates not on disk yet, so the cycle button and
    the list pages' headers (stored_images()) find them there. Best-effort:
    a failed one is simply fetched on demand later."""
    try:
        for url in urls:
            if is_image_cached(url):
                continue
            await image(url)
            await asyncio.sleep(_PREFETCH_GAP)
    finally:
        _prefetching.pop(mbid, None)


def _answer(mbid: str, art: dict | None) -> dict | None:
    """_choose(), plus the background download of the other candidates:
    the banners first, being small and what the list pages' headers show,
    then the backgrounds. The shown background is left to the image route,
    which the page requests right away - fetching it here too would download
    it twice. The chosen banner goes last for the same reason, since the
    Home page asks for that one; by then it is usually on disk and skipped."""
    chosen = _choose(art)
    if chosen and mbid not in _prefetching:
        banners = (art or {}).get("banner") or []
        rest = [url for url in banners if url != chosen["banner"]]
        rest += [url for url in chosen["backgrounds"] if url != chosen["background"]]
        if chosen["banner"]:
            rest.append(chosen["banner"])
        if rest:
            _prefetching[mbid] = asyncio.create_task(_prefetch_images(mbid, rest))
    return chosen


async def request_all(mbid: str) -> dict | None:
    """Everything Fanart.tv lists for the artist, None for nothing. Raises
    httpx.HTTPError or ValueError if it could not be asked."""
    personal = api_keys.get("fanart")
    # The personal key is the API key when there is one (Fanart.tv's own
    # documented arrangement, and what gets the fresher cache); without
    # one the project key is, and it needs no client_key.
    params = {"api_key": personal or _PROJECT_KEY}
    if personal and _PROJECT_KEY:
        params["client_key"] = _PROJECT_KEY
    r = await _client.get(_BASE_URL.format(mbid=mbid), params=params)
    if r.status_code == 404:
        return None
    r.raise_for_status()
    return r.json()


async def _request(mbid: str) -> dict | None:
    """request_all(), down to the images Beacon dresses an artist with."""
    data = await request_all(mbid)
    return _pick(data) if data else None


async def look_up(name: str) -> dict | None:
    """{banner, background, logo} as lists of URLs, for an artist who is not
    to count as one of this installation's: nothing is cached."""
    mbid = await resolve_mbid(name)
    try:
        return await _request(mbid) if mbid else None
    except (httpx.HTTPError, ValueError) as e:
        logger.warning(f"[fanart] Lookup failed for {name!r} ({mbid}): {e}")
        return None


async def get_artist_art(name: str, mbid: str = "") -> dict | None:
    """{banner, background, backgrounds, logo} for an artist, or None when
    there is nothing to show (no MBID, no art) or Fanart.tv could not be
    reached. Cache-first, memory then disk.

    A personal key is not required: Beacon's own project key fetches the
    images on its own, just with Fanart.tv's slower project-level cache. An
    installation's personal key (core/api_keys.py's "fanart" entry) is sent
    instead when one is set, which identifies the listener and gets fresher
    artwork - and keeps the requests off the shared project key's rate
    limit.

    `mbid` is the artist's own, from a library where several have the name:
    asked by the name, all of them would get the best known one's images."""
    mbid = mbid or await resolve_mbid(name)
    if not mbid:
        # A collaboration credit ("Cardi B & Bruno Mars") has no MusicBrainz
        # artist of its own, so nothing resolves and the track would go
        # undressed. The first performer named is who it gets dressed with;
        # the whole name is tried first, so a band called "Simon & Garfunkel"
        # stays itself.
        main = first_artist(name)
        if main:
            mbid = await resolve_mbid(main)
    if not mbid:
        return None

    now = time.time()
    entry = _cache.get(mbid)
    if entry is None:
        cache = _load_cache()
        entry = cache.get(mbid) if isinstance(cache.get(mbid), dict) else None
        if entry is not None:
            _cache[mbid] = entry
    if entry is not None and _is_fresh(entry, now):
        _mark_used(mbid, entry, now)
        return _answer(mbid, entry.get("art"))

    try:
        result = await _request(mbid)
    except (httpx.HTTPError, ValueError) as e:
        logger.warning(f"[fanart] Lookup failed for {name!r} ({mbid}): {e}")
        # A stale list still names images that are on disk; it is asked for
        # again on the next visit.
        if entry is None:
            return None
        _mark_used(mbid, entry, now)
        return _answer(mbid, entry.get("art"))

    # Images the new list still names keep their bytes; the ones it dropped
    # are pruned by _save_cache().
    entry = {"fetched": now, "used": now, "version": _CACHE_VERSION, "art": result}
    _cache[mbid] = entry
    cache = _load_cache()
    cache[mbid] = entry
    _save_cache(cache)
    return _answer(mbid, result)


# How many stored images stored_images() hands out at most - a header
# cycling through them every few seconds never gets near this many, and the
# whole library's worth would be a needlessly long answer.
_STORED_LIMIT = 60


def stored_images(names: list[str] | None = None, kind: str = "background") -> list[dict]:
    """Images of one kind ("background" or "banner") whose bytes are already on
    disk - for all artists, or for `names` only - each as {url, artists}:
    the names the artist is known by, so a header can link to their page.
    Makes no request of anyone: an artist is found only through an MBID
    already resolved before, and only images already downloaded are offered,
    so a header can show them without Fanart.tv or MusicBrainz ever hearing
    of it.

    In random order, but dealt out one artist at a time: every artist once,
    in a shuffled order, before any of them a second time. Drawn from one
    pool instead, an artist with ten images would come round ten times as
    often as one with a single image, and often twice in a row."""
    cache = _load_cache()
    if names is None:
        names_of = names_by_mbid()
        mbids = list(cache)
    else:
        # A collaboration credit through its first performer, as the lookup
        # itself does (get_artist_art()).
        candidates = {*names, *(first_artist(name) for name in names)} - {None}
        names_of = {}
        for name, mbid in cached_mbids(candidates).items():
            names_of.setdefault(mbid, []).append(name)
        mbids = list(names_of)
    per_artist = []
    for mbid in mbids:
        entry = cache.get(mbid)
        if not isinstance(entry, dict):
            continue
        urls = [url for url in (entry.get("art") or {}).get(kind) or [] if is_image_cached(url)]
        if urls:
            random.shuffle(urls)
            artists = sorted(names_of.get(mbid, []))
            per_artist.append([{"url": url, "artists": artists} for url in urls])
    random.shuffle(per_artist)

    dealt: list[dict] = []
    seen: set[str] = set()
    for round_ in range(max((len(images) for images in per_artist), default=0)):
        for images in per_artist:
            if round_ < len(images) and images[round_]["url"] not in seen:
                seen.add(images[round_]["url"])
                dealt.append(images[round_])
                if len(dealt) == _STORED_LIMIT:
                    return dealt
    return dealt


def stored_portraits() -> list[dict]:
    """{url, logo} for every artist with a background on disk: one of those,
    and the artist's logo or None. In random order. The logo need not be on
    disk yet."""
    portraits = []
    for entry in _load_cache().values():
        art = (entry.get("art") if isinstance(entry, dict) else None) or {}
        urls = [url for url in art.get("background") or [] if is_image_cached(url)]
        if urls:
            portraits.append({"url": random.choice(urls), "logo": _first(art.get("logo") or [])})
    random.shuffle(portraits)
    return portraits


# ── image bytes ──────────────────────────────────────────────────────────────

# Only Fanart.tv's own image hosts, and Wikimedia's for the photos of
# core/commons.py, may be fetched through get_image() below.
# The URLs come from Fanart.tv's API, but the route that serves them is
# reachable by anyone with the token, and an open image proxy is an SSRF
# hole (a caller passing http://169.254.169.254/...). An allowlist is the
# cheap fix; the Fanart.tv CDN has been assets.fanart.tv, and this tolerates
# a subdomain change.
_ALLOWED_IMAGE_SUFFIXES = (".fanart.tv", ".wikimedia.org")


def is_allowed_image_url(url: str) -> bool:
    """Whether this is an image URL this backend may fetch."""
    try:
        parsed = httpx.URL(url)
    except (httpx.InvalidURL, ValueError):
        return False
    if parsed.scheme != "https":
        return False
    return f".{parsed.host}".endswith(_ALLOWED_IMAGE_SUFFIXES)


# The widths connect scales an image down to on request, for a screen that
# cannot show more (a phone): a fixed few, so each image has at most this
# many scaled copies on disk. The clients round up to one of these.
IMAGE_WIDTHS = (1280, 1920, 2560)

# WebP quality for photos. Measured on a 4K background, 3.8 MB as Fanart.tv's
# JPEG: 1.4 MB at 90 (0.9 at 85, 2.3 at 95), about 200 KB scaled to 1280 and
# 700 KB to 2560. Past 90 the file grows fast for little to see. A PNG (a
# logo, a transparent clear-art) is encoded losslessly instead - barely
# bigger than the PNG, and its hard edges stay clean.
_WEBP_QUALITY = 90


def _image_path(url: str, width: int | None = None) -> str:
    name = hashlib.sha256(url.encode("utf-8")).hexdigest()
    return os.path.join(_IMAGE_DIR, f"{name}.w{width}" if width else name)


def _is_webp(data: bytes) -> bool:
    return data[:4] == b"RIFF" and data[8:12] == b"WEBP"


def media_type(data: bytes) -> str:
    """The type of stored bytes, from their own signature: an image stored
    before the WebP conversion, or one Pillow could not read, is still
    Fanart.tv's JPEG or PNG."""
    if _is_webp(data):
        return "image/webp"
    if data[:8] == b"\x89PNG\r\n\x1a\n":
        return "image/png"
    return "image/jpeg"


def _encode(data: bytes, width: int | None = None) -> bytes | None:
    """`data` as WebP, scaled down to `width` if given. None when there is
    nothing to do (already WebP and no wider than `width`) or Pillow cannot
    read it."""
    try:
        with Image.open(io.BytesIO(data)) as img:
            lossless = img.format == "PNG"
            scale = bool(width) and img.width > width
            if not scale and img.format == "WEBP":
                return None
            size = (width, round(img.height * width / img.width)) if scale else img.size
            # JPEG only: decodes at a fraction of the size straight away.
            img.draft("RGB", size)
            alpha = img.mode in ("RGBA", "LA", "PA") or "transparency" in img.info
            frame = img.convert("RGBA" if alpha else "RGB")
            if frame.size != size:
                frame = frame.resize(size, Image.LANCZOS)
            out = io.BytesIO()
            if lossless:
                frame.save(out, "WEBP", lossless=True)
            else:
                frame.save(out, "WEBP", quality=_WEBP_QUALITY)
            return out.getvalue()
    except Exception as e:
        logger.warning(f"[fanart] Could not convert an image: {e}")
        return None


def _read(path: str) -> bytes | None:
    try:
        with open(path, "rb") as f:
            return f.read()
    except FileNotFoundError:
        return None
    except Exception as e:
        logger.warning(f"[fanart] Could not read a cached image: {e}")
        return None


def _write(path: str, data: bytes) -> None:
    try:
        os.makedirs(_IMAGE_DIR, exist_ok=True)
        with open(path, "wb") as f:
            f.write(data)
    except Exception as e:
        logger.error(f"[fanart] Could not store an image: {e}")


async def image(url: str, width: int | None = None) -> bytes | None:
    """The image to serve for a Fanart.tv URL, as WebP: from disk, else
    fetched, converted once and stored that way. With one of IMAGE_WIDTHS,
    a copy scaled down to it, itself kept on disk; a width not among them
    gets the full image. None when the URL is not one this backend fetches
    or the image cannot be had. The conversions run off the event loop -
    a 4K one takes most of a second."""
    stored = get_cached_image(url)
    if stored is None or not _is_webp(stored):
        if stored is None:
            fetched = await fetch_image(url)
            if fetched is None:
                return None
            stored = fetched[0]
        # An image stored before the conversion existed is converted on
        # its first ask; one Pillow cannot read is kept as it came.
        converted = await asyncio.to_thread(_encode, stored)
        stored = converted or stored
        store_image(url, stored)
    if width not in IMAGE_WIDTHS:
        return stored
    path = _image_path(url, width)
    scaled = _read(path)
    if scaled is None:
        scaled = await asyncio.to_thread(_encode, stored, width)
        if scaled is None:
            return stored
        _write(path, scaled)
    return scaled


def is_image_cached(url: str) -> bool:
    return os.path.exists(_image_path(url))


def get_cached_image(url: str) -> bytes | None:
    """The stored bytes for `url`, or None if it was never fetched. They do
    not age: a Fanart.tv image URL never changes content, so the bytes stay
    until no artist lists the URL any more (see _save_cache())."""
    return _read(_image_path(url))


def store_image(url: str, data: bytes) -> None:
    _write(_image_path(url), data)


async def fetch_image(url: str) -> tuple[bytes, str] | None:
    """Fetches an allowed Fanart.tv image, or None when the URL is not one
    this backend will fetch or the request failed."""
    if not is_allowed_image_url(url):
        return None
    try:
        r = await _client.get(url)
        r.raise_for_status()
    except httpx.HTTPError as e:
        logger.warning(f"[fanart] Image fetch failed for {url!r}: {e}")
        return None
    return r.content, r.headers.get("content-type") or media_type(r.content)
