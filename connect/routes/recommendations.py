"""routes/recommendations.py — GET /recommendations/similar-artists,
GET /recommendations/artist-images, GET /recommendations/artist-links,
GET /recommendations/artist-links-by-mbid, GET /recommendations/artist-bio,
GET /recommendations/album-bio

Machine-to-machine (CONNECT_TOKEN), not session-scoped — none of these
touch session.media, all are pure MusicBrainz/ListenBrainz/Deezer lookups
keyed on whatever artist names (or, for artist-links-by-mbid, MBIDs) the
frontend already knows (see core/recommendations.py); artist-bio goes on to
Wikidata and Wikipedia from there. Opt-out lives
entirely in the frontend (a localStorage toggle — see
stores/recommendations.ts): similar-artists and artist-images are only ever
called from HomeView.vue's shelves, which just don't fire when the toggle
is off. artist-links(-by-mbid) is used both there (same toggle, same
shelves) *and* from ArtistDetailView.vue for whichever artist page happens
to be open — independent of the toggle there, since a single on-demand
lookup for the one artist you're actively looking at isn't the kind of
unasked-for background pass the toggle exists to guard against; see that
view's own comment. artist-bio is only ever called from that artist page,
on the same terms, and album-bio from the album page.
"""

from fastapi import APIRouter, Depends, Query

from core import artist_thumbs, mb_ask
from core.auth import require_token
from core.recommendations import (
    get_album_bio,
    get_artist_bio,
    get_artist_images,
    get_artist_links,
    get_artist_links_by_mbid,
    get_similar_artists,
)
from core.session import require_authenticated_session

router = APIRouter(
    prefix="/recommendations",
    dependencies=[Depends(require_token), Depends(require_authenticated_session)],
)


@router.get("/similar-artists")
async def similar_artists(seed: list[str] = Query(default=[]), limit: int = 100):
    artists = await get_similar_artists(seed, limit=limit)
    return {"artists": artists}


@router.get("/artist-images")
async def artist_images(name: list[str] = Query(default=[]), mbid: list[str] = Query(default=[])):
    """With `mbid`, one for each `name` in the same order, an artist Deezer
    has no photo of gets Fanart.tv's."""
    images = await get_artist_images(name)
    if len(mbid) == len(name):
        images = await artist_thumbs.fill_in(images, dict(zip(name, mbid)))
    return {"images": images}


@router.get("/artist-links")
async def artist_links(name: list[str] = Query(default=[])):
    links = await get_artist_links(name)
    return {"links": links}


@router.get("/artist-links-by-mbid")
async def artist_links_by_mbid(mbid: list[str] = Query(default=[])):
    links = await get_artist_links_by_mbid(mbid)
    return {"links": links}


@router.get("/artist-bio")
async def artist_bio(name: str, lang: str = "en", mbid: str = ""):
    bio = await get_artist_bio(name, lang, mb_ask.mbid(mbid))
    return {"bio": bio}


@router.get("/album-bio")
async def album_bio(
    artist: str, album: str, mbid: str | None = None, type: str | None = None, lang: str = "en"
):
    """The album page's Wikipedia paragraph, like artist-bio above. `mbid`
    is the MusicBrainz release (or release group) the media server knows
    the album as, and `type` its release type ("album", "single"), where
    the server knows them."""
    bio = await get_album_bio(mbid or None, artist, album, lang, type or None)
    return {"bio": bio}
