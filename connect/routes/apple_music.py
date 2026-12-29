"""routes/apple_music.py - GET /apple-music/songs

Machine-to-machine (CONNECT_TOKEN), like routes/deezer.py: no session, no
key, nothing to configure. See core/apple_music.py.
"""

from fastapi import APIRouter, Depends, HTTPException, Query

from core import apple_music
from core.auth import require_token
from core.session import require_authenticated_session

router = APIRouter(
    prefix="/apple-music",
    dependencies=[Depends(require_token), Depends(require_authenticated_session)],
)


@router.get("/songs")
async def songs(
    # Goes into the address Apple is asked at, hence nothing but two letters.
    country: str = Query(pattern=r"^[A-Za-z]{2}$"),
    limit: int = Query(default=50, ge=1, le=apple_music.MAX_LIMIT),
) -> dict:
    try:
        return {"tracks": await apple_music.get_chart(country, limit)}
    except apple_music.AppleMusicError as e:
        raise HTTPException(status_code=502, detail=str(e)) from e
