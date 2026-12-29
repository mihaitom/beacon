"""core/song_sort.py - which album each of an artist's songs belongs on, by
the library's settings. For songs that are tagged as what they are, only
scattered: over compilations, singles and editions.

Nothing moves without a gain. An album at least half there stays together,
and a song goes only where the release has a track of its length. Songs that
came out on compilations alone go on as few of them as possible. What may be
another version of the song is only suggested.

Or, if asked for, all of it afresh (`_Sorting.afresh`): no song belongs
anywhere yet, and the fullest albums are made of them. One is taken apart only
where that brings songs together, not to scatter them (`keep_together`).

Or only the editions of an album put together (`_Sorting.joined`): all other
songs stay where they are.
"""

import asyncio
import heapq
import re
from collections import Counter, defaultdict
from collections.abc import Callable, Container, Iterable, Mapping
from dataclasses import dataclass, field, replace
from enum import StrEnum

from core import (
    deezer,
    mb_ask,
    mb_release,
    recommendations,
    recording_cache,
    song_match,
    song_names,
    song_sound,
)
from core.tag_match import Preferences, is_best_of

_COMPILATION = "Compilation"
# Songs asked about by name in one question. In their length hardly any has
# more than a few recordings; in any length some have a hundred by themselves.
_NAMED_AT_ONCE = 10
_NAMED_AT_ONCE_ANY_LENGTH = 5
_MOST = 100  # recordings in one answer, MusicBrainz' limit
# Around the length asked for, so that one answer does for a file a little off.
_ABOUT_SECONDS = 10
# Said of a track and not of the song, these make it another one, though
# MusicBrainz files both as one recording.
_TELLING = frozenset(
    ["live", "instrumental", "karaoke", "acoustic", "unplugged", "demo", "acapella", "backing"]
)
_MIXES = frozenset(["mix", "remix", "rmx", "edit", "version"])
# Beside the name of whoever mixed it.
_OF_ANY_MIX = _MIXES | frozenset(
    ["radio", "club", "vocal", "video", "single", "album", "extended", "short", "long", "full"]
    + ["main", "special", "exclusive", "original", "the", "and", "vs", "feat", "dj", "mc", "re"]
    + ["7", "12", "inch"]
)
_WORDS = re.compile(r"[^\W_]+")
_IN_BRACKETS = re.compile(r"[(\[]([^()\[\]]*)[)\]]")
# Samplers aside, which is all that songs without a home came out on.
_ON_AN_ALBUM = (
    "(primarytype:single OR primarytype:ep"
    " OR (primarytype:album AND NOT secondarytype:compilation))"
)


class Compilations(StrEnum):
    """What becomes of songs on compilations."""

    DISSOLVE = "dissolve"
    EQUAL = "equal"
    GATHER = "gather"

    @classmethod
    def of(cls, preferences: Preferences) -> "Compilations":
        if _COMPILATION in preferences.avoid_types:
            return cls.DISSOLVE
        return cls.GATHER if _COMPILATION in preferences.types else cls.EQUAL


class Why(StrEnum):
    """What a song's place was decided by."""

    MOVES = "moves"
    WHOLE = "whole"  # its album is at least half there
    BEST = "best"  # nothing better came out
    THERE = "there"  # the better album has the song already
    ALONE = "alone"  # out on compilations only, and to be kept with its artist
    UNKNOWN = "unknown"  # MusicBrainz does not know the recording
    UNLISTED = "unlisted"  # MusicBrainz does not have it on its album
    UNHEARD = "unheard"  # neither its tags nor its sound say which recording


class Fits(StrEnum):
    """Whether a song is right where it is."""

    LISTED = "listed"
    OTHER_LENGTH = "other_length"
    UNLISTED = "unlisted"
    NO_ALBUM = "no_album"  # its tags name no release
    UNKNOWN = "unknown"


@dataclass(frozen=True)
class Song:
    id: str
    release: str
    duration: float
    recordings: tuple[str, ...]
    # What AcoustID hears in it, where that is what its tags say.
    sound: song_sound.Sound | None = None


@dataclass
class Shelf:
    """What the library has of a release."""

    songs: set[str] = field(default_factory=set)
    # The songs on each track: by its id, or for files that name none by its
    # disc and number.
    tracks: dict[str | tuple[int, int], set[str]] = field(default_factory=dict)
    # Its release group, "" where the files do not say.
    group: str = ""


@dataclass(frozen=True)
class Place:
    song: str
    why: Why
    # Where to, or the better album that has it.
    option: dict | None = None
    # The song that has its place there.
    there: str = ""
    # An album of its artist's that has another version of it, and room for it.
    maybe: dict | None = None
    # Its track where it is, and whether it is right there.
    now: dict | None = None
    fits: Fits = Fits.UNKNOWN


def _with(preferences: Preferences, compilations: Compilations) -> Preferences:
    """The settings, as if they said this about compilations."""
    types = tuple(t for t in preferences.types if t != _COMPILATION)
    avoid = tuple(t for t in preferences.avoid_types if t != _COMPILATION)
    if compilations is Compilations.DISSOLVE:
        avoid += (_COMPILATION,)
    elif compilations is Compilations.GATHER:
        # Where it was put, or else before all others.
        types = preferences.types if _COMPILATION in preferences.types else (_COMPILATION, *types)
    return replace(preferences, types=types, avoid_types=avoid)


def _artists(credited: dict) -> list[str]:
    return [(p.get("artist") or {}).get("id") or "" for p in mb_release.credit_of(credited)]


def main_artist(recordings: Mapping[str, dict], ids: Iterable[str]) -> dict[str, str]:
    """Whose song it is, without its guests."""
    for id in ids:
        for part in mb_release.credit_of(recordings.get(id) or {})[:1]:
            artist = part.get("artist") or {}
            name = artist.get("name") or part.get("name") or ""
            return {
                "id": artist.get("id") or "",
                "name": name,
                "sort": artist.get("sort-name") or name,
            }
    return {"id": "", "name": "", "sort": ""}


