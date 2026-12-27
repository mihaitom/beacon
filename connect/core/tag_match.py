"""core/tag_match.py - which MusicBrainz release an album's files are, which
file is which of its tracks, and the tags that follow from that.

Three steps, each asked for by the tagging dialog (routes/tagging.py):

  candidates()  the releases it could be, with a score to order them by
  pair()        a release's tracks handed to the files, doubtful ones marked
  fields()      the tags MusicBrainz has for one track of it

Everything goes through recommendations.mb_get(), which keeps to
MusicBrainz' one request a second for all of connect. So a search result is
used as it comes: nothing is asked per candidate.
"""

import asyncio
import json
import re
import time
from collections import Counter
from collections.abc import AsyncIterator, Awaitable, Callable, Iterator
from contextlib import contextmanager
from contextvars import ContextVar
from dataclasses import dataclass, field, replace
from difflib import SequenceMatcher
from functools import lru_cache
from weakref import WeakValueDictionary

from core import deezer, recommendations, recording_cache


class ReleaseNotFound(Exception):
    """MusicBrainz has no such release, or the text names none."""


class Unavailable(Exception):
    """MusicBrainz did not answer."""


@dataclass(frozen=True)
class File:
    id: str
    title: str = ""
    artist: str = ""
    album: str = ""
    albumartist: str = ""
    track: str = ""
    disc: str = ""
    duration: float = 0
    mb_release: str = ""
    mb_recording: str = ""
    mb_releasetrack: str = ""


@dataclass(frozen=True)
class Sound:
    """What AcoustID knows a file's sound as (acoustid.Heard)."""

    # AcoustID's own id, not a recording's.
    id: str = ""
    sure: bool = False
    # {id, title, artists: [{id, name}]}
    songs: list[dict] = field(default_factory=list)


@dataclass(frozen=True)
class Track:
    id: str
    disc: int
    position: int
    # As printed: "A1" on a record.
    number: str
    title: str
    artist: str
    # In seconds, 0 where MusicBrainz does not know it.
    length: float
    recording: str
    medium: dict = field(repr=False, compare=False)
    raw: dict = field(repr=False, compare=False)


@dataclass
class Pair:
    track: Track | None = None
    confidence: str = "none"
    notes: list[str] = field(default_factory=list)
    # Without a track: the one it would be, had another file not got it.
    given: str = ""


# ── ids ─────────────────────────────────────────────────────────────────────

_MBID = r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"
_MBID_RE = re.compile(_MBID)
_RELEASE_LINK_RE = re.compile(
    rf"(?:https?://)?(?:[a-z]+\.)?musicbrainz\.org/release/({_MBID})(?:[/?#].*)?"
)

VARIOUS_ARTISTS = "89ad4ac3-39f7-470e-963a-56509c546377"


def mbid(text: str) -> str:
    """`text` as an MBID, '' if it is none. What goes into a URL passes here."""
    text = text.strip().lower()
    return text if _MBID_RE.fullmatch(text) else ""


def release_id(text: str) -> str:
    """The release a pasted link or id names, '' if it names none."""
    link = _RELEASE_LINK_RE.fullmatch(text.strip().lower())
    return link.group(1) if link else mbid(text)


# ── comparing ───────────────────────────────────────────────────────────────

# From here on two titles are taken for the same.
_SAME_TITLE = 0.75
# Rips and editions of one song differ by a few seconds of silence.
_LENGTH_TOLERANCE = 7.0

_FEATURING = re.compile(
    r"\s*(?:\((?:feat|ft|featuring)\b[^()]*\)|\[(?:feat|ft|featuring)\b[^\[\]]*\]"
    r"|\s(?:feat\.|ft\.|featuring)\s.*$)",
    re.IGNORECASE,
)
_PLAIN_VERSION = re.compile(r"\s*[(\[](?:album|original) version[)\]]", re.IGNORECASE)
# What a ripper names a track it knows nothing about.
_NO_TITLE = re.compile(
    r"(?:audio ?track|track|titel|piste|spur|pista|traccia)? ?\d*", re.IGNORECASE
)
# Another recording of the song, however alike the rest of the title is.
_VERSION_WORDS = frozenset(
    [
        "live",
        "demo",
        "remix",
        "mix",
        "edit",
        "instrumental",
        "acoustic",
        "karaoke",
        "unplugged",
        "reprise",
        "dub",
        "extended",
    ]
)
_ROMAN = {"ii": "2", "iii": "3", "iv": "4", "v": "5", "vi": "6", "vii": "7", "viii": "8", "ix": "9"}


@lru_cache(maxsize=8192)
def _title_key(title: str) -> tuple[str, frozenset, frozenset]:
    """(folded title, its version words, its numbers)."""
    bare = _PLAIN_VERSION.sub("", _FEATURING.sub("", title[:300]))
    # plain() leaves nothing of a title that is all punctuation.
    text = deezer.plain(deezer.without_edition(bare)) or title[:300].strip().casefold()
    words = text.split()
    numbers = frozenset(_ROMAN.get(word, word.lstrip("0")) for word in words if _is_number(word))
    # "Part I" and "Part 1" are the same, and so is no number at all.
    return text, _VERSION_WORDS.intersection(words), numbers - {"1", ""}


def _is_number(word: str) -> bool:
    return word in _ROMAN or (word.isascii() and word.isdigit())


def _ratio(a: str, b: str) -> float:
    if a == b:
        return 1.0
    return SequenceMatcher(None, a, b, autojunk=False).ratio()


def similar(a: str, b: str) -> float:
    """0..1. "Song (Live)" and "Song", or "Part 1" and "Part 2", stay below
    what counts as the same title."""
    text_a, versions_a, numbers_a = _title_key(a)
    text_b, versions_b, numbers_b = _title_key(b)
    ratio = _ratio(text_a, text_b)
    if versions_a != versions_b or numbers_a != numbers_b:
        return min(ratio, _SAME_TITLE - 0.05)
    return ratio


def _title_match(file: File, track: Track) -> float | None:
    """None where the file, or MusicBrainz, has no title to compare."""
    if _NO_TITLE.fullmatch(file.title.strip()) and file.title.strip() != track.title:
        return None
    return similar(file.title, track.title) if track.title else None


def _length_match(file: File, track: Track) -> bool | None:
    if file.duration <= 0 or track.length <= 0:
        return None
    return abs(file.duration - track.length) <= _LENGTH_TOLERANCE


def _evidence(file: File, track: Track) -> float:
    """How much speaks for the pair, 0..2; what is unknown counts half."""
    title, length = _title_match(file, track), _length_match(file, track)
    return (0.5 if title is None else title) + (0.5 if length is None else float(length))


def _number(text: str) -> int | None:
    """ "3", "03" and "3/12"."""
    match = re.match(r"\s*(\d{1,5})\s*(?:/|$)", text)
    return int(match.group(1)) if match else None


# ── reading a release ───────────────────────────────────────────────────────

# MusicBrainz' names for what has none. Written into a file they would read
# as if they were one.
_PLACEHOLDERS = frozenset(
    [
        "[unknown]",
        "[none]",
        "[untitled]",
        "[no artist]",
        "[no label]",
        "[anonymous]",
        "[traditional]",
        "[data track]",
        "[data]",
    ]
)


def _value(value) -> str:
    text = value.strip() if isinstance(value, str) else ""
    return "" if text.casefold() in _PLACEHOLDERS else text


def _credit(entity: dict) -> list[dict]:
    return [part for part in entity.get("artist-credit") or [] if isinstance(part, dict)]


def _credit_name(part: dict) -> str:
    return part.get("name") or (part.get("artist") or {}).get("name") or ""


def _printed(credit: list[dict]) -> str:
    return "".join(_credit_name(p) + (p.get("joinphrase") or "") for p in credit).strip()


def _playable(medium: dict) -> list[dict]:
    """The medium's own tracks. MusicBrainz lists data tracks apart from
    them, but older entries name one "[data track]" instead."""
    return [
        track
        for track in medium.get("tracks") or []
        if (track.get("title") or "").strip().casefold() not in ("[data track]", "[data]")
    ]


