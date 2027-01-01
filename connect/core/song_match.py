"""core/song_match.py - which songs files are that belong to no album
together, and an album each of them came out on.

For a folder of songs somebody tagged as one album they are not from
(routes/tagging.py). The tags are the last thing to go by there, so it is the
sound, or what somebody types. The tags of a song then come from the release
chosen for it, as for any album (tag_match.compared).
"""

import asyncio
import re
from collections import Counter, defaultdict
from collections.abc import Awaitable, Callable, Mapping
from dataclasses import replace
from typing import NamedTuple

from core import (
    deezer,
    mb_ask,
    mb_release,
    recommendations,
    recording_cache,
    shop_releases,
    song_names,
    song_sound,
    tag_match,
)
from core.song_sound import File, Sound
from core.tag_match import Preferences

# Of the song it likely is, and of each other one filed under the sound.
_MAX_HEARD = 6
_MAX_HEARD_OTHER = 2
_MAX_SONGS = 4
# As many as one question to MusicBrainz takes.
_AT_ONCE = 60
_MAX_OPTIONS = 12
# Of the recordings filed under a sound, those of one song that make the rest
# not worth showing.
_ALONE_SHARE = 0.9
# Seconds a file may be off the version it is to be taken for.
_SAME_VERSION = 1.5
# So many songs of an album that are exactly as long as those of another
# edition are from it. With 1,576 well tagged songs the album was always right
# from four on, and two or three were too few (docs/plans/tagging.md).
_EDITION_FROM = 4
_EXACTLY = 0.5
# Versions as long as the song itself, or that hardly anybody has: never taken
# unasked.
_NEVER_UNASKED = re.compile(
    r"\b(?:a ?cap+ella|instrumentals?|karaoke|demos?|atmos|surround|quad|binaural|5[. ]1|360)\b",
    re.IGNORECASE,
)
# What a comment says that is about no other performance or mix.
_SAME_MIX = re.compile(
    r"\b(?:(?:album|original|main|full|lp|stereo|clean|explicit|dirty|(?:un)?censored"
    r"|remaster(?:ed)?(?:\s+\d{4})?)\s+)+(?:version|edit|mix)\b"
)
# What it calls one that is another.
_OTHER_MIX = song_names.VERSION_WORDS | {
    "alternate",
    "alternative",
    "medley",
    "mono",
    "outtake",
    "rehearsal",
    "session",
    "sessions",
    "take",
    "version",
}
_RECORDED_ANEW = re.compile(r"\bre ?record(?:ed|ing)\b")
# An album of nothing but other performances.
_OTHER_PERFORMANCES = {"Live", "Demo"}
# Seconds between two cuts of a song, less than between two editions.
_SAME_CUT = 3
_LIMIT = {"limit": "100"}


class Shelves(NamedTuple):
    """What the library has beside the files."""

    editions: tag_match.Library
    # Of one release.
    songs: Callable[[str], Awaitable[list[dict]]]
    # All files of the songs heard, by the id of the one asked about: asked
    # with its AcoustID, its recordings and its length.
    heard: Callable[[list[dict]], Awaitable[dict[str, dict]]]


def _tracks(recording: dict) -> list[tuple[dict, dict]]:
    """(release, track) for every one the recording is on. A video is no
    track a file could be, see mb_release.tracks_of."""
    if recording.get("video"):
        return []
    return [
        (release, track | {"at": (medium.get("position") or 1, medium.get("track-offset"))})
        for release in recording.get("releases") or []
        for medium in release.get("media") or []
        for track in medium.get("track") or []
        if release.get("id") and track.get("id")
    ]


