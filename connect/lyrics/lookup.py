"""lyrics/lookup.py - finding a song's lyrics across the providers, cached.

Answers are cached in memory (see _cache below). Every one of them costs
requests to third-party services - one search per provider plus a fetch for a
single song - and those are requests that carry this deployment's listening
habits off it, so not making them twice matters here for more than speed:
one shared cache means a second device, a second person and a browser that
reloaded are all answered without any provider hearing about it
again. The browser keeps its own copy too (src/renderer/src/stores/
lyrics.ts); this is what makes that copy cheap to rebuild and what covers
every client at once.

Same shape as routes/coverart.py's and radio.py's caches - an LRU bounded by
what it actually holds, a long life for an answer and a short one for "there
is nothing", and one in-flight lookup per key so a burst asks once.

Used by routes/lyrics.py, party mode, the DJ mix and the account's own apps.
"""

from __future__ import annotations

import asyncio
import json
import logging
import statistics
import time
from collections import OrderedDict
from collections.abc import Iterator
from contextlib import contextmanager
from contextvars import ContextVar
from difflib import SequenceMatcher
from typing import TYPE_CHECKING, Any

from . import (
    ACTIVE_SOURCES,
    DISABLED_SOURCES,
    NO_LYRICS,
    LyricSource,
    artist_matches,
    has_sung_lines,
    lastwave,
    lrclib,
    lrcred,
    netease,
    order_search_results,
    simpmusic,
)
from .shared import duration_rank, has_word_timing, parse_lyrics, without_word_timing

if TYPE_CHECKING:
    from core.lyrics_sheets import Sheet
    from core.mix_engine import MixItem

logger = logging.getLogger("connect.lyrics")

# Mirrors src/shared/types/domain-types.ts LyricSource — Genius is not
# implemented here (HTML scraping needs extra deps in the PyInstaller build),
# but the response shape stays compatible with the frontend, which just
# iterates over whatever keys are present.
SEARCH_FETCHERS = {
    LyricSource.LRCLIB: lrclib.get_search_results,
    LyricSource.LRCRED: lrcred.get_search_results,
    LyricSource.SIMPMUSIC: simpmusic.get_search_results,
    LyricSource.NETEASE: netease.get_search_results,
    LyricSource.LASTWAVE: lastwave.get_search_results,
}
GET_FETCHERS = {
    LyricSource.LRCLIB: lrclib.get_lyrics_by_song_id,
    LyricSource.LRCRED: lrcred.get_lyrics_by_song_id,
    LyricSource.SIMPMUSIC: simpmusic.get_lyrics_by_song_id,
    LyricSource.NETEASE: netease.get_lyrics_by_song_id,
    LyricSource.LASTWAVE: lastwave.get_lyrics_by_song_id,
}

# Who times single words, the most precise first: held against where the
# voice sets in, in the audio of eleven songs, lrc.red was closest in nine and
# lrclib furthest off in all, by about 0.2s a word (2027-01-01). Lastwave has
# mostly lrclib's, for more requests. Asked for a second sheet when the best match has no word
# times or less precise ones (see _with_words()).
WORD_TIMING_SOURCES = [
    LyricSource.LRCRED,
    LyricSource.NETEASE,
    LyricSource.LRCLIB,
    LyricSource.LASTWAVE,
]

# Same as getRemoteLyrics' matchThreshold in index.ts.
MATCH_THRESHOLD = 0.55

# Each of these is a request to a provider for a sheet that may not be used.
# Of every source.
_MOST_RIVALS = 3
_MOST_CHECKED_FOR_TIMES = 5

# How long a found answer is kept. Lyrics for a given recording do not
# change, and the identity of the request (title, artist, album, length,
# which providers were asked) already covers everything that would make the
# answer different — so this is long, and mostly a bound on memory rather
# than on staleness.
_CACHE_TTL = 30 * 86400.0

# How long "nothing found" is kept. Far shorter, and deliberately the same
# day the browser's own cache uses for the same answer (see
# NEGATIVE_TTL_MS in stores/lyrics.ts): a song missing from every provider
# today may well be added tomorrow, and a mistagged file that gets fixed
# should not keep being answered from a lookup made under the old tags.
_NEGATIVE_CACHE_TTL = 86400.0