def _by_its_artist(recording: dict, release: dict) -> bool:
    """Not another one's album that holds the song, such as a mixtape. For a
    sampler of various artists its kind decides."""
    # A release names its artist only where that is another one.
    of = set(_artists(release))
    return not of or bool(of & set(_artists(recording))) or mb_release.is_various(release)


def is_compilation(release: dict) -> bool:
    """Not all samplers of various artists are filed as one."""
    return _COMPILATION in mb_release.types_of(release) or mb_release.is_various(release)


def _is_single(release: dict) -> bool:
    return mb_release.types_of(release)[:1] == ["Single"]


def _is_official(release: dict) -> bool:
    return release.get("status") in (None, "Official")


def has_home(song: Song, recordings: Mapping[str, dict]) -> bool:
    """Whether it came out in its length on more than compilations."""
    return any(
        not is_compilation(release) and _is_official(release)
        for release, _, sure in _options(song, recordings)
        if sure
    )


def _words(text: str) -> set[str]:
    return set(_WORDS.findall(text.casefold()))


def _mixed_by(title: str) -> set[str]:
    return {
        word
        for said in map(_words, _IN_BRACKETS.findall(title))
        if said & _MIXES
        for word in said - _OF_ANY_MIX
        # Of "Ann's mix" the "s" is nobody's name.
        if len(word) > 1 or word.isdigit()
    }


def _is_same_mix(by: set[str], other: set[str]) -> bool:
    """By the words _mixed_by() gives. One may leave some out, or misspell them."""
    if {w for w in by if w.isdigit()} != {w for w in other if w.isdigit()}:
        return False
    return by == other or 2 * len(by & other) >= min(len(by), len(other)) > 0


def _is_sure(option: dict, now: dict | None, recording: dict, own: dict) -> bool:
    """Whether it is the version the song has where it is `now`: one recording
    at MusicBrainz can be several, by the names and albums it has. `own` is the
    recording the song is, `recording` the one that is on the track: AcoustID
    also has a live version or a remix for the sound of another."""
    title = now["title"] if now else recording.get("title") or ""
    said, there = _words(title), _words(option["title"])
    if (there - said) & _TELLING:
        return False
    by, by_there = _mixed_by(title), _mixed_by(option["title"])
    if by and by_there and not _is_same_mix(by, by_there):
        return False
    known = said | _words(own.get("disambiguation") or "")
    if recording is not own:
        if (_words(recording.get("disambiguation") or "") - known) & _TELLING:
            return False
        # A "radio edit" is not the one somebody else made.
        if by_there and not by and said & _MIXES:
            return False
    types = option["types"]
    if "Live" in types and not known & {"live", "unplugged"}:
        return bool(now) and "Live" in now["types"]
    # An artist's album of remixes. Samplers are often mixed.
    remixes = types[:1] == ["Album"] and {"Remix", "DJ-mix"} & set(types)
    return not remixes or _COMPILATION in types or option["various"] or bool(known & _MIXES)


def _sounds_other(song: Song, option: dict, recording: dict) -> bool:
    """Whether AcoustID hears another song or version in the file than this
    track is. Judged by it again once the file has the track's tags
    (song_sound.heard_against_tags), so it is better said before."""
    if not song.sound or not song.sound.sure:
        return False
    credit = {"artist-credit": mb_release.credit_of(recording)}
    heard = [
        song_sound.sounds_like(
            song.sound,
            mb_release.Track("", 0, 0, "", title, "", 0, recording["id"], {}, credit),
        )
        for title in mb_release.once([option["title"], *option["title"].split(" / ")])
    ]
    return False in heard and not any(heard)


def _tagged(song: Song, recordings: Mapping[str, dict]) -> tuple[str, dict, dict] | None:
    """Its recording, release and track by its tags, whatever the length."""
    here = [
        (id, release, song_match._option(recordings[id], release, track))
        for id in song.recordings
        if id in recordings
        for release, track in song_match._tracks(recordings[id])
        if release["id"] == song.release
    ]
    return min(
        here,
        key=lambda h: (not h[2]["length"], abs(h[2]["length"] - song.duration)),
        default=None,
    )


def _same_track(song: Song, recordings: Mapping[str, dict]) -> list[tuple[dict, dict]]:
    """The track the song has by its tags, on the other editions of its album.
    A file of another length is as right there as where it is."""
    if not (tagged := _tagged(song, recordings)):
        return []
    its_id, its_release, its = tagged
    if not its["length"]:
        return []
    return [
        (release, option)
        # A remaster may be a recording of its own.
        for id in song.recordings
        if id in recordings
        for release, track in song_match._tracks(recordings[id])
        for option in [song_match._option(recordings[id], release, track)]
        if song_match._group(release) == song_match._group(its_release)
        and option["length"]
        and not song_match._off(option["length"], its["length"])
        # An artist's album may hold a remix of another one's song.
        and (_by_its_artist(recordings[id], release) or _artists(release) == _artists(its_release))
        and _is_sure(option, its, recordings[id], recordings[its_id])
        and not _sounds_other(song, option, recordings[id])
    ]


def _options(song: Song, recordings: Mapping[str, dict]) -> list[tuple[dict, dict, bool]]:
    """Every (release, track) it is on, in its length, and whether that is
    surely the same version."""
    seen = {}
    for id in song.recordings:
        recording = recordings.get(id) or {}
        for release, track in song_match._tracks(recording):
            option = song_match._option(recording, release, track)
            if (
                option["length"]
                and not song_match._off(option["length"], song.duration)
                and _by_its_artist(recording, release)
            ):
                option["otherSound"] = _sounds_other(song, option, recording)
                seen[release["id"], option["track"]] = (release, option, recording)
    now, own = next(
        (
            (option, recording)
            for release, option, recording in seen.values()
            if release["id"] == song.release
        ),
        (None, next((recordings[id] for id in song.recordings if id in recordings), {})),
    )
    return [
        (
            release,
            option,
            release["id"] == song.release
            or (not option["otherSound"] and _is_sure(option, now, recording, own)),
        )
        for release, option, recording in seen.values()
    ]