def tracks_of(release: dict) -> list[Track]:
    """Every track a file could be, in order. The hidden track before the
    first is one, at position 0. Data tracks are not, and neither are videos,
    unless the release is nothing else: the DVD beside a CD repeats its
    titles."""
    tracks = []
    videos = set()
    for index, medium in enumerate(release.get("media") or [], 1):
        disc = medium.get("position") or index
        pregap = medium.get("pregap")
        for raw in ([pregap] if isinstance(pregap, dict) else []) + _playable(medium):
            recording = raw.get("recording") or {}
            length = raw.get("length") or recording.get("length") or 0
            credit = _credit(raw) or _credit(recording) or _credit(release)
            track = Track(
                id=raw.get("id") or "",
                disc=disc,
                position=0 if raw is pregap else raw.get("position") or 0,
                number=str(raw.get("number") or raw.get("position") or 0),
                title=(raw.get("title") or recording.get("title") or "").strip(),
                artist=_printed(credit),
                length=length / 1000,
                recording=recording.get("id") or "",
                medium=medium,
                raw=raw,
            )
            tracks.append(track)
            if recording.get("video"):
                videos.add(track.id)
    return [t for t in tracks if t.id not in videos] or tracks


def _ripped_from(release: dict) -> bool:
    """Whether files are likely from it, by its medium: of two editions that
    fit alike the CD or the download, not the first pressing on vinyl."""
    formats = [m.get("format") or "" for m in release.get("media") or []]
    return bool(formats) and all("CD" in f or f == "Digital Media" for f in formats)


def _formats(release: dict) -> str:
    """ "2×CD + DVD"."""
    counted = Counter(medium.get("format") or "" for medium in release.get("media") or [])
    counted.pop("", None)
    return " + ".join(f"{n}×{name}" if n > 1 else name for name, n in counted.items())


def _label(release: dict) -> tuple[list[str], list[str]]:
    """(labels, catalogue numbers), each once."""
    info = [entry for entry in release.get("label-info") or [] if isinstance(entry, dict)]
    labels = [_value((entry.get("label") or {}).get("name")) for entry in info]
    numbers = [_value(entry.get("catalog-number")) for entry in info]
    return _once(labels), _once(numbers)


def _once(values: list[str]) -> list[str]:
    return list(dict.fromkeys(value for value in values if value))


def _is_various(release: dict) -> bool:
    return any((p.get("artist") or {}).get("id") == VARIOUS_ARTISTS for p in _credit(release))


# ── asking MusicBrainz ──────────────────────────────────────────────────────

_RELEASE_INC = "artist-credits+recordings+labels+release-groups+isrcs+media+genres"
# The dialog asks for the same release at every changed pairing.
_KEPT_SECONDS = 10 * 60
# All a page lists (_MAX_CANDIDATES), which are looked at one after another
# and then opened, and a few more.
_KEPT_RELEASES = 32
_releases: dict[str, tuple[float, dict]] = {}
_fetching: WeakValueDictionary[str, asyncio.Lock] = WeakValueDictionary()


# MusicBrainz refuses every other request at busy times, for longer than
# mb_get() goes on asking. Here somebody is waiting for just this answer.
_BUSY_PAUSES = (2.0, 4.0, 8.0)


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


async def _ask(path: str, params: dict[str, str]) -> dict | None:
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
    for pause in (*_BUSY_PAUSES, None):
        try:
            data = await recommendations.mb_get(path, params)
        except recommendations.MbNotFound:
            return None
        if isinstance(data, dict):
            return data
        if pause is not None:
            await asyncio.sleep(pause)
    raise Unavailable(path)


def _kept(id: str) -> dict | None:
    at, release = _releases.get(id, (0.0, None))
    return release if release and time.monotonic() - at < _KEPT_SECONDS else None


async def fetch_release(id: str) -> dict:
    """The release with everything fields() needs. Raises ReleaseNotFound."""
    if not mbid(id):
        raise ReleaseNotFound(id)
    # A second question for the same one waits, and finds it kept.
    lock = _fetching.setdefault(id, asyncio.Lock())
    async with lock:
        kept = _kept(id)
        if kept:
            return kept
        release = await _ask(f"release/{id}", {"inc": _RELEASE_INC})
        if release is None or not release.get("id"):
            raise ReleaseNotFound(id)
        # Also by the id it has now, if it was merged into another.
        for name in {id, release["id"]}:
            _releases.pop(name, None)
            _releases[name] = (time.monotonic(), release)
        while len(_releases) > _KEPT_RELEASES:
            del _releases[next(iter(_releases))]
        return release


def kept_release_group(id: str) -> str:
    """The release group of a release asked for a moment ago, or ''."""
    return ((_kept(id) or {}).get("release-group") or {}).get("id") or ""


# ── the releases it could be ────────────────────────────────────────────────

_SEARCH_LIMIT = 100
_MAX_CANDIDATES = 25
_MAX_RECORDINGS = 60

_VARIOUS_NAMES = frozenset(["various artists", "various", "va", "v a", "verschiedene interpreten"])
_DISC_SUFFIX = re.compile(r"[\s,:-]*[(\[]?\b(?:cd|dis[ck])\s*\d+\b[^)\]]*[)\]]?\s*$", re.IGNORECASE)


@dataclass(frozen=True)
class Wanted:
    """What the files say about their album."""

    artist: str
    album: str
    various: bool
    count: int


def _most_common(values: list[str]) -> tuple[str, int]:
    counted = Counter(value.strip() for value in values if value.strip())
    return counted.most_common(1)[0] if counted else ("", 0)


def _album_name(album: str) -> str:
    """Without the disc some rippers put behind it."""
    return _DISC_SUFFIX.sub("", album).strip() or album.strip()


def wanted(files: list[File], artist: str = "", album: str = "") -> Wanted:
    artist = artist.strip() or _most_common([f.albumartist for f in files])[0]
    various = deezer.plain(artist) in _VARIOUS_NAMES
    if not artist:
        artist, times = _most_common([f.artist for f in files])
        # Everybody somebody else: a compilation, whatever it is called.
        if artist and times * 2 < len(files):
            artist, various = "", True
        # A guest on the song is rarely one on the album.
        artist = _FEATURING.sub("", artist).strip() or artist
    album = album.strip() or _most_common([f.album for f in files])[0]
    return Wanted("" if various else artist, _album_name(album), various, len(files))


def _ranked_as(want: Wanted, files: list[File], preferences: "Preferences") -> Wanted:
    """What the list is ordered by. Songs of one artist that were taken from a
    compilation say "Various Artists", which would put other compilations
    before the artist's own albums, against what was asked for."""
    if not want.various or "Compilation" not in preferences.avoid_types:
        return want
    names = {deezer.plain(_FEATURING.sub("", f.artist)): f.artist for f in files}
    if len(names) != 1 or not next(iter(names)):
        return want
    [artist] = names.values()
    return replace(want, artist=_FEATURING.sub("", artist).strip(), various=False)


def _base(album: str) -> str:
    return deezer.plain(deezer.without_edition(album))


def _title_score(release: dict, album: str) -> float | None:
    if not album:
        return None
    title, more = release.get("title") or "", release.get("disambiguation") or ""
    exact = max(
        _ratio(deezer.plain(name), deezer.plain(album)) for name in (title, f"{title} {more}")
    )
    # The same album in another edition.
    return max(exact, 0.9 * _ratio(_base(title), _base(album)))


def _artist_score(release: dict, want: Wanted) -> float | None:
    credit = _credit(release)
    if want.various:
        return 1.0 if _is_various(release) else 0.3
    if not credit:
        return None
    # Unknown counts half: too little to be sure without somebody looking.
    if not want.artist:
        return 0.5
    artist = deezer.plain(want.artist)
    names = [_credit_name(p) for p in credit]
    names += [(p.get("artist") or {}).get("name") or "" for p in credit]
    whole = _ratio(deezer.plain(_printed(credit)), artist)
    single = max(_ratio(deezer.plain(name), artist) for name in names)
    return max(whole, single if len(credit) == 1 else 0.9 * single)


def _count_score(tracks: int, files: int) -> float | None:
    if not tracks or not files:
        return None
    # Songs may be missing here; a release with too few of them is wrong.
    return files / tracks if files <= tracks else (tracks / files) ** 3


def _length_score(release: dict, files: list[File]) -> float | None:
    if not tracks_of(release):
        return None
    measured = [f for f in files if f.duration > 0]
    if not measured:
        return None
    pairs = pair(release, files)
    agree = []
    for file in measured:
        track = pairs[file.id].track
        same = _length_match(file, track) if track else False
        # MusicBrainz often has no length, which says nothing. Nor does
        # another one than the file's where its tags name that very track.
        if same is None or (same is False and track and _tagged_as(file, track)):
            continue
        agree.append(same)
    return sum(agree) / len(agree) if agree else None


def _track_count(release: dict) -> int:
    tracks = tracks_of(release)
    if tracks:
        return sum(1 for t in tracks if t.position > 0)
    media = release.get("media") or []
    return release.get("track-count") or sum(m.get("track-count") or 0 for m in media)