# Lyrics are text — a few kilobytes each, where a cover is tens. This holds
# a very large listening history and still costs less memory than a single
# screenful of artwork. A search briefly adds a whole result list's worth of
# sheets (see _seed_sheets), but those expire with the track they were
# searched for, so they don't accumulate.
_CACHE_MAX_BYTES = 8 * 1024 * 1024

# How long a sheet that came along with a search stays reachable by its id,
# when the track has no known length to go by. See _prefill_ttl().
_PREFILL_FALLBACK_TTL = 10 * 60.0

_CacheKey = tuple
_cache: OrderedDict[_CacheKey, tuple[float, Any]] = OrderedDict()
_cache_bytes = 0
# One in-flight lookup per key, so the same song asked for by two devices at
# the same moment is searched for once.
_inflight: dict[_CacheKey, asyncio.Task] = {}


def _sizeof(key: _CacheKey, value: Any) -> int:
    """What one entry costs. The key counts as well as the value, and
    deliberately so: a remembered "this song has nothing" is four bytes of
    value against a key carrying a title, an artist, an album and a provider
    list, so charging only for the value would leave a cache made entirely
    of misses growing without limit no matter what the budget says."""
    try:
        return len(str(key)) + len(json.dumps(value, default=str))
    except Exception:
        return len(str(key))


def _cache_drop(key: _CacheKey) -> None:
    global _cache_bytes
    entry = _cache.pop(key, None)
    if entry is not None:
        _cache_bytes -= _sizeof(key, entry[1])


def _cache_get(key: _CacheKey) -> tuple[bool, Any]:
    """(whether this key is cached at all, what it resolved to) — separate,
    since a cached "no lyrics anywhere" is a real answer and is also None."""
    entry = _cache.get(key)
    if entry is None:
        return False, None
    expires, value = entry
    if time.monotonic() >= expires:
        _cache_drop(key)
        return False, None
    _cache.move_to_end(key)
    return True, value


def _cache_put(key: _CacheKey, value: Any, ttl: float | None = None) -> None:
    global _cache_bytes
    _cache_drop(key)
    if ttl is None:
        ttl = _NEGATIVE_CACHE_TTL if _is_empty(value) else _CACHE_TTL
    _cache[key] = (time.monotonic() + ttl, value)
    _cache_bytes += _sizeof(key, value)
    while _cache_bytes > _CACHE_MAX_BYTES and len(_cache) > 1:
        _cache_drop(next(iter(_cache)))


def _is_empty(value: Any) -> bool:
    """Whether this counts as "nothing was found" for the TTL above — None
    for /auto and /by-remote-id, and a set of per-source lists with nothing
    in any of them for /search."""
    if not value:
        return True
    if isinstance(value, dict) and all(isinstance(v, list) for v in value.values()):
        return not any(value.values())
    return False


# What a lookup that could not actually be carried out answers with —
# distinct from "asked, and there are no lyrics", which is a real result.
# The two must not be confused anywhere: telling a caller "this song has no
# lyrics" because a provider happened to be unreachable is an answer it will
# remember, on both sides of the wire (see stores/lyrics.ts, which caches a
# miss for a day), so a five-second outage would leave songs blank long
# after it ended. routes/lyrics.py turns this into a 503, which the frontend
# treats as the transient failure it is.
UNAVAILABLE = object()


class Unavailable(Exception):
    """UNAVAILABLE, from the lookups that answer with lines."""


_turns: ContextVar[asyncio.Semaphore | None] = ContextVar("lyrics_turns", default=None)


@contextmanager
def in_turns(turns: asyncio.Semaphore) -> Iterator[None]:
    """Lookups in here wait for their turn before they ask a provider. What is
    cached, or on its way for somebody else, does not wait."""
    token = _turns.set(turns)
    try:
        yield
    finally:
        _turns.reset(token)


async def _lookup(key: _CacheKey, produce) -> Any:
    """`produce` returns (answer, whether it is worth remembering). An
    answer that only came out empty because a provider was unreachable is
    not worth remembering *and* is not an answer — it comes back as
    UNAVAILABLE rather than as "nothing found"."""
    hit, value = _cache_get(key)
    if hit:
        return value
    turns = _turns.get()
    if turns and key not in _inflight:
        # Waited for out here, so that nobody else joins a lookup in a queue.
        async with turns:
            return await _ask(key, produce)
    return await _ask(key, produce)


