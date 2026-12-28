"""core/cover_art.py - an album's front cover: from the Cover Art Archive,
which has it per edition, and where that has none or is away, from Deezer or
the iTunes Store, found by artist and title.

The archive answers with a redirect to one of archive.org's many hosts, so
redirects are followed by hand, and each source's pictures are fetched from
its own hosts only.
"""

import asyncio
import base64
import logging
import time
from collections import OrderedDict
from collections.abc import Awaitable, Callable
from urllib.parse import urlsplit

import httpx

from core import deezer, itunes, shop_releases
from lyrics.shared import USER_AGENT

logger = logging.getLogger("connect.cover_art")

_BASE_URL = "https://coverartarchive.org"
_ARCHIVE_HOSTS = ("coverartarchive.org", "archive.org")
_DEEZER_HOSTS = ("dzcdn.net",)
_ITUNES_HOSTS = ("mzstatic.com",)
_MAX_REDIRECTS = 5
_MAX_COVER = 20 << 20
_MAX_THUMBNAIL = 1 << 20

_client = httpx.AsyncClient(
    # archive.org takes its time for a picture nobody asked for lately.
    timeout=httpx.Timeout(30.0, connect=10.0),
    headers={"User-Agent": USER_AGENT},
    follow_redirects=False,
)


class NoCover(Exception):
    """None of those asked has a front cover for it."""


class Unavailable(Exception):
    """A source did not answer, or not with a picture."""


def image_type(data: bytes) -> str:
    """By content: "image/jpeg", "image/png", or '' for anything else."""
    if data.startswith(b"\xff\xd8\xff"):
        return "image/jpeg"
    if data.startswith(b"\x89PNG\r\n\x1a\n"):
        return "image/png"
    return ""


def _allowed(url: str, hosts: tuple[str, ...]) -> bool:
    try:
        parts = urlsplit(url)
        port = parts.port
    except ValueError:
        return False
    host = (parts.hostname or "").lower()
    return (
        parts.scheme == "https"
        and port in (None, 443)
        and any(host == known or host.endswith(f".{known}") for known in hosts)
    )


async def _get(url: str, limit: int, hosts: tuple[str, ...]) -> bytes:
    for _ in range(_MAX_REDIRECTS + 1):
        if not _allowed(url, hosts):
            raise Unavailable("sent to a host that is not the source's")
        async with _client.stream("GET", url) as response:
            if response.has_redirect_location:
                url = str(response.url.join(response.headers["location"]))
                continue
            if response.status_code == 404:
                raise NoCover
            if response.status_code != 200:
                raise Unavailable(f"HTTP {response.status_code}")
            data = bytearray()
            async for chunk in response.aiter_bytes():
                data += chunk
                if len(data) > limit:
                    raise Unavailable("too large")
            return bytes(data)
    raise Unavailable("too many redirects")


async def _image(url: str, limit: int, hosts: tuple[str, ...] = _ARCHIVE_HOSTS) -> bytes:
    try:
        data = await _get(url, limit, hosts)
    except (httpx.HTTPError, httpx.InvalidURL) as e:
        raise Unavailable(repr(e)) from e
    if not image_type(data):
        raise Unavailable("not a JPEG or PNG")
    return data


async def _thumbnail(url: str, hosts: tuple[str, ...] = _ARCHIVE_HOSTS) -> str:
    """As a data URL, '' when it failed: the cover itself is there."""
    try:
        small = await _image(url, _MAX_THUMBNAIL, hosts)
    except (NoCover, Unavailable) as e:
        logger.warning(f"[cover-art] no thumbnail at {url}: {e!r}")
        return ""
    return f"data:{image_type(small)};base64,{base64.b64encode(small).decode()}"


async def front(
    release: str, release_group: str = "", with_thumbnail: bool = True
) -> tuple[bytes, str]:
    """(the archive's front cover at 1200 pixels, a small one as a data
    URL), of this edition or else of the album. Both ids are the caller's to
    check. The small one is '' when only that failed, or nobody wants it."""
    url = f"{_BASE_URL}/release/{release}"
    try:
        cover = await _image(f"{url}/front-1200", _MAX_COVER)
    except NoCover:
        if not release_group:
            raise
        url = f"{_BASE_URL}/release-group/{release_group}"
        cover = await _image(f"{url}/front-1200", _MAX_COVER)
    return cover, await _thumbnail(f"{url}/front-250") if with_thumbnail else ""


