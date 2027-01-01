"""netease.py — NetEase lyrics provider.

Port of src/main/features/core/lyrics/netease.ts. The translated-lyrics
merge (enableNeteaseTranslation) is an Electron-only setting and not exposed
via Connect, so this only returns the original lyrics.
"""

import logging
import re
from typing import Any

import httpx

from .shared import USER_AGENT, order_search_results, with_timed_words

logger = logging.getLogger("connect.lyrics")

SEARCH_URL = "https://music.163.com/api/search/get"
LYRICS_URL = "https://music.163.com/api/song/lyric"

# See lrclib.py — observed slow on some networks, so a short timeout causes
# spurious failures.
TIMEOUT = 15.0

# "[31280,3270](31280,240,0)I (31520,210,0)hear": start and length of the
# line, then of each word, in milliseconds.
_TIMED_LINE = re.compile(r"^\[(\d+),(\d+)\](.*)$", re.MULTILINE)
_TIMED_WORD = re.compile(r"\((\d+),\d+,\d+\)(.*?)(?=\(\d+,\d+,\d+\)|$)")


def _body(r: httpx.Response) -> dict[str, Any]:
    """NetEase refuses with HTTP 200 and says so in the body."""
    r.raise_for_status()
    body = r.json()
    if body.get("code", 200) != 200:
        raise httpx.HTTPError(f"refused with code {body['code']}")
    return body


def _timed_lines(sheet: str) -> list[tuple[int, int, list[tuple[int, str]]]]:
    lines = []
    for start, length, rest in _TIMED_LINE.findall(sheet):
        words = [(int(at), text) for at, text in _TIMED_WORD.findall(rest) if text.strip()]
        if words:
            lines.append((int(start), int(start) + int(length), words))
    return lines


async def get_lyrics_by_song_id(song_id: str) -> str | None:
    """None means NetEase has no words for this song. A failed request
    raises instead: /search decides from this answer whether a candidate is
    shown at all, and an outage must not read as "no lyrics" there."""
    try:
        async with httpx.AsyncClient(timeout=TIMEOUT, headers={"User-Agent": USER_AGENT}) as client:
            r = await client.get(
                LYRICS_URL, params={"id": song_id, "kv": "-1", "lv": "-1", "tv": "-1", "yv": "-1"}
            )
            data = _body(r)
    except httpx.HTTPError as e:
        logger.warning(f"[netease] lyrics request failed: {type(e).__name__}: {e}")
        raise

    # `.get("lrc", {})` only substitutes the default when the key is
    # *missing* — NetEase returns "lrc": null (not an absent key) for songs
    # with no lyrics, which would otherwise reach .get("lyric") as None and
    # raise AttributeError.
    sheet = (data.get("lrc") or {}).get("lyric") or None
    timed = _timed_lines((data.get("yrc") or {}).get("lyric") or "")
    return with_timed_words(sheet or "", timed) if timed else sheet


async def get_search_results(params: dict[str, Any]) -> list[dict[str, Any]] | None:
    name = params.get("name")
    artist = params.get("artist")
    search_query = " ".join(p for p in (artist, name) if p)
    if not search_query:
        return None

    try:
        async with httpx.AsyncClient(timeout=TIMEOUT, headers={"User-Agent": USER_AGENT}) as client:
            r = await client.get(
                SEARCH_URL,
                params={"limit": 5, "offset": 0, "s": search_query, "type": "1"},
            )
            found = _body(r)
    except httpx.HTTPError as e:
        logger.warning(f"[netease] search request failed: {type(e).__name__}: {e}")
        # Raised, not None, for the same reason as get_lyrics_by_song_id().
        raise

    songs = found.get("result", {}).get("songs")
    if not songs:
        return None

    results = [
        {
            "artist": ", ".join(a["name"] for a in song.get("artists", [])),
            "id": str(song["id"]),
            "isSync": None,
            "name": song["name"],
            "source": "NetEase",
            # NetEase's own duration is milliseconds, unlike the other two
            # sources — normalized to seconds here so the frontend doesn't
            # need to know which source it came from to display it.
            "duration": song["duration"] / 1000 if song.get("duration") is not None else None,
        }
        for song in songs
    ]

    return order_search_results(params, results)