async def _ask(key: _CacheKey, produce) -> Any:
    hit, value = _cache_get(key)
    if hit:
        return value

    async def run() -> Any:
        # Deliberately returns rather than raises, so a caller that walks
        # away (a disconnected client) leaves a task that still finishes and
        # still fills the cache, instead of one whose exception nobody
        # retrieves.
        try:
            answer, worth_keeping = await produce()
        except Exception:
            logger.exception(f"[lyrics] lookup for {key[0]} failed")
            return UNAVAILABLE
        finally:
            _inflight.pop(key, None)
        if worth_keeping:
            _cache_put(key, answer)
            return answer
        # Not worth keeping and empty: every provider that was asked failed,
        # so there is no answer here at all. A *partial* result (one
        # provider answered, another didn't) is still an answer worth
        # showing — it just isn't one worth storing.
        return UNAVAILABLE if _is_empty(answer) else answer

    task = _inflight.get(key)
    if task is None:
        task = asyncio.ensure_future(run())
        _inflight[key] = task
    # Shielded: one client giving up must not cancel the lookup the others
    # are still waiting on.
    return await asyncio.shield(task)


def _key(endpoint: str, params: dict, wanted: list[LyricSource]) -> _CacheKey:
    """What makes two lookups the same one. The providers are part of it,
    not just the song: asking lrclib alone and asking all of them are
    different questions with legitimately different answers, and the
    frontend changes that set from Settings.

    So is having an ISRC, which finds songs a title does not. Party mode's
    fallback (auto_for_party) and the DJ mix ask without one, and get what was
    found with it instead of asking twice."""
    song = (
        endpoint,
        params["name"],
        params["artist"],
        params["album"],
        params["duration"],
        tuple(sorted(s.value for s in wanted)),
    )
    with_isrc = (*song, True)
    known = _cache_get(with_isrc)[0] or with_isrc in _inflight
    return with_isrc if params.get("isrc") or known else (*song, False)


def reset_cache() -> None:
    """Test seam — the cache outlives any one request, so a test that
    doesn't clear it is answered by the previous one's fixtures."""
    global _cache_bytes
    _cache.clear()
    _cache_bytes = 0
    _inflight.clear()


def parse_sources(sources: str | None) -> list[LyricSource]:
    if not sources:
        return list(ACTIVE_SOURCES)

    parsed = []
    for raw in sources.split(","):
        try:
            parsed.append(LyricSource(raw.strip()))
        except ValueError:
            continue
    # A disabled source is dropped like an unknown one: an app that still
    # has it stored in its selection must not reach it through here.
    parsed = [source for source in parsed if source not in DISABLED_SOURCES]
    return parsed or list(ACTIVE_SOURCES)


def _fmt_sources(sources: list[LyricSource]) -> str:
    return ",".join(s.value for s in sources)


def _prefill_ttl(duration: float | None) -> float:
    """How long a sheet that came along with a search stays reachable by its
    id: roughly the track's own length.

    The picker is a per-track thing — the frontend drops its candidate list
    when the song changes, and a tap after that runs a fresh lookup anyway —
    so there is no point keeping a whole search's worth of sheets for the
    long _CACHE_TTL. That would only make the LRU evict answers playback
    still needs. A track with no known length falls back to a short bound."""
    if duration and duration > 0:
        return float(duration)
    return _PREFILL_FALLBACK_TTL


def _seed_sheets(
    source: LyricSource, found: list[dict[str, Any]] | None, ttl: float
) -> list[dict[str, Any]] | None:
    """Moves any sheets the provider's search already returned into the
    by-remote-id cache, and hands the results back without them.

    The picker exists to try candidates until one fits, so a tap is exactly
    the moment a second request would otherwise be made for a sheet that was
    already in hand: lrclib's search response carries one (see
    lyrics/lrclib.py), the others' were fetched by _fetch_missing_sheets().
    The sheets must not travel on to the app, whose candidate list is
    deliberately metadata only - nor must anything else a provider handed
    over under a leading underscore. `hasWords` tells the picker which of
    them time every word.
    """
    if not found:
        return found
    cleaned = []
    for item in found:
        sheet = item.get("_lyrics")
        if sheet:
            _cache_put(("by-remote-id", source.value, item["id"]), sheet, ttl)
        public = {k: v for k, v in item.items() if not k.startswith("_")}
        cleaned.append({**public, "hasWords": has_word_timing(sheet)})
    return cleaned


