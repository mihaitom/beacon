"""shared.py — search-result ranking.

Port of src/main/features/core/lyrics/shared.ts (orderSearchResults), which
uses Fuse.js. The Connect backend uses the stdlib difflib instead to avoid an
extra dependency — scores are still in the Fuse convention (0 = perfect
match, 1 = worst), so the existing MATCH_THRESHOLD = 0.55 behaves the same.
"""

import re
from difflib import SequenceMatcher
from typing import Any

# Kept in sync with package.json by scripts/sync-connect-version.mjs
# (runs via the `postversion` hook on `pnpm version`).
CONNECT_VERSION = "2.1.0"

# Shared across providers — some (e.g. SimpMusic) reject requests without one.
USER_AGENT = f"Beacon/{CONNECT_VERSION} (https://github.com/mihaitom/beacon)"


def _distance(a: str | None, b: str | None) -> float:
    """0 = identical (ignoring case), 1 = completely different."""
    if not a or not b:
        return 1.0
    return 1.0 - SequenceMatcher(None, a.lower(), b.lower()).ratio()


# A featured-artist credit: "(feat. Kimbra)", "[ft. X]" in a title, or a
# trailing " feat. X" / " featuring X" in either field.
_FEATURING = re.compile(
    r"\s*(?:[(\[]\s*(?:feat\.?|ft\.?|featuring)\s[^)\]]*[)\]]"
    r"|\s(?:feat\.?|ft\.?|featuring)\s.*$)",
    re.IGNORECASE,
)


def _without_featuring(value: str | None) -> str | None:
    """Where the featured artist is written differs from tag to tag and
    provider to provider - "Gotye feat. Kimbra" against "Gotye" with the
    credit in the title instead - and on its own that is enough to push a
    perfect match past MATCH_THRESHOLD (measured 0.57, 2026-10-20). Left
    out of the comparison on both sides."""
    if not value:
        return value
    return _FEATURING.sub("", value).strip() or value


# How far a candidate's own length may be from the track's before it is
# treated as a different recording rather than an imprecise tag. Kept the
# same as rankCandidates.ts's LENGTH_TOLERANCE_S, which lists such a
# candidate last in the picker — the automatic choice and the list have to
# agree, or the app picks something it then shows as another version.
DURATION_TOLERANCE_S = 5


def duration_rank(expected: float | None, actual: float | None) -> int:
    """0 = length matches, 1 = nothing to compare, 2 = clearly a different
    recording.

    Unknown sits between the two on purpose: a provider that returns no
    duration (NetEase's search, some SimpMusic entries) has said nothing
    about the recording, which is no reason to prefer it over a confirmed
    match — but also no reason to rank it with the ones that are provably
    the wrong edit."""
    if expected is None or actual is None:
        return 1
    return 0 if abs(expected - actual) <= DURATION_TOLERANCE_S else 2


# A leading LRC timestamp, including the trailing "-N" some sources append
# (`[00:00.00-1]`).
_TIMESTAMP = re.compile(r"^\[\d{1,3}:\d{2}(?:\.\d{1,3})?(?:-\d+)?\]")
# An LRC header tag: [ar:...], [ti:...], [offset:+200].
_METADATA_TAG = re.compile(r"^\[[a-zA-Z#][^\]]*\]$")
# Songwriter/producer credits, which several sources put at the top of a
# sheet — "作词 : ...", "Written by ...". Kept in step with parseLrc.ts's
# own pair, which decides where they are shown.
_CREDIT_PREFIX = re.compile(r"^\s*(?:[^:\s][^:]{0,29})\s:\s")
_CREDIT_BY = re.compile(
    r"^\s*(?:lyrics?|music|composed|written|arranged|produced|mixed|mastered|vocals?)\s+by\b",
    re.IGNORECASE,
)
# NetEase's stand-in for an instrumental ("纯音乐，请欣赏" - "pure music,
# please enjoy"), on a timed line of its own as if it were sung.
_PURE_MUSIC = re.compile(r"^纯音乐.*欣赏")


# How different a candidate's artist may read before it counts as somebody
# else's song. Measured against real pairs (2026-08-27): genuine matches
# that aren't caught by the containment rule below sit at 0.11 and under
# ("Massappeals"/"Mass Appeals", "Simon & Garfunkel"/"Simon and
# Garfunkel"), while the closest wrong one measured — "Massappeals" against
# "Amanda Palmer", which shares most of its letters — is 0.50.
ARTIST_TOLERANCE = 0.35


