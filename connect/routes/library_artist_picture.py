"""routes/library_artist_picture.py - an artist's photo at Fanart.tv, for the library.

  GET /library-artist-picture    from the library only (library/internal/similar/fanart.go)

The library asks for the artists Deezer has no picture of; connect has the
keys and the MusicBrainz lookup (core/artist_thumbs.py). An artist without a
photo is a null `url`; 503 says nobody answered, so it is asked again later.
"""

from fastapi import APIRouter, Header, HTTPException, Query

from core import artist_thumbs
from routes.library_plays import check_library_token

router = APIRouter()


@router.get("/library-artist-picture")
async def library_artist_picture(
    name: str = Query(min_length=1),
    mbid: str = "",
    x_library_token: str | None = Header(default=None),
) -> dict:
    check_library_token(x_library_token)
    try:
        return {"url": await artist_thumbs.for_library(name, mbid)}
    except artist_thumbs.Unavailable as e:
        raise HTTPException(status_code=503, detail=str(e)) from e