async def _fetch_missing_sheets(source: LyricSource, found: list[dict[str, Any]]) -> bool:
    """Fetches the sheet for every candidate whose search result came
    without one, so the picker can leave out the ones that have no words.
    NetEase's search covers its whole catalogue, not only songs it has
    lyrics for: most hits for an instrumental act come back empty, credits
    only or with a "pure music" line (sampled 2026-10-11).

    Returns whether every fetch got an answer. A candidate whose fetch
    failed stays in, still unchecked - it may well have words."""

    async def fetch(item: dict[str, Any]) -> bool:
        try:
            sheet = await GET_FETCHERS[source](item["id"])
        except Exception as e:
            logger.warning(f"[search] fetch {source} {item['id']}: {e}")
            return False
        item["_lyrics"] = sheet
        # Settles an "unknown" from a search that carried no sheet.
        if sheet and item.get("isSync") is None:
            item["isSync"] = parse_lyrics(sheet)[0]
        return True

    unchecked = [item for item in found if "_lyrics" not in item]
    return all(await asyncio.gather(*(fetch(item) for item in unchecked)))


def _may_have_words(item: dict[str, Any]) -> bool:
    """False only for a candidate whose sheet is known and has no sung
    line in it."""
    if "_lyrics" not in item:
        return True
    sheet = item["_lyrics"]
    return bool(sheet) and has_sung_lines(sheet)


async def _do_search(
    params: dict, wanted: list[LyricSource]
) -> tuple[dict[str, list[dict[str, Any]]], bool]:
    name, artist = params["name"], params["artist"]
    logger.info(f"[search] name={name!r} artist={artist!r} sources={_fmt_sources(wanted)}")

    prefill_ttl = _prefill_ttl(params.get("duration"))

    async def ask(source: LyricSource) -> tuple[list[dict[str, Any]], bool]:
        found = await SEARCH_FETCHERS[source](params)
        reachable = True
        if found:
            reachable = await _fetch_missing_sheets(source, found)
            found = [item for item in found if _may_have_words(item)]
        return _seed_sheets(source, found, prefill_ttl) or [], reachable

    # All at once: one that hangs must not hold up the rest.
    answers = await asyncio.gather(*(ask(source) for source in wanted), return_exceptions=True)
    results: dict[str, list[dict[str, Any]]] = {}
    reachable = True
    for source, answer in zip(wanted, answers, strict=True):
        if isinstance(answer, BaseException):
            logger.warning(f"[search] {source}: {answer}")
            answer = [], False
        results[source.value], answered = answer
        reachable = reachable and answered

    total = sum(len(v) for v in results.values())
    logger.info(f"[search] name={name!r} artist={artist!r} -> {total} result(s)")
    # A partial answer is not one to keep: whatever the reachable providers
    # returned is fine to show now, but caching it would hide the missing
    # provider's results for as long as the entry lives.
    return results, reachable


def _acceptable(candidate: dict[str, Any], params: dict) -> bool:
    # Another version of the song: no lyrics are better than those running off
    # the music. The picker still offers it.
    if duration_rank(params["duration"], candidate.get("duration")) == 2:
        return False
    # Checked separately from the score, which is lenient enough to let a
    # different act through on a similar title - see artist_matches(). An
    # ISRC match is this recording however its artist is billed.
    return candidate["score"] <= MATCH_THRESHOLD and bool(
        candidate.get("_exact") or artist_matches(params["artist"], candidate.get("artist"))
    )


def _precision(source: str) -> int:
    """A source's place among those that time words, 0 being the best."""
    names = [timing.value for timing in WORD_TIMING_SOURCES]
    return names.index(source) if source in names else len(names)


def _may_time_words(candidate: dict[str, Any]) -> bool:
    if "_lyrics" in candidate:
        return has_word_timing(candidate["_lyrics"])
    return candidate.get("_times_words", True)


