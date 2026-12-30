"""routes/library_import.py - what the library asks about its import folder.

  POST /library-import/match    the release an album's files likely are
  POST /library-import/listen   what AcoustID knows songs of the library as
  POST /library-import/judge    whether songs heard before are what their tags say
  POST /library-import/lengths  how long the tracks are that songs' tags name
  POST /library-import/versions  which songs are likely another version than tagged
  POST /library-import/cover    a release's cover, as the picture itself
  POST /library-import/has-cover  whether there is one where the release has none

All from the library only (library/internal/importing), which looks for
matches before anybody opens the page; the page itself asks through
routes/tagging.py. A null `match` is an album MusicBrainz does not have, 503
that it did not answer, so the library asks again later.
"""

import logging

from fastapi import APIRouter, Header, HTTPException, Response
from pydantic import BaseModel, Field

from core import (
    acoustid,
    cover_art,
    mb_ask,
    media_login,
    shop_match,
    shop_releases,
    song_match,
    song_sound,
    tag_match,
)
from routes.library_plays import check_library_token
from routes.tagging import (
    ACOUSTID_KEY_NEEDED,
    ACOUSTID_UNREACHABLE,
    CoverRequest,
    Files,
    HeardSound,
    SongId,
    Sounds,
    Text,
    _files,
    _release_id,
    _sounds,
    _told,
)

logger = logging.getLogger("connect.library_import")

router = APIRouter(prefix="/library-import")


# The library waits three minutes for an answer, and AcoustID takes three
# songs a second.
_MAX_SOUNDS = 50
_MAX_FINGERPRINT = 20_000


class SongSound(BaseModel):
    """A song by the AcoustID its file names, or by its fingerprint."""

    id: SongId
    acoustid: Text = ""
    fingerprint: str = Field(default="", max_length=_MAX_FINGERPRINT)
    duration: float = Field(default=0, ge=0, allow_inf_nan=False)
    # What its tags say, where the sound is to be held against them.
    title: Text = ""
    artist: Text = ""
    recording: Text = ""


class SoundRequest(BaseModel):
    songs: list[SongSound] = Field(min_length=1, max_length=_MAX_SOUNDS)


class KnownSong(BaseModel):
    """A song's tags, and what /listen said about it before."""

    id: SongId
    title: Text = ""
    artist: Text = ""
    recording: Text = ""
    sound: HeardSound = Field(default_factory=HeardSound)


class JudgeRequest(BaseModel):
    songs: list[KnownSong] = Field(min_length=1, max_length=_MAX_SOUNDS)


class TaggedTrack(BaseModel):
    id: SongId
    recording: Text = ""
    track: Text = ""


class RivalSong(KnownSong):
    duration: float = Field(default=0, ge=0, allow_inf_nan=False)


class VersionsRequest(BaseModel):
    songs: list[RivalSong] = Field(min_length=1, max_length=_MAX_SOUNDS)


class LengthsRequest(BaseModel):
    songs: list[TaggedTrack] = Field(min_length=1, max_length=_MAX_SOUNDS)


class Uncovered(BaseModel):
    releaseGroup: Text = ""
    artist: Text = ""
    album: Text = ""


class ImportedAlbum(BaseModel):
    files: Files
    # From the folder's name, where the files name no album.
    artist: Text = ""
    album: Text = ""
    # Parts that may be one album: only an edition with all of them counts.
    together: bool = False
    # The releases the library has the album in already: only these are looked
    # at, and with `complete` only for an album none of whose songs is missing.
    editions: list[Text] = Field(default_factory=list, max_length=20)
    complete: bool = False
    # Whether a shop's album will do where MusicBrainz has none.
    shops: bool = False
    # One is known from before, so they need not be asked again.
    shopFound: bool = False
    # The library's setting of that name.
    tagPreferences: dict = Field(default_factory=dict)
    # By file, where the songs were listened to.
    sounds: Sounds = Field(default_factory=dict)


@router.post("/match")
async def match(req: ImportedAlbum, x_library_token: str | None = Header(default=None)) -> dict:
    check_library_token(x_library_token)
    preferences = tag_match.Preferences.of({"tagPreferences": req.tagPreferences})
    away = False
    try:
        with mb_ask.from_disk():
            files = _files(req.files)
            if req.editions:
                editions = [id for text in req.editions if (id := mb_ask.mbid(text))]
                found = await tag_match.best_of(
                    editions, files, req.artist, req.album, req.complete
                )
            else:
                look = tag_match.best_together if req.together else tag_match.best
                sounds = _sounds(req.sounds)
                found = await look(files, req.artist, req.album, preferences, sounds)
                if req.shops and not req.together:
                    # Nobody is here whose country it could be. MusicBrainz' own
                    # codes, such as XE for Europe, are no store's.
                    country = next((c for c in preferences.countries if c[:1] != "X"), "").lower()
                    found, away = await shop_match.best(
                        found, files, req.artist, req.album, sounds, country, not req.shopFound
                    )
    except mb_ask.ReleaseNotFound:
        found = None  # merged or removed since the search listed it
    except mb_ask.Unavailable as e:
        raise HTTPException(status_code=503, detail="musicbrainz_unreachable") from e
    # shopsAway: one that did not answer may have a better one.
    return {"match": found, "shopsAway": away}