# Two files of one recording, whatever their formats, are as long to within this.
_SAME_FILE_SECONDS = 2.0


def _songs(files: list[File]) -> list[File]:
    """The files without second ones of the same song, as an album has that is
    there as WAV and MP3: counted twice, a longer edition would fit better."""
    songs: list[File] = []
    titled: dict[tuple, list[File]] = {}
    for file in files:
        if file.duration > 0 and not _NO_TITLE.fullmatch(file.title.strip()):
            alike = titled.setdefault(_title_key(file.title), [])
            if any(_same_song(file, other) for other in alike):
                continue
            alike.append(file)
        songs.append(file)
    return songs


def _same_song(a: File, b: File) -> bool:
    """Of two with the same title."""
    numbers = ((_number(a.disc), _number(b.disc)), (_number(a.track), _number(b.track)))
    if any(None not in pair and pair[0] != pair[1] for pair in numbers):
        return False
    return abs(a.duration - b.duration) <= _SAME_FILE_SECONDS


def score(release: dict, files: list[File], want: Wanted, heard: float | None = None) -> int:
    """0..100, over what is known. `heard`: the share of the files whose
    recording AcoustID heard on this release."""
    songs = _songs(files)
    count = max(want.count - (len(files) - len(songs)), 0)
    parts = [
        (30, _title_score(release, want.album)),
        (25, _artist_score(release, want)),
        (25, _count_score(_track_count(release), count)),
        (20, _length_score(release, songs)),
        (40, heard),
    ]
    known = [(weight, value) for weight, value in parts if value is not None]
    if not known:
        return 0
    return round(100 * sum(w * v for w, v in known) / sum(w for w, _ in known))


# What the administrator's preferences are worth, in points of score().
# The preferred ones stay below one point together, so they decide only
# between editions that fit alike: one song more than there are files costs
# just two points on an album of twelve, and one on a longer album. In
# searches for real albums more points brought the country up no more often,
# but editions with the wrong number of songs as well. What is avoided goes
# below everything that fits about as well.
_AVOIDED = -15.0
_PREFERRED_TYPE = 0.45
_PREFERRED_COUNTRY = 0.45


@dataclass(frozen=True)
class Preferences:
    """Which editions to list first. They only order: neither the score
    shown nor the pairing knows them."""

    types: tuple[str, ...] = ()
    avoid_types: tuple[str, ...] = ()
    countries: tuple[str, ...] = ()

    @classmethod
    def of(cls, settings: dict) -> "Preferences":
        """From the library's settings. One older than they are has none."""
        kept = settings.get("tagPreferences")
        kept = kept if isinstance(kept, dict) else {}

        def names(key: str) -> tuple[str, ...]:
            values = kept.get(key)
            return (
                tuple(v for v in values if isinstance(v, str)) if isinstance(values, list) else ()
            )

        return cls(names("types"), names("avoidTypes"), names("countries"))

    def bonus(self, release: dict) -> float:
        types = _types(release)
        points = _PREFERRED_COUNTRY * _rank(self.countries, _countries(release))
        if any(t in self.avoid_types for t in types):
            return points + _AVOIDED
        return points + _PREFERRED_TYPE * _rank(self.types, types)


def _rank(preferred: tuple[str, ...], values: list[str]) -> float:
    """1 for the first of the preferred, less for each after it, 0 for none."""
    for i, name in enumerate(preferred):
        if name in values:
            return 1 - i / len(preferred)
    return 0.0


def _types(release: dict) -> list[str]:
    """The primary type, then the secondary ones: "Album", "Live"."""
    group = release.get("release-group") or {}
    return _once([group.get("primary-type"), *(group.get("secondary-types") or [])])


def _countries(release: dict) -> list[str]:
    """Everywhere it came out: one release can have several countries."""
    events = release.get("release-events") or []
    areas = [(event.get("area") or {}) for event in events if isinstance(event, dict)]
    codes = [code for area in areas for code in area.get("iso-3166-1-codes") or []]
    return _once(codes) or _once([release.get("country")])


def candidate(release: dict, points: int, own: bool) -> dict:
    labels, numbers = _label(release)
    return {
        "id": release.get("id") or "",
        "title": release.get("title") or "",
        "artist": _printed(_credit(release)),
        "date": release.get("date") or "",
        "country": release.get("country") or "",
        "countries": _countries(release),
        "types": _types(release),
        "formats": _formats(release),
        "label": ", ".join(labels),
        "catalogNumber": ", ".join(numbers),
        "trackCount": _track_count(release),
        "disambiguation": release.get("disambiguation") or "",
        "score": points,
        "own": own,
    }


def _own_releases(files: list[File]) -> set[str]:
    """The releases the files name, also by the id one has now if it was
    merged into another and asked for a moment ago."""
    named = {id for f in files if (id := mbid(f.mb_release))}
    return named | {release["id"] for id in named if (release := _kept(id))}


def _heard_on(found: list[dict], heard: dict[str, list[str]]) -> dict[str, tuple[dict, float]]:
    """The releases of the recordings found, by id, each with the share of
    the files heard on it. A recording lists only the disc it is on, so the
    discs are put together again."""
    files_of: dict[str, set[str]] = {}
    for file_id, recordings in heard.items():
        for recording in recordings:
            files_of.setdefault(recording, set()).add(file_id)
    releases: dict[str, dict] = {}
    on: dict[str, set[str]] = {}
    for recording in found:
        for release in recording.get("releases") or []:
            id = release.get("id")
            if not id:
                continue
            merged = releases.setdefault(
                id,
                {"artist-credit": recording.get("artist-credit"), **release, "media": []},
            )
            known = {medium.get("position") for medium in merged["media"]}
            merged["media"] += [
                medium
                for medium in release.get("media") or []
                if medium.get("position") not in known
            ]
            on.setdefault(id, set()).update(files_of.get(recording.get("id") or "", ()))
    return {id: (r, len(on[id]) / max(len(heard), 1)) for id, r in releases.items()}


async def _by_recordings(heard: dict[str, list[str]]) -> dict[str, tuple[dict, float]]:
    # The likeliest recording of every file before anybody's second.
    ranked = sorted((i, r) for recordings in heard.values() for i, r in enumerate(recordings))
    ids = _once([mbid(recording) for _, recording in ranked])[:_MAX_RECORDINGS]
    if not ids:
        return {}
    query = {"query": f"rid:({' OR '.join(ids)})", "limit": str(_SEARCH_LIMIT)}
    found = await _ask("recording", query)
    return _heard_on((found or {}).get("recordings") or [], heard)


def _words(text: str) -> str:
    """The words of a name, all wanted but in any order, longer ones also
    with a letter wrong: a misspelt album is just what needs correcting.
    Folded to letters and digits, which leaves nothing of the query language
    in them."""
    words = deezer.plain(text).split()[:20]
    return " AND ".join(
        f"{word}~1" if len(word) > 3 else recommendations.phrase(word) for word in words
    )


# The search for a few songs' album starts with what was just asked.
_KEPT_SEARCHES = 8
_searches: dict[tuple, tuple[float, list[dict]]] = {}


async def _by_name(want: Wanted) -> list[dict]:
    key = (want.artist, want.album, want.various)
    at, found = _searches.pop(key, (0.0, None))
    if found is None or time.monotonic() - at >= _KEPT_SECONDS:
        at, found = time.monotonic(), await _search(want)
    _searches[key] = (at, found)
    while len(_searches) > _KEPT_SEARCHES:
        del _searches[next(iter(_searches))]
    return list(found)


async def _search(want: Wanted) -> list[dict]:
    album = deezer.without_edition(want.album).strip() or want.album
    if not album:
        return []
    phrase = recommendations.phrase
    artist = f" AND arid:{VARIOUS_ARTISTS}" if want.various else ""
    if want.artist:
        artist = f" AND artist:{phrase(want.artist)}"
    limit = {"limit": str(_SEARCH_LIMIT)}
    found = await _ask("release", {"query": f"release:{phrase(album)}{artist}", **limit})
    releases = (found or {}).get("releases") or []
    if releases or not _words(album):
        return releases
    # Written differently: once more by the words alone.
    query = f"release:({_words(album)})"
    if _words(want.artist):
        query += f" AND artist:({_words(want.artist)})"
    found = await _ask("release", {"query": query, **limit})
    return (found or {}).get("releases") or []


# An edition the library has a part of, and lacks as many songs as there are
# files: they are likely the rest of it. Worth more than a preference or a
# song too many, not more than being the right album.
_COMPLETES = 5.0
# Editions the library has that the search did not bring, each a request.
_MAX_ADDED = 2
_LIKELY_GROUPS = 3


