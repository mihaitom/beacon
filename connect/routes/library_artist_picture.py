"""routes/library_artist_picture.py - what the library asks connect about an artist.

  GET /library-artist-picture    a photo at Fanart.tv or Wikimedia Commons
  GET /library-artist-id         the MusicBrainz id of an artist whose files name none
  GET /library-artist-note       what tells an artist from others of the same name

All from the library only (library/internal/similar/fanart.go).

The library asks for the artists Deezer has no picture of; connect has the
keys and the MusicBrainz lookup (core/artist_thumbs.py). An artist without a
photo is a null `url`, with `unknown` when MusicBrainz knows nobody of that
name, which is worth asking again far later; 503 says nobody answered, so it is asked again later.
"""

from fastapi import APIRouter, Header, HTTPException, Query

from core import artist_thumbs, mb_ask, recommendations
from routes.library_plays import check_library_token

router = APIRouter()


@router.get("/library-artist-picture")
async def library_artist_picture(
    name: str = Query(min_length=1),
    mbid: str = "",
    x_library_token: str | None = Header(default=None),
) -> dict:
    check_library_token(x_library_token)
    unknown = False
    try:
        photo = await artist_thumbs.for_library(name, mbid) or {}
    except artist_thumbs.UnknownArtist:
        photo, unknown = {}, True
    except artist_thumbs.Unavailable as e:
        raise HTTPException(status_code=503, detail=str(e)) from e
    return {"url": photo.get("url"), "credit": photo.get("credit"), "unknown": unknown}


@router.get("/library-artist-id")
async def library_artist_id(
    name: str = Query(min_length=1),
    x_library_token: str | None = Header(default=None),
) -> dict:
    """By the exact name; "" for an artist MusicBrainz does not know."""
    check_library_token(x_library_token)
    try:
        return {"mbid": await recommendations.mbid_of_exactly(name) or ""}
    except recommendations.MusicBrainzUnavailable as e:
        raise HTTPException(status_code=503, detail="MusicBrainz did not answer") from e


@router.get("/library-artist-note")
async def library_artist_note(
    mbid: str,
    x_library_token: str | None = Header(default=None),
) -> dict:
    """MusicBrainz' disambiguation ("American singer"); "" where it has none."""
    check_library_token(x_library_token)
    artist_id = mb_ask.mbid(mbid)
    if not artist_id:
        return {"note": ""}
    try:
        artist = await recommendations.mb_get(f"artist/{artist_id}", {}, background=True)
    except recommendations.MbNotFound:
        return {"note": ""}
    if not isinstance(artist, dict):
        raise HTTPException(status_code=503, detail="MusicBrainz did not answer")
    return {"note": artist.get("disambiguation") or ""}
