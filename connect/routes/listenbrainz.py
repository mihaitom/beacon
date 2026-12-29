"""routes/listenbrainz.py — GET /listenbrainz/songs, /playlists, /playlists/{id} and
/artists

Nothing here touches session.media. The answer is a list of title/artist names (plus display
fields where ListenBrainz knows them) straight from ListenBrainz — finding
the ones that exist in the library is the renderer's job (see
core/listenbrainz.py's docstring for why).

No API key and no configuration: ListenBrainz's stats, popularity and
collaborative-filtering endpoints are public, so a username is all a query
needs.
"""

import logging
from typing import Literal
from uuid import UUID

from fastapi import APIRouter, Depends, HTTPException, Query

from core import listenbrainz
from core.auth import require_token
from core.session import require_authenticated_session

logger = logging.getLogger("connect.listenbrainz")
router = APIRouter(
    prefix="/listenbrainz",
    dependencies=[Depends(require_token), Depends(require_authenticated_session)],
)

# The stats ranges ListenBrainz accepts. Validated here rather than passed
# through so a typo comes back as a 422 naming the alternatives, instead of
# ListenBrainz's own generic 400.
Period = Literal["week", "month", "quarter", "half_yearly", "year", "all_time"]


# The path says "songs" while everything else here says "tracks": ad-blocker
# filter lists flag a /tracks segment as a tracker endpoint, which had the
# web build's requests blocked before they reached connect.
@router.get("/songs")
async def tracks(
    op: Literal["charts", "genre", "artist", "radio", "mytop", "recommended", "playlist"],
    limit: int = Query(default=50, ge=1, le=500),
    artist: str = "",
    tag: str = "",
    username: str = "",
    period: Period = "month",
    playlist: UUID | None = None,
) -> dict:
    try:
        if op == "charts":
            result = await listenbrainz.get_sitewide_top_recordings(period, limit)
        elif op == "genre":
            if not tag:
                raise HTTPException(status_code=422, detail="genre needs a tag")
            result = await listenbrainz.get_tag_recordings(tag, limit)
        elif op in ("artist", "radio"):
            if not artist:
                raise HTTPException(status_code=422, detail=f"{op} needs an artist name")
            if op == "artist":
                result = await listenbrainz.get_artist_top_recordings(artist, limit)
            else:
                result = await listenbrainz.get_artist_radio(artist, limit)
        elif op == "playlist":
            if not playlist:
                raise HTTPException(status_code=422, detail="playlist needs a playlist id")
            result = await listenbrainz.get_playlist_tracks(str(playlist))
        elif op == "mytop":
            if not username:
                raise HTTPException(status_code=422, detail="mytop needs a ListenBrainz username")
            result = await listenbrainz.get_user_top_recordings(username, period, limit)
        else:
            if not username:
                raise HTTPException(
                    status_code=422, detail="recommended needs a ListenBrainz username"
                )
            result = await listenbrainz.get_recommendations(username, limit)
    except listenbrainz.ListenbrainzError as e:
        # 404 for something the listener can correct (an unknown username or
        # artist), 502 for anything upstream they cannot.
        raise HTTPException(status_code=404 if e.not_found else 502, detail=str(e)) from e

    return {"tracks": result}


@router.get("/playlists")
async def playlists(q: str = "", username: str = "") -> dict:
    """The builder's playlist picker: a user's playlists, or a search by name
    or link."""
    try:
        if username.strip():
            result = await listenbrainz.get_user_playlists(username.strip())
        else:
            result = await listenbrainz.search_playlists(q)
    except listenbrainz.ListenbrainzError as e:
        raise HTTPException(status_code=404 if e.not_found else 502, detail=str(e)) from e
    return {"playlists": result}


@router.get("/playlists/{playlist}")
async def playlist_summary(playlist: UUID) -> dict:
    """{trackCount, coverArtUrls, artists} of one playlist, which the lists
    above come without."""
    try:
        return await listenbrainz.get_playlist_summary(str(playlist))
    except listenbrainz.ListenbrainzError as e:
        raise HTTPException(status_code=404 if e.not_found else 502, detail=str(e)) from e


@router.get("/artists")
async def artists(username: str, limit: int = Query(default=30, ge=1, le=200)) -> dict:
    """The artists behind the listener's recommended recordings — Home's
    personalized shelf. Same shape as routes/recommendations.py's
    similar-artists ({name, mbid, score}), so the frontend reuses its
    enrichment and shelf component unchanged."""
    try:
        result = await listenbrainz.get_recommended_artists(username, limit)
    except listenbrainz.ListenbrainzError as e:
        raise HTTPException(status_code=404 if e.not_found else 502, detail=str(e)) from e

    return {"artists": result}
