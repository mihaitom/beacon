"""core/song_match.py - which songs files are that belong to no album
together, and an album each of them came out on.

For a folder of songs somebody tagged as one album they are not from
(routes/tagging.py). The tags are the last thing to go by there, so it is the
sound, or what somebody types. The tags of a song then come from the release
chosen for it, as for any album (tag_match.compared).
"""

from collections import Counter

from core import recommendations, tag_match
from core.tag_match import File, Preferences, Sound

# Of one song, the likeliest first.
_MAX_HEARD = 6
# As many as one question to MusicBrainz takes.
_AT_ONCE = 60
_MAX_OPTIONS = 12
# Of the recordings filed under a sound, those that have to be one song.
_CLEAR_SHARE = 0.9
# What makes a longer title a version of the song, not another one.
_VERSIONS = tag_match._VERSION_WORDS | {"version", "radio", "remaster", "remastered"}
# Seconds between two cuts of a song, less than between two editions.
_SAME_CUT = 3
_LIMIT = {"limit": "100"}


def _tracks(recording: dict) -> list[tuple[dict, dict]]:
    """(release, track) for every one the recording is on. A video is no
    track a file could be, see tag_match.tracks_of."""
    if recording.get("video"):
        return []
    return [
        (release, track)
        for release in recording.get("releases") or []
        for medium in release.get("media") or []
        for track in medium.get("track") or []
        if release.get("id") and track.get("id")
    ]


def _option(recording: dict, release: dict, track: dict) -> dict:
    # A release names its artist only where that is another one.
    credit = tag_match._credit(release) or tag_match._credit(recording)
    return {
        "title": track.get("title") or recording.get("title") or "",
        "artist": tag_match._printed(tag_match._credit(recording)),
        "length": (track.get("length") or recording.get("length") or 0) / 1000,
        "track": track["id"],
        "release": release["id"],
        "album": release.get("title") or "",
        "albumArtist": tag_match._printed(credit),
        "date": release.get("date") or "",
        "types": tag_match._types(release),
    }


def _off(length: float, duration: float) -> bool:
    known = length > 0 and duration > 0
    return known and abs(length - duration) > tag_match._LENGTH_TOLERANCE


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
) -> list[dict]:
    """The albums and singles with one of the recordings, one edition of
    each: with a track as long as the file first, then the artist's own album
    before a compilation, then the earliest. `shared` (_shared) keeps songs of
    one album together: of its editions, the one with most of them."""
    ranked = []
    for recording in recordings:
        for release, track in _tracks(recording):
            option = _option(recording, release, track)
            off = abs(option["length"] - duration) if option["length"] and duration else None
            types = option["types"]
            rank = (
                off is None or off > tag_match._LENGTH_TOLERANCE,
                release.get("status") not in (None, "Official"),
                any(t in preferences.avoid_types for t in types),
                tag_match._is_various(release),
                len(types) > 1,
                # AcoustID files a remix or a radio edit with the song.
                bool(tag_match._title_key(option["title"])[1]),
                tag_match._type_rank(release),
                int(off or 0) // _SAME_CUT,
                tag_match._date(release),
                -preferences.bonus(release),
                release["id"],
            )
            ranked.append((rank, (_group(release), _song_key(option)), option, release))
    ranked.sort(key=lambda entry: entry[0])
    best: dict[tuple, tuple] = {}
    for rank, album, option, release in ranked:
        files = (shared or {}).get(release["id"], 0)
        # Nothing of the song in here, or the files would part at a draw.
        together = (tag_match._date(release), -preferences.bonus(release), release["id"])
        edition = (*rank[:2], -files, together if files > 1 else (), rank)
        if album not in best or edition < best[album][0]:
            best[album] = (edition, option)
    return [option for _, option in best.values()][:_MAX_OPTIONS]


def _song_key(option: dict) -> str:
    return tag_match._title_key(option["title"])[0]


def _same_song(title: str, other: str) -> bool:
    """Whether the other title is the song's, or a version of it: "One More
    Time" is none of "One"."""
    song, key = tag_match._title_key(title)[0], tag_match._title_key(other)[0]
    if key == song:
        return True
    return key.startswith(f"{song} ") and not _VERSIONS.isdisjoint(key[len(song) :].split())


def _one_song(sound: Sound) -> set[str]:
    """The recordings of the song a sound is without a doubt, or none. Now and
    then two songs are filed under one, and which of them it is only a
    listener can tell; a single stray among many says nothing."""
    named = [
        # By id: Puff Daddy is Diddy.
        (s["id"], s["title"], {a.get("id") or a.get("name") for a in s.get("artists") or [{}]})
        for s in sound.songs
        if s.get("title")
    ]
    if not named or not sound.sure:
        return set()
    [(artist, _)] = Counter(one for _, _, artists in named for one in artists).most_common(1)
    same = max(
        (
            {id for id, other, artists in named if artist in artists and _same_song(title, other)}
            for title in {title for _, title, _ in named}
        ),
        key=len,
    )
    return same if len(same) >= _CLEAR_SHARE * len(named) else set()


async def heard(
    files: list[File], sounds: dict[str, Sound], preferences: Preferences
) -> dict[str, dict]:
    """For each file AcoustID knows: the albums its song is on, and whether
    there is no doubt which song it is."""
    one = {id: _one_song(sound) for id, sound in sounds.items()}
    ids = {
        id: [r for r in recordings if not one[id] or r in one[id]][:_MAX_HEARD]
        for id, recordings in tag_match.heard_in(sounds).items()
    }
    wanted = tag_match._once([id for recordings in ids.values() for id in recordings])
    found: dict[str, dict] = {}
    for start in range(0, len(wanted), _AT_ONCE):
        query = f"rid:({' OR '.join(wanted[start : start + _AT_ONCE])})"
        answer = await tag_match._ask("recording", {"query": query, **_LIMIT}) or {}
        found.update({r["id"]: r for r in answer.get("recordings") or [] if r.get("id")})
    known = {f.id: [found[id] for id in ids.get(f.id, []) if id in found] for f in files}
    shared = _shared(known, {file.id: file.duration for file in files})
    songs = {}
    for file in files:
        if listed := options(known[file.id], file.duration, preferences, shared):
            # The right song in another cut is for the user to pick.
            clear = bool(one[file.id]) and not _off(listed[0]["length"], file.duration)
            songs[file.id] = {"clear": clear, "options": listed}
    return songs


def _as_long(duration: float) -> str:
    shortest = max(0, round((duration - tag_match._LENGTH_TOLERANCE) * 1000))
    return f"dur:[{shortest} TO {round((duration + tag_match._LENGTH_TOLERANCE) * 1000)}]"


async def called(title: str, artist: str, duration: float, preferences: Preferences) -> list[dict]:
    """The same for a song by its name; a name written differently is looked
    for by its words."""
    phrase, words = recommendations.phrase, tag_match._words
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
            answer = await tag_match._ask("recording", {"query": asked, **_LIMIT}) or {}
            found |= {r["id"]: r for r in answer.get("recordings") or [] if r.get("id")}
        if listed := options(list(found.values()), duration, preferences):
            return listed
    return []