@router.post("/listen")
async def listen(req: SoundRequest, x_library_token: str | None = Header(default=None)) -> dict:
    check_library_token(x_library_token)
    songs = [{**song.model_dump(), "acoustid": mb_ask.mbid(song.acoustid)} for song in req.songs]
    try:
        heard = await acoustid.listen(media_login.own_library_url(), songs)
    except acoustid.KeyNeeded as e:
        raise HTTPException(status_code=409, detail=ACOUSTID_KEY_NEEDED) from e
    except acoustid.Unavailable as e:
        logger.info(f"[import] AcoustID: {e}")
        raise HTTPException(status_code=503, detail=ACOUSTID_UNREACHABLE) from e
    told = _told(heard)
    for song in req.songs:
        if song.title and (sound := told.get(song.id)):
            sound["tagged"] = _tagged(song, song_sound.Sound(**sound))
    return {"sounds": told}


def _tagged(song: SongSound | KnownSong, sound: song_sound.Sound) -> str:
    tags = song_sound.File(song.id, song.title, song.artist, mb_recording=song.recording)
    return song_sound.heard_against_tags(tags, sound)


# Not async: it only compares, which many songs would hold everything up with.
@router.post("/judge")
def judge(req: JudgeRequest, x_library_token: str | None = Header(default=None)) -> dict:
    check_library_token(x_library_token)
    sounds = _sounds({song.id: song.sound for song in req.songs})
    return {"tagged": {song.id: _tagged(song, sounds[song.id]) for song in req.songs if song.title}}


@router.post("/lengths")
async def lengths(req: LengthsRequest, x_library_token: str | None = Header(default=None)) -> dict:
    check_library_token(x_library_token)
    asked = {
        s.id: (id, mb_ask.mbid(s.track)) for s in req.songs if (id := mb_ask.mbid(s.recording))
    }
    try:
        return {"lengths": await song_match.lengths(asked)}
    except mb_ask.Unavailable as e:
        raise HTTPException(status_code=503, detail="musicbrainz_unreachable") from e


@router.post("/versions")
async def versions(
    req: VersionsRequest, x_library_token: str | None = Header(default=None)
) -> dict:
    check_library_token(x_library_token)
    sounds = _sounds({song.id: song.sound for song in req.songs})
    songs = {
        s.id: (
            song_sound.File(
                s.id, s.title, s.artist, duration=s.duration, mb_recording=mb_ask.mbid(s.recording)
            ),
            sounds[s.id],
        )
        for s in req.songs
    }
    try:
        return {"songs": await song_match.versions(songs)}
    except mb_ask.Unavailable as e:
        raise HTTPException(status_code=503, detail="musicbrainz_unreachable") from e


@router.post("/has-cover")
async def has_cover(req: Uncovered, x_library_token: str | None = Header(default=None)) -> dict:
    check_library_token(x_library_token)
    try:
        # In the store /cover asks without a country: what is promised here is
        # fetched there.
        there = await cover_art.exists(mb_ask.mbid(req.releaseGroup), req.artist, req.album, "")
    except cover_art.Unavailable as e:
        logger.warning(f"[import] no answer about a cover of {req.album!r}: {e}")
        raise HTTPException(status_code=503, detail="cover_unreachable") from e
    return {"cover": there}


@router.post("/cover")
async def cover(req: CoverRequest, x_library_token: str | None = Header(default=None)) -> Response:
    check_library_token(x_library_token)
    id = _release_id(req.release)
    if not id:
        raise HTTPException(status_code=404, detail="release_not_found")
    group = mb_ask.mbid(req.releaseGroup)
    try:
        if shop_releases.shop_of(id):
            image, _, source = await cover_art.of_shop_release(id, with_thumbnail=False)
        else:
            image, _, source = await cover_art.find(
                id, group, req.artist, req.album, req.country, with_thumbnail=False
            )
    except cover_art.NoCover as e:
        raise HTTPException(status_code=404, detail="no_cover") from e
    except cover_art.Unavailable as e:
        logger.warning(f"[import] cover of {id}: {e}")
        raise HTTPException(status_code=503, detail="cover_unreachable") from e
    logger.debug(f"[import] cover of {id} from {source}")
    return Response(image, media_type="application/octet-stream")