def artist_matches(expected: str | None, actual: str | None) -> bool:
    """Whether two artist names plausibly name the same act.

    Deliberately separate from the overall similarity score: a title may
    legitimately differ ("Song" vs "Song - Remastered 2011"), an artist
    much less so, and a lyric sheet by the wrong artist is the wrong song's
    words no matter how close the title reads. Exactly how "Drowning in
    Beauty" by Massappeals ended up matched to Amanda Palmer's "Drowning in
    the Sound" (2026-08-27): a 0.50 score, under the general threshold.

    Containment first, since a featured artist ("Dua Lipa" against "Dua
    Lipa, Gwen Stefani") or a dropped article ("The Weeknd" against
    "Weeknd") is the same act billed differently — and both would otherwise
    fail on distance alone."""
    if not expected or not actual:
        return True
    left, right = expected.lower(), actual.lower()
    if left in right or right in left:
        return True
    return _distance(left, right) <= ARTIST_TOLERANCE


# Per-word timing, as lrc.red sends it: "[00:58.00]<00:58.00>In <00:58.34>the
# <00:58.55>", the last mark being the end of the line.
_WORD_MARK = r"<\d{1,3}:\d{2}(?:\.\d{1,3})?>"
_WORD_TIMESTAMP = re.compile(_WORD_MARK)
_TIMED_WORD = re.compile(rf"{_WORD_MARK}\s*[^<\s]")


def has_word_timing(sheet: str | None) -> bool:
    """Whether a sheet times single words. One mark for a whole line says
    no more than the line's own timestamp."""
    return any(len(_TIMED_WORD.findall(line)) > 1 for line in (sheet or "").splitlines())


def without_word_timing(sheet: str) -> str:
    """The sheet for whoever would show the marks as text."""
    if not _WORD_TIMESTAMP.search(sheet):
        return sheet
    return "\n".join(_WORD_TIMESTAMP.sub("", line).rstrip() for line in sheet.splitlines()).strip()


def _stamp(ms: int) -> str:
    return f"{ms // 60000:02d}:{ms // 1000 % 60:02d}.{ms % 1000:03d}"


def _timed_row(start: int, end: int, words: list[tuple[int, str]]) -> str:
    """One line the way lrc.red writes it, from times in milliseconds."""
    marked = "".join(f"<{_stamp(at)}>{word}" for at, word in words)
    ends = max(end, words[-1][0])
    return f"[{_stamp(start)}]{' '.join(marked.split())} <{_stamp(ends)}>"


# One character for one, so that places stay the same.
_PLAIN_QUOTES = str.maketrans("\u2018\u2019\u02bc\u201c\u201d", "'''\"\"")


def spaced_as_in(text: str, words: list[tuple[int, str]]) -> list[tuple[int, str]]:
    """The words with what follows each in `text`, its line: some sheets have
    them without the spaces. Where they are not the line's own, those without
    any get one each, if the line has some."""
    starts = []
    after = 0
    plain = text.translate(_PLAIN_QUOTES)
    for _, word in words:
        begins = plain.find(word.strip().translate(_PLAIN_QUOTES), after)
        if begins < 0:
            glued = " " in text.strip() and not any(" " in word for _, word in words)
            return [(at, f"{word} ") for at, word in words] if glued else words
        starts.append(begins)
        after = begins + len(word.strip())
    if not starts:
        return words
    starts[0] = 0
    ends = [*starts[1:], len(text)]
    return [
        (at, text[begins:end]) for (at, _), begins, end in zip(words, starts, ends, strict=True)
    ]


# A pause shorter than this is not worth ending a line for.
_LEAST_PAUSE_MS = 1000


def with_timed_words(sheet: str, lines: list[tuple[int, int, list[tuple[int, str]]]]) -> str:
    """`sheet` with its lines replaced by the (start, end, words) the provider
    has for the same song. What those lack is kept: the credits at the top,
    and the empty lines that say nobody is singing."""
    credits, rows = [], [(start, _timed_row(start, end, words)) for start, end, words in lines]
    for raw in sheet.splitlines():
        match = _TIMESTAMP_TAG.match(raw)
        if match is None:
            continue
        text = raw[match.end() :].strip()
        if _is_credit(text):
            credits.append(raw)
        if text:
            continue
        minutes, seconds, fraction = match.groups()
        at = (int(minutes) * 60 + int(seconds)) * 1000 + int((fraction or "").ljust(3, "0")[:3])
        # The two are timed apart by a little: not in the middle of a line.
        while running := [end for start, end, _ in lines if start <= at < end]:
            at = max(running)
        if all(not at <= start < at + _LEAST_PAUSE_MS for start, _, _ in lines):
            rows.append((at, f"[{_stamp(at)}]"))
    return "\n".join([*credits, *(row for _, row in sorted(rows, key=lambda row: row[0]))])


# A leading LRC timestamp, with capture groups for parsing (parse_lyrics
# below). The same shape as _TIMESTAMP above, which has no groups.
_TIMESTAMP_TAG = re.compile(r"^\[(\d{1,3}):(\d{2})(?:\.(\d{1,3}))?(?:-\d+)?\]")


