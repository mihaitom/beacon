"""core/apple_music.py - what a country plays most on Apple Music, for the
playlist builder.

Apple's public chart feed (rss.marketingtools.apple.com) needs no key and no
login, unlike the Apple Music API. It has one chart per country, without
genres. Like core/deezer.py this only returns names; finding the ones the
library holds is the renderer's job (services/library/trackMatcher.ts).
"""

import logging

import httpx

from lyrics.shared import USER_AGENT

logger = logging.getLogger("connect.apple_music")

_BASE_URL = "https://rss.marketingtools.apple.com/api/v2"
_TIMEOUT = 15.0

# The feed's ceiling, measured 2026-12-27: it answers a larger number with a
# 500, the same as a country it has no chart for.
MAX_LIMIT = 100

_client = httpx.AsyncClient(
    timeout=_TIMEOUT, headers={"User-Agent": USER_AGENT}, follow_redirects=True
)


class AppleMusicError(Exception):
    """Apple did not answer, or not with a chart."""


async def get_chart(country: str, limit: int) -> list[dict]:
    """The country's most played songs, best first, in the shape every
    builder source returns. The feed names neither album nor duration."""
    country = country.lower()
    try:
        resp = await _client.get(f"{_BASE_URL}/{country}/music/most-played/{MAX_LIMIT}/songs.json")
        resp.raise_for_status()
        entries = resp.json()["feed"]["results"]
        if not isinstance(entries, list):
            raise TypeError("no list of songs")
    except (httpx.HTTPError, ValueError, KeyError, TypeError) as e:
        logger.warning(f"[apple_music] chart of {country} failed: {e}")
        raise AppleMusicError(f"Apple Music request failed: {e}") from e
    tracks = []
    for entry in entries:
        if not isinstance(entry, dict):
            continue
        title = (entry.get("name") or "").strip()
        artist = (entry.get("artistName") or "").strip()
        if not title or not artist:
            continue
        tracks.append(
            {
                "title": title,
                "artist": artist,
                "mbid": "",
                "album": "",
                "coverArtUrl": entry.get("artworkUrl100") or "",
                "duration": 0,
            }
        )
    return tracks[:limit]