def _word_timed_rivals(
    ranked: list[dict[str, Any]], best: dict[str, Any], params: dict, timed: bool
) -> list[dict[str, Any]]:
    """The candidates that may time every word, the most precise source first,
    and have a length that fits as well as that of `best`; for one that is
    `timed` itself only those of a more precise source. Whether they are the same recording is for their
    lines to say (_timed_alike()), not for how close the title reads: "Song!"
    is one, and the first hit may have no word times where the second does."""
    rank = duration_rank(params["duration"], best.get("duration"))
    worst = _precision(best["source"]) if timed else len(WORD_TIMING_SOURCES)
    rivals = []
    for source in WORD_TIMING_SOURCES[:worst]:
        fitting = [
            r
            for r in ranked
            if r is not best
            and r["source"] == source.value
            and _may_time_words(r)
            and duration_rank(params["duration"], r.get("duration")) == rank
            and _acceptable(r, params)
        ]
        rivals += fitting[:_MOST_RIVALS]
    return rivals


async def _usable_sheet(candidate: dict[str, Any]) -> tuple[str | None, bool]:
    """(a candidate's sheet if it has words to sing, whether its provider
    answered)."""
    source = LyricSource(candidate["source"])
    # A sheet the search already carried is the same one the by-id fetch
    # would return, so it is used as-is rather than asked for twice - also
    # where it says there are none.
    lyrics = candidate.get("_lyrics")
    if "_lyrics" not in candidate:
        try:
            lyrics = await GET_FETCHERS[source](candidate["id"])
        except Exception as e:
            logger.warning(f"[auto] fetch {source}: {e}")
            return None, False
    if not lyrics:
        logger.info(f"[auto] {candidate['name']!r} from {source}: no lyrics body, next")
        return None, True
    if not has_sung_lines(lyrics):
        logger.info(f"[auto] {candidate['name']!r} from {source}: credits only, next")
        return None, True
    return lyrics, True


def _match(candidate: dict[str, Any], lyrics: str | None) -> dict[str, Any]:
    return {
        "artist": candidate["artist"],
        "id": candidate["id"],
        "lyrics": lyrics,
        "name": candidate["name"],
        "source": candidate["source"],
    }


async def _do_auto(params: dict, wanted: list[LyricSource]) -> tuple[dict[str, Any] | None, bool]:
    """{"best": the match, "rivals": see _word_timed_rivals(), ...}, or None.
    All in one answer, so that asking with and without word timing searches
    the providers only once."""
    name, artist, album = params["name"], params["artist"], params["album"]
    logger.info(
        f"[auto] name={name!r} artist={artist!r} album={album!r} sources={_fmt_sources(wanted)}"
    )

    all_results: list[dict[str, Any]] = []
    # Whether every provider this asked actually answered. A "no lyrics"
    # produced while one of them was unreachable says nothing about the
    # song, so it is deliberately not remembered — same reasoning as
    # stores/lyrics.ts's own "deliberately not cached" for a failed request.
    reachable = True
    words_unknown = False
    answers = await asyncio.gather(
        *(SEARCH_FETCHERS[source](params) for source in wanted), return_exceptions=True
    )
    for source, found in zip(wanted, answers, strict=True):
        if isinstance(found, BaseException):
            logger.warning(f"[auto] {source}: {found}")
            reachable = False
            words_unknown = words_unknown or source in WORD_TIMING_SOURCES
        elif found:
            all_results.extend(found)

    if not all_results:
        logger.info(f"[auto] name={name!r} artist={artist!r} -> no search results")
        return None, reachable

    ranked = order_search_results(params, all_results)
    # The first candidate whose *name* is close enough, not simply the
    # first one: ranking leads with the recording's length now (see
    # order_search_results), so the top entry can be one that matches this
    # exact edit while being titled differently enough to fail the
    # threshold — in which case the next one down may still be a perfectly
    # good match. Checking only the top entry used to throw the whole
    # search away in that case.
    best = next((r for r in ranked if r["score"] <= MATCH_THRESHOLD), None)
    if best is None:
        closest = min(ranked, key=lambda r: r["score"])
        logger.info(
            f"[auto] name={name!r} artist={artist!r} -> best match "
            f"{closest['name']!r}/{closest['artist']!r} match={(1 - closest['score']) * 100:.0f}% "
            f"below threshold {(1 - MATCH_THRESHOLD) * 100:.0f}%, discarding"
        )
        return None, reachable

    # Walks down the acceptable candidates rather than standing or falling
    # with the first: a match can be the right song and still come back
    # with no usable words — an empty body, or a "lyric sheet" that is
    # nothing but the songwriter credits (see has_sung_lines). Those are
    # skipped in favour of the next candidate, which may well be the same
    # song from a different source.
    #
    # One without times is only settled on once those whose search did not say
    # whether they have any were looked at: ranked as if they had none, they
    # come after it.
    chosen: tuple[dict[str, Any], str] | None = None
    checked = 0
    for candidate in ranked:
        # Skipped, not the end of the walk: the ranking is by length first,
        # not by score, so an acceptable candidate can sit below one that
        # isn't.
        if candidate["score"] > MATCH_THRESHOLD:
            continue
        if not _acceptable(candidate, params):
            logger.info(
                f"[auto] {candidate['name']!r} by {candidate.get('artist')!r}: "
                "other artist or version, next"
            )
            continue
        if chosen:
            fits_worse = duration_rank(params["duration"], candidate.get("duration")) > (
                duration_rank(params["duration"], chosen[0].get("duration"))
            )
            if fits_worse or checked == _MOST_CHECKED_FOR_TIMES:
                break
            if candidate.get("isSync") is False:
                continue
            checked += 1
        lyrics, answered = await _usable_sheet(candidate)
        reachable = reachable and answered
        if not lyrics:
            continue
        synced = parse_lyrics(lyrics)[0]
        if chosen and not (
            synced and (candidate["score"] <= chosen[0]["score"] or _timed_alike(chosen[1], lyrics))
        ):
            # A title less close could be another song of theirs; the same
            # lines say it is not.
            continue
        chosen = candidate, lyrics
        if synced:
            break

    if chosen:
        candidate, lyrics = chosen
        logger.info(
            f"[auto] name={name!r} artist={artist!r} -> found via {candidate['source']} "
            f"(match={(1 - candidate['score']) * 100:.0f}%)"
        )
        synced = parse_lyrics(lyrics)[0]
        timed = has_word_timing(lyrics)
        rivals = _word_timed_rivals(ranked, candidate, params, timed) if synced else []
        # Whoever did not answer may have had the times this one lacks.
        unknown = not timed and (words_unknown if synced else not reachable)
        return {
            "best": _match(candidate, lyrics),
            "synced": synced,
            "rivals": [_match(rival, rival.get("_lyrics")) for rival in rivals],
            "length_fits": duration_rank(params["duration"], candidate.get("duration")) == 0,
            "words_unknown": unknown,
            # Found - a provider that failed cannot make the words any less
            # correct. Only better times may still be out there then.
        }, not unknown

    logger.info(f"[auto] name={name!r} artist={artist!r} -> no candidate had usable lyrics")
    return None, reachable