@dataclass(frozen=True)
class There:
    """An album the library has beside the files."""

    release: str
    songs: int


# Asked for releases and release groups, those with the most songs first.
Library = Callable[[list[str], list[str]], Awaitable[list[There]]]


def _group_of(release: dict) -> str:
    return (release.get("release-group") or {}).get("id") or ""


def _there(release: dict, files: list[File], songs: int) -> dict | None:
    if not songs:
        return None
    return {"songs": songs, "completes": songs + len(files) <= _track_count(release)}


async def _in_library(
    library: Library | None,
    found: dict[str, tuple[dict, float | None]],
    files: list[File],
    want: Wanted,
) -> dict[str, int]:
    """How many songs the library has of each release found. Other editions
    it has of the likeliest albums are added to those found."""
    if not library or not found:
        return {}

    def likeliest() -> list[str]:
        by_score = sorted(
            found.values(), key=lambda f: score(f[0], files, want, f[1]), reverse=True
        )
        return _once([_group_of(entry) for entry, _ in by_score])[:_LIKELY_GROUPS]

    there = await library(list(found), await asyncio.to_thread(likeliest))
    for edition in [e for e in there if e.release not in found][:_MAX_ADDED]:
        try:
            release = await fetch_release(edition.release)
        except (ReleaseNotFound, Unavailable):
            continue
        # Merged into another since: its songs would not join that one's.
        if release["id"] == edition.release:
            found.setdefault(release["id"], (release, None))
    return {edition.release: edition.songs for edition in there}


async def candidates(
    files: list[File],
    artist: str = "",
    album: str = "",
    release: str = "",
    heard: dict[str, list[str]] | None = None,
    preferences: Preferences = Preferences(),
    beside: bool = False,
    library: Library | None = None,
) -> list[dict]:
    """The releases the files could be, the likeliest first, or a preferred
    edition of those that fit about as well. One that is
    named is the only one. Otherwise the one the files name themselves, then
    those with the recordings heard, and a search by name where that brought
    nothing. Listening, or typing a name, always adds to the files' own
    release, or there would be no way past a wrong id; with `beside` the
    search by name does as well. `library` tells which of them it has songs
    of: those the files would complete come before others that fit about as
    well."""
    want = wanted(files, artist, album)
    own = _own_releases(files)
    if release:
        id = release_id(release)
        if not id:
            raise ReleaseNotFound(release)
        named = await fetch_release(id)
        points = await asyncio.to_thread(score, named, files, want)
        songs = await library([named["id"]], []) if library else []
        shape = candidate(named, points, id in own or named["id"] in own)
        return [shape | {"there": _there(named, files, songs[0].songs if songs else 0)}]

    typed = bool(artist.strip() or album.strip())
    found: dict[str, tuple[dict, float | None]] = {}
    named_by_files = _most_common([mbid(f.mb_release) for f in files])[0]
    if named_by_files:
        try:
            named = await fetch_release(named_by_files)
            found[named["id"]] = (named, None)
            own.add(named["id"])  # merged into another since
        except ReleaseNotFound:
            pass
    if heard:
        for id, entry in (await _by_recordings(heard)).items():
            # The one known in full stays, with what was heard on it.
            found[id] = (found[id][0] if id in found else entry[0], entry[1])
    if typed or beside or not found:
        try:
            named_alike = await _by_name(want)
        except Unavailable:
            if typed or not found:
                raise
            named_alike = []  # the files' own is better than nothing
        for entry in named_alike:
            if entry.get("id"):
                found.setdefault(entry["id"], (entry, None))

    songs_there = await _in_library(library, found, files, want)
    ordered_by = _ranked_as(want, files, preferences)

    def ranked() -> list[dict]:
        listed = []
        for id, (entry, share) in found.items():
            points = score(entry, files, want, share)
            official = entry.get("status") in (None, "Official")
            date = entry.get("date") or "9999"
            fits = points if ordered_by is want else score(entry, files, ordered_by, share)
            there = _there(entry, files, songs_there.get(id, 0))
            rank = fits + preferences.bonus(entry)
            if there and there["completes"]:
                rank += _COMPLETES
            order = (id not in own, -rank, not official, not _ripped_from(entry), date)
            shape = candidate(entry, points, id in own) | {"there": there}
            # The app shows only the first of many countries.
            shape["countries"].sort(key=lambda code: code not in preferences.countries)
            listed.append((order, shape))
        listed.sort(key=lambda item: item[0])
        return [shape for _, shape in listed[:_MAX_CANDIDATES]]

    return await asyncio.to_thread(ranked)


# ── which file is which track ───────────────────────────────────────────────


def _by_position(files: list[File], tracks: list[Track]) -> dict[str, Track]:
    """Disc and track number as they are on the release."""
    places = {(t.disc, t.position): t for t in tracks}
    discs = {t.disc for t in tracks}
    printed = Counter(t.number.casefold() for t in tracks)
    found = {}
    for file in files:
        number, disc = _number(file.track), _number(file.disc)
        if disc is None and len(discs) == 1:
            disc = next(iter(discs))
        track = places.get((disc, number))
        if number is None and printed[file.track.strip().casefold()] == 1:
            wanted_number = file.track.strip().casefold()
            track = next(t for t in tracks if t.number.casefold() == wanted_number)
        if track:
            found[file.id] = track
    return found


def _by_running_number(files: list[File], tracks: list[Track]) -> dict[str, Track]:
    """Numbers that run on over all discs."""
    running = dict(enumerate((t for t in tracks if t.position > 0), 1))
    return {f.id: running[n] for f in files if (n := _number(f.track)) in running}


def _numbering(files: list[File], tracks: list[Track]) -> dict[str, Track]:
    """The track every file's number names. Whether the numbers run on over
    the discs is decided for the album: one file alone cannot tell."""

    def fit(places: dict[str, Track]) -> float:
        best: dict[str, float] = {}
        for file in files:
            if track := places.get(file.id):
                value = 0.2 + _evidence(file, track)
                best[track.id] = max(best.get(track.id, 0), value)
        return sum(best.values())

    by_position, running = _by_position(files, tracks), _by_running_number(files, tracks)
    return running if fit(running) > fit(by_position) else by_position


class _Pairing:
    def __init__(self, files: list[File]):
        self.files = files
        self.of: dict[str, Track] = {}
        self.taken: set[str] = set()
        # Left without a track by the administrator.
        self.left_out: set[str] = set()

    def open(self) -> list[File]:
        return [f for f in self.files if f.id not in self.of and f.id not in self.left_out]

    def take(self, options: list[tuple[float, File, Track]]) -> None:
        """The best option first; each file and each track once."""
        for _, file, track in sorted(options, key=lambda option: -option[0]):
            if file.id not in self.of and track.id not in self.taken:
                self.of[file.id] = track
                self.taken.add(track.id)


def _recorded_as(file: File, tracks: list[Track], heard: list[str]) -> list[Track]:
    """The tracks with the recording heard, else those the file's ids name.
    A release can hold one recording twice."""
    if by_ear := [t for t in tracks if t.recording and t.recording in heard]:
        same = [t for t in by_ear if t.recording == file.mb_recording.lower()]
        return same or by_ear
    if by_track := [t for t in tracks if t.id and t.id == file.mb_releasetrack.lower()]:
        return by_track
    return [t for t in tracks if t.recording and t.recording == file.mb_recording.lower()]


def _alike(file: File, track: Track) -> bool:
    """Whether title and length alone make them the same."""
    title, length = _title_match(file, track), _length_match(file, track)
    if title is None:
        return length is True and abs(file.duration - track.length) <= 2
    return title >= (0.5 if length else _SAME_TITLE)


def _tagged_as(file: File, track: Track) -> bool:
    """The file's tags name this very track, by its id and its title."""
    title = _title_match(file, track)
    named = bool(track.id) and track.id == file.mb_releasetrack.lower()
    return named and title is not None and title >= _SAME_TITLE


def _notes(file: File, track: Track, numbered: dict[str, Track]) -> list[str]:
    notes = []
    title = _title_match(file, track)
    if title is not None and title < _SAME_TITLE:
        notes.append("title")
    if _length_match(file, track) is False:
        notes.append("length")
    if file.track.strip():
        named = numbered.get(file.id)
        same = named is not None and named.id == track.id
        # Without a disc, the place on its own disc is all it can say.
        if not same and not file.disc.strip():
            same = _number(file.track) == track.position
        if not same:
            notes.append("number")
    return notes


