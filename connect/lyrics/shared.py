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
CONNECT_VERSION = "2.2.0"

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


# "Help! - Remastered 2009", "Heroes - 2017 Remaster", "Song (Remastered)".
# Only where nothing else is said: "(Live / Remastered)" is another recording.
_REMASTER_NOTE = (
    r"(?:\d{4}\s+)?(?:digital(?:ly)?\s+)?remaster(?:ed)?(?:\s+(?:in\s+)?\d{4})?(?:\s+version)?"
)
_REMASTER = re.compile(
    rf"\s*(?:[(\[]\s*{_REMASTER_NOTE}\s*[)\]]|\s[-\u2013]\s+{_REMASTER_NOTE}\s*$)",
    re.IGNORECASE,
)


def _plain_title(value: str | None) -> str | None:
    """A title without what says nothing about its words."""
    title = _without_featuring(value)
    if not title:
        return title
    return _REMASTER.sub("", title).strip() or title


# "Song (Instrumental)", "Song - Instrumental Version"; not "Instrumental Illness".
_INSTRUMENTAL_NOTE = re.compile(r"(?:[(\[]|\s[-\u2013]\s)[^)\]]*\binstrumental\b", re.IGNORECASE)


def _is_vocal_version_of(name: str | None, other: str | None) -> bool:
    """Whether `name` is an instrumental and `other` does not say it is one."""
    return bool(_INSTRUMENTAL_NOTE.search(name or "")) and "instrumental" not in (
        (other or "").lower()
    )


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


# An LRC header tag: [ar:...], [ti:...], [offset:+200].
_METADATA_TAG = re.compile(r"^\[[a-zA-Z#][^\]]*\]$")
# Songwriter/producer credits, which several sources put at the top of a
# sheet — "作词 : ...", "Written by ...". Kept in step with parseLrc.ts's
# own pair, which decides where they are shown.
_CREDIT_PREFIX = re.compile(r"^\s*(?:[^:\s][^:]{0,29})\s:\s")
# The roles such a line names. French puts a space before every colon, and
# duets name the singer that way: "Elle me dit : viens danser".
_CREDIT_ROLE = re.compile(
    r"^\s*(?:[^:]{0,20}(?:"
    r"作词|作詞|填词|填詞|作曲|编曲|編曲|制作|製作|监制|監製|"
    r"出品|发行|發行|企划|企劃|统筹|統籌|混音|母带|母帶|录音|錄音|"
    r"和声|和聲|配唱|吉他|贝斯|貝斯|鼓|键盘|鍵盤|钢琴|鋼琴|弦乐|弦樂|[词詞曲]"
    r")[^:]{0,20}|(?:[a-z/&,.-]+\s+){0,3}(?:"
    r"producers?|composers?|lyricists?|lyrics?|songwriters?|writers?|arrangers?|"
    r"arrangement|engineers?|mix(?:er|ing)?|mastering|publishers?|music|guitars?|bass|"
    r"drums|piano|keyboards?|strings|(?:backing|background)\s+vocals?"
    r"))\s:\s",
    re.IGNORECASE,
)
_CREDIT_BY = re.compile(
    r"^\s*(?:lyrics?|music|composed|written|arranged|produced|mixed|mastered|vocals?)\s+by\b",
    re.IGNORECASE,
)
# Any other role counts only where the block of them sits: nobody sings yet in
# the first second of a timed sheet.
_CREDITS_UNTIL_S = 1
# Lines spread further than this are sung, whatever they look like.
_CREDITS_SPAN_S = 30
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


# What may stand between two artists in one field.
_BEFORE_ARTIST = r"(?:^|[,;/&+]\s*|\s(?:and|x|vs\.?|with)\s+)(?:the\s+)?"
_AFTER_ARTIST = r"(?:$|\s*[,;/&+]|\s(?:and|x|vs\.?|with)\s)"
# Not quite 0, so that the same artists in full still come first.
_ONE_OF_THE_ARTISTS = 0.05


def _artist_distance(a: str | None, b: str | None) -> float:
    """_distance(), but "Sia" against "Sia, Sean Paul" is nearly perfect.
    Only whole names count: "Queen" is not "Queen Latifah"."""
    distance = _distance(a, b)
    if not a or not b:
        return distance
    short, long = sorted((a.lower().strip(), b.lower().strip()), key=len)
    short = short.removeprefix("the ")
    if re.search(f"{_BEFORE_ARTIST}{re.escape(short)}{_AFTER_ARTIST}", long):
        return min(distance, _ONE_OF_THE_ARTISTS)
    return distance


# Titles further apart than this may be two songs ("Love" and "Real Love",
# 0.38), closer ones are spelled differently ("Song!", 0.11).
_SAME_TITLE = 0.2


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
        minutes, seconds, fraction = match.groups()
        at = (int(minutes) * 60 + int(seconds)) * 1000 + int((fraction or "").ljust(3, "0")[:3])
        if _is_credit(text, at / 1000):
            credits.append(raw)
        if text:
            continue
        # The two are timed apart by a little: not in the middle of a line.
        while running := [end for start, end, _ in lines if start <= at < end]:
            at = max(running)
        if all(not at <= start < at + _LEAST_PAUSE_MS for start, _, _ in lines):
            rows.append((at, f"[{_stamp(at)}]"))
    return "\n".join([*credits, *(row for _, row in sorted(rows, key=lambda row: row[0]))])


