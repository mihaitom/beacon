"""core/artist_thumbs.py - an artist's photo from Fanart.tv, or else from
Wikimedia Commons (core/commons.py), where Deezer has none.

Fanart.tv calls it `artistthumb`: a square of 1000 pixels, with a preview of
200. Two callers: the suggested artists on Home (fill_in(), cached here), and
Beacon's own library for its artists (for_library(), which keeps the answer
itself). Apart from core/fanart.py's cache, whose artists count as ones
somebody listens to here.
"""

import asyncio
import json
import logging
import os
import re
import time

import httpx

from core import commons, fanart, recommendations
from core.paths import cache_dir

logger = logging.getLogger("connect.artist_thumbs")

_PATH = os.path.join(cache_dir(), "artist-thumbs.json")
_REFRESH = 30 * 86400.0

# The id goes into the address asked, and comes from a caller.
_MBID = re.compile(r"[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}")

# Deezer's picture for an artist it has none of: the MD5 of nothing, or no
# hash at all, where a picture's hash belongs.
_PLACEHOLDER = re.compile(r"/d41d8cd98f00b204e9800998ecf8427e/|/images/[^/]+//")

# A shelf asks about dozens of artists at once.
_asking = asyncio.Semaphore(4)


class Unavailable(Exception):
    """Fanart.tv, Wikimedia or MusicBrainz did not answer, which says nothing about
    whether there is a photo."""


class UnknownArtist(Exception):
    """MusicBrainz has nobody called that."""


async def _ask(mbid: str) -> dict | None:
    """{url, small, credit}, credit None for Fanart.tv's."""
    if not _MBID.fullmatch(mbid):
        return None
    try:
        async with _asking:
            data = await fanart.request_all(mbid)
            photos = fanart.top_urls(data.get("artistthumb")) if isinstance(data, dict) else []
            url = next((url for url in photos if fanart.is_allowed_image_url(url)), None)
            if url:
                return {"url": url, "small": _preview(url), "credit": None}
            found = await commons.photo(mbid)
    except (httpx.HTTPError, ValueError, KeyError) as e:
        raise Unavailable(str(e)) from e
    return found if found and fanart.is_allowed_image_url(found["url"]) else None


def _load() -> dict:
    try:
        with open(_PATH, encoding="utf-8") as f:
            data = json.load(f)
        # One without "photo" is from before Commons was asked.
        return {
            k: v for k, v in data.items() if "photo" in v and time.time() - v["fetched"] < _REFRESH
        }
    except FileNotFoundError:
        return {}
    except Exception as e:
        logger.warning(f"[artist-thumbs] Could not read the cache: {e}")
        return {}


def _save(new: dict) -> None:
    try:
        os.makedirs(os.path.dirname(_PATH), exist_ok=True)
        # Read again: another shelf may have written its own meanwhile.
        cache = {**_load(), **new}
        with open(_PATH, "w", encoding="utf-8") as f:
            json.dump(cache, f)
    except Exception as e:
        logger.warning(f"[artist-thumbs] Could not store the cache: {e}")


def _preview(url: str) -> str:
    """The same photo at 200 pixels, enough for a card."""
    return url.replace("/fanart/", "/preview/", 1)


# The photos are served through core/fanart.py's image folder, which deletes
# what nobody claims.
fanart.also_keep(
    lambda: [
        size
        for v in _load().values()
        if v["photo"]
        for size in (v["photo"]["url"], v["photo"]["small"])
    ]
)


async def _photos(mbids: set[str]) -> dict[str, dict | None]:
    cache = _load()
    found = {mbid: cache[mbid]["photo"] for mbid in mbids if mbid in cache}
    new = {}

    async def look_up(mbid: str) -> None:
        try:
            found[mbid] = await _ask(mbid)
        except Unavailable as e:
            logger.warning(f"[artist-thumbs] Lookup failed for {mbid}: {e}")
        else:
            new[mbid] = {"photo": found[mbid], "fetched": time.time()}

    await asyncio.gather(*(look_up(mbid) for mbid in mbids if mbid not in cache))
    if new:
        _save(new)
    return found


async def fill_in(images: dict[str, dict | None], mbids: dict[str, str]) -> dict[str, dict | None]:
    """`images` (recommendations.get_artist_images()) with a photo
    for each artist Deezer has none of, by `mbids`, name to id. Deezer's link
    stays."""

    def lacks_one(name: str) -> bool:
        image = (images.get(name) or {}).get("image")
        return not image or bool(_PLACEHOLDER.search(image))

    wanted = {name: mbid for name, mbid in mbids.items() if mbid and lacks_one(name)}
    photos = await _photos(set(wanted.values()))
    filled = dict(images)
    for name, mbid in wanted.items():
        if photo := photos.get(mbid):
            filled[name] = {
                "image": photo["small"],
                "image_large": photo["url"],
                "credit": photo["credit"],
                "link": (images.get(name) or {}).get("link"),
            }
    return filled


async def for_library(name: str, mbid: str) -> dict | None:
    """{url, credit} of the photo of an artist in Beacon's own library, whose files may not
    name a MusicBrainz id. Raises Unavailable and UnknownArtist."""
    if not mbid:
        try:
            mbid = await recommendations.mbid_of_exactly(name, background=True) or ""
        except recommendations.MusicBrainzUnavailable as e:
            raise Unavailable("MusicBrainz did not answer") from e
        if not mbid:
            raise UnknownArtist(name)
    return await _ask(mbid)