def _confidence(file: File, track: Track, notes: list[str], by_recording: bool) -> str:
    if notes == ["length"] and _tagged_as(file, track):
        return "high"  # still noted, for whoever looks
    if notes:
        return "check"
    # Nothing against it is not yet something for it.
    known = _title_match(file, track) is not None or _length_match(file, track)
    return "high" if known or by_recording else "check"


def _given_away(file: File, tracks: list[Track], heard: dict[str, list[str]]) -> Track | None:
    """The track of a file that got none, which another file then has: every
    free one that fits is taken by now. A title that is only alike is no
    reason to say so."""

    def fits(track: Track) -> bool:
        title = _title_match(file, track)
        return _alike(file, track) and (title is None or title >= _SAME_TITLE)

    fitting = _recorded_as(file, tracks, heard.get(file.id, [])) or [t for t in tracks if fits(t)]
    return max(fitting, key=lambda t: _evidence(file, t), default=None)


def pair(
    release: dict,
    files: list[File],
    chosen: dict[str, str | None] | None = None,
    heard: dict[str, list[str]] | None = None,
) -> dict[str, Pair]:
    """A track for every file, each at most once: the administrator's choice,
    then the recording, then the number unless title and length both speak
    against it, then title and length."""
    tracks = tracks_of(release)
    chosen, heard = chosen or {}, heard or {}
    pairing = _Pairing(files)

    by_id = {t.id: t for t in tracks}
    pairing.left_out = {f.id for f in files if f.id in chosen and chosen[f.id] is None}
    pairing.take([(0, f, by_id[c]) for f in files if (c := chosen.get(f.id)) in by_id])

    numbered = _numbering(files, tracks)
    options = []
    for file in pairing.open():
        for track in _recorded_as(file, tracks, heard.get(file.id, [])):
            at_place = numbered.get(file.id) is track
            options.append((_evidence(file, track) + at_place, file, track))
    pairing.take(options)
    by_recording = {file.id for _, file, track in options if pairing.of.get(file.id) is track}

    options = []
    for file in pairing.open():
        track = numbered.get(file.id)
        if track is None:
            continue
        title = _title_match(file, track)
        if title is not None and title < _SAME_TITLE and _length_match(file, track) is False:
            continue
        options.append((_evidence(file, track), file, track))
    pairing.take(options)

    free = [t for t in tracks if t.id not in pairing.taken]
    pairing.take([(_evidence(f, t), f, t) for f in pairing.open() for t in free if _alike(f, t)])

    pairs = {}
    for file in files:
        track = pairing.of.get(file.id)
        if track is None:
            given = None if file.id in pairing.left_out else _given_away(file, tracks, heard)
            pairs[file.id] = Pair(given=given.id if given else "")
            continue
        notes = _notes(file, track, numbered)
        sure = _confidence(file, track, notes, file.id in by_recording)
        pairs[file.id] = Pair(track, sure, notes)
    return pairs


# ── the tags ────────────────────────────────────────────────────────────────

_MAX_GENRES = 5
# Read as letters. The rest of MusicBrainz' lower-case names become titles.
_GENRE_CAPITALS = frozenset(["aor", "dj", "ebm", "edm", "idm", "mpb", "nwobhm", "ost", "uk", "us"])
_GENRE_SMALL = frozenset(["and", "n", "of", "the"])
_WORD = re.compile(r"[^\W\d_]+")


def genre_name(name: str) -> str:
    """ "contemporary r&b" as "Contemporary R&B"."""

    def titled(match: re.Match) -> str:
        word = match.group()
        if word in _GENRE_CAPITALS:
            return word.upper()
        if word in _GENRE_SMALL and match.start() > 0:
            return word
        return word[0].upper() + word[1:]

    return _WORD.sub(titled, name.strip())


def _genres(release: dict) -> list[str]:
    """The album's, voted on for all its editions together; an edition of its
    own rarely has any."""
    for entity in (release.get("release-group") or {}, release):
        voted = [
            (-(genre.get("count") or 0), genre["name"])
            for genre in entity.get("genres") or []
            if genre.get("name") and (genre.get("count") or 0) > 0
        ]
        if voted:
            return [genre_name(name) for _, name in sorted(voted)[:_MAX_GENRES]]
    return []


def _credit_fields(credit: list[dict], names: tuple[str, str, str, str]) -> dict[str, list[str]]:
    """The credit as printed, its single names, their sort name and ids. All
    or nothing: names and ids have to stay the same number."""
    if not credit or not all(_value(_credit_name(part)) for part in credit):
        return {}
    ids = [(part.get("artist") or {}).get("id") or "" for part in credit]
    sort = "".join(
        ((part.get("artist") or {}).get("sort-name") or _credit_name(part))
        + (part.get("joinphrase") or "")
        for part in credit
    ).strip()
    printed, single, sorted_as, mb = names
    fields = {
        printed: [_printed(credit)],
        single: [_credit_name(part).strip() for part in credit],
        sorted_as: [sort],
    }
    if all(ids):
        fields[mb] = ids
    return fields


def fields(release: dict, track: Track) -> dict[str, list[str]]:
    """The tags for a file that is `track`, by the library's field names,
    only those MusicBrainz has a value for."""
    group = release.get("release-group") or {}
    credit = _credit(track.raw) or _credit(track.raw.get("recording") or {}) or _credit(release)
    labels, numbers = _label(release)
    types = [group.get("primary-type"), *(group.get("secondary-types") or [])]
    one = {
        "title": track.title,
        "album": release.get("title"),
        "track": str(track.position),
        "tracktotal": str(len(_playable(track.medium)) or ""),
        "disc": str(track.disc),
        "disctotal": str(len(release.get("media") or []) or ""),
        "discsubtitle": track.medium.get("title"),
        "date": release.get("date"),
        "originaldate": group.get("first-release-date"),
        "albumversion": release.get("disambiguation"),
        "compilation": "1" if _is_various(release) else "",
        "media": track.medium.get("format"),
        "catalognumber": numbers[0] if numbers else "",
        "barcode": release.get("barcode"),
        "releasecountry": release.get("country"),
        "releasestatus": (release.get("status") or "").lower(),
        "mb_recording": track.recording,
        "mb_releasetrack": track.id,
        "mb_release": release.get("id"),
        "mb_releasegroup": group.get("id"),
    }
    several = {
        "genre": _genres(release),
        "label": labels,
        "isrc": _once((track.raw.get("recording") or {}).get("isrcs") or []),
        "releasetype": [kind.lower() for kind in types if kind],
    }
    return {
        **{name: [value] for name, text in one.items() if (value := _value(text))},
        **{name: values for name, values in several.items() if values},
        **_credit_fields(credit, ("artist", "artists", "artistsort", "mb_artist")),
        **_credit_fields(
            _credit(release),
            ("albumartist", "albumartists", "albumartistsort", "mb_albumartist"),
        ),
    }


def matched(
    release: dict,
    files: list[File],
    chosen: dict[str, str | None] | None = None,
    heard: dict[str, list[str]] | None = None,
    want: Wanted | None = None,
) -> dict:
    """A release beside the files, as the dialog shows it. `want` is for files
    that do not name their album themselves."""
    pairs = pair(release, files, chosen, heard)
    own = release["id"] in _own_releases(files)
    shape = candidate(release, score(release, files, want or wanted(files)), own)
    return {
        "release": {
            **shape,
            "releaseGroup": (release.get("release-group") or {}).get("id") or "",
            "hasCover": bool((release.get("cover-art-archive") or {}).get("front")),
        },
        "tracks": [
            {
                "id": t.id,
                "disc": t.disc,
                "position": t.position,
                "number": t.number,
                "title": t.title,
                "artist": t.artist,
                "length": t.length,
            }
            for t in tracks_of(release)
        ],
        "pairs": {
            id: {
                "track": p.track.id if p.track else None,
                "confidence": p.confidence,
                "notes": p.notes,
                "given": p.given or None,
            }
            for id, p in pairs.items()
        },
        "fields": {id: fields(release, p.track) if p.track else {} for id, p in pairs.items()},
    }


# ── how well it fits, for whoever looks ─────────────────────────────────────


def _fit(file: File, paired: Pair, given: Track | None, sound: Sound | None) -> str:
    """What the file itself says about its pair, whatever its tags do:

    fits    as long as the track, or heard to be it
    length  another length
    other   AcoustID surely hears another song
    unsure  neither length nor title to go by
    double  a second file of a track another one has
    none    no track of this release
    """
    track = paired.track
    beside = track or given
    alike = _sounds_like(sound, beside) if sound and beside else None
    another = alike is False and sound is not None and sound.sure
    if track is None:
        same = given and not another and _length_match(file, given) is not False
        return "double" if same else "none"
    if another:
        return "other"
    length = _length_match(file, track)
    if length is not None:
        return "fits" if length else "length"
    title = _title_match(file, track)
    return "fits" if alike or (title is not None and title >= _SAME_TITLE) else "unsure"


