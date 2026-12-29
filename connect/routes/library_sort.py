"""routes/library_sort.py - what the library asks when it puts an artist's
songs onto the albums they belong on (library/internal/sorting).

  POST /library-sort/look-up   what some songs came out on, to be kept
  POST /library-sort/places    where each of all songs belongs
  POST /library-sort/fields    a release's tags for the songs that go there

MusicBrainz takes an hour for a few thousand songs, so the library has them
looked up in small parts first. `places` then finds the answers kept
(core/recording_cache.py), and is asked again whenever a setting changes.
"""

import asyncio
from typing import Annotated

from fastapi import APIRouter, Header, HTTPException, Response
from pydantic import BaseModel, Field

from core import mb_ask, song_match, song_sort, song_sound, sort_worker, tag_match
from routes.library_plays import check_library_token
from routes.tagging import Files, HeardSound, SongId, Text, _files

router = APIRouter(prefix="/library-sort")

# The library waits three minutes for an answer.
_MAX_LOOKED_UP = 50
_MAX_SONGS = 50_000
_MAX_THERE = 1_000_000


class SortedSong(BaseModel):
    id: SongId
    release: Text = ""
    recording: Text = ""
    duration: float = Field(default=0, ge=0, allow_inf_nan=False)
    # Only where it is what the tags say.
    sound: HeardSound | None = None


class LookUpRequest(BaseModel):
    songs: list[SortedSong] = Field(min_length=1, max_length=_MAX_LOOKED_UP)


class PlacesRequest(BaseModel):
    songs: list[SortedSong] = Field(min_length=1, max_length=_MAX_SONGS)
    # Everything the library has: release, track and song of each, and the disc
    # and number for those that name no track.
    there: list[tuple[Text, Text, SongId, int, int]] = Field(
        default_factory=list, max_length=_MAX_THERE
    )
    # The release groups of those releases, where the files say.
    groups: dict[Text, Text] = Field(default_factory=dict, max_length=_MAX_THERE)
    tagPreferences: dict = Field(default_factory=dict)
    # "" goes by the preferences.
    compilations: Annotated[str, Field(pattern="^(dissolve|equal|gather)?$")] = ""
    whole: bool = False
    alone: bool = False
    # All songs are placed anew, whatever they are on.
    fresh: bool = False
    # Only editions of one album are put together, whatever else is asked.
    join: bool = False


class FieldsRequest(BaseModel):
    release: Text
    files: Files
    chosen: dict[SongId, Text] = Field(max_length=500)


def _song(song: SortedSong) -> song_sort.Song:
    recording = mb_ask.mbid(song.recording)
    recordings = [recording] if recording else []
    sound = song_sound.Sound(**song.sound.model_dump()) if song.sound else None
    if sound:
        # The song may be filed under several recordings.
        same = song_match._one_song(sound)
        # Without one in the tags the sound alone says what it is: it comes
        # only where title and artist agree with it.
        same |= song_sort.heard_as(sound.songs, recording)
        if not recording or recording in same:
            recordings += sorted(same - {recording})
    return song_sort.Song(
        song.id, mb_ask.mbid(song.release), song.duration, tuple(recordings), sound
    )


@router.post("/look-up")
async def look_up(req: LookUpRequest, x_library_token: str | None = Header(default=None)) -> dict:
    check_library_token(x_library_token)
    try:
        await song_sort.look_up([_song(song) for song in req.songs], tag_match.Preferences())
    except mb_ask.Unavailable as e:
        raise HTTPException(status_code=503, detail="musicbrainz_unreachable") from e
    return {"songs": len(req.songs)}


@router.post("/places")
async def places(
    req: PlacesRequest, x_library_token: str | None = Header(default=None)
) -> Response:
    check_library_token(x_library_token)
    try:
        answer = await sort_worker.places(req.model_dump_json().encode())
    except mb_ask.Unavailable as e:
        raise HTTPException(status_code=503, detail="musicbrainz_unreachable") from e
    return Response(answer, media_type="application/json")


async def placed(req: PlacesRequest) -> dict:
    """The answer of `places`, worked out in core/sort_worker.py's process."""
    preferences = tag_match.Preferences.of({"tagPreferences": req.tagPreferences})
    mode = song_sort.Compilations(req.compilations or song_sort.Compilations.of(preferences))
    found = await song_sort.look_up([_song(song) for song in req.songs], preferences)
    shelves: dict[str, song_sort.Shelf] = {}
    for release, track, song, disc, number in req.there:
        if release := mb_ask.mbid(release):
            shelf = shelves.setdefault(release, song_sort.Shelf())
            shelf.songs.add(song)
            if slot := mb_ask.mbid(track) or (number > 0 and (disc or 1, number)):
                shelf.tracks.setdefault(slot, set()).add(song)
    for release, group in req.groups.items():
        if shelf := shelves.get(mb_ask.mbid(release)):
            shelf.group = mb_ask.mbid(group)
    sorted_songs = song_sort.sort(
        found.songs,
        found.recordings,
        shelves,
        preferences,
        mode,
        req.whole,
        req.alone,
        found.maybe,
        req.fresh,
        req.join,
    )

    recordings = {song.id: song.recordings for song in found.songs}
    out = {}
    for place in sorted_songs:
        told: dict = {"why": place.why.value, "fits": place.fits.value}
        if place.now:
            told["now"] = place.now
        if place.option:
            told["to"] = place.option
        if place.there:
            told["there"] = place.there
        if place.maybe:
            told["maybe"] = place.maybe
        if place.why is song_sort.Why.ALONE:
            told["by"] = song_sort.main_artist(found.recordings, recordings[place.song])
        out[place.song] = told
    return {"compilations": mode.value, "places": out}


@router.post("/fields")
async def fields(req: FieldsRequest, x_library_token: str | None = Header(default=None)) -> dict:
    check_library_token(x_library_token)
    try:
        release = await mb_ask.fetch_release(mb_ask.release_id(req.release))
    except mb_ask.ReleaseNotFound as e:
        raise HTTPException(status_code=404, detail="release_not_found") from e
    except mb_ask.Unavailable as e:
        raise HTTPException(status_code=503, detail="musicbrainz_unreachable") from e
    match = await asyncio.to_thread(tag_match.matched, release, _files(req.files), dict(req.chosen))
    # A track that is gone would leave its song to a guess.
    sure = {
        id: found
        for id, found in match["fields"].items()
        if found and match["pairs"][id]["track"] == req.chosen.get(id)
    }
    return {"release": match["release"], "fields": sure}