def _option(recording: dict, release: dict, track: dict) -> dict:
    # A release names its artist only where that is another one.
    credit = mb_release.credit_of(release) or mb_release.credit_of(recording)
    return {
        "title": track.get("title") or recording.get("title") or "",
        "artist": mb_release.printed(mb_release.credit_of(recording)),
        "by": next(map(mb_release.credit_name, mb_release.credit_of(recording)), ""),
        "length": (track.get("length") or recording.get("length") or 0) / 1000,
        "track": track["id"],
        "release": release["id"],
        "album": release.get("title") or "",
        "albumArtist": mb_release.printed(credit),
        "date": release.get("date") or "",
        "types": mb_release.types_of(release),
        "of": release.get("track-count") or 0,
        "various": mb_release.is_various(release),
        "at": track.get("at"),
    }


def kind_rank(release: dict, preferences: Preferences) -> tuple:
    """How far back an album's kind puts it: by the library's settings, and
    where those say nothing, the artist's own album before a compilation."""
    types = preferences.types_of(release)
    wanted = preferences.types
    # What sets it apart says more than being an album: a compilation is one too.
    said = [t for t in types[1:] if t in wanted] or [t for t in types[:1] if t in wanted]
    plain = types[1:] == [] or types[1:] == said
    return (
        any(t in preferences.avoid_types for t in types),
        min(map(wanted.index, said), default=len(wanted)),
        mb_release.is_various(release) and "Compilation" not in said,
        not plain,
    )


def _off(length: float, duration: float) -> bool:
    known = length > 0 and duration > 0
    return known and abs(length - duration) > song_sound.LENGTH_TOLERANCE


def _group(release: dict) -> str:
    return (release.get("release-group") or {}).get("id") or release["id"]


def _shared(found: dict[str, list[dict]], durations: dict[str, float]) -> Counter:
    """For each edition, how many of the files are on it in their length."""
    return Counter(
        release
        for id, recordings in found.items()
        for release in {
            release["id"]
            for recording in recordings
            for release, track in _tracks(recording)
            if not _off(_option(recording, release, track)["length"], durations[id])
        }
    )


def options(
    recordings: list[dict],
    duration: float,
    preferences: Preferences,
    shared: Counter | None = None,
    there: Mapping[str, int] | None = None,
) -> list[dict]:
    """The albums and singles with one of the recordings, one edition of
    each: with a track as long as the file first, then by their kind
    (kind_rank), then the earliest. `shared` (_shared) keeps songs of
    one album together: of its editions, the one with most of them. `there`
    are the editions the library has songs of, which come first."""
    there = there or {}
    ranked = []
    for recording in recordings:
        for release, track in _tracks(recording):
            option = _option(recording, release, track)
            off = abs(option["length"] - duration) if option["length"] and duration else None
            rank = (
                off is None or off > song_sound.LENGTH_TOLERANCE,
                release.get("status") not in (None, "Official"),
                *kind_rank(release, preferences),
                # AcoustID files a remix or a radio edit with the song.
                bool(song_names.title_key(option["title"])[1]),
                mb_release.type_rank(release),
                int(off or 0) // _SAME_CUT,
                mb_release.date_of(release),
                -preferences.bonus(release),
                release["id"],
            )
            ranked.append((rank, (_group(release), _song_key(option)), option, release))
    ranked.sort(key=lambda entry: entry[0])
    best: dict[tuple, tuple] = {}
    for rank, album, option, release in ranked:
        files = (shared or {}).get(release["id"], 0)
        # Nothing of the song in here, or the files would part at a draw.
        together = (mb_release.date_of(release), -preferences.bonus(release), release["id"])
        edition = (
            rank[0],
            release["id"] not in there,
            rank[1],
            -files,
            together if files > 1 else (),
            rank,
        )
        if album not in best or edition < best[album][0]:
            best[album] = (edition, option)
    listed = [
        option | {"ours": _is_ours(option, there) and not _off(option["length"], duration)}
        for _, option in best.values()
    ]
    listed.sort(key=lambda o: not o["ours"])
    return listed[:_MAX_OPTIONS]