def fits(
    release: dict, files: list[File], pairs: dict[str, Pair], sounds: dict[str, Sound]
) -> dict[str, str]:
    tracks = {t.id: t for t in tracks_of(release)}
    return {
        f.id: _fit(f, pairs[f.id], tracks.get(pairs[f.id].given), sounds.get(f.id)) for f in files
    }


def heard_in(sounds: dict[str, Sound]) -> dict[str, list[str]]:
    """The recordings of each file's sound, as pair() wants them."""
    found = {id: [i for s in sound.songs if (i := mbid(s["id"]))] for id, sound in sounds.items()}
    return {id: recordings for id, recordings in found.items() if recordings}


def _heard_here(release: dict, files: list[File], sounds: dict[str, Sound]) -> dict[str, list[str]]:
    """heard_in() without what is on this release by mistake: a song hardly
    ever filed under the sound, and of another length than the file."""
    heard, tracks = heard_in(sounds), tracks_of(release)
    for file in files:
        if file.id not in heard:
            continue
        stray = {
            t.recording
            for t in tracks
            if t.recording in heard[file.id]
            and _length_match(file, t) is False
            and _is_stray(sounds[file.id], t)
        }
        heard[file.id] = [id for id in heard[file.id] if id not in stray]
    return heard


def fitting(release: dict, files: list[File], sounds: dict[str, Sound]) -> dict:
    """How many of the files the release fits, and how many are on one of its
    tracks although they are not it."""
    pairs = pair(release, files, heard=_heard_here(release, files, sounds))
    said = Counter(fits(release, files, pairs, sounds).values())
    return {
        "files": len(files),
        "fits": said["fits"] + said["double"],
        "off": said["length"] + said["other"],
    }


def compared(
    release: dict,
    files: list[File],
    chosen: dict[str, str | None] | None = None,
    sounds: dict[str, Sound] | None = None,
) -> dict:
    """matched() with what each file says about its pair, for the page."""
    sounds = sounds or {}
    heard = _heard_here(release, files, sounds)
    pairs = pair(release, files, chosen, heard)
    shown = matched(release, files, chosen, heard)
    for id, fit in fits(release, files, pairs, sounds).items():
        shown["pairs"][id]["fit"] = fit
    for file in files:
        # Without a track the tags are all there is to hold a sound against.
        if said := heard_against_tags(file, sounds.get(file.id, Sound())):
            shown["pairs"][file.id]["tagged"] = said
        sound, track = sounds.get(file.id), pairs[file.id].track
        if sound and len(songs := _filed_under(sound)) > 1:
            shown["pairs"][file.id]["sounds"] = [
                {"song": _name_of(entries[0]), "entries": len(entries)} for entries in songs
            ]
        if name := _heard_as(sound, track):
            stray = _is_stray(sound, track)
            shown["pairs"][file.id]["heard"] = _name_of(songs[0][0]) if stray else name
            shown["pairs"][file.id]["stray"] = stray
    shown["fields"] = _with_sound(shown["fields"], pairs, sounds)
    return shown


def tracks_there(release: dict, songs: list[dict]) -> dict[str, dict]:
    """Which tracks the library has already, from what it says of the songs
    it has of this release: by the track they name, or else by their number."""
    tracks = tracks_of(release)
    by_id = {track.id: track.id for track in tracks}
    by_number = {(track.disc, track.position): track.id for track in tracks}
    there: dict[str, dict] = {}
    for song in songs:
        number = (song["disc"] or 1, song["track"])
        if id := by_id.get(song["releaseTrack"]) or by_number.get(number):
            there.setdefault(id, {key: song[key] for key in ("id", "title", "path", "duration")})
    return there


# ── the best match, without anybody looking ─────────────────────────────────
#
# The library keeps these verdicts. When a change here clears up doubts, raise
# Judging in library/internal/importing/match.go: doubtful ones are asked anew.

# As the page opens an edition by itself (TagMatchSearch.vue).
_CLEAR_SCORE = 90
# Below, it is more likely another album than this one with odd tags.
_LIKELY_SCORE = 50


# So many songs, and more than half of those with a known length, have to be
# of another one: then it is another album under these tags. Single ones are
# common on the right album. In a library of 18,800 albums this holds for
# about 1 in 50 of those with three songs or more.
_FEWEST_OFF = 3


def _other_lengths(files: list[File], pairs: dict[str, Pair]) -> tuple[int, int]:
    """How many songs are of another length than their track, of how many."""
    same = [_length_match(f, track) for f in files if (p := pairs.get(f.id)) and (track := p.track)]
    known = [s for s in same if s is not None]
    return known.count(False), len(known)


def _sounds_like(sound: Sound, track: Track) -> bool | None:
    """Whether AcoustID hears the track in a file, None where it cannot say."""
    if track.recording and any(song.get("id") == track.recording for song in sound.songs):
        return True
    # The same song is there as several recordings, some without a name.
    named = [song for song in sound.songs if song.get("title")]
    if not named or not track.title:
        return None
    return any(_same_named(song, track) for song in named)


def _heard_as(sound: Sound | None, track: Track | None) -> str:
    """The track as AcoustID names it, "" where it does not hear it. It may
    file another song under the same sound, which would be named instead."""
    if not sound or not track:
        return ""
    named = [song for song in sound.songs if song.get("title")]
    ours = [s for s in named if track.recording and s.get("id") == track.recording]
    ours += [s for s in named if track.title and _same_named(s, track)]
    if not ours:
        return ""
    return _name_of(ours[0])


def _name_of(song: dict) -> str:
    artists = ", ".join(a["name"] for a in song.get("artists") or [] if a.get("name"))
    return " - ".join(part for part in (artists, song["title"]) if part)


def _same_recorded_song(a: dict, b: dict) -> bool:
    """By the title and one of the artists: Madonna and The Hangovers both
    have a "Sorry"."""
    return _same_title(a["title"], b["title"]) and _share_artist(a, b)


def _share_artist(a: dict, b: dict) -> bool:
    """Whether they have one of the artists in common, or one names none."""
    ours, theirs = a.get("artists") or [], b.get("artists") or []
    return (
        not ours
        or not theirs
        or any(
            (one.get("id") and one["id"] == other.get("id"))
            or _same_artist(one.get("name") or "", other.get("name") or "")
            for one in ours
            for other in theirs
        )
    )


def _filed_under(sound: Sound) -> list[list[dict]]:
    """The songs AcoustID has the sound as, each with its recordings, the one
    with the most first. Of 35,000 songs a quarter had more than one, mostly
    a single recording filed wrongly beside many of the right song."""
    songs: list[list[dict]] = []
    # Two sounds alike may both list it.
    for song in {s["id"]: s for s in reversed(sound.songs) if s.get("title")}.values():
        for others in songs:
            if _same_recorded_song(song, others[0]):
                others.insert(0, song)
                break
        else:
            songs.insert(0, [song])
    return sorted(songs, key=len, reverse=True)


# So many times as often another song has to be there.
_STRAY = 3


def _is_stray(sound: Sound, track: Track) -> bool:
    """Whether the track is among the songs of the sound, but likely filed
    there by mistake."""
    songs = _filed_under(sound)
    ours = [
        len(entries)
        for entries in songs
        if any(
            (track.recording and s["id"] == track.recording)
            or (track.title and _same_named(s, track))
            for s in entries
        )
    ]
    return bool(ours) and len(songs[0]) >= _STRAY * max(ours)


_BETWEEN_ARTISTS = re.compile(
    r"[;,&/+•]|\s(?:presents?|pres\.?|with|mit|vs\.?|versus|and|und|et|y|e|x|meets)\s",
    re.IGNORECASE,
)


def heard_against_tags(file: File, sound: Sound) -> str:
    """Whether AcoustID surely hears the song a file's tags name: "same",
    "other", or "" where one of them does not say."""
    if not sound.sure or _NO_TITLE.fullmatch(file.title.strip()):
        return ""
    # Several are one text by now, and may each be the one it knows. "&" may
    # stand between two of them or in one's name.
    names = [file.artist]
    for artist in file.artist.split(";"):
        names += [artist, *_BETWEEN_ARTISTS.split(_FEATURING.sub("", artist))]
    credit = [{"name": name} for name in _once([name.strip() for name in names])]
    recording = mbid(file.mb_recording)
    # A medley is known by one of its songs.
    alike = [
        _sounds_like(
            sound,
            Track("", 0, 0, "", title, file.artist, 0, recording, {}, {"artist-credit": credit}),
        )
        for title in _once([file.title, *file.title.split(" / ")])
        if title.strip()
    ]
    if any(alike):
        return "same"
    return "other" if False in alike else ""


