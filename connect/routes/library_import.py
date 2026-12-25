"""routes/library_import.py - what the library asks about its import folder.

  POST /library-import/match    the release an album's files likely are
  POST /library-import/listen   what AcoustID knows songs of the library as
  POST /library-import/cover    a release's cover, as the picture itself

Both from the library only (library/internal/importing), which looks for
matches before anybody opens the page; the page itself asks through
routes/tagging.py. A null `match` is an album MusicBrainz does not have, 503
that it did not answer, so the library asks again later.
"""

import logging

from fastapi import APIRouter, Header, HTTPException, Response
from pydantic import BaseModel, Field

from core import acoustid, cover_art, media_login, tag_match
from routes.library_plays import check_library_token
from routes.tagging import (
    ACOUSTID_KEY_NEEDED,
    ACOUSTID_UNREACHABLE,
    CoverRequest,
    Files,
    SongId,
    Text,
    _files,
)

logger = logging.getLogger("connect.library_import")

router = APIRouter(prefix="/library-import")


# The library waits three minutes for an answer, and AcoustID takes three
# songs a second.
_MAX_SOUNDS = 50
_MAX_FINGERPRINT = 20_000


class HeardArtist(BaseModel):
    id: Text = ""
    name: Text = ""


class HeardSong(BaseModel):
    id: Text
    title: Text = ""
    artists: list[HeardArtist] = Field(default_factory=list, max_length=100)


class HeardSound(BaseModel):
    """An answer of /listen, handed back with /match."""

    id: Text = ""
    sure: bool = False
    songs: list[HeardSong] = Field(default_factory=list, max_length=100)


class SongSound(BaseModel):
    """A song by the AcoustID its file names, or by its fingerprint."""

    id: SongId
    acoustid: Text = ""
    fingerprint: str = Field(default="", max_length=_MAX_FINGERPRINT)
    duration: float = Field(default=0, ge=0, allow_inf_nan=False)


class SoundRequest(BaseModel):
    songs: list[SongSound] = Field(min_length=1, max_length=_MAX_SOUNDS)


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
    # The library's setting of that name.
    tagPreferences: dict = Field(default_factory=dict)
    # By file, where the songs were listened to.
    sounds: dict[SongId, HeardSound] = Field(default_factory=dict, max_length=500)


@router.post("/match")
async def match(req: ImportedAlbum, x_library_token: str | None = Header(default=None)) -> dict:
    check_library_token(x_library_token)
    preferences = tag_match.Preferences.of({"tagPreferences": req.tagPreferences})
    try:
        files = _files(req.files)
        if req.editions:
            editions = [id for text in req.editions if (id := tag_match.mbid(text))]
            found = await tag_match.best_of(editions, files, req.artist, req.album, req.complete)
        else:
            look = tag_match.best_together if req.together else tag_match.best
            sounds = {id: tag_match.Sound(**s.model_dump()) for id, s in req.sounds.items()}
            found = await look(files, req.artist, req.album, preferences, sounds)
    except tag_match.ReleaseNotFound:
        found = None  # merged or removed since the search listed it
    except tag_match.Unavailable as e:
        raise HTTPException(status_code=503, detail="musicbrainz_unreachable") from e
    return {"match": found}


@router.post("/listen")
async def listen(req: SoundRequest, x_library_token: str | None = Header(default=None)) -> dict:
    check_library_token(x_library_token)
    songs = [{**song.model_dump(), "acoustid": tag_match.mbid(song.acoustid)} for song in req.songs]
    try:
        heard = await acoustid.listen(media_login.own_library_url(), songs)
    except acoustid.KeyNeeded as e:
        raise HTTPException(status_code=409, detail=ACOUSTID_KEY_NEEDED) from e
    except acoustid.Unavailable as e:
        logger.info(f"[import] AcoustID: {e}")
        raise HTTPException(status_code=503, detail=ACOUSTID_UNREACHABLE) from e
    return {
        "sounds": {
            id: {"id": found.id, "sure": found.sure, "songs": found.songs}
            for id, found in heard.items()
        }
    }


@router.post("/cover")
async def cover(req: CoverRequest, x_library_token: str | None = Header(default=None)) -> Response:
    check_library_token(x_library_token)
    id = tag_match.release_id(req.release)
    if not id:
        raise HTTPException(status_code=404, detail="release_not_found")
    group = tag_match.mbid(req.releaseGroup)
    try:
        image, _, source = await cover_art.find(id, group, req.artist, req.album, req.country)
    except cover_art.NoCover as e:
        raise HTTPException(status_code=404, detail="no_cover") from e
    except cover_art.Unavailable as e:
        logger.warning(f"[import] cover of {id}: {e}")
        raise HTTPException(status_code=503, detail="cover_unreachable") from e
    logger.debug(f"[import] cover of {id} from {source}")
    return Response(image, media_type="application/octet-stream")