# A list of editions asks for all of its pictures at once, and archive.org
# is slow enough to be asked politely.
_editions_at_once = asyncio.Semaphore(4)
_EDITIONS_KEPT = 200
_editions: OrderedDict[str, str] = OrderedDict()


async def of_edition(release: str) -> str:
    """The small cover of just this edition as a data URL, from the archive or
    the shop whose album it is, '' when that has none: to tell editions apart,
    another one's is worse than none. Kept, since the list is opened again and again. The id is the caller's
    to check."""
    if release in _editions:
        _editions.move_to_end(release)
        return _editions[release]
    async with _editions_at_once:
        try:
            if shop := shop_releases.shop_of(release):
                if not (url := await _shop_url(release)):
                    raise NoCover
                small = await _image(_sizes(shop, url)[1], _MAX_THUMBNAIL, _SHOP_HOSTS[shop])
            else:
                small = await _image(f"{_BASE_URL}/release/{release}/front-250", _MAX_THUMBNAIL)
        except NoCover:
            found = ""
        else:
            found = f"data:{image_type(small)};base64,{base64.b64encode(small).decode()}"
    _editions[release] = found
    if len(_editions) > _EDITIONS_KEPT:
        _editions.popitem(last=False)
    return found


def _pick(albums: list[tuple[str, str, str]], artist: str, title: str) -> str:
    """The picture of the album called just that, or else of another edition
    of it; '' rather than a different album's. `albums` are (artist, title,
    picture), best hit first."""
    own = [
        (deezer.plain(name), picture)
        for by, name, picture in albums
        if picture
        and deezer.plain(by) == deezer.plain(artist)
        and deezer.album_base(name) == deezer.album_base(title)
    ]
    exact = [picture for name, picture in own if name == deezer.plain(title)]
    return (exact or [picture for _, picture in own] or [""])[0]


def _sizes(shop: str, url: str) -> tuple[str, str]:
    """(large, small): the size is part of the address. A smaller original
    comes as it is."""
    if shop == "deezer":
        return url, url.replace("/1000x1000-", "/250x250-")
    return url.replace("/100x100bb.", "/1200x1200bb."), url.replace("/100x100bb.", "/250x250bb.")


_SHOP_HOSTS = {"deezer": _DEEZER_HOSTS, "itunes": _ITUNES_HOSTS}


async def _of_shop(shop: str, url: str, with_thumbnail: bool) -> tuple[bytes, str]:
    large, small = _sizes(shop, url)
    cover = await _image(large, _MAX_COVER, _SHOP_HOSTS[shop])
    return cover, await _thumbnail(small, _SHOP_HOSTS[shop]) if with_thumbnail else ""


async def _shop_url(release: str) -> str:
    try:
        return await shop_releases.cover_url(release)
    except shop_releases.NotFound:
        return ""
    except shop_releases.Unavailable as e:
        raise Unavailable(str(e)) from e


async def of_shop_release(release: str, with_thumbnail: bool = True) -> tuple[bytes, str, str]:
    """find() for an album a shop lists itself (core/shop_releases.py)."""
    url = await _shop_url(release)
    if not url:
        raise NoCover
    shop = shop_releases.shop_of(release)
    return *await _of_shop(shop, url, with_thumbnail), shop


async def _on_deezer(artist: str, title: str, country: str) -> str:
    try:
        entries = await deezer.search_albums(artist, title)
    except deezer.DeezerError as e:
        raise Unavailable(str(e)) from e
    return _pick(
        [
            (
                (e.get("artist") or {}).get("name") or "",
                e.get("title") or "",
                e.get("cover_xl") or "",
            )
            for e in entries
            # An album without a picture has an address without its hash.
            if "/cover//" not in (e.get("cover_xl") or "")
        ],
        artist,
        title,
    )


async def _on_itunes(artist: str, title: str, country: str) -> str:
    try:
        results = await itunes.search_albums(artist, title, country)
    except itunes.ItunesError as e:
        raise Unavailable(str(e)) from e
    return _pick(
        [
            (r.get("artistName") or "", r.get("collectionName") or "", r.get("artworkUrl100") or "")
            for r in results
        ],
        artist,
        title,
    )


