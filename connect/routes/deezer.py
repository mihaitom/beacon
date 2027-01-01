"""routes/deezer.py — GET /deezer/songs, /playlists, /album, /artist-link,
/genres and /status

Machine-to-machine (CONNECT_TOKEN), like routes/listenbrainz.py: no session,
no key, nothing to configure. See core/deezer.py.
"""

import logging
from typing import Literal

from fastapi import APIRouter, Depends, HTTPException, Query

from core import album_editions, deezer, previews
from core.auth import require_token
from core.session import require_authenticated_session

logger = logging.getLogger("connect.deezer")
router = APIRouter(
    prefix="/deezer", dependencies=[Depends(require_token), Depends(require_authenticated_session)]
)


# "songs", not "tracks": ad-blocker lists block a /tracks segment (see
# routes/listenbrainz.py).
@router.get("/songs")
async def songs(
    op: Literal["charts", "artist", "radio", "playlist"],
    limit: int = Query(default=50, ge=1, le=200),
    genre: int = 0,
    artist: str = "",
    playlist: int = 0,
) -> dict:
    try:
        if op == "charts":
            result = await deezer.get_chart(genre, limit)
        elif op == "playlist":
            if not playlist:
                raise HTTPException(status_code=422, detail="playlist needs a playlist id")
            result = await deezer.get_playlist_tracks(playlist)
        else:
            if not artist.strip():
                raise HTTPException(status_code=422, detail=f"{op} needs an artist name")
            fetch = deezer.get_artist_top if op == "artist" else deezer.get_artist_radio
            result = await fetch(artist.strip(), limit)
    except deezer.DeezerError as e:
        raise HTTPException(status_code=404 if e.not_found else 502, detail=str(e)) from e
    return {"tracks": result}


@router.get("/playlists")
async def playlists(q: str = "") -> dict:
    """The builder's playlist picker: popular playlists, a search, or the
    playlist behind a pasted Deezer link."""
    try:
        result = await deezer.search_playlists(q)
    except deezer.DeezerError as e:
        raise HTTPException(status_code=404 if e.not_found else 502, detail=str(e)) from e
    return {"playlists": result}


@router.get("/album")
async def album(artist: str = "", title: str = "", country: str = "") -> dict:
    """The fullest edition of an album, for the album page's missing tracks:
    Deezer's, the iTunes Store's or MusicBrainz's (core/album_editions.py).
    `album` null when none carries it - an ordinary answer, not an error."""
    if not (artist.strip() and title.strip()):
        raise HTTPException(status_code=422, detail="album needs an artist and a title")
    try:
        result = await album_editions.get_album(artist.strip(), title.strip(), country)
    except album_editions.Unavailable as e:
        raise HTTPException(status_code=502, detail=str(e)) from e
    return {"album": result}


@router.get("/artist-link")
async def artist_link(
    name: str = Query(min_length=1),
    title: list[str] = Query(default=[], max_length=100),
) -> dict:
    """The page of an artist who shares the name, told by titles of their own.
    `link` null when nobody has them - an ordinary answer, not an error."""
    try:
        return {"link": await deezer.artist_link(name.strip(), title)}
    except deezer.DeezerError as e:
        raise HTTPException(status_code=502, detail=str(e)) from e


@router.get("/status")
async def status() -> dict:
    """{available, previews}, so the app offers only what still works:
    whether Deezer answers, and whether anyone has previews."""
    return {
        "available": (await deezer.status())["available"],
        "previews": await previews.available(),
    }


@router.get("/genres")
async def genres(lang: str = "") -> dict:
    """`lang` is the app's language, so the genre picker reads in it."""
    try:
        result = await deezer.get_genres(lang)
    except deezer.DeezerError as e:
        raise HTTPException(status_code=502, detail=str(e)) from e
    return {"genres": result}