def _fewest(
    waiting: Mapping[str, Iterable[str]],
    there: Callable[[str], int],
    order: Callable[[str], tuple],
    share: Callable[[str, int], float] = lambda release, songs: 0,
) -> list[tuple[str, list[str]]]:
    """Songs onto as few of their releases as possible: the one that takes the
    most first, counting what is on it, then by `order`. A release that is
    there costs none, so those come before all others, and with `share` first
    the one that gets fullest."""
    left = {song: set(releases) for song, releases in waiting.items()}
    takes: dict[str, set[str]] = {}
    for song, releases in left.items():
        for release in releases:
            takes.setdefault(release, set()).add(song)

    def rank(release: str) -> tuple:
        has = there(release)
        then = has + len(takes[release])
        return (has == 0, -share(release, then) if has else 0, -then, order(release))

    # What a release takes only gets less, so an old rank is never too bad.
    heap = [(rank(release), release) for release in takes]
    heapq.heapify(heap)
    out = []
    while heap:
        known, release = heapq.heappop(heap)
        if not takes[release]:
            continue
        if (now := rank(release)) != known:
            heapq.heappush(heap, (now, release))
            continue
        songs = sorted(takes[release])
        out.append((release, songs))
        for song in songs:
            for other in left.pop(song):
                takes[other].discard(song)
    return out


# ── finding them ────────────────────────────────────────────────────────────


@dataclass
class Found:
    recordings: dict[str, dict]
    songs: list[Song]
    # By song, albums of its artist's that have it in another length or
    # version, the best first: only a listener can say whether one will do.
    maybe: dict[str, list[dict]]


async def look_up(songs: list[Song], preferences: Preferences) -> Found:
    """What the songs came out on. MusicBrainz often lists a song on a sampler
    as a recording of its own, so those out on nothing else are looked for by
    artist and title as well: in their length wherever they are, and then in
    any length on an album."""
    ids = mb_release.once([id for song in songs for id in song.recordings])
    recordings = await song_match._recordings(ids)
    known = {song.id: song for song in songs}

    def homeless() -> dict[str, dict]:
        out = {}
        for song in known.values():
            about = next((recordings[id] for id in song.recordings if id in recordings), None)
            if about and _name(about) and not has_home(song, recordings):
                out[song.id] = about
        return out

    asked = homeless()
    named = {id: _question(about, known[id].duration) for id, about in asked.items()}
    answers = await _by_name(list(named.values()), _NAMED_AT_ONCE)

    def add(id: str, same: list[str]) -> None:
        song = known[id]
        more = tuple(r for r in same if r not in song.recordings)
        known[id] = replace(song, recordings=(*song.recordings, *more))

    recordings |= answers.recordings
    for id, question in named.items():
        add(id, [r for r in answers.of(question) if _is_same_version(recordings[r], asked[id])])

    asked = homeless()
    named = {id: _question(about) for id, about in asked.items()}
    answers = await _by_name(list(named.values()), _NAMED_AT_ONCE_ANY_LENGTH)
    recordings |= answers.recordings
    maybe = {}
    for id, question in named.items():
        same = [recordings[r] for r in answers.of(question)]
        same = [r for r in same if _is_same(r, asked[id])]
        # A stable sort: those that are only longer or shorter come first.
        same.sort(key=lambda r: not _is_same_version(r, asked[id]))
        if options := _other_versions(known[id], same, preferences):
            maybe[id] = options
        add(id, [r["id"] for r in same if _is_same_version(r, asked[id])])
    return Found(recordings, list(known.values()), maybe)


def heard_as(sound: Iterable[dict], recording: str) -> set[str]:
    """The other recordings AcoustID has for a sound that are the version
    `recording` is. Samplers often have one of their own for the same audio."""
    sound = list(sound)
    tagged = next((song for song in sound if song["id"] == recording), None)
    if not tagged:
        return set()

    def by(song: dict) -> str:
        return deezer.plain(next((a["name"] for a in song["artists"]), ""))

    return {
        song["id"]
        for song in sound
        if by(song) == by(tagged) and _is_same_title(song["title"], tagged["title"])
    }


@dataclass(frozen=True)
class _Question:
    """Recordings of an artist by their title, without what is in brackets:
    that is written in too many ways. `about` 0 is for those on albums."""

    artist: str
    title: str
    about: int = 0

    @property
    def query(self) -> str:
        # As it is written: MusicBrainz finds "Can't" by neither "Cant" nor "Can t".
        query = f"arid:{self.artist} AND recording:{recommendations.phrase(self.title)}"
        if not self.about:
            return f"{query} AND {_ON_AN_ALBUM}"
        low, high = self.within
        return f"{query} AND dur:[{max(0, int(1000 * low))} TO {int(1000 * high)}]"

    @property
    def within(self) -> tuple[float, float]:
        return self.about - 1.5 * _ABOUT_SECONDS, self.about + 1.5 * _ABOUT_SECONDS

    def is_answered_by(self, recording: dict) -> bool:
        """Which of the questions put together it is an answer to."""
        seconds = (recording.get("length") or 0) / 1000
        low, high = self.within
        return (
            _artists(recording)[:1] == [self.artist]
            and _bare_key(recording.get("title") or "") == _bare_key(self.title)
            and (not self.about or low <= seconds <= high)
        )


def _name(recording: dict) -> tuple[str, str] | None:
    artist = next(iter(_artists(recording)), "")
    title = recording.get("title") or ""
    if not artist or artist == mb_release.VARIOUS_ARTISTS or not _bare_key(title):
        return None
    return artist, _bare(title)


def _question(recording: dict, duration: float = 0) -> _Question:
    artist, title = _name(recording) or ("", "")
    return _Question(artist, title, round(duration / _ABOUT_SECONDS) * _ABOUT_SECONDS)