def _is_ours(option: dict, there: Mapping[str, int]) -> bool:
    """Whether the library has the album, and not a song or two of a sampler:
    those say little about where another one is from. An artist's best-of is an
    album like any other here."""
    songs = there.get(option["release"], 0)
    if not songs or not option["various"]:
        return songs > 0
    return songs * 2 >= option["of"] > 0


async def _editions_there(recordings: list[dict], library: Shelves | None) -> dict[str, int]:
    releases = mb_release.once([r["id"] for found in recordings for r, _ in _tracks(found)])
    if not library or not releases:
        return {}
    return {edition.release: edition.songs for edition in await library.editions(releases, [])}


def _is_track(song: dict, option: dict) -> bool:
    if song.get("releaseTrack"):
        return song["releaseTrack"] == option["track"]
    disc, offset = option["at"] or (0, None)
    return offset is not None and (song["disc"] or 1, song["track"]) == (disc, offset + 1)


async def _with_shelves(
    listed: list[dict], there: Mapping[str, int], library: Shelves | None
) -> list[dict]:
    """The options with what the library has of their album, and which file of
    the very song. Those it lacks the song of come first."""
    owned = mb_release.once([o["release"] for o in listed if o["release"] in there])
    found = await asyncio.gather(*(library.songs(id) for id in owned)) if library else []
    songs = dict(zip(owned, found, strict=False))
    out = []
    for option in listed:
        shown = {key: value for key, value in option.items() if key not in ("of", "at", "various")}
        if option["release"] in songs:
            same = [s for s in songs[option["release"]] if _is_track(s, option)]
            shown["there"] = {
                "songs": there[option["release"]],
                "of": option["of"],
                "double": same[0]["path"] if same else "",
            }
        out.append(shown)
    return out


def _as_song(name: str, entries: int, listed: list[dict], duration: float) -> dict:
    """A song with its albums. `fits` when the first can be taken unseen: in
    the file's length, and the library lacks the song there."""

    def off(option: dict) -> bool:
        return _off(option["length"], duration)

    def double(option: dict) -> bool:
        return bool((option.get("there") or {}).get("double"))

    listed = sorted(listed, key=lambda o: (off(o), not o["ours"], double(o)))
    by = listed[0]["by"]
    listed = [{key: value for key, value in o.items() if key not in ("ours", "by")} for o in listed]
    return {
        "song": name or f"{listed[0]['artist']} - {listed[0]['title']}",
        # Its first artist alone, as shops name it: to find a preview.
        "by": by,
        "entries": entries,
        "fits": not off(listed[0]) and not double(listed[0]),
        "options": listed,
    }


def _song_key(option: dict) -> str:
    return song_names.title_key(option["title"])[0]


def _by_song(sound: Sound) -> list[list[dict]]:
    """The recordings filed under a sound by song, with all its versions, the
    one with the most first. Each starts with the one that names the song."""
    # AcoustID lists a recording once for each of its submissions.
    left = list({s["id"]: s for s in sound.songs if s.get("title")}.values())
    songs = []
    while left:
        alike = [
            [one]
            + [
                s
                for s in left
                if s is not one
                and song_names.same_song(one["title"], s["title"])
                and song_sound.share_artist(one, s)
            ]
            for one in left
        ]
        songs.append(max(alike, key=lambda song: (len(song), -len(song[0]["title"]))))
        taken = {s["id"] for s in songs[-1]}
        left = [s for s in left if s["id"] not in taken]
    return songs


def _is_one_song(sound: Sound, songs: list[list[dict]]) -> bool:
    """Whether a sound is the first of these without a doubt. Now and then two
    are filed under one, and which of them it is only a listener can tell. Of
    800 sounds most had strays beside many recordings of the right song, but
    each stray another song: so it is the next most frequent song that counts,
    not only how many strays there are."""
    if not songs or not sound.sure:
        return False
    most, *others = map(len, songs)
    return most > sum(others) and most >= song_sound.STRAY * max(others, default=0)


def _one_song(sound: Sound) -> set[str]:
    """The recordings of the song a sound is without a doubt, or none."""
    songs = _by_song(sound)
    return {s["id"] for s in songs[0]} if _is_one_song(sound, songs) else set()


