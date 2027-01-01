"""lastwave.py — Lastwave Lyrics provider (clashgram.org).

An open-source lyrics service without keys, whose catalogue grew out of
lrclib's public one and others. Its lrclib-compatible endpoints time lines
only, so this uses its own (https://clashgram.org/docs).
"""

import logging
from typing import Any
from urllib.parse import quote

import httpx

from .shared import USER_AGENT, order_search_results, spaced_as_in, with_timed_words

logger = logging.getLogger("connect.lyrics")

BASE_URL = "https://clashgram.org"
TIMEOUT = 15.0
# The picker fetches the sheet of every candidate it lists.
MAX_SEARCH_RESULTS = 8

_client = httpx.AsyncClient(timeout=TIMEOUT, headers={"User-Agent": USER_AGENT})


async def _ask(path: str, params: dict[str, Any] | None = None) -> dict[str, Any] | None:
    """None for a 404; any other failure raises, so it is not mistaken for
    there being nothing."""
    try:
        r = await _client.get(f"{BASE_URL}{path}", params=params)
        if r.status_code == 404:
            return None
        r.raise_for_status()
    except httpx.HTTPError as e:
        logger.warning(f"[lastwave] {path} failed: {type(e).__name__}: {e}")
        raise
    return r.json()


async def get_lyrics_by_song_id(song_id: str) -> str | None:
    """By id there are only the times of the lines. Those of the words come
    from asking for the song as it is listed, if that is what is found."""
    track = await _ask(f"/api/get/{quote(song_id, safe='')}")
    if track is None:
        return None
    sheet = track.get("syncedLyrics") or track.get("plainLyrics") or None
    if not track.get("syncedLyrics"):
        return sheet
    listed = {
        "title": track["trackName"],
        "artist": track["artistName"],
        "album": track.get("albumName"),
        "duration": track.get("duration"),
    }
    found = await _ask("/v1/lyrics", {k: v for k, v in listed.items() if v})
    if found is None or str(found["id"]) != song_id or found.get("syncType") != "word":
        return sheet
    lines = [
        (
            line["start"],
            line.get("end") or line["start"],
            spaced_as_in(
                line.get("text") or "",
                [(word["start"], word["text"]) for word in line.get("words") or []],
            )
            or [(line["start"], line.get("text") or "")],
        )
        for line in found["lines"]
    ]
    return with_timed_words(sheet, lines)


async def get_search_results(params: dict[str, Any]) -> list[dict[str, Any]] | None:
    query = " ".join(p for p in (params.get("artist"), params.get("name")) if p)
    if not query:
        return None
    found = await _ask("/v1/search", {"q": query}) or {}
    results = [
        {
            "artist": hit["artist"],
            "id": str(hit["id"]),
            "isSync": hit.get("syncType") in ("line", "word"),
            "name": hit["title"],
            "source": "Lastwave",
            "duration": hit["durationMs"] / 1000 if hit.get("durationMs") else None,
            "_times_words": hit.get("syncType") == "word",
        }
        for hit in found.get("results") or []
    ]
    return order_search_results(params, results)[:MAX_SEARCH_RESULTS] or None