async def search(params: dict, wanted: list[LyricSource]) -> Any:
    """Every provider's candidates for a song, or UNAVAILABLE."""
    return await _lookup(_key("search", params, wanted), lambda: _do_search(params, wanted))


async def auto(params: dict, wanted: list[LyricSource], words: bool = False) -> Any:
    """The best match's lyrics, None for none, or UNAVAILABLE. With `words`
    a sheet that times every word is preferred among equally good ones, and
    keeps its marks; "wordsUnknown" says that one could not be looked for."""
    found = await _lookup(_key("auto", params, wanted), lambda: _do_auto(params, wanted))
    if found is UNAVAILABLE or not found:
        return found
    if words:
        return await _with_words(found)
    return {**found["best"], "lyrics": without_word_timing(found["best"]["lyrics"])}


# Two people's timing of the same recording was within 0.25s of each other in
# nine of ten songs; the tenth, another version of the same length, 2s off.
_TIMED_ALIKE_S = 0.5
_LEAST_LINES_COMPARED = 3


def _shared_lines(one: str, other: str) -> list[tuple[dict, dict]]:
    """The lines both sheets have, in order."""
    lines, others = parse_lyrics(one)[1], parse_lyrics(other)[1]

    def letters(sheet: list[dict]) -> list[str]:
        return ["".join(filter(str.isalnum, line["text"].casefold())) for line in sheet]

    alike = SequenceMatcher(None, letters(lines), letters(others), autojunk=False)
    return [
        (lines[block.a + i], others[block.b + i])
        for block in alike.get_matching_blocks()
        for i in range(block.size)
        if lines[block.a + i]["text"]
    ]


def _timed_alike(one: str, other: str) -> bool:
    """Whether the lines both sheets have begin at the same time. An equal
    length alone does not make it the same version of a song. Where `one` has
    no times, having the same lines has to do."""
    shared = _shared_lines(one, other)
    if len(shared) < _LEAST_LINES_COMPARED:
        return False
    if not parse_lyrics(one)[0]:
        return True
    apart = statistics.median(theirs["time"] - ours["time"] for ours, theirs in shared)
    return abs(apart) <= _TIMED_ALIKE_S