def _songs_of(sound: Sound, most: int | None = _MAX_HEARD) -> list[tuple[str, int, list[str]]]:
    """The songs a sound may be, likeliest first: the name, how many of its
    recordings are that song, and those to ask about."""
    songs = _by_song(sound) or [sound.songs]
    if _is_one_song(sound, songs) and len(songs[0]) >= _ALONE_SHARE * sum(map(len, songs)):
        songs = songs[:1]
    out = []
    for at, entries in enumerate(songs[:_MAX_SONGS]):
        ids = mb_release.once([id for s in entries if (id := mb_ask.mbid(s["id"]))])
        if ids:
            name = song_sound.name_of(entries[0]) if entries[0].get("title") else ""
            out.append((name, len(ids), ids[: _MAX_HEARD_OTHER if at else most]))
    return out


async def _recordings(ids: list[str]) -> dict[str, dict]:
    kept = await asyncio.to_thread(recording_cache.read, ids)
    missing = [id for id in ids if id not in kept]
    for start in range(0, len(missing), _AT_ONCE):
        some = missing[start : start + _AT_ONCE]
        answer = await mb_ask.ask("recording", {"query": f"rid:({' OR '.join(some)})", **_LIMIT})
        if answer is None:
            continue
        found = {r["id"]: r for r in answer.get("recordings") or [] if r.get("id")}
        told = {id: found.get(id) for id in some}
        await asyncio.to_thread(recording_cache.write, told)
        kept |= told
    return {id: recording for id, recording in kept.items() if recording}


async def lengths(songs: Mapping[str, tuple[str, str]]) -> dict[str, float]:
    """How long the track is that each song's tags name, given as (recording,
    track of a release): the recording's own length where that has none."""
    found = await _recordings(mb_release.once([recording for recording, _ in songs.values()]))
    out = {}
    for id, (recording, track) in songs.items():
        if known := found.get(recording):
            its = {t["id"]: t.get("length") for _, t in _tracks(known)}
            if length := its.get(track) or known.get("length"):
                out[id] = length / 1000
    return out


async def versions(songs: Mapping[str, tuple[File, Sound]]) -> list[str]:
    """Which files are likely another version of the song than their tags name:
    one filed under their sound, as long as they are, and on a release of its
    own."""
    others = {id: _without_tagged(file, sound).songs for id, (file, sound) in songs.items()}
    ids = {id: [r for s in heard if (r := mb_ask.mbid(s["id"]))] for id, heard in others.items()}
    found = await _recordings(mb_release.once([r for some in ids.values() for r in some]))
    return [
        id
        for id, (file, _) in songs.items()
        if any(_versions_of(file, found[r], _SAME_VERSION) for r in ids[id] if r in found)
    ]


def _versions_of(file: File, recording: dict, within: float) -> list[tuple[dict, dict]]:
    """The tracks of a recording a file may be, by its song, its artist and its
    length, on releases of the artist's own: (release, option)."""
    by = mb_release.printed(mb_release.credit_of(recording))
    if not song_names.is_by(file.artist, by):
        return []
    found = [
        (release, _option(recording, release, track))
        for release, track in _tracks(recording)
        if _keeps_its_songs(release)
    ]
    return [
        (release, option)
        for release, option in found
        if option["length"]
        and _apart(option, file) <= within
        and song_names.same_song(file.title, option["title"])
    ]


def _keeps_its_songs(release: dict) -> bool:
    """Whether songs are on it as they are: samplers and DJ mixes cut them their
    own way, and a version only on those is no better name for a file."""
    types = mb_release.types_of(release)
    if "DJ-mix" in types or mb_release.is_various(release):
        return False
    return "Compilation" not in types or tag_match.is_best_of(release)


def _without_tagged(file: File, sound: Sound) -> Sound:
    tagged = mb_ask.mbid(file.mb_recording)
    return replace(sound, songs=[s for s in sound.songs if mb_ask.mbid(s["id"]) != tagged])


