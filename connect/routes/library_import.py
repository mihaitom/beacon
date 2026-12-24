"""routes/library_import.py - what the library asks about its import folder.

  POST /library-import/match    the release an album's files likely are
  POST /library-import/cover    a release's cover, as the picture itself

Both from the library only (library/internal/importing), which looks for
matches before anybody opens the page; the page itself asks through
routes/tagging.py. A null `match` is an album MusicBrainz does not have, 503
that it did not answer, so the library asks again later.
"""

import logging

from fastapi import APIRouter, Header, HTTPException, Response
from pydantic import BaseModel, Field

from core import cover_art, tag_match
from routes.library_plays import check_library_token
from routes.tagging import CoverRequest, Files, Text, _files

logger = logging.getLogger("connect.library_import")

router = APIRouter(prefix="/library-import")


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
            found = await look(files, req.artist, req.album, preferences)
    except tag_match.ReleaseNotFound:
        found = None  # merged or removed since the search listed it
    except tag_match.Unavailable as e:
        raise HTTPException(status_code=503, detail="musicbrainz_unreachable") from e
    return {"match": found}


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
