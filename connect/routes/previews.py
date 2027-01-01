"""routes/previews.py - GET /previews/song and /previews/artist

30-second previews of songs outside the library (core/previews.py).
Machine-to-machine (CONNECT_TOKEN), like routes/deezer.py. `country` is the
listener's, for the store the songs are looked up in.
"""

from fastapi import APIRouter, Depends, HTTPException, Query

from core import previews
from core.auth import require_token
from core.session import require_authenticated_session

router = APIRouter(
    prefix="/previews",
    dependencies=[Depends(require_token), Depends(require_authenticated_session)],
)


@router.get("/song")
async def song(artist: str = "", title: str = "", id: str = "", country: str = "") -> dict:
    """The preview id of a song, by the one it came with or by artist and
    title. "" when there is none - an ordinary answer, not an error."""
    artist, title = artist.strip(), title.strip()
    if not id and not (artist and title):
        raise HTTPException(status_code=422, detail="a preview needs an id or artist and title")
    try:
        return {"id": await previews.find(artist, title, id, country) or ""}
    except previews.Unavailable as e:
        raise HTTPException(status_code=502, detail=str(e)) from e


@router.get("/artist")
async def artist(
    name: str = Query(min_length=1),
    limit: int = Query(default=6, ge=1, le=50),
    country: str = "",
    title: list[str] = Query(default=[], max_length=100),
) -> dict:
    try:
        return {"tracks": await previews.artist_top(name.strip(), limit, country, title)}
    except previews.Unavailable as e:
        raise HTTPException(status_code=502, detail=str(e)) from e