def _bare(title: str) -> str:
    return " ".join(_IN_BRACKETS.sub(" ", title).split()) or title


def _bare_key(title: str) -> str:
    return song_names.title_key(_bare(title))[0]


def _without_mix(title: str) -> str:
    return _IN_BRACKETS.sub(lambda m: "" if _words(m[1]) & _MIXES else m[0], title).strip()


def _is_same_title(title: str, other: str) -> bool:
    """The same song, mixed by the same one: a radio edit and a club mix of it
    are told apart by their length."""
    if song_names.title_key(_without_mix(title)) != song_names.title_key(_without_mix(other)):
        return False
    return _is_same_mix(_mixed_by(title), _mixed_by(other))


def _versions(recording: dict) -> set[str]:
    """What the title does not say: "live, 1987-07-04"."""
    said = song_names.title_key(recording.get("disambiguation") or "")[1]
    return set(said) - _MIXES


def _is_same(recording: dict, other: dict) -> bool:
    return _artists(recording)[:1] == _artists(other)[:1] and _is_same_title(
        _full_title(recording), _full_title(other)
    )


def _full_title(recording: dict) -> str:
    """With the mix, where only the note beside the title names it."""
    title, note = recording.get("title") or "", recording.get("disambiguation") or ""
    return f"{title} ({note})" if _words(note) & _MIXES and not _mixed_by(title) else title


def _is_same_version(recording: dict, other: dict) -> bool:
    return _is_same(recording, other) and _versions(recording) == _versions(other)


@dataclass
class _Answers:
    ids: dict[str, list[str]]
    recordings: dict[str, dict]

    def of(self, question: _Question) -> list[str]:
        return [id for id in self.ids.get(question.query, []) if id in self.recordings]


async def _by_name(questions: list[_Question], at_once: int) -> _Answers:
    """The recordings for each query, several asked for in one question. Kept
    like the recordings themselves."""
    asked = {question.query: question for question in questions}
    kept = await asyncio.to_thread(recording_cache.read, list(asked))
    ids = {query: (answer or {}).get("ids") or [] for query, answer in kept.items()}
    recordings: dict[str, dict] = {}
    missing = [query for query in asked if query not in kept]
    waiting = [missing[i : i + at_once] for i in range(0, len(missing), at_once)]
    while waiting:
        some = waiting.pop()
        query = " OR ".join(f"({one})" for one in some)
        answer = await mb_ask.ask("recording", {"query": query, "limit": str(_MOST)})
        if answer is None:
            continue
        if (answer.get("count") or 0) > _MOST and len(some) > 1:
            half = len(some) // 2
            waiting += [some[:half], some[half:]]
            continue
        found = {r["id"]: r for r in answer.get("recordings") or [] if r.get("id")}
        told = {
            one: {
                "ids": [
                    id for id, recording in found.items() if asked[one].is_answered_by(recording)
                ]
            }
            for one in some
        }
        ids |= {one: answer["ids"] for one, answer in told.items()}
        recordings |= found
        await asyncio.to_thread(recording_cache.write, told | found)
    wanted = [id for some in ids.values() for id in some if id not in recordings]
    return _Answers(ids, recordings | await song_match._recordings(mb_release.once(wanted)))


def _other_versions(song: Song, recordings: list[dict], preferences: Preferences) -> list[dict]:
    options = [
        (
            nth,
            song_match.kind_rank(release, preferences),
            mb_release.date_of(release),
            option["track"],
            option | {"otherSound": _sounds_other(song, option, recording)},
        )
        for nth, recording in enumerate(recordings)
        for release, track in song_match._tracks(recording)
        for option in [song_match._option(recording, release, track)]
        if option["length"]
        and _is_official(release)
        and not is_compilation(release)
        and _by_its_artist(recording, release)
    ]
    return [option for *_, option in sorted(options, key=lambda o: o[:4])]


# ── sorting them ────────────────────────────────────────────────────────────

# One song's move frees the track for the next; long chains are rare.
_ROUNDS = 10
# From here on an album is more there than not.
_MOSTLY = 0.5


