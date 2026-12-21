"""core/commons.py - an artist's photo from Wikimedia Commons: the one
Wikidata names for the artist with a MusicBrainz id.

Asked where neither Deezer nor Fanart.tv has one (core/artist_thumbs.py).
Measured 2026-12-22 on 150 artists: of those with 5,000 to 100,000 fans,
Fanart.tv has a photo of 68 %, together with this one of 90 %.

Most licences there want the author named, so a photo comes with its credit,
which the artwork viewer shows.
"""

import html
import re

import httpx

from lyrics.shared import USER_AGENT

_WIKIDATA = "https://www.wikidata.org/w/api.php"
_COMMONS = "https://commons.wikimedia.org/w/api.php"
# Commons only scales to a few widths; these are two of them.
_LARGE = 960
_SMALL = 330
# No SVG: that is a logo.
_PHOTOS = {"image/jpeg", "image/png", "image/webp"}
_MAX_AUTHOR = 120

_client = httpx.AsyncClient(timeout=15.0, headers={"User-Agent": USER_AGENT})


async def _get(url: str, **params: str) -> dict:
    """Raises httpx.HTTPError or ValueError when there is no answer."""
    resp = await _client.get(url, params={**params, "format": "json"})
    resp.raise_for_status()
    data = resp.json()
    # A refusal ("maxlag", "ratelimited") comes with a 200.
    if not isinstance(data, dict) or data.get("error"):
        raise ValueError(f"no answer: {str(data)[:200]}")
    return data


def _text(value: str) -> str:
    """The author is HTML there, mostly a link."""
    plain = html.unescape(re.sub(r"<[^>]+>", " ", value))
    plain = re.sub(r"\s+([,;.)])", r"\1", " ".join(plain.split()))
    return plain[:_MAX_AUTHOR]


async def _file_of(mbid: str) -> str | None:
    found = await _get(
        _WIKIDATA, action="query", list="search", srsearch=f"haswbstatement:P434={mbid}"
    )
    items = (found.get("query") or {}).get("search") or []
    if not items:
        return None
    data = await _get(_WIKIDATA, action="wbgetclaims", entity=items[0]["title"], property="P18")
    claims = (data.get("claims") or {}).get("P18") or []
    # The preferred one, where the item has several.
    claims.sort(key=lambda claim: claim.get("rank") != "preferred")
    for claim in claims:
        name = ((claim.get("mainsnak") or {}).get("datavalue") or {}).get("value")
        if name:
            return name
    return None


async def photo(mbid: str) -> dict | None:
    """{url, small, credit: {author, license, licenseUrl, page}}, or None
    when there is no photo. Raises httpx.HTTPError or ValueError when nobody
    answered."""
    name = await _file_of(mbid)
    if not name:
        return None
    data = await _get(
        _COMMONS,
        action="query",
        titles=f"File:{name}",
        prop="imageinfo",
        iiprop="url|mime|extmetadata",
        iiurlwidth=str(_LARGE),
        iiextmetadatafilter="Artist|LicenseShortName|LicenseUrl",
    )
    pages = ((data.get("query") or {}).get("pages") or {}).values()
    info = next((page["imageinfo"][0] for page in pages if page.get("imageinfo")), None)
    if not info or info.get("mime") not in _PHOTOS or not info.get("thumburl"):
        return None
    url = info["thumburl"].partition("?")[0]
    about = {key: (entry or {}).get("value") or "" for key, entry in info["extmetadata"].items()}
    license_url = about.get("LicenseUrl", "")
    return {
        "url": url,
        # One not wider than that is there in its own size only.
        "small": url.replace(f"/{_LARGE}px-", f"/{_SMALL}px-"),
        "credit": {
            "author": _text(about.get("Artist", "")),
            "license": _text(about.get("LicenseShortName", "")),
            "licenseUrl": license_url if license_url.startswith(("https://", "http://")) else "",
            "page": info.get("descriptionurl") or "",
        },
    }
