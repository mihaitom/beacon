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
from collections import OrderedDict
from urllib.parse import urlsplit

import httpx

from core import deezer, itunes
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
    """The archive's small cover of just this edition as a data URL, '' when
    it has none: to tell editions apart, another one's is worse than none.
    Kept, since the list is opened again and again. The id is the caller's
    to check."""
    if release in _editions:
        _editions.move_to_end(release)
        return _editions[release]
    async with _editions_at_once:
        try:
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


async def _from_deezer(
    artist: str, title: str, country: str, with_thumbnail: bool
) -> tuple[bytes, str]:
    try:
        entries = await deezer.search_albums(artist, title)
    except deezer.DeezerError as e:
        raise Unavailable(str(e)) from e
    url = _pick(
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
    if not url:
        raise NoCover
    small = url.replace("/1000x1000-", "/250x250-")
    cover = await _image(url, _MAX_COVER, _DEEZER_HOSTS)
    return cover, await _thumbnail(small, _DEEZER_HOSTS) if with_thumbnail else ""


async def _from_itunes(
    artist: str, title: str, country: str, with_thumbnail: bool
) -> tuple[bytes, str]:
    try:
        results = await itunes.search_albums(artist, title, country)
    except itunes.ItunesError as e:
        raise Unavailable(str(e)) from e
    url = _pick(
        [
            (r.get("artistName") or "", r.get("collectionName") or "", r.get("artworkUrl100") or "")
            for r in results
        ],
        artist,
        title,
    )
    if not url:
        raise NoCover
    # The size is part of the address; a smaller original comes as it is.
    large, small = (url.replace("/100x100bb.", f"/{n}x{n}bb.") for n in (1200, 250))
    cover = await _image(large, _MAX_COVER, _ITUNES_HOSTS)
    return cover, await _thumbnail(small, _ITUNES_HOSTS) if with_thumbnail else ""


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
    away: list[str] = []
    try:
        return *await front(release, release_group, with_thumbnail), "archive"
    except NoCover:
        pass
    except Unavailable as e:
        away.append(f"archive: {e}")
    if deezer.plain(artist) and deezer.plain(title):
        for source, ask in (("deezer", _from_deezer), ("itunes", _from_itunes)):
            try:
                return *await ask(artist, title, country, with_thumbnail), source
            except NoCover:
                continue
            except Unavailable as e:
                away.append(f"{source}: {e}")
    if away:
        raise Unavailable(", ".join(away))
    raise NoCover