# Where exists() or preview() found a cover, so that find() need not search for it again.
_FOUND_KEPT = 5000
_found: OrderedDict[tuple[str, str], tuple[str, str]] = OrderedDict()


def _keep(artist: str, title: str, shop: str, url: str) -> None:
    _found[artist, title] = shop, url
    if len(_found) > _FOUND_KEPT:
        _found.popitem(last=False)


# A run over thousands of albums asks exists(), and nobody waits for it: well
# below Deezer's fifty requests in five seconds and Apple's twenty a minute.
_PAUSES = {"deezer": 1.0, "itunes": 4.0}
_one_at_a_time = asyncio.Lock()
_next_at: dict[str, float] = {}


async def _unhurried(shop: str) -> None:
    await asyncio.sleep(_next_at.get(shop, 0.0) - time.monotonic())
    _next_at[shop] = time.monotonic() + _PAUSES[shop]


async def exists(release_group: str, artist: str, title: str, country: str) -> bool:
    """Whether find() would have a cover for a release that has none of its
    own in the archive. Unavailable where one that did not answer may."""
    away: list[str] = []
    if release_group:
        url = f"{_BASE_URL}/release-group/{release_group}/front-250"
        try:
            await _image(url, _MAX_THUMBNAIL)
            return True
        except NoCover:
            pass
        except Unavailable as e:
            away.append(f"archive: {e}")
    if deezer.plain(artist) and deezer.plain(title):
        if (artist, title) in _found:
            return True
        async with _one_at_a_time:
            for shop, ask in (("deezer", _on_deezer), ("itunes", _on_itunes)):
                await _unhurried(shop)
                try:
                    url = await ask(artist, title, country)
                except Unavailable as e:
                    away.append(f"{shop}: {e}")
                    continue
                if url:
                    _keep(artist, title, shop, url)
                    return True
    if away:
        raise Unavailable(", ".join(away))
    return False


async def find(
    release: str,
    release_group: str,
    artist: str,
    title: str,
    country: str,
    with_thumbnail: bool = True,
) -> tuple[bytes, str, str]:
    """(cover, thumbnail, which source it is from), from the first that has
    it. NoCover only when every one of them answered."""

    async def of_shop(shop: str, url: str) -> tuple[bytes, str]:
        return await _of_shop(shop, url, with_thumbnail)

    archive = front(release, release_group, with_thumbnail)
    (cover, thumbnail), source = await _first(archive, of_shop, artist, title, country)
    return cover, thumbnail, source


async def preview(release: str, release_group: str, artist: str, title: str) -> tuple[str, str]:
    """(the small picture as a data URL, its source) of what find() would
    take without a country, as a run over many albums does."""

    async def of_archive() -> bytes:
        try:
            return await _image(f"{_BASE_URL}/release/{release}/front-250", _MAX_THUMBNAIL)
        except NoCover:
            if not release_group:
                raise
            url = f"{_BASE_URL}/release-group/{release_group}/front-250"
            return await _image(url, _MAX_THUMBNAIL)

    async def of_shop(shop: str, url: str) -> bytes:
        small = await _image(_sizes(shop, url)[1], _MAX_THUMBNAIL, _SHOP_HOSTS[shop])
        _keep(artist, title, shop, url)
        return small

    small, source = await _first(of_archive(), of_shop, artist, title, "")
    return f"data:{image_type(small)};base64,{base64.b64encode(small).decode()}", source


async def _first[T](
    archive: Awaitable[T],
    of_shop: Callable[[str, str], Awaitable[T]],
    artist: str,
    title: str,
    country: str,
) -> tuple[T, str]:
    """What the first source has, and which it is."""
    away: list[str] = []
    try:
        return await archive, "archive"
    except NoCover:
        pass
    except Unavailable as e:
        away.append(f"archive: {e}")
    if deezer.plain(artist) and deezer.plain(title):
        known = _found.get((artist, title), ("", ""))
        for source, ask in (("deezer", _on_deezer), ("itunes", _on_itunes)):
            if known[0] == "itunes" and source == "deezer":
                continue  # it was asked first then
            try:
                url = known[1] if source == known[0] else await ask(artist, title, country)
                if url:
                    return await of_shop(source, url), source
            except NoCover:
                continue
            except Unavailable as e:
                away.append(f"{source}: {e}")
    if away:
        raise Unavailable(", ".join(away))
    raise NoCover