# Where a title goes on to say which part or version of the song it is.
_ADDITION = re.compile(r"\s*[(\[:,/]|\s+-\s")


def _named_within(title: str, longer: str) -> bool:
    """Whether `longer` is the title with something added: "Song (Live)" is
    "Song", and "One More Time" is not "One"."""
    key, (whole, _, _) = _title_key(title)[0], _title_key(longer)
    if any(_title_key(longer[: m.start()])[0] == key for m in _ADDITION.finditer(longer)):
        return True
    added = whole.removeprefix(f"{key} ")
    return added != whole and _VERSION_WORDS.issuperset(added.split())


def _same_artist(a: str, b: str) -> bool:
    """Spaces aside: similar() takes the 2 of "2 Eivissa" for a number that
    "2Eivissa" lacks."""
    joined = [_title_key(name)[0].replace(" ", "") for name in (a, b)]
    return joined[0] == joined[1] or similar(a, b) >= _SAME_TITLE


def _same_title(a: str, b: str) -> bool:
    """Also "Song (Live)" and "Song", which MusicBrainz often files under one
    sound."""
    return (
        _ratio(_title_key(a)[0], _title_key(b)[0]) >= _SAME_TITLE
        or _named_within(a, b)
        or _named_within(b, a)
    )


def _same_named(song: dict, track: Track) -> bool:
    if not _same_title(song["title"], track.title):
        return False
    credit = _credit(track.raw) or _credit(track.raw.get("recording") or {})
    ids = {(part.get("artist") or {}).get("id") for part in credit}
    names = [name for part in credit if (name := _credit_name(part))]
    artists = song.get("artists") or []
    if not artists or not names:
        return True
    return any(
        (artist.get("id") and artist["id"] in ids)
        or any(_same_artist(artist.get("name") or "", name) for name in names)
        for artist in artists
    )


def _against(files: list[File], pairs: dict[str, Pair], sounds: dict[str, Sound]) -> list[dict]:
    """The doubts that hold whatever the tags say: they may all be right for
    the album, and on the files of another one."""
    found = []
    off, of = _other_lengths(files, pairs)
    if off >= _FEWEST_OFF and off * 2 > of:
        found.append({"kind": "lengths", "have": off, "of": of})
    said = [
        (sound, _sounds_like(sound, track))
        for f in files
        if (sound := sounds.get(f.id)) and (p := pairs.get(f.id)) and (track := p.track)
    ]
    other = sum(alike is False and sound.sure for sound, alike in said)
    if other:
        found.append({"kind": "sound", "have": other, "of": len(files)})
    return found


def _with_sound(
    shown: dict[str, dict], pairs: dict[str, Pair], sounds: dict[str, Sound]
) -> dict[str, dict]:
    """The tags with AcoustID's id, where it hears that very song."""
    out = {}
    for id, values in shown.items():
        sound, track = sounds.get(id), pairs[id].track
        if values and sound and track and sound.sure and sound.id and _sounds_like(sound, track):
            values = {**values, "acoustid": [sound.id]}
        out[id] = values
    return out


def _by_ear(files: list[File], sounds: dict[str, Sound]) -> dict[str, list[str]]:
    """The recordings of files whose tags say nothing. For all others the
    sound only confirms: a recording is on many releases, and cannot say
    which one somebody has."""
    return {
        f.id: [song["id"] for song in sound.songs]
        for f in files
        if (sound := sounds.get(f.id))
        and sound.songs
        and _NO_TITLE.fullmatch(f.title.strip())
        and not (mbid(f.mb_recording) or mbid(f.mb_releasetrack))
    }


def doubts(release: dict, pairs: dict[str, Pair], points: int) -> list[dict]:
    """Why somebody should look before the files are taken for this release;
    empty for a clear match. Each with how many of how many."""
    songs, tracks = len(pairs), _track_count(release)
    unsure = sum(p.confidence != "high" for p in pairs.values())
    found = [
        ("missing", songs, tracks, songs < tracks),
        ("extra", songs, tracks, songs > tracks),
        ("pairs", unsure, songs, unsure > 0),
        ("score", points, 100, points < _CLEAR_SCORE),
    ]
    return [{"kind": kind, "have": have, "of": of} for kind, have, of, holds in found if holds]


def _verdict(
    release: dict, files: list[File], want: Wanted, sounds: dict[str, Sound] | None = None
) -> dict | None:
    """A release for files nobody has looked at yet, None for one that is
    more likely another album; one the files name is never that. `incomplete` is an album of which songs are
    missing, but those there are fit it without a doubt."""
    sounds = sounds or {}
    by_ear = _by_ear(files, sounds)
    shown = matched(release, files, heard=by_ear, want=want)
    points = shown["release"]["score"]
    # How many songs are there says nothing against the album.
    fitting = score(release, files, replace(want, count=0))
    if not shown["release"]["own"] and max(points, fitting) < _LIKELY_SCORE:
        return None
    pairs = pair(release, files, heard=by_ear)
    against = doubts(release, pairs, points) + _against(files, pairs, sounds)
    kinds = {doubt["kind"] for doubt in against}
    incomplete = (
        "missing" in kinds
        and not kinds & {"extra", "pairs", "lengths", "sound"}
        and fitting >= _CLEAR_SCORE
    )
    if incomplete:
        against = [doubt for doubt in against if doubt["kind"] == "missing"]
    return {
        "release": shown["release"],
        "fields": _with_sound(shown["fields"], pairs, sounds),
        "clear": not against,
        "incomplete": incomplete,
        "doubts": against,
    }


async def best(
    files: list[File],
    artist: str = "",
    album: str = "",
    preferences: Preferences = Preferences(),
    sounds: dict[str, Sound] | None = None,
) -> dict | None:
    """The likeliest release with the tags that follow, for files nobody has
    looked at yet. `artist` and `album` are for files that name neither.
    `sounds` are what AcoustID hears in the files, where it was asked."""
    by_ear = _by_ear(files, sounds or {})
    found = await candidates(files, artist, album, heard=by_ear, preferences=preferences)
    likely = None
    release = await _still_there(found[0]["id"]) if found else None
    if release:
        want = wanted(files, artist, album)
        likely = await asyncio.to_thread(_verdict, release, files, want, sounds)
        # The edition the files name is never exchanged for another.
        if found[0]["own"] or (likely and (likely["clear"] or likely["incomplete"])):
            return likely
    return await _part_of(files, artist, album, preferences, sounds) or likely


async def best_of(
    editions: list[str],
    files: list[File],
    artist: str = "",
    album: str = "",
    complete: bool = False,
) -> dict | None:
    """The first of these releases the files surely are, with none missing
    where `complete`."""
    want = wanted(files, artist, album)
    unnumbered = [replace(f, track="", disc="") for f in files]
    for id in editions:
        release = await _still_there(id)
        if not release:
            continue
        # Another edition may count differently (_surely_on).
        for listed in (files, unnumbered):
            verdict = await asyncio.to_thread(_verdict, release, listed, want)
            if verdict and (verdict["clear"] or (verdict["incomplete"] and not complete)):
                return verdict
    return None


async def _still_there(id: str) -> dict | None:
    """The release, None if it was removed since the search listed it."""
    try:
        return await fetch_release(id)
    except ReleaseNotFound:
        return None


# ── the album a few songs are from ──────────────────────────────────────────

# Songs looked for one by one; the others are then compared with the album.
_MAX_SOUGHT = 3
_PRIMARY_TYPES = ("Album", "EP", "Single")


async def _part_of(
    files: list[File],
    artist: str,
    album: str,
    preferences: Preferences,
    sounds: dict[str, Sound] | None = None,
) -> dict | None:
    """The album the songs are surely from, where the likeliest release is
    not it: a single is often called like its album, and fits a few songs
    better by their number."""
    want = wanted(files, artist, album)
    found = None
    if want.album:
        groups = await _groups_named(files, want, preferences)
        found = await _surely_on(groups, files, want, preferences, sounds)
    if not found and not any(f.album.strip() for f in files):
        # What the folder is called need not be an album.
        groups = await _groups_with(files, want, preferences)
        found = await _surely_on(groups, files, replace(want, album=""), preferences, sounds)
    return found