def _is_plain_version(file: File, option: dict, recordings: list[dict]) -> bool:
    """Whether a file with another one's tags is surely this version of the
    song: as long as it, and no other version is. AcoustID files a remix or a
    radio edit with the song, so its word alone is not enough here."""
    if not song_names.same_song(file.title, option["title"]):
        return False
    close = {
        (_song_key(version), _performance(recording))
        for recording in recordings
        for release, track in _tracks(recording)
        if (version := _option(recording, release, track))["length"]
        and not _is_another_cut(version["length"], file)
    }
    as_long = option["length"] and not _is_another_cut(option["length"], file)
    return bool(as_long) and len(close) == 1


def _performance(recording: dict) -> str:
    """Which performance or mix a recording is beyond its title, "" for the
    usual one. MusicBrainz names two concerts alike and tells them apart in the
    comment."""
    comment = " ".join(re.findall(r"\w+", (recording.get("disambiguation") or "").casefold()))
    said = _RECORDED_ANEW.sub("version", _SAME_MIX.sub("", comment))
    if not _OTHER_MIX.isdisjoint(said.split()):
        return comment
    kinds = [set(mb_release.types_of(r)) for r in recording.get("releases") or []]
    others = [not _OTHER_PERFORMANCES.isdisjoint(types) for types in kinds]
    # A best-of has live songs and others alike, and says nothing.
    usual = any("Compilation" not in t for t, o in zip(kinds, others, strict=True) if not o)
    return recording["id"] if any(others) and not usual else ""


def _is_by_tagged(file: File, sound: Sound, option: dict, recordings: list[dict]) -> bool:
    """Whether an option is by the artist a file's tags name. They name them by
    the recording too, whose artist has an id where the name is written in
    another way."""
    if file.artist and song_names.is_by(file.artist, option["artist"]):
        return True
    tagged = [s for s in sound.songs if mb_ask.mbid(s["id"]) == mb_ask.mbid(file.mb_recording)]
    credits = [
        {
            "artists": [
                {"id": (part.get("artist") or {}).get("id"), "name": mb_release.credit_name(part)}
                for part in mb_release.credit_of(recording)
            ]
        }
        for recording in recordings
        if any(track["id"] == option["track"] for _, track in _tracks(recording))
    ]
    return any(
        song.get("artists") and credit["artists"] and song_sound.share_artist(song, credit)
        for song in tagged
        for credit in credits
    )


def _is_another_cut(length: float, file: File) -> bool:
    return abs(length - file.duration) > _SAME_CUT