# Lastwave has lrclib's sheets, so the two agreeing says nothing.
_SAME_ORIGIN = {LyricSource.LASTWAVE.value, LyricSource.LRCLIB.value}


def _independent(one: str, other: str) -> bool:
    return one != other and not {one, other} <= _SAME_ORIGIN


async def _with_words(found: dict[str, Any]) -> dict[str, Any]:
    """The best match, or a rival that times its words and fits it. Where two
    rivals from different origins agree with each other and not with the best
    match, it is that one that is off ("Yellow" by 2.3s, 2027-01-01)."""
    unknown = found["words_unknown"]
    refused: list[dict[str, Any]] = []
    for rival in found["rivals"]:
        sheet = await _sheet_of(rival)
        if sheet is UNAVAILABLE:
            unknown = True
            continue
        if not has_word_timing(sheet) or not has_sung_lines(sheet):
            continue
        if not _timed_alike(found["best"]["lyrics"], sheet):
            for other in refused:
                if _independent(other["source"], rival["source"]) and _timed_alike(
                    other["lyrics"], sheet
                ):
                    logger.info(
                        f"[auto] {other['name']!r} from {other['source']} instead: "
                        f"{rival['source']} times it the same"
                    )
                    return other
            refused.append({**rival, "lyrics": sheet})
            logger.info(
                f"[auto] {rival['name']!r} from {rival['source']}: timed differently, not taken"
            )
            continue
        logger.info(f"[auto] {rival['name']!r} from {rival['source']} instead: times every word")
        return {**rival, "lyrics": sheet}
    return {**found["best"], "wordsUnknown": unknown}


async def words_instead(params: dict, wanted: list[LyricSource], source: str, id: str) -> Any:
    """A sheet with better times that can take the place of the one a listener
    already has: one that times every word, or for one without any times, one
    that has them. The same sheet once more where its source times its words
    by now and no more precise one fits. None where there is none, UNAVAILABLE where that could not
    be found out. Stricter than auto(), as theirs has been fine so far: the
    length has to be known to fit, and the lines are compared with their
    sheet, not with today's best match."""
    found = await _lookup(_key("auto", params, wanted), lambda: _do_auto(params, wanted))
    if found is UNAVAILABLE or not found:
        return found
    nothing = UNAVAILABLE if found["words_unknown"] else None
    theirs = await by_remote_id(source, id, words=True)
    if theirs is UNAVAILABLE or not theirs:
        return theirs
    timed = has_word_timing(theirs)
    if timed:
        nothing = {
            "artist": params["artist"],
            "id": id,
            "lyrics": theirs,
            "name": params["name"],
            "source": source,
        }
    if not found["length_fits"]:
        return nothing
    matches = [*found["rivals"], *([found["best"]] if found["synced"] else [])]
    matches = [
        match
        for match in matches
        if (match["source"], match["id"]) != (source, id)
        and not (timed and _precision(match["source"]) >= _precision(source))
    ]
    without_times = not parse_lyrics(theirs)[0]
    for match in matches:
        sheet = await _sheet_of(match)
        if sheet is UNAVAILABLE:
            nothing = nothing or UNAVAILABLE
            continue
        if not sheet or not has_sung_lines(sheet):
            continue
        if not has_word_timing(sheet) and not (without_times and parse_lyrics(sheet)[0]):
            continue
        if _timed_alike(theirs, sheet):
            logger.info(f"[words] {match['name']!r}: from {match['source']} instead of {source}")
            return {**match, "lyrics": sheet}
        logger.info(f"[words] {match['name']!r}: does not fit the sheet from {source}, not taken")
    return nothing


async def _sheet_of(match: dict[str, Any]) -> Any:
    return match["lyrics"] or await by_remote_id(match["source"], match["id"], words=True)


async def by_remote_id(source: str, id: str, words: bool = False) -> Any:
    """One provider's lyrics by its own id, or UNAVAILABLE. Cached as the
    provider sent them; without `words` the timing of single words is taken
    out on the way."""
    sheet = await _lookup(("by-remote-id", source, id), lambda: _do_by_remote_id(source, id))
    if words or not isinstance(sheet, str):
        return sheet
    return without_word_timing(sheet)