def _is_credit(text: str) -> bool:
    return bool(_CREDIT_PREFIX.match(text) or _CREDIT_BY.match(text))


def _split_off_credits(lines: list[dict]) -> list[dict]:
    """Drops the credit lines some sources put at the top of a sheet — same
    rule as parseLrc.ts's splitOffCredits: only from the front, stopping at
    the first line that is actually sung."""
    count = 0
    while count < len(lines) and _is_credit(lines[count]["text"]):
        count += 1
    return lines[count:]


def parse_lyrics(text: str) -> tuple[bool, list[dict]]:
    """LRC text -> (synced, lines), matching parseLrc.ts's parseLyrics: a
    line may carry several timestamps (a repeated chorus), untimed sheets
    come back as one line per row with time 0, and credit lines are left
    out. Used by party mode's lyrics fallback (core/party.py), so guests
    read the same lines the host's own parser would have produced. The
    timing of single words is left out."""
    text = without_word_timing(text)
    synced: list[dict] = []
    for raw in text.splitlines():
        rest = raw
        times: list[float] = []
        while True:
            match = _TIMESTAMP_TAG.match(rest)
            if match is None:
                break
            minutes = int(match.group(1))
            seconds = int(match.group(2))
            fraction = match.group(3) or ""
            # Centiseconds by convention, but 3 digits (milliseconds) in the
            # wild - pad/truncate to milliseconds either way, as the TS side
            # does.
            millis = int(fraction.ljust(3, "0")[:3] or 0)
            times.append(minutes * 60 + seconds + millis / 1000)
            rest = rest[match.end() :]
        if not times:
            continue
        text_line = rest.strip()
        synced.extend({"time": t, "text": text_line} for t in times)
    if synced:
        synced.sort(key=lambda line: line["time"])
        return True, _split_off_credits(synced)
    plain = [{"time": 0.0, "text": line.strip()} for line in text.splitlines() if line.strip()]
    return False, _split_off_credits(plain)


def has_sung_lines(text: str) -> bool:
    """Whether a lyric sheet contains any actual singing, as opposed to
    nothing but credits and metadata.

    Some sources answer with a "lyric sheet" that is only the songwriter
    and composer — NetEase does this for tracks it has no words for
    (verified 2026-08-27 on "Drowning in Beauty"), and adds its "pure
    music" line for instrumentals. Showing those as if they were the song
    is worse than admitting there are no lyrics, so /auto passes over such
    a result and /search leaves it out of the picker."""
    for raw in without_word_timing(text).splitlines():
        line = raw.strip()
        while True:
            stripped = _TIMESTAMP.sub("", line, count=1).strip()
            if stripped == line:
                break
            line = stripped
        if not line or _METADATA_TAG.match(line):
            continue
        if _CREDIT_PREFIX.match(line) or _CREDIT_BY.match(line) or _PURE_MUSIC.match(line):
            continue
        return True
    return False


def order_search_results(
    params: dict[str, Any], results: list[dict[str, Any]]
) -> list[dict[str, Any]]:
    """Rank `results` by how well they match the track: first by length,
    then synced before plain, then by title/artist similarity.

    Returns a new list of result dicts with a `score` key added (lower is
    better).

    Length leads because it is the only signal here that is about the
    *recording* rather than about its name. A radio edit, a live take and
    an album version share a title and artist exactly, and lyrics fetched
    for the wrong one of them are wrong in the way that shows: synced lines
    drift further apart the longer the song plays. A title that reads
    slightly differently, which is all `score` can see, is a far weaker
    signal than a duration that is a minute off.

    For the same reason length outranks synced-vs-plain: timed lyrics
    belonging to a different edit are worse than untimed ones belonging to
    this one.

    A result found by the track's ISRC (`_exact`, see lyrics/lrcred.py) is
    that recording by definition: it counts as a perfect name match and
    leads among results of the same length and timing."""
    name = _without_featuring(params.get("name"))
    artist = _without_featuring(params.get("artist"))
    duration = params.get("duration")

    scored = []
    for item in results:
        name_score = _distance(name, _without_featuring(item.get("name"))) if name else 0.0
        artist_score = _distance(artist, _without_featuring(item.get("artist"))) if artist else 0.0

        if item.get("_exact"):
            score = 0.0
        elif name and artist:
            score = max(name_score, artist_score)
        else:
            score = name_score or artist_score

        scored.append({**item, "score": score})

    scored.sort(
        key=lambda r: (
            duration_rank(duration, r.get("duration")),
            0 if r.get("isSync") else 1,
            0 if r.get("_exact") else 1,
            r["score"],
        )
    )
    return scored
