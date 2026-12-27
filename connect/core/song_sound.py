"""core/song_sound.py - what AcoustID knows the sound of a file as, held
against its tags and against a track."""

import re
from dataclasses import dataclass, field

from core import mb_ask, mb_release, song_names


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


# Rips and editions of one song differ by a few seconds of silence.
LENGTH_TOLERANCE = 7.0


def sounds_like(sound: Sound, track: mb_release.Track) -> bool | None:
    """Whether AcoustID hears the track in a file, None where it cannot say."""
    if track.recording and any(song.get("id") == track.recording for song in sound.songs):
        return True
    # The same song is there as several recordings, some without a name.
    named = [song for song in sound.songs if song.get("title")]
    if not named or not track.title:
        return None
    return any(_same_named(song, track) for song in named)


def heard_as(sound: Sound | None, track: mb_release.Track | None) -> str:
    """The track as AcoustID names it, "" where it does not hear it. It may
    file another song under the same sound, which would be named instead."""
    if not sound or not track:
        return ""
    named = [song for song in sound.songs if song.get("title")]
    ours = [s for s in named if track.recording and s.get("id") == track.recording]
    ours += [s for s in named if track.title and _same_named(s, track)]
    if not ours:
        return ""
    return name_of(ours[0])


def name_of(song: dict) -> str:
    artists = ", ".join(a["name"] for a in song.get("artists") or [] if a.get("name"))
    return " - ".join(part for part in (artists, song["title"]) if part)


def _same_recorded_song(a: dict, b: dict) -> bool:
    """By the title and one of the artists: Madonna and The Hangovers both
    have a "Sorry"."""
    return song_names.same_title(a["title"], b["title"]) and share_artist(a, b)


def share_artist(a: dict, b: dict) -> bool:
    """Whether they have one of the artists in common, or one names none."""
    ours, theirs = a.get("artists") or [], b.get("artists") or []
    return (
        not ours
        or not theirs
        or any(
            (one.get("id") and one["id"] == other.get("id"))
            or song_names.same_artist(one.get("name") or "", other.get("name") or "")
            for one in ours
            for other in theirs
        )
    )


def filed_under(sound: Sound) -> list[list[dict]]:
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
STRAY = 3


def is_stray(sound: Sound, track: mb_release.Track) -> bool:
    """Whether the track is among the songs of the sound, but likely filed
    there by mistake."""
    songs = filed_under(sound)
    ours = [
        len(entries)
        for entries in songs
        if any(
            (track.recording and s["id"] == track.recording)
            or (track.title and _same_named(s, track))
            for s in entries
        )
    ]
    return bool(ours) and len(songs[0]) >= STRAY * max(ours)


_BETWEEN_ARTISTS = re.compile(
    r"[;,&/+•]|\s(?:presents?|pres\.?|with|mit|vs\.?|versus|and|und|et|y|e|x|meets)\s",
    re.IGNORECASE,
)


def heard_against_tags(file: File, sound: Sound) -> str:
    """Whether AcoustID surely hears the song a file's tags name: "same",
    "other", or "" where one of them does not say."""
    if not sound.sure or song_names.NO_TITLE.fullmatch(file.title.strip()):
        return ""
    # Several are one text by now, and may each be the one it knows. "&" may
    # stand between two of them or in one's name.
    names = [file.artist]
    for artist in file.artist.split(";"):
        names += [artist, *_BETWEEN_ARTISTS.split(song_names.FEATURING.sub("", artist))]
    credit = [{"name": name} for name in mb_release.once([name.strip() for name in names])]
    recording = mb_ask.mbid(file.mb_recording)
    # A medley is known by one of its songs.
    alike = [
        sounds_like(
            sound,
            mb_release.Track(
                "", 0, 0, "", title, file.artist, 0, recording, {}, {"artist-credit": credit}
            ),
        )
        for title in mb_release.once([file.title, *file.title.split(" / ")])
        if title.strip()
    ]
    if any(alike):
        return "same"
    return "other" if False in alike else ""


def _same_named(song: dict, track: mb_release.Track) -> bool:
    if not song_names.same_title(song["title"], track.title):
        return False
    credit = mb_release.credit_of(track.raw) or mb_release.credit_of(
        track.raw.get("recording") or {}
    )
    ids = {(part.get("artist") or {}).get("id") for part in credit}
    names = [name for part in credit if (name := mb_release.credit_name(part))]
    artists = song.get("artists") or []
    if not artists or not names:
        return True
    return any(
        (artist.get("id") and artist["id"] in ids)
        or any(song_names.same_artist(artist.get("name") or "", name) for name in names)
        for artist in artists
    )