async def heard(
    files: list[File],
    sounds: dict[str, Sound],
    preferences: Preferences,
    library: Shelves | None = None,
    rivals: Mapping[str, bool] | None = None,
) -> dict[str, dict]:
    """For each file AcoustID knows: the songs it may be with the albums each
    is on, whether there is no doubt which song it is (`one`), and whether the
    first album can be taken unseen too (`clear`). `rivals` are the files whose
    tags another one has too that sounds different, and whether they are surely
    that one's: then it is none of what they name. Several of an album may be
    from another edition of it, which then comes first (_other_editions)."""
    rivals = rivals or {}
    whole = sounds
    sounds = sounds | {
        f.id: _without_tagged(f, sounds[f.id]) for f in files if rivals.get(f.id) and f.id in sounds
    }
    # A version not asked about may be as long as the file too.
    maybe = {
        id: _songs_of(sound, None if id in rivals else _MAX_HEARD) for id, sound in sounds.items()
    }
    wanted = mb_release.once([id for songs in maybe.values() for *_, ids in songs for id in ids])
    found = await _recordings(wanted)
    known = {
        f.id: [found[id] for *_, ids in maybe.get(f.id, []) for id in ids if id in found]
        for f in files
    }
    shared = _shared(known, {file.id: file.duration for file in files})
    there = await _editions_there(list(found.values()), library)
    elsewhere = await _elsewhere(files, sounds, library)
    editions = await _other_editions(files, known, rivals, preferences, there, library)
    out = {}
    for file in files:
        songs, first, versions = [], False, []
        for at, (name, entries, ids) in enumerate(maybe.get(file.id, [])):
            recordings = [found[id] for id in ids if id in found]
            if listed := options(recordings, file.duration, preferences, shared, there):
                listed = await _with_shelves(listed, there, library)
                songs.append(_as_song(name, entries, listed, file.duration))
                if at == 0:
                    first, versions = True, recordings
        if songs:
            # The right song in another cut is for the user to pick.
            length = songs[0]["options"][0]["length"]
            one = first and not _off(length, file.duration) and bool(_one_song(sounds[file.id]))
            if file.id in rivals:
                # Strays under the sound are no doubt here: the title tells them.
                one = (
                    first
                    and rivals[file.id]
                    and not _is_unusual(songs[0]["options"][0], versions)
                    and _is_plain_version(file, songs[0]["options"][0], versions)
                    and _is_by_tagged(file, whole[file.id], songs[0]["options"][0], versions)
                )
            clear = one and songs[0]["fits"]
            if edition := editions.get(file.id):
                songs, one, clear = _with_edition(songs, edition, file, known[file.id]), True, True
            out[file.id] = {"clear": clear, "one": one, "songs": songs}
            if file.id in elsewhere:
                out[file.id]["elsewhere"] = elsewhere[file.id]
    return out


async def _other_editions(
    files: list[File],
    known: dict[str, list[dict]],
    rivals: Mapping[str, bool],
    preferences: Preferences,
    there: Mapping[str, int],
    library: Shelves | None,
) -> dict[str, dict]:
    """The track each file likely is of another edition of its album: one song
    may be as long as another version by chance, several of them are not."""
    albums = defaultdict(list)
    for file in files:
        if file.id in rivals and file.album:
            album = song_names.title_key(file.album)[0]
            albums[album, song_names.title_key(file.albumartist)[0]].append(file)
    out = {}
    for some in albums.values():
        if len(some) < _EDITION_FROM:
            continue
        releases: dict[str, dict] = {}
        # By release, then by file, the tracks it may be.
        tracks: dict[str, dict[str, dict[str, dict]]] = defaultdict(lambda: defaultdict(dict))
        for file in some:
            for release, option in _exact_tracks(file, known[file.id]):
                releases[release["id"]] = release
                tracks[release["id"]][file.id][option["track"]] = option
        # Two files of one track are no two songs of it.
        songs = {id: len(set(_sure_tracks(its).values())) for id, its in tracks.items()}
        likely = [id for id, n in songs.items() if n >= _EDITION_FROM]
        if not likely:
            continue
        best = min(
            likely,
            key=lambda id: _edition_rank(releases[id], songs[id], preferences, there),
        )
        taken = Counter(track for its in tracks[best].values() for track in its)
        its = {
            id: tracks[best][id][track]
            for id, track in _sure_tracks(tracks[best]).items()
            if taken[track] == 1
        }
        shown = await _with_shelves(list(its.values()), there, library)
        for id, option in zip(its, shown, strict=True):
            if not (option.get("there") or {}).get("double"):
                out[id] = option
    return out


def _sure_tracks(tracks: dict[str, dict[str, dict]]) -> dict[str, str]:
    """The track of each file that can be only one: the length says nothing
    where a release has two remixes of a song equally long."""
    return {id: next(iter(its)) for id, its in tracks.items() if len(its) == 1}


def _edition_rank(
    release: dict, songs: int, preferences: Preferences, there: Mapping[str, int]
) -> tuple:
    """Lower is better, for an edition with so many of the files."""
    return (
        any(t in preferences.avoid_types for t in preferences.types_of(release)),
        -songs,
        # Songs are on a best-of as they are on their album.
        tag_match.is_best_of(release),
        release["id"] not in there,
        mb_release.date_of(release),
        -preferences.bonus(release),
        release["id"],
    )