async def auto_for_party(song: dict, sources: list[LyricSource]) -> dict | None:
    """The auto lyrics match for a song, parsed into {synced, lines}: for
    party mode's fallback (core/party.py) when the host's window has not
    named the song's lyrics, and for the account's own apps
    (routes/device_link.py). Reuses the same cache as /lyrics/auto, so the
    host's own window looking the song up costs nothing extra. `sources` are
    the ones the account allows (core/lookups_allowed.py). Raises Unavailable
    where the song could not be looked up."""
    if not sources:
        return None
    duration = song.get("duration")
    params = {
        "name": song.get("title"),
        "artist": song.get("artist"),
        "album": song.get("album"),
        # Coerced to float so the cache key matches what /lyrics/auto built
        # for the same song (its `duration` query parameter arrives as a
        # float), and the two lookups share one entry rather than asking
        # the providers twice.
        "duration": float(duration) if duration is not None else None,
        "isrc": song.get("isrc"),
    }
    # With words, though they are not passed on: it is how the host's window
    # asks, and may end at another sheet.
    result = await auto(params, sources, words=True)
    if result is UNAVAILABLE:
        raise Unavailable
    if not result:
        return None
    synced, lines = parse_lyrics(result["lyrics"])
    if not lines:
        return None
    sheet = {"source": result["source"], "id": result["id"]}
    return {"synced": synced, "lines": lines, "sheet": sheet}


async def sheet_for_apps(sheet: Sheet | None, sources: list[LyricSource]) -> dict | None:
    """A sheet an account has settled on (core/lyrics_sheets.py), in
    auto_for_party()'s shape. None where its source is switched off or has it
    no more, Unavailable where that could not be asked."""
    if sheet is None or sheet["source"] not in {source.value for source in sources}:
        return None
    raw = await by_remote_id(sheet["source"], sheet["id"])
    if raw is UNAVAILABLE:
        raise Unavailable
    synced, lines = parse_lyrics(raw or "")
    if not lines:
        return None
    settled = {"source": sheet["source"], "id": sheet["id"]}
    return {"synced": synced, "lines": lines, "sheet": settled}


async def lyrics_for_apps(
    sheet: Sheet | None, song: dict, sources: list[LyricSource]
) -> dict | None:
    """What another app gets for a song: the sheet the account has settled on,
    or else the automatic match. Raises Unavailable where there may be some
    that could not be asked for."""
    if sheet and sheet["picked"] and sheet["source"] == NO_LYRICS:
        return None
    unavailable = False
    try:
        found = await sheet_for_apps(sheet, sources)
    except Unavailable:
        found, unavailable = None, True
    if found is None and song.get("title") and song.get("artist"):
        found = await auto_for_party(song, sources)
    if found is None and unavailable:
        raise Unavailable
    return found


async def first_sung_line(item: MixItem, sources: list[LyricSource]) -> float | None:
    """Where `item`'s singing starts: its first synced lyric line, by the
    same lookup and cache as /lyrics/auto - None for a song without synced
    lyrics. What a DJ mix ends on (core/transition_planner.py)."""
    if not sources or not item.title or not item.artist:
        return None
    params = {
        "name": item.title,
        "artist": item.artist,
        "album": item.album,
        "duration": float(item.duration) if item.duration else None,
    }
    result = await auto(params, sources)
    if result is UNAVAILABLE or not result:
        return None
    synced, lines = parse_lyrics(result["lyrics"])
    sung = [line["time"] for line in lines if line["text"]]
    return float(sung[0]) if synced and sung else None


async def _do_by_remote_id(source: str, id: str) -> tuple[str | None, bool]:
    logger.info(f"[by-remote-id] source={source!r} id={id!r}")
    try:
        src = LyricSource(source)
    except ValueError:
        src = None
    if src is None or src in DISABLED_SOURCES:
        logger.warning(f"[by-remote-id] unknown or disabled source: {source!r}")
        # Neither becomes askable without a restart, so this is worth
        # remembering.
        return None, True

    try:
        result = await GET_FETCHERS[src](id)
    except Exception as e:
        logger.warning(f"[by-remote-id] {src}: {e}")
        return None, False

    logger.info(
        f"[by-remote-id] source={source!r} id={id!r} -> {'found' if result else 'no lyrics'}"
    )
    return result, True
