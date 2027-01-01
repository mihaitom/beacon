"""routes/fanart.py — GET /fanart/artist, GET /fanart/image,
GET /fanart/login-backdrops, POST /fanart/stored-images

Artist images from Fanart.tv (core/fanart.py). Nothing here
touches session.media. An artist Fanart.tv has nothing for comes back as
a null `art` rather than an error - the page works without it.

The image route serves the actual bytes, disk-cached by core/fanart.py, so
the browser can load them with a plain <img>/background-image and cache them
itself (Cache-Control below) instead of fetching the Fanart.tv CDN directly.
The token may ride in the query (require_token accepts it) because an <img>
tag cannot send a header.
"""

import asyncio
from typing import Literal

from fastapi import APIRouter, Depends, HTTPException, Query, Response
from pydantic import BaseModel

from core import fanart, login_backdrops, mb_ask
from core.auth import require_token
from core.session import require_authenticated_session

router = APIRouter(prefix="/fanart", dependencies=[Depends(require_token)])

# Not for the login page: its backdrops, and the image route that serves them.
_SIGNED_IN = [Depends(require_authenticated_session)]

# A month, matching the cache's own TTL and the app's other artwork paths.
_CACHE_CONTROL = "public, max-age=2592000"


@router.get("/artist", dependencies=_SIGNED_IN)
async def artist(name: str = Query(...), mbid: str = "") -> dict:
    return {"art": await fanart.get_artist_art(name, mb_ask.mbid(mbid))}


class StoredImagesRequest(BaseModel):
    # None for every artist; a list (a genre's artists) for those only.
    # A body rather than a query string, since a big genre names hundreds.
    artists: list[str] | None = None
    kind: Literal["background", "banner"] = "background"


@router.post("/stored-images", dependencies=_SIGNED_IN)
async def stored_images(body: StoredImagesRequest) -> dict:
    """The images of one kind already downloaded, for the list pages'
    headers to cycle through - see core/fanart.py's stored_images()."""
    # Off the event loop: it reads two cache files and checks every image on
    # disk, and a genre names hundreds of artists - on the loop, that held up
    # the audio streams connect is serving at the same time.
    images = await asyncio.to_thread(fanart.stored_images, body.artists, body.kind)
    return {"images": images}


@router.get("/login-backdrops")
async def backdrops_for_login() -> dict:
    """The pictures behind the login page, see core/login_backdrops.py."""
    return await login_backdrops.backdrops()


@router.get("/image")
async def image(url: str = Query(...), w: int | None = None) -> Response:
    """The image as WebP, scaled down to `w` when that is one of
    core/fanart.py's IMAGE_WIDTHS - what a smaller screen asks for."""
    data = await fanart.image(url, w)
    if data is None:
        # Either not a Fanart.tv URL, or the fetch failed. The page simply
        # shows no image, so a 404 is the honest answer.
        raise HTTPException(status_code=404, detail="Image not available")
    return Response(
        content=data,
        media_type=fanart.media_type(data),
        headers={
            "Cache-Control": _CACHE_CONTROL,
            # The colour extractor reads these pixels through a canvas, which
            # needs CORS; `*` (rather than echoing the origin) means no
            # Vary: Origin, so the shared cache above stays simple.
            "Access-Control-Allow-Origin": "*",
        },
    )
