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
# Seconds between two cuts of a song, less than between two editions.
_SAME_CUT = 3
_LIMIT = {"limit": "100"}


def _tracks(recording: dict) -> list[tuple[dict, dict]]:
    """(release, track) for every one the recording is on."""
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


def options(recordings: list[dict], duration: float, preferences: Preferences) -> list[dict]:
    """The albums and singles with one of the recordings, one edition of
    each: with a track as long as the file first, then the artist's own album
    before a compilation, then the earliest."""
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
            group = (release.get("release-group") or {}).get("id") or release["id"]
            ranked.append((rank, (group, _song_key(option)), option))
    ranked.sort(key=lambda entry: entry[0])
    best: dict[tuple, dict] = {}
    for _, album, option in ranked:
        best.setdefault(album, option)
    return list(best.values())[:_MAX_OPTIONS]


def _song_key(option: dict) -> str:
    return tag_match._title_key(option["title"])[0]


def _one_song(sound: Sound) -> set[str]:
    """The recordings of the song a sound is without a doubt, or none. Now and
    then two songs are filed under one, and which of them it is only a
    listener can tell; a single stray among many says nothing."""
    named = [
        # By id: Puff Daddy is Diddy.
        (
            s["id"],
            tag_match._title_key(s["title"])[0],
            {a.get("id") or a.get("name") for a in s.get("artists") or [{}]},
        )
        for s in sound.songs
        if s.get("title")
    ]
    if not named or not sound.sure:
        return set()
    [(artist, _)] = Counter(one for _, _, artists in named for one in artists).most_common(1)
    [(title, _)] = Counter(key for _, key, _ in named).most_common(1)
    same = {id for id, key, artists in named if artist in artists and key.startswith(title)}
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
    songs = {}
    for file in files:
        recordings = [found[id] for id in ids.get(file.id, []) if id in found]
        if listed := options(recordings, file.duration, preferences):
            songs[file.id] = {"clear": bool(one[file.id]), "options": listed}
    return songs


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
        answer = await tag_match._ask("recording", {"query": query, **_LIMIT}) or {}
        if listed := options(answer.get("recordings") or [], duration, preferences):
            return listed
    return []