def _apart(option: dict, file: File) -> float:
    return abs(option["length"] - file.duration)


def _exact_tracks(file: File, recordings: list[dict]) -> list[tuple[dict, dict]]:
    """The tracks of _versions_of that may be chosen unasked."""
    tagged = mb_ask.mbid(file.mb_recording)
    return [
        (release, option)
        for recording in recordings
        if recording["id"] != tagged
        for release, option in _versions_of(file, recording, _EXACTLY)
        if release.get("status") in (None, "Official")
        and _is_by_artist(file, release)
        and not _names_unusual(recording, release, option["title"])
    ]


def _is_by_artist(file: File, release: dict) -> bool:
    """Not so for a sampler named after the one who put it together."""
    credit = mb_release.credit_of(release)
    return (
        not credit
        or not tag_match.is_best_of(release)
        or song_names.is_by(file.artist, mb_release.printed(credit))
    )


def _names_unusual(recording: dict, release: dict, title: str) -> bool:
    said = [title, release.get("title"), *(r.get("disambiguation") for r in (recording, release))]
    return any(_NEVER_UNASKED.search(text or "") for text in said)


def _is_unusual(option: dict, recordings: list[dict]) -> bool:
    return any(
        _names_unusual(recording, release, option["title"])
        for recording in recordings
        for release, track in _tracks(recording)
        if (release["id"], track["id"]) == (option["release"], option["track"])
    )


def _with_edition(
    songs: list[dict], option: dict, file: File, recordings: list[dict]
) -> list[dict]:
    """The songs with this track as the first option of the first one, in place
    of the song on other editions of the album."""
    groups = {r["id"]: _group(r) for recording in recordings for r, _ in _tracks(recording)}
    at = next(
        (
            n
            for n, s in enumerate(songs)
            if song_names.same_song(file.title, s["options"][0]["title"])
        ),
        0,
    )
    song = songs[at]
    shown = {key: value for key, value in option.items() if key != "by"}
    others = [
        o
        for o in song["options"]
        if o["track"] != option["track"]
        and (groups.get(o["release"]), _song_key(o))
        != (groups.get(option["release"]), _song_key(option))
    ]
    first = song | {"fits": True, "options": [shown, *others][:_MAX_OPTIONS]}
    return [first, *songs[:at], *songs[at + 1 :]]


async def _elsewhere(
    files: list[File], sounds: dict[str, Sound], library: Shelves | None
) -> dict[str, dict]:
    """Which of the songs the library has other files of. Only of those that
    are one song without a doubt."""
    asked = [
        {
            "id": file.id,
            "acoustid": sounds[file.id].id,
            "recordings": sorted(one),
            "duration": file.duration,
        }
        for file in files
        if file.id in sounds and (one := _one_song(sounds[file.id]))
    ]
    return await library.heard(asked) if library and asked else {}


def _as_long(duration: float) -> str:
    shortest = max(0, round((duration - song_sound.LENGTH_TOLERANCE) * 1000))
    return f"dur:[{shortest} TO {round((duration + song_sound.LENGTH_TOLERANCE) * 1000)}]"


async def _named_at_musicbrainz(
    title: str,
    artist: str,
    duration: float,
    preferences: Preferences,
    library: Shelves | None,
) -> list[dict]:
    """The options of a name; one written differently is looked for by its
    words."""
    phrase, words = recommendations.phrase, mb_ask.words_query
    if not words(title):
        return []
    queries = [f"recording:{phrase(title)}", f"recording:({words(title)})"]
    if words(artist):
        queries[0] += f" AND artist:{phrase(artist)}"
        queries[1] += f" AND artist:({words(artist)})"
    for query in queries:
        found: dict[str, dict] = {}
        # Those as long as the file by themselves: a well-known song has more
        # recordings than one answer holds.
        for asked in ([f"{query} AND {_as_long(duration)}"] if duration > 0 else []) + [query]:
            answer = await mb_ask.ask("recording", {"query": asked, **_LIMIT}) or {}
            found |= {r["id"]: r for r in answer.get("recordings") or [] if r.get("id")}
        there = await _editions_there(list(found.values()), library)
        if listed := options(list(found.values()), duration, preferences, there=there):
            return await _with_shelves(listed, there, library)
    return []


