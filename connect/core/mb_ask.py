"""core/mb_ask.py - asking MusicBrainz about releases and recordings.

Everything goes through recommendations.mb_get(), which keeps to
MusicBrainz' one request a second for all of connect. Here a busy one is
asked again, and a release is kept for a while.
"""

import asyncio
import json
import re
import time
from collections.abc import Iterator
from contextlib import contextmanager
from contextvars import ContextVar
from weakref import WeakValueDictionary

from core import deezer, recommendations, recording_cache


class ReleaseNotFound(Exception):
    """MusicBrainz has no such release, or the text names none."""


class Unavailable(Exception):
    """MusicBrainz did not answer."""


_MBID = r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"
_MBID_RE = re.compile(_MBID)
_RELEASE_LINK_RE = re.compile(
    rf"(?:https?://)?(?:[a-z]+\.)?musicbrainz\.org/release/({_MBID})(?:[/?#].*)?"
)


def mbid(text: str) -> str:
    """`text` as an MBID, '' if it is none. What goes into a URL passes here."""
    text = text.strip().lower()
    return text if _MBID_RE.fullmatch(text) else ""


def release_id(text: str) -> str:
    """The release a pasted link or id names, '' if it names none."""
    link = _RELEASE_LINK_RE.fullmatch(text.strip().lower())
    return link.group(1) if link else mbid(text)


_RELEASE_INC = "artist-credits+recordings+labels+release-groups+isrcs+media+genres"
# The dialog asks for the same release at every changed pairing.
KEPT_SECONDS = 10 * 60
# All a page lists (tag_match._MAX_CANDIDATES), which are looked at one after another
# and then opened, and a few more.
KEPT_RELEASES = 32
releases_kept: dict[str, tuple[float, dict]] = {}
_fetching: WeakValueDictionary[str, asyncio.Lock] = WeakValueDictionary()
# MusicBrainz refuses every other request at busy times, for longer than
# mb_get() goes on asking. Here somebody is waiting for just this answer.
BUSY_PAUSES = (2.0, 4.0, 8.0)
_from_disk: ContextVar[bool] = ContextVar("from_disk", default=False)


@contextmanager
def from_disk() -> Iterator[None]:
    """Takes answers from recording_cache in here, and keeps new ones there.
    For looking up many albums, which takes hours. Whoever searches for one by
    hand may just have corrected it at MusicBrainz, and gets it as it is now."""
    token = _from_disk.set(True)
    try:
        yield
    finally:
        _from_disk.reset(token)


async def ask(path: str, params: dict[str, str]) -> dict | None:
    """None when there is no such entity."""
    if not _from_disk.get():
        return await _ask_now(path, params)
    key = f"{path}?{json.dumps(params, sort_keys=True)}"
    kept = await asyncio.to_thread(recording_cache.read, [key])
    if key in kept:
        return kept[key]
    answer = await _ask_now(path, params)
    if answer and (answer.get("releases") == [] or answer.get("recordings") == []):
        answer = None  # a search that found nothing
    await asyncio.to_thread(recording_cache.write, {key: answer})
    return answer


async def _ask_now(path: str, params: dict[str, str]) -> dict | None:
    for pause in (*BUSY_PAUSES, None):
        try:
            data = await recommendations.mb_get(path, params)
        except recommendations.MbNotFound:
            return None
        if isinstance(data, dict):
            return data
        if pause is not None:
            await asyncio.sleep(pause)
    raise Unavailable(path)


def kept_release(id: str) -> dict | None:
    at, release = releases_kept.get(id, (0.0, None))
    return release if release and time.monotonic() - at < KEPT_SECONDS else None


async def fetch_release(id: str) -> dict:
    """The release with everything fields() needs. Raises ReleaseNotFound."""
    if not mbid(id):
        raise ReleaseNotFound(id)
    # A second question for the same one waits, and finds it kept.
    lock = _fetching.setdefault(id, asyncio.Lock())
    async with lock:
        kept = kept_release(id)
        if kept:
            return kept
        release = await ask(f"release/{id}", {"inc": _RELEASE_INC})
        if release is None or not release.get("id"):
            raise ReleaseNotFound(id)
        # Also by the id it has now, if it was merged into another.
        for name in {id, release["id"]}:
            releases_kept.pop(name, None)
            releases_kept[name] = (time.monotonic(), release)
        while len(releases_kept) > KEPT_RELEASES:
            del releases_kept[next(iter(releases_kept))]
        return release


def kept_release_group(id: str) -> str:
    """The release group of a release asked for a moment ago, or ''."""
    return ((kept_release(id) or {}).get("release-group") or {}).get("id") or ""


def words_query(text: str) -> str:
    """The words of a name, all wanted but in any order, longer ones also
    with a letter wrong: a misspelt album is just what needs correcting.
    Folded to letters and digits, which leaves nothing of the query language
    in them."""
    words = deezer.plain(text).split()[:20]
    return " AND ".join(
        f"{word}~1" if len(word) > 3 else recommendations.phrase(word) for word in words
    )