class _Sorting:
    def __init__(
        self, songs, recordings, shelves, preferences, compilations, whole_too, fresh, join
    ):
        self.songs = {song.id: song for song in songs}
        self.recordings = recordings
        self.shelves = shelves
        self.mode = compilations
        self.preferences = _with(preferences, compilations)
        self.whole_too = whole_too
        self.fresh = fresh
        self.joining = join
        self.releases = {
            release["id"]: release
            for song in songs
            for id in song.recordings
            for release, _ in song_match._tracks(recordings.get(id) or {})
        }
        self.editions: dict[str, set[str]] = defaultdict(set)
        for id, shelf in shelves.items():
            group = shelf.group or (id in self.releases and song_match._group(self.releases[id]))
            if group and shelf.songs:
                self.editions[group].add(id)
        self.options: dict[str, list[tuple[dict, dict]]] = {}
        # Only to be suggested.
        self.unsure: dict[str, list[dict]] = {}
        for song in songs:
            sure, unsure = [], []
            for release, option, same in _options(song, recordings):
                if same and (fresh or not self.splits(song, release)):
                    sure.append((release, option))
                elif self.is_home(release):
                    unsure.append((self.rank(release), option["date"] or "9999", option))
            self.options[song.id] = sure
            self.unsure[song.id] = [o for *_, o in sorted(unsure, key=lambda u: u[:2])]
        self.places: dict[str, Place] = {}
        # Of each release, how many songs are there to stay.
        self.staying: Counter = Counter({id: len(shelf.songs) for id, shelf in shelves.items()})
        # The songs on each track, and the tracks of each song.
        self.taken: dict[tuple, set[str]] = defaultdict(set)
        self.slots: dict[str, list[tuple]] = defaultdict(list)
        for id, shelf in shelves.items():
            for track, there in shelf.tracks.items():
                for song in there:
                    self.take(song, (id, track))
        self.left: dict[str, list[tuple]] = {}

    def take(self, song: str, slot: tuple) -> None:
        self.taken[slot].add(song)
        self.slots[song].append(slot)

    def on(self, option: dict) -> str:
        """The song that has this track, "" while it is free."""
        return next(
            (min(songs) for slot in self.slots_of(option) if (songs := self.taken.get(slot))), ""
        )

    @staticmethod
    def slots_of(option: dict) -> list[tuple]:
        slots = [(option["release"], option["track"])]
        disc, offset = option["at"] or (0, None)
        if offset is not None:
            slots.append((option["release"], (disc, offset + 1)))
        return slots

    def splits(self, song: Song, release: dict) -> bool:
        """An album that is there would be there a second time, as another
        edition. MusicBrainz does not have this recording on the first."""
        if self.is_compilation(release) or release["id"] in self.shelves:
            return False
        return bool(self.editions.get(song_match._group(release), set()) - {song.release})

    def is_home(self, release: dict) -> bool:
        """An album of its artist's, of a kind that is wanted."""
        return (
            not self.is_compilation(release) and _is_official(release) and not self.kind(release)[0]
        )

    def is_compilation(self, release: dict) -> bool:
        """Where compilations are avoided, that means samplers of various
        artists: a best-of is an album of its artist's. One listed for itself
        is a kind of its own."""
        own = self.mode is Compilations.DISSOLVE or self.preferences.names_best_of
        if own and is_best_of(release):
            return False
        return is_compilation(release)

    def kind(self, release: dict) -> tuple:
        """How far back its kind puts it, see kind_rank(). A best-of comes
        right after the other albums, unless the settings list it."""
        best_of = (
            self.mode is Compilations.DISSOLVE
            and not self.preferences.names_best_of
            and is_best_of(release)
        )
        if best_of:
            group = release["release-group"]
            types = [t for t in group.get("secondary-types") or [] if t != _COMPILATION]
            release = release | {"release-group": group | {"secondary-types": types}}
        avoided, wanted, *more = song_match.kind_rank(release, self.preferences)
        return (avoided, wanted, best_of, *more)

    def rank(self, release: dict) -> tuple:
        kind = self.kind(release)
        return (*kind, mb_release.type_rank(release))

    def here(self, id: str) -> int:
        """Those on it already, whom it spares the move."""
        return len(self.shelves[id].songs) if id in self.shelves else 0

    def order(self, id: str) -> tuple:
        release = self.releases[id]
        return (
            self.rank(release),
            -self.here(id),
            mb_release.date_of(release),
            -self.preferences.bonus(release),
            id,
        )

    def share(self, id: str, songs: int) -> float:
        """How full a release is with so many songs."""
        of = self.releases[id].get("track-count") or 0
        return min(1.0, songs / of) if of else 0

    def whole(self, id: str) -> bool:
        of = self.releases[id].get("track-count") or 0
        return id in self.shelves and len(self.shelves[id].songs) * 2 >= of > 0

    def joined(self) -> list[Place]:
        """Every song where it is, but one edition of an album where one will do."""
        for id, song in self.songs.items():
            if not song.recordings:
                why = Why.UNHEARD
            elif not any(r in self.recordings for r in song.recordings):
                why = Why.UNKNOWN
            elif song.release and song.release not in self.releases:
                why = Why.UNLISTED
            else:
                why = Why.BEST
            self.places[id] = Place(id, why)
        self.join_editions(frozenset())
        return [self.with_now(self.places[id]) for id in self.songs]

    def run(self, alone: bool, maybe: Mapping[str, list[dict]]) -> list[Place]:
        leaving, loose, may_stay = [], [], []
        for id, song in self.songs.items():
            now = self.releases.get(song.release)
            if not song.recordings:
                self.places[id] = Place(id, Why.UNHEARD)
            elif not any(r in self.recordings for r in song.recordings):
                self.places[id] = Place(id, Why.UNKNOWN)
            elif self.fresh:
                leaving.append(id)
            elif not song.release:
                loose.append(id)
            elif now is None:
                self.places[id] = Place(id, Why.UNLISTED)
            elif self.whole(song.release) and not self.whole_too and not _is_single(now):
                self.places[id] = Place(id, Why.WHOLE)
            elif self.is_compilation(now):
                leaving.append(id)
            # A single gives its songs to the album, however complete it is.
            else:
                may_stay.append(id)
        if self.fresh:
            self.rest(self.afresh(leaving), alone)
        else:
            self.dissolve(leaving, alone)
        self.settle(loose)
        # Whoever had the track may have moved on, and an album may have got
        # more songs than the one a song stayed on.
        for _ in range(0 if self.fresh else _ROUNDS):
            moved = [id for id in may_stay if self.stays(id) and self.complete(id)]
            free = {id for id in (*leaving, *loose) if self.is_free(self.places[id])}
            if not moved and not free:
                break
            self.dissolve([id for id in leaving if id in free], alone)
            self.settle([id for id in loose if id in free])
        return [
            self.with_now(self.with_maybe(self.places[id], maybe.get(id, ()))) for id in self.songs
        ]

    def stays(self, id: str) -> bool:
        return id not in self.places or self.places[id].why is Why.BEST

    def is_free(self, place: Place) -> bool:
        """The track another song had."""
        return bool(place.there) and not self.on(place.option)

    def with_now(self, place: Place) -> Place:
        song = self.songs[place.song]
        if not song.release:
            return replace(place, fits=Fits.NO_ALBUM)
        if not any(id in self.recordings for id in song.recordings):
            return place
        if not (now := self.tagged(song)):
            return replace(place, fits=Fits.UNLISTED)
        off = now["length"] and song_match._off(now["length"], song.duration)
        return replace(place, now=now, fits=Fits.OTHER_LENGTH if off else Fits.LISTED)

    def tagged(self, song: Song) -> dict | None:
        """Its track on the release its tags name, whatever the length."""
        found = _tagged(song, self.recordings)
        return found[2] if found else None

    def with_maybe(self, place: Place, options: Iterable[dict]) -> Place:
        """Only for a song on a compilation or on no album: one on an album of
        its artist's is right where it is, whatever else it came out on."""
        now = self.releases.get(self.songs[place.song].release)
        if place.why not in (Why.ALONE, Why.BEST) or (now and not self.is_compilation(now)):
            return place
        options = (*self.unsure[place.song], *options)
        return replace(place, maybe=next((o for o in options if not self.on(o)), None))

    def dissolve(self, leaving: list[str], alone: bool) -> None:
        for id in leaving:
            self.leave(id)
        self.rest(self.home(leaving), alone)

    def rest(self, homeless: list[str], alone: bool) -> None:
        """Songs on compilations that came out on no album of their artist's."""
        if alone and self.mode is Compilations.DISSOLVE:
            self.places |= {id: Place(id, Why.ALONE) for id in homeless}
            return
        self.pack(homeless)

    def afresh(self, songs: list[str]) -> list[str]:
        """All of them off their albums, and onto those that get fullest, one
        album after the other. Gives those on compilations that have none."""
        for id in songs:
            self.leave(id)
        # By release and song, the tracks it could be.
        open_: dict[str, dict[str, list[dict]]] = defaultdict(dict)
        wanted: dict[str, set[str]] = {}
        # Where a song stays for want of another place, the others may too: a
        # bootleg is not left by one half of its songs.
        held = {self.songs[id].release for id in songs if not self.candidates(id)}
        for id in songs:
            wanted[id] = set()
            for release, option in self.candidates(id, held):
                open_[release["id"]].setdefault(id, []).append(option)
                wanted[id].add(release["id"])

        def gains(release: str) -> int:
            free = [
                {o["track"] for o in options if not self.on(o)}
                for options in open_[release].values()
            ]
            # Two files of one song fill one track.
            return min(len(set().union(*free)), sum(map(bool, free)))

        def rank(release: str) -> tuple:
            then = self.staying[release] + gains(release)
            known = self.releases[release]
            group = self.editions[song_match._group(known)]
            second = any(self.staying[other] > 0 for other in group if other != release)
            return (
                # The start of an album that is there already comes last of all.
                second and self.share(release, then) < _MOSTLY,
                # A song goes to an album rather than fill up a single.
                (self.kind(known)[1], _is_single(known), self.kind(known)[2]),
                # Another edition only for what the first does not have.
                second,
                # Four of four before eight of twelve, but not two of two
                # before eleven of twelve.
                -then * self.share(release, then) ** 2,
                -self.here(release),
                self.order(release),
            )

        # Nothing gets better by what others take, so an old rank is never too bad.
        heap = [(rank(release), release) for release in open_]
        heapq.heapify(heap)
        while heap:
            known, release = heapq.heappop(heap)
            if not gains(release):
                continue
            if (now := rank(release)) != known:
                heapq.heappush(heap, (now, release))
                continue
            for id in self.fill(release, open_[release]):
                for other in wanted.pop(id):
                    open_[other].pop(id, None)
            open_[release] = {}
            self.editions[song_match._group(self.releases[release])].add(release)
        gone = self.join_editions(held)
        gone |= self.keep_together(wanted)
        homeless = []
        for id, releases in wanted.items():
            releases -= gone  # a second file would bring one back
            now = self.releases.get(self.songs[id].release)
            if releases:  # and each has it already
                self.place(id, min(releases, key=self.order))
            elif now and self.is_compilation(now):
                homeless.append(id)
            else:
                self.stay(id)
                unlisted = self.songs[id].release and not now
                self.places[id] = Place(id, Why.UNLISTED if unlisted else Why.BEST)
        return homeless

    def join_editions(self, held: Container[str]) -> set[str]:
        """One edition of an album where that has room for all songs of
        another. A single of one track is full with it, and came first.
        Gives those that are no more."""
        placed: dict[str, set[str]] = defaultdict(set)
        for id, place in self.places.items():
            if place.why is Why.MOVES:
                placed[place.option["release"]].add(id)
            elif place.why is Why.BEST:
                placed[self.songs[id].release].add(id)
        # A second file of a song stays behind, and the edition with it. Its
        # track there is not to be given away.
        behind = [id for id in self.songs if id not in self.places]
        kept = {self.songs[id].release for id in behind}
        reserved = {slot for id in behind for slot in self.left.get(id, ())}
        groups: dict[str, list[str]] = defaultdict(list)
        for release in placed:
            if release in self.releases and release not in kept:
                groups[song_match._group(self.releases[release])].append(release)
        gone = set()
        for group, used in groups.items():
            # The smallest first, and of two the emptier: it is the others
            # that it is a part of.
            used.sort(key=self.order, reverse=True)
            used.sort(key=lambda r: (self.staying[r], self.share(r, self.staying[r])))
            for release in used:
                songs = placed[release]
                if self.staying[release] != len(songs):
                    continue  # with songs that are not to be moved
                others = [
                    r
                    for r in self.editions[group]
                    if r != release
                    and r in self.releases
                    and self.staying[r] > 0
                    and self.rank(self.releases[r]) <= self.rank(self.releases[release])
                ]
                for other in sorted(others, key=lambda r: (-self.staying[r], self.order(r))):
                    then = self.share(other, self.staying[other] + len(songs))
                    # An album mostly there is not to become the start of
                    # another. Two starts are better off as one, however long.
                    if then < _MOSTLY <= self.share(release, len(songs)):
                        continue
                    if tracks := self.room(other, songs, held, reserved):
                        self.join(release, other, tracks)
                        placed[other] |= placed.pop(release)
                        gone.add(release)
                        break
        return gone

    def keep_together(self, waiting: Iterable[str]) -> set[str]:
        """Puts albums back together that were taken apart for nothing: their
        songs would be on more albums, or on as many. Each release is filled
        for itself, without a look at what that leaves of others. `waiting`
        are the songs without a place yet. Gives the releases that no song is
        on any more."""
        # Where they are is where most of them will stay.
        kept = {self.songs[id].release for id in waiting}
        gone: set[str] = set()
        while back := self.scattered(kept):
            release, songs = back
            for id in songs:
                left = self.places[id].option["release"]
                self.staying[left] -= 1
                for slot in self.slots.pop(id, []):
                    self.taken[slot].discard(id)
                self.stay(id)
                self.places[id] = Place(id, Why.BEST)
                if self.staying[left] <= 0:
                    gone.add(left)
            gone.discard(release)
        return gone

    def scattered(self, kept: Container[str]) -> tuple[str, list[str]] | None:
        """An album taken apart for nothing, and the songs to go back to it."""
        off: dict[str, list[str]] = defaultdict(list)
        for id, place in self.places.items():
            song = self.songs[id]
            # Not one that is wrong where it is.
            if place.why is Why.MOVES and song.release in self.releases and self.tagged(song):
                off[song.release].append(id)
        for release, songs in sorted(off.items(), key=lambda o: (-len(o[1]), o[0])):
            known = self.releases[release]
            if self.kind(known)[0]:
                continue
            if self.mode is Compilations.DISSOLVE and self.is_compilation(known):
                continue
            onto: dict[str, list[str]] = defaultdict(list)
            for id in songs:
                onto[self.places[id].option["release"]].append(id)
            # Those that are there for these songs alone.
            alone = [r for r in onto if self.staying[r] == len(onto[r]) and r not in kept]
            if self.staying[release] > 0 or release in kept:
                # What went to an album with others filled that up.
                songs = [id for r in alone for id in onto[r]]
            # A song goes from a single or a bootleg to an album, but not
            # several to one each.
            better = any(self.worth(r) < self.worth(release) for r in alone)
            if len(alone) > better and all(map(self.is_open, songs)):
                return release, songs
        return None

    def worth(self, id: str) -> tuple:
        """Its kind, roughly: the lower the better."""
        release = self.releases[id]
        sampler = self.mode is not Compilations.GATHER and self.is_compilation(release)
        # One withdrawn since was an album all the same, a bootleg never was.
        real = _is_official(release) or release["status"] == "Withdrawn"
        return (not real, self.kind(release)[1], sampler, _is_single(release))

    def is_open(self, id: str) -> bool:
        """Whether nobody took the track it had."""
        now = self.tagged(self.songs[id])
        return not (now and self.on(now)) and not any(map(self.taken.get, self.left.get(id, ())))

    def room(
        self, release: str, songs: set[str], held: Container[str], reserved: Container[tuple]
    ) -> dict[str, dict]:
        """A free track there for each of the songs, {} where one has none."""
        free: dict[str, list[dict]] = {}
        for id in sorted(songs):
            song = self.songs[id]
            options = {
                option["track"]: option
                for there, option in (
                    *_same_track(song, self.recordings),
                    *self.candidates(id, held),
                )
                if there["id"] == release
                and self.allows(song, there, held)
                and not self.on(option)
                and not any(slot in reserved for slot in self.slots_of(option))
            }
            free[id] = sorted(options.values(), key=lambda o: abs(o["length"] - song.duration))
        has: dict[str, str] = {}  # by track, its song
        tracks: dict[str, dict] = {}

        def give(id: str, tried: set[str]) -> bool:
            """Has another song take its next track, where that makes room."""
            for option in free[id]:
                track = option["track"]
                if track not in tried:
                    tried.add(track)
                    if track not in has or give(has[track], tried):
                        has[track], tracks[id] = id, option
                        return True
            return False

        return tracks if all(give(id, set()) for id in free) else {}

    def join(self, release: str, other: str, tracks: Mapping[str, dict]) -> None:
        for id, option in tracks.items():
            for slot in self.slots.pop(id, []):
                self.taken[slot].discard(id)
            self.take(id, (other, option["track"]))
            stays = self.songs[id].release == other
            self.places[id] = Place(id, Why.BEST) if stays else Place(id, Why.MOVES, option)
        self.staying[release] -= len(tracks)
        self.staying[other] += len(tracks)

    def candidates(self, id: str, held: Container[str] = ()) -> list[tuple[dict, dict]]:
        """Where a song may go when all are placed afresh. Onto an unofficial
        release only if it is on it and that is `held`."""
        song = self.songs[id]
        options = list(self.options[id])
        # A track a little off in length does not cost an album its song.
        listed = any(release["id"] == song.release for release, _ in options)
        if not listed and (now := self.tagged(song)):
            options.append((self.releases[song.release], now))
        return [
            (release, option) for release, option in options if self.allows(song, release, held)
        ]

    def allows(self, song: Song, release: dict, held: Container[str]) -> bool:
        if self.joining:
            # An edition of the album it is on: of that, no setting thinks better.
            return _is_official(release)
        # One without an album may have been set aside by an earlier run.
        albums_only = self.mode is Compilations.DISSOLVE or not song.release
        return (
            (_is_official(release) or (release["id"] == song.release and release["id"] in held))
            and not self.kind(release)[0]
            and not (albums_only and self.is_compilation(release))
        )

    def fill(self, release: str, songs: Mapping[str, list[dict]]) -> list[str]:
        """Each free track with one song, those on it already first. Gives the
        songs that got one."""
        pairs = sorted(
            (self.songs[id].release != release, abs(o["length"] - self.songs[id].duration), id, n)
            for id, options in songs.items()
            for n, o in enumerate(options)
        )
        placed = []
        for elsewhere, _, id, n in pairs:
            option = songs[id][n]
            if id in self.places or self.on(option):
                continue
            self.take(id, (release, option["track"]))
            self.staying[release] += 1
            self.places[id] = Place(id, Why.MOVES, option) if elsewhere else Place(id, Why.BEST)
            placed.append(id)
        return placed

    def settle(self, loose: list[str]) -> None:
        """Songs on no album, onto one of their artist's. Never onto a
        compilation: those set aside by an earlier run have no album either."""
        for id in loose:
            self.leave(id)
        homeless = self.put_home({id: self.homes(id) for id in loose})
        for id in homeless:
            self.stay(id)
            self.places[id] = Place(id, Why.BEST)

    def leave(self, id: str) -> None:
        release = self.songs[id].release
        self.staying[release] -= release in self.shelves
        self.left[id] = self.slots.pop(id, [])
        for slot in self.left[id]:
            self.taken[slot].discard(id)

    def stay(self, id: str) -> None:
        """After all: it is still where it was."""
        self.staying[self.songs[id].release] += 1
        for slot in self.left.pop(id, []):
            self.take(id, slot)

    def home(self, leaving: list[str]) -> list[str]:
        """Songs off compilations onto the albums of their artists, of the
        best kind each came out on. Gives those without one."""
        if self.mode is Compilations.GATHER:
            return leaving
        there_only = self.mode is Compilations.EQUAL
        return self.put_home({id: self.homes(id, there_only) for id in leaving})

    def homes(self, id: str, there_only: bool = False) -> list[dict]:
        """Albums of its artist's, those that are there before all others."""
        homes = [release for release, _ in self.options[id] if self.is_home(release)]
        there = [r for r in homes if self.staying[r["id"]] > 0]
        return there if there_only else there or homes

    def put_home(self, homes: Mapping[str, list[dict]]) -> list[str]:
        """Each on one of the best kind. Gives those that have none."""
        waiting = {}
        for id, releases in homes.items():
            if releases:
                best = min(map(self.rank, releases))
                waiting[id] = {r["id"] for r in releases if self.rank(r) == best}
        self.put(waiting, self.order, self.share)
        return [id for id in homes if id not in waiting]

    def pack(self, homeless: list[str]) -> None:
        """Onto as few compilations as possible. One of a film stays there."""
        waiting = {}
        for id in homeless:
            if "Soundtrack" in mb_release.types_of(self.releases[self.songs[id].release]):
                waiting[id] = {self.songs[id].release}
                continue
            on = {
                release["id"]
                for release, _ in self.options[id]
                if self.is_compilation(release) and _is_official(release)
            }
            waiting[id] = on | {self.songs[id].release}
        # From one compilation to another that takes no more is no gain,
        # whatever their kinds.
        self.put(waiting, lambda id: (-self.here(id), self.order(id)))

    def put(
        self,
        waiting: Mapping[str, set[str]],
        order: Callable[[str], tuple],
        *share: Callable[[str, int], float],
    ) -> None:
        def there(id: str) -> int:
            return max(0, self.staying[id])

        for release, songs in _fewest(waiting, there, order, *share):
            # Those on it first, before another gets the track they have.
            for id in sorted(songs, key=lambda id: self.songs[id].release != release):
                self.place(id, release)

    def place(self, id: str, target: str) -> None:
        """On that release: its free track nearest in length."""
        song = self.songs[id]
        here = [option for release, option in self.options[id] if release["id"] == target]
        here.sort(key=lambda o: (bool(self.on(o)), abs(o["length"] - song.duration)))
        if not here:  # where it is, in a length MusicBrainz does not have
            self.stay(id)
            self.places[id] = Place(id, Why.BEST)
            return
        option = here[0]
        if there := self.on(option):
            self.stay(id)
            self.places[id] = Place(id, Why.THERE, option, there)
            return
        self.take(id, (target, option["track"]))
        self.staying[target] += 1
        stays = target == song.release
        self.places[id] = Place(id, Why.BEST) if stays else Place(id, Why.MOVES, option)

    def complete(self, id: str) -> bool:
        """A song that may stay: it goes only to an album that is there, of no
        worse a kind, lacks this one and is fuller with it than the one it is
        on. Whether it did."""
        song = self.songs[id]
        now = self.releases[song.release]
        better = [
            (release, option)
            for release, option in self.options[id]
            if release["id"] != song.release
            and _is_official(release)
            and not self.on(option)
            and self.staying[release["id"]] > 0
            and self.rank(release) <= self.rank(now)
            and (self.mode is not Compilations.DISSOLVE or not self.is_compilation(release))
            and (
                self.share(release["id"], self.staying[release["id"]] + 1)
                > self.share(song.release, self.staying[song.release])
                or (_is_single(now) and self.rank(release) < self.rank(now))
            )
        ]
        if not better:
            self.places[id] = Place(id, Why.BEST)
            return False
        release, _ = min(
            better,
            key=lambda o: (
                self.rank(o[0]),
                -self.share(o[0]["id"], self.staying[o[0]["id"]] + 1),
                -self.staying[o[0]["id"]],
                abs(o[1]["length"] - song.duration),
                o[0]["id"],
            ),
        )
        self.leave(id)
        self.place(id, release["id"])
        return self.places[id].why is Why.MOVES


def sort(
    songs: list[Song],
    recordings: Mapping[str, dict],
    shelves: Mapping[str, Shelf],
    preferences: Preferences,
    compilations: Compilations,
    whole_too: bool = False,
    alone: bool = False,
    maybe: Mapping[str, list[dict]] | None = None,
    fresh: bool = False,
    join: bool = False,
) -> list[Place]:
    """Where each song belongs. `shelves` is all the library has, by release,
    these songs included. With `whole_too` albums mostly there are taken apart
    as well. With `alone` songs that came out on compilations only are set
    aside for an album of their artist's, instead of packed together. `maybe`
    is Found.maybe. With `fresh` no song is held by the album it is on. With
    `join` only editions of one album come together, whatever else is asked."""
    sorting = _Sorting(
        songs, recordings, shelves, preferences, compilations, whole_too, fresh, join
    )
    return sorting.joined() if join else sorting.run(alone, maybe or {})