def _album_key(option: dict) -> tuple[str, str, str]:
    artist, album = deezer.plain(option["albumArtist"]), deezer.plain(option["album"])
    return artist, album or option["album"], _song_key(option)


async def _named_in_shops(
    title: str, artist: str, duration: float, preferences: Preferences, country: str
) -> list[dict]:
    """The options of a name at Deezer and in the iTunes Store, an album both
    have once."""
    recordings = await shop_releases.search(title, artist, duration, country)
    listed = await _with_shelves(options(recordings, duration, preferences), {}, None)
    once: dict[tuple, dict] = {}
    for option in listed:
        shown = option | {"source": shop_releases.shop_of(option["release"])}
        key = (*_album_key(option), *option["types"][:1])
        # Deezer's says more: its label, its barcode and the song's ISRC.
        if key not in once or (
            shown["source"] == "deezer"
            and once[key]["source"] != "deezer"
            and not _off(option["length"], once[key]["length"])
        ):
            once[key] = shown
    return list(once.values())


def _is_listed(option: dict, listed: list[dict], duration: float) -> bool:
    """Whether MusicBrainz has a shop's album too, with the song as long."""
    return any(
        _album_key(one) == _album_key(option)
        and (not one["types"] or one["types"][0] == option["types"][0])
        and (not _off(one["length"], duration) or _off(option["length"], duration))
        for one in listed
    )


async def called(
    title: str,
    artist: str,
    duration: float,
    preferences: Preferences,
    library: Shelves | None = None,
    country: str = "",
) -> tuple[list[dict], bool]:
    """The songs of a name with their albums, and whether MusicBrainz
    answered. The shops are asked only where it did not, or lacks the song in
    the file's length: its albums alone are known by an id."""
    away = None
    try:
        known = await _named_at_musicbrainz(title, artist, duration, preferences, library)
    except mb_ask.Unavailable as e:
        known, away = [], e
    sold = []
    if not any(_is_called(o, title, artist) and not _off(o["length"], duration) for o in known):
        sold = await _named_in_shops(title, artist, duration, preferences, country)
    if away and not sold:
        raise away
    songs: dict[tuple, list[dict]] = {}
    for option in known:
        songs.setdefault(_named(option), []).append(option)
    for option in sold:
        if not _is_listed(option, known, duration):
            songs.setdefault(_song_named(option, list(songs)), []).append(option)
    found = [_as_song("", 0, albums, duration) for albums in songs.values()]
    # What MusicBrainz finds by single words may be somebody else's song.
    found.sort(key=lambda song: not _is_called(song["options"][0], title, artist))
    return found, away is None


def _named(option: dict) -> tuple[str, str]:
    return option["artist"].casefold(), _song_key(option)


def _song_named(option: dict, songs: list[tuple[str, str]]) -> tuple[str, str]:
    """Which of the songs a shop's is, or itself. MusicBrainz has the guests
    with the artist, a shop has them in the title."""
    words = set(deezer.plain(f"{option['artist']} {option['title']}").split())
    alike = [
        (len(words.intersection(deezer.plain(artist).split())), (artist, song))
        for artist, song in songs
        if song == _song_key(option) and song_names.is_by(option["artist"], artist)
    ]
    return max(alike, key=lambda one: one[0])[1] if alike else _named(option)


def _is_called(option: dict, title: str, artist: str) -> bool:
    return song_names.same_title(title, option["title"]) and (
        not deezer.plain(artist) or song_names.is_by(artist, option["artist"])
    )