async def _surely_on(
    groups: list[str],
    files: list[File],
    want: Wanted,
    preferences: Preferences,
    sounds: dict[str, Sound] | None = None,
) -> dict | None:
    unnumbered = [replace(f, track="", disc="") for f in files]
    for group in groups:
        async for release, _ in _holding_all(group, files, set(), preferences, by_number=True):
            # Titles and lengths decide: another edition may count differently.
            for listed in (files, unnumbered):
                verdict = await asyncio.to_thread(_verdict, release, listed, want, sounds)
                if verdict and (verdict["clear"] or verdict["incomplete"]):
                    return verdict
    return None


async def _groups_named(files: list[File], want: Wanted, preferences: Preferences) -> list[str]:
    """The albums (release groups) called what the files say, an album before
    the single of that name."""
    named = await _by_name(want)
    uncounted = replace(want, count=0)

    def order(entry: dict) -> tuple:
        return (-score(entry, files, uncounted) - preferences.bonus(entry), _type_rank(entry))

    return _groups(sorted(named, key=order))[:_MAX_GROUPS]


async def _groups_with(files: list[File], want: Wanted, preferences: Preferences) -> list[str]:
    """The artist's own albums with these songs, for files that name none.
    Compilations are left out: a song belongs on the album it came out on."""
    artist = want.artist
    sought = [f for f in files if f.title.strip() and f.duration > 0][:_MAX_SOUGHT]
    if not artist:
        return []
    by_id: dict[str, dict] = {}
    common: set[str] | None = None
    for file in sought:
        entries = [
            release
            for recording in await _recordings_named(file, artist)
            if similar(file.title, recording.get("title") or "") >= _SAME_TITLE
            for release in recording.get("releases") or []
            if _is_own_album(release)
        ]
        for entry in entries:
            id = entry["release-group"]["id"]
            if id not in by_id or _date(entry) < _date(by_id[id]):
                by_id[id] = entry
        ids = {entry["release-group"]["id"] for entry in entries}
        # One not found may be written differently: all are compared with the
        # album in the end.
        if not ids:
            continue
        common = ids if common is None else common & ids
        if not common:
            return []

    def order(id: str) -> tuple:
        entry = by_id[id]
        avoided = any(t in preferences.avoid_types for t in _types(entry))
        preferred = _rank(preferences.types, _types(entry))
        return avoided, -preferred, _type_rank(entry), _date(entry), id

    return sorted(common or (), key=order)[:_MAX_GROUPS]


async def _recordings_named(file: File, artist: str) -> list[dict]:
    phrase = recommendations.phrase
    title = _FEATURING.sub("", file.title).strip() or file.title
    shortest = max(0, round((file.duration - _LENGTH_TOLERANCE) * 1000))
    longest = round((file.duration + _LENGTH_TOLERANCE) * 1000)
    # By length too: a well-known song has hundreds of live recordings.
    query = (
        f"recording:{phrase(title)} AND artist:{phrase(artist)} AND dur:[{shortest} TO {longest}]"
    )
    found = await _ask("recording", {"query": query, "limit": str(_SEARCH_LIMIT)})
    return (found or {}).get("recordings") or []


def _is_own_album(release: dict) -> bool:
    """Neither by various artists nor a compilation, live album or the like."""
    group = release.get("release-group") or {}
    return bool(
        group.get("id")
        and group.get("primary-type") in _PRIMARY_TYPES
        and not group.get("secondary-types")
        and release.get("status") in (None, "Official")
        and not _is_various(release)
    )


def _type_rank(release: dict) -> int:
    primary = (release.get("release-group") or {}).get("primary-type")
    return _PRIMARY_TYPES.index(primary) if primary in _PRIMARY_TYPES else len(_PRIMARY_TYPES)


def _date(release: dict) -> str:
    return release.get("date") or "9999"


def _groups(releases: list[dict]) -> list[str]:
    return _once([(release.get("release-group") or {}).get("id") or "" for release in releases])


# ── parts that may be one album ─────────────────────────────────────────────

# Asked for in full, to learn which album they are editions of.
_MAX_OWN_RELEASES = 3
_MAX_GROUPS = 2
_MAX_EDITION_PAGES = 8
# Of those that seemed to hold all songs, how many are looked at in full.
_MAX_HOLDING = 3
_EDITIONS_INC = "recordings+media+release-groups"


async def _groups_of(files: list[File], want: Wanted) -> tuple[list[str], set[str]]:
    """The albums (release groups) the files could be of, the likeliest first,
    and the releases the files name, by the ids those have now."""
    own = Counter(id for f in files if (id := mbid(f.mb_release)))
    groups, named_now = [], set()
    for id, _ in own.most_common(_MAX_OWN_RELEASES):
        try:
            release = await fetch_release(id)
        except ReleaseNotFound:
            continue
        named_now.add(release["id"])
        groups.append((release.get("release-group") or {}).get("id") or "")
    if not any(groups):
        named = await _by_name(want)
        named.sort(key=lambda entry: -score(entry, files, want))
        groups = [(entry.get("release-group") or {}).get("id") or "" for entry in named]
    return _once([group for group in groups if group])[:_MAX_GROUPS], named_now


async def _editions(group: str) -> list[dict]:
    """All editions of an album with their songs. MusicBrainz answers with
    fewer than asked for once they have many songs together."""
    found: dict[str, dict] = {}
    offset = 0
    for _ in range(_MAX_EDITION_PAGES):
        query = {"release-group": group, "inc": _EDITIONS_INC, "limit": str(_SEARCH_LIMIT)}
        if offset:
            query["offset"] = str(offset)
        answer = await _ask("release", query) or {}
        page = answer.get("releases") or []
        found.update({release["id"]: release for release in page if release.get("id")})
        offset += len(page)
        if not page or offset >= (answer.get("release-count") or 0):
            break
    return list(found.values())


def _all_on(release: dict, files: list[File]) -> list[File] | None:
    """The files if each surely is a track of its own on the release, with
    their numbers or without: another edition counts differently."""

    def sure(file: File, paired: Pair) -> bool:
        if paired.track is None:
            return False
        if paired.confidence == "high":
            return True
        # Another cut of it, as long as the file names the very recording.
        named = file.mb_recording and file.mb_recording.lower() == paired.track.recording
        against = set(paired.notes) - ({"number", "length"} if named else {"number"})
        return not against and _title_match(file, paired.track) is not None

    for listed in (files, [replace(f, track="", disc="") for f in files]):
        pairs = pair(release, listed)
        if all(sure(f, pairs[f.id]) for f in listed):
            return listed
    return None


async def _holding_all(
    group: str,
    files: list[File],
    own: set[str],
    preferences: Preferences,
    by_number: bool = False,
) -> AsyncIterator[tuple[dict, list[File]]]:
    """The editions of an album with all of the files, and the files as they
    are found on it: one they name themselves, then a preferred one, then the
    one with the fewest songs besides. `by_number` puts those before it that
    count as the files do."""

    def misnumbered(release: dict) -> int:
        return sum("number" in p.notes for p in pair(release, files).values())

    def rank(release: dict) -> tuple:
        return (
            release["id"] not in own,
            misnumbered(release) if by_number else 0,
            -preferences.bonus(release),
            release.get("status") not in (None, "Official"),
            _track_count(release),
            _date(release),
            release["id"],
        )

    def holding(releases: list[dict]) -> list[str]:
        fit = [release for release in releases if release.get("id") and _all_on(release, files)]
        return [release["id"] for release in sorted(fit, key=rank)]

    editions = await _editions(group)
    for id in (await asyncio.to_thread(holding, editions))[:_MAX_HOLDING]:
        release = await _still_there(id)
        listed = release and await asyncio.to_thread(_all_on, release, files)
        if release and listed:
            yield release, listed


async def best_together(
    files: list[File],
    artist: str = "",
    album: str = "",
    preferences: Preferences = Preferences(),
    sounds: dict[str, Sound] | None = None,
) -> dict | None:
    """As best(), for the files of several albums that may be parts of one:
    the edition that holds all of them, however many songs are missing. None
    where there is no such edition, which leaves the parts what they are."""
    want = wanted(files, artist, album)
    groups, own = await _groups_of(files, want)
    own |= _own_releases(files)

    for group in groups:
        async for release, listed in _holding_all(group, files, own, preferences):
            shown = await asyncio.to_thread(matched, release, listed, want=want)
            pairs = await asyncio.to_thread(pair, release, listed)
            against = _against(listed, pairs, sounds or {})
            return {
                "release": shown["release"],
                "fields": _with_sound(shown["fields"], pairs, sounds or {}),
                "clear": not against,
                "doubts": against,
                "joins": True,
            }
    return None
