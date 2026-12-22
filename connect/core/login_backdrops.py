"""core/login_backdrops.py - the pictures behind the login page.

Artist backgrounds this installation has already downloaded, one per artist,
with the artist's logo. Asked for before anybody is signed in: whoever can
open the login page sees them, which was a deliberate choice.

A new installation has none yet. Until it has enough, artists from Deezer's
charts fill in (from the track charts: the artist charts are led by audio
dramas in some countries, whichever genre is asked for), or ListenBrainz's
most listened ones where Deezer does not answer. They are kept apart
from core/fanart.py's own cache, which the library's headers show and which
would otherwise count them as artists somebody listens to here.
"""

import asyncio
import json
import logging
import os
import random
import time

from core import account_settings, deezer, fanart, listenbrainz
from core.paths import cache_dir

logger = logging.getLogger("connect.login_backdrops")

_PATH = os.path.join(cache_dir(), "login-backdrops.json")

_SHOWN = 12
#: With this many artists of its own, an installation needs no charts.
_ENOUGH = 5

_CHART_GENRES = (132, 152, 85)  # pop, rock, alternative
_CHART_TRACKS = 10
_CHART_WANTED = 8
_REFRESH = 7 * 86400.0
_RETRY = 600.0

# The chart's pictures: {"fetched": wall clock, "images": [{url, logo}]}.
_chart: dict | None = None
_task: asyncio.Task | None = None
_retry_at = 0.0


def _load() -> dict:
    global _chart
    if _chart is None:
        try:
            with open(_PATH, encoding="utf-8") as f:
                data = json.load(f)
            images = [{"url": i["url"], "logo": i["logo"]} for i in data["images"]]
            _chart = {"fetched": float(data["fetched"]), "images": images}
        except FileNotFoundError:
            _chart = {"fetched": 0.0, "images": []}
        except Exception as e:
            logger.warning(f"[login-backdrops] Could not read the chart's pictures: {e}")
            _chart = {"fetched": 0.0, "images": []}
    return _chart


def _save(chart: dict) -> None:
    global _chart
    _chart = chart
    try:
        os.makedirs(os.path.dirname(_PATH), exist_ok=True)
        with open(_PATH, "w", encoding="utf-8") as f:
            json.dump(chart, f)
    except Exception as e:
        logger.warning(f"[login-backdrops] Could not store the chart's pictures: {e}")


# The image folder is fanart's, which deletes what nobody claims.
fanart.also_keep(lambda: [url for i in _load()["images"] for url in i.values() if url])


def _may_ask() -> bool:
    """Whether anything may be fetched for this page. Not where somebody has
    switched Fanart.tv off: nobody is signed in here who could have it on."""
    settings = account_settings.load_all()
    return all(account.get("fanartEnabled") is not False for account in settings)


def _own(may_ask: bool) -> list[dict]:
    """The installation's own artists, those with a logo to show first."""
    images = fanart.stored_portraits()
    for image in images:
        if image["logo"] and not may_ask and not fanart.is_image_cached(image["logo"]):
            image["logo"] = None
    images.sort(key=lambda image: image["logo"] is None)
    return images[:_SHOWN]


async def _chart_artists() -> list[str]:
    """The charts' artists, taking turns between the genres."""
    try:
        charts = [await deezer.get_chart(genre, _CHART_TRACKS) for genre in _CHART_GENRES]
    except deezer.DeezerError:
        return await listenbrainz.get_sitewide_top_artists(len(_CHART_GENRES) * _CHART_TRACKS)
    ranked = [
        chart[i]["artist"] for i in range(_CHART_TRACKS) for chart in charts if i < len(chart)
    ]
    return list(dict.fromkeys(ranked))


async def _fetch_chart() -> None:
    global _retry_at
    images: list[dict] = []
    before = _load()
    try:
        for name in await _chart_artists():
            art = await fanart.look_up(name) or {}
            if not art.get("background") or not art.get("logo"):
                continue
            image = {"url": art["background"][0], "logo": art["logo"][0]}
            # Named first: fanart's clean-up may run while they are loading.
            kept = [i for i in before["images"] if i not in images and i != image]
            _save({"fetched": 0.0, "images": [*images, image, *kept]})
            if await fanart.image(image["logo"]) and await fanart.image(image["url"]):
                images.append(image)
            if len(images) == _CHART_WANTED:
                break
    except Exception as e:
        logger.warning(f"[login-backdrops] The charts' pictures could not be had: {e}")
    if images:
        _save({"fetched": time.time(), "images": images})
    else:
        _save(before)
        _retry_at = time.monotonic() + _RETRY


async def backdrops() -> dict:
    """{images, more}: {url, logo} each, at Fanart.tv, and whether asking
    again in a moment is worth it."""
    global _task
    may_ask = await asyncio.to_thread(_may_ask)
    own = await asyncio.to_thread(_own, may_ask)
    if len(own) >= _ENOUGH:
        if _load()["images"] and (_task is None or _task.done()):
            _save({"fetched": 0.0, "images": []})
        return {"images": own, "more": False}
    if not may_ask:
        return {"images": own, "more": False}
    running = _task is not None and not _task.done()
    stale = time.time() - _load()["fetched"] > _REFRESH
    if not running and stale and time.monotonic() >= _retry_at:
        _task = asyncio.create_task(_fetch_chart())
        running = True
    shown = {image["url"] for image in own}
    chart = [
        image
        for image in _load()["images"]
        if image["url"] not in shown and fanart.is_image_cached(image["url"])
    ]
    random.shuffle(chart)
    return {"images": [*own, *chart][:_SHOWN], "more": running}
