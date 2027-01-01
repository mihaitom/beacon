"""lrclib.py — lrclib.net lyrics provider.

Port of src/main/features/core/lyrics/lrclib.ts.
Credits to https://github.com/tranxuanthang/lrcget for the API.
"""

import asyncio
import logging
import time
from typing import Any

import httpx
import yaml

from .shared import USER_AGENT, order_search_results, spaced_as_in, with_timed_words

logger = logging.getLogger("connect.lyrics")

FETCH_URL = "https://lrclib.net/api/get"
SEARCH_URL = "https://lrclib.net/api/search"

# lrclib.net's API has been observed taking 6-12s to respond on some
# networks, so a short timeout causes spurious failures.
TIMEOUT = 20.0

# Shared client so repeated requests reuse the same TCP/TLS connection
# instead of paying a new handshake every time.
_client = httpx.AsyncClient(timeout=TIMEOUT, headers={"User-Agent": USER_AGENT})


# Ten times as fast where PyYAML was built with it.
_Loader = getattr(yaml, "CBaseLoader", yaml.BaseLoader)
# Its "lyricsfile" is YAML somebody uploaded; real ones are 40 KB at most.
_MOST_LYRICSFILE = 300_000


# A real one nests four deep: the song, its lines, their words.
_MOST_NESTED = 10


def _refuse_hostile(lyricsfile: str) -> None:
    """An alias repeats a part of the file as often as it likes, and building
    a deeply nested one exhausts the stack."""
    depth = 0
    for event in yaml.parse(lyricsfile, Loader=_Loader):
        if isinstance(event, yaml.AliasEvent):
            raise yaml.YAMLError("has an alias")
        if isinstance(event, yaml.CollectionStartEvent):
            depth += 1
        elif isinstance(event, yaml.CollectionEndEvent):
            depth -= 1
        if depth > _MOST_NESTED:
            raise yaml.YAMLError("nested too deeply")


def _timed_lines(lyricsfile: str) -> list[tuple[int, int, list[tuple[int, str]]]]:
    _refuse_hostile(lyricsfile)
    # Everything as text: a sung "No" is not a false.
    lines = yaml.load(lyricsfile, Loader=_Loader)["lines"]
    timed = []
    for line in lines:
        words = [(int(word["start_ms"]), word["text"]) for word in line.get("words") or []]
        if not words:
            words = [(int(line["start_ms"]), line["text"])]
        words = spaced_as_in(line["text"], words)
        timed.append((int(line["start_ms"]), int(line.get("end_ms") or words[-1][0]), words))
    return timed


def _sheet(song: dict[str, Any]) -> str | None:
    sheet = song.get("syncedLyrics") or song.get("plainLyrics") or None
    lyricsfile = song.get("lyricsfile")
    if not song.get("hasWordSync") or not lyricsfile or len(lyricsfile) > _MOST_LYRICSFILE:
        return sheet
    try:
        return with_timed_words(sheet or "", _timed_lines(lyricsfile)) or sheet
    except (yaml.YAMLError, KeyError, TypeError, ValueError, AttributeError) as e:
        logger.info(f"[lrclib] word times of {song.get('id')} not readable: {type(e).__name__}")
        return sheet


# A failed request raises in both functions below rather than answering
# None: lyrics/lookup.py remembers "nothing found" (for a day, 30 days for a
# search), and lrclib answering 503 for a moment (seen 2026-10-11) must not
# turn into a song without lyrics.


async def get_lyrics_by_song_id(song_id: str) -> str | None:
    start = time.perf_counter()
    try:
        r = await _client.get(f"{FETCH_URL}/{song_id}")
        if r.status_code == 404:
            return None
        r.raise_for_status()
    except httpx.HTTPError as e:
        logger.warning(
            f"[lrclib] lyrics request failed for song_id={song_id}: {type(e).__name__}: {e}"
        )
        raise

    logger.info(
        f"[lrclib] fetched lyrics for song_id={song_id} in {time.perf_counter() - start:.2f}s"
    )

    # In a thread: a large one takes a while to read.
    return await asyncio.to_thread(_sheet, r.json())


async def get_search_results(params: dict[str, Any]) -> list[dict[str, Any]] | None:
    name = params.get("name")
    artist = params.get("artist")
    if not name and not artist:
        return None

    query = " ".join(p for p in (name, artist) if p)

    start = time.perf_counter()
    try:
        r = await _client.get(SEARCH_URL, params={"q": query})
        r.raise_for_status()
    except httpx.HTTPError as e:
        logger.warning(
            f"[lrclib] search request failed for query={query!r}: {type(e).__name__}: {e}"
        )
        raise

    logger.info(
        f"[lrclib] fetched search results for query={query!r} in {time.perf_counter() - start:.2f}s"
    )

    songs = r.json()
    if not isinstance(songs, list):
        return None

    def result(song: dict[str, Any]) -> dict[str, Any]:
        return {
            "artist": song["artistName"],
            "id": str(song["id"]),
            "isSync": bool(song.get("syncedLyrics")),
            "name": song["name"],
            "source": "lrclib.net",
            "duration": song.get("duration"),
            # lrclib's search response already carries the full sheet, which
            # is exactly what a tap on this candidate would otherwise fetch
            # by id. Handed to the route under a leading underscore so it can
            # seed the by-remote-id cache with it; stripped before the answer
            # reaches the app. See lookup.py's _seed_sheets().
            "_lyrics": _sheet(song),
        }

    results = await asyncio.to_thread(lambda: [result(song) for song in songs])
    return order_search_results(params, results)