# A leading LRC timestamp, including the trailing "-N" some sources append
# (`[00:00.00-1]`).
# Some have a colon before the fraction too ([00:10:50] is 10.5 seconds, not an
# hour's notation) or spaces around the tags.
_TIMESTAMP_TAG = re.compile(r"^\s*\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?(?:-\d+)?\]")
# The headers known by name, which an untimed sheet would show as lyrics. Not
# any tag: "[Chorus: Both]" belongs to the words.
_HEADER = re.compile(r"^\[(?:ti|ar|al|au|by|re|ve|length|offset|la|lang|tool):.*\]$", re.IGNORECASE)


def _is_credit(text: str, at: float | None) -> bool:
    """`at` is the line's time in seconds, None in an untimed sheet."""
    if _CREDIT_ROLE.match(text) or _CREDIT_BY.match(text):
        return True
    return at is not None and at < _CREDITS_UNTIL_S and bool(_CREDIT_PREFIX.match(text))


def _split_off_credits(lines: list[dict], synced: bool) -> list[dict]:
    """Drops the credit lines some sources put at the top of a sheet — same
    rule as parseLrc.ts's splitOffCredits: only from the front, stopping at
    the first line that is actually sung."""
    count = 0
    while count < len(lines) and _is_credit(
        lines[count]["text"], lines[count]["time"] if synced else None
    ):
        count += 1
    spread = count > 0 and lines[count - 1]["time"] - lines[0]["time"] > _CREDITS_SPAN_S
    if spread and not any(line["text"] for line in lines[count:]):
        return lines
    return lines[count:]


def parse_lyrics(text: str) -> tuple[bool, list[dict]]:
    """LRC text -> (synced, lines), matching parseLrc.ts's parseLyrics: a
    line may carry several timestamps (a repeated chorus), untimed sheets
    come back as one line per row with time 0, and credit lines are left
    out. Used by party mode's lyrics fallback (core/party.py), so guests
    read the same lines the host's own parser would have produced. The
    timing of single words is left out."""
    synced, lines = _read_lines(text)
    return synced, _split_off_credits(lines, synced)


def _read_lines(text: str) -> tuple[bool, list[dict]]:
    """parse_lyrics with the credits still in."""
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
        return True, synced
    rows = [line.strip() for line in text.splitlines()]
    return False, [{"time": 0.0, "text": row} for row in rows if row and not _HEADER.match(row)]


def has_sung_lines(text: str) -> bool:
    """Whether a lyric sheet contains any actual singing, as opposed to
    nothing but credits and metadata.

    Some sources answer with a "lyric sheet" that is only the songwriter
    and composer — NetEase does this for tracks it has no words for
    (verified 2026-08-27 on "Drowning in Beauty"), and adds its "pure
    music" line for instrumentals. Showing those as if they were the song
    is worse than admitting there are no lyrics, so /auto passes over such
    a result and /search leaves it out of the picker."""
    synced, lines = _read_lines(text)
    # A header or the placeholder would otherwise end the credits early.
    lines = [
        line
        for line in lines
        if not _METADATA_TAG.match(line["text"]) and not _PURE_MUSIC.match(line["text"])
    ]
    return any(line["text"] for line in _split_off_credits(lines, synced))


def order_search_results(
    params: dict[str, Any], results: list[dict[str, Any]]
) -> list[dict[str, Any]]:
    """Rank `results` by how well they match the track: first by length,
    then a title that is the song's before one that is only similar, then
    synced before plain, then by title/artist similarity.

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
    name = _plain_title(params.get("name"))
    artist = _without_featuring(params.get("artist"))
    duration = params.get("duration")

    scored = []
    for item in results:
        name_score = _distance(name, _plain_title(item.get("name"))) if name else 0.0
        artist_score = (
            _artist_distance(artist, _without_featuring(item.get("artist"))) if artist else 0.0
        )

        if item.get("_exact"):
            score = name_score = 0.0
        elif _is_vocal_version_of(params.get("name"), item.get("name")):
            # Nobody sings in it, whatever the rest of the title reads like.
            score = name_score = 1.0
        elif name and artist:
            score = max(name_score, artist_score)
        else:
            score = name_score or artist_score

        scored.append(({**item, "score": score}, name_score <= _SAME_TITLE))

    scored.sort(
        key=lambda entry: (
            duration_rank(duration, entry[0].get("duration")),
            0 if entry[1] else 1,
            0 if entry[0].get("isSync") else 1,
            0 if entry[0].get("_exact") else 1,
            entry[0]["score"],
        )
    )
    return [item for item, _ in scored]
