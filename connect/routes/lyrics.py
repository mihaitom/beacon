"""routes/lyrics.py - /lyrics/search, /lyrics/auto, /lyrics/by-remote-id

Remote-lyrics counterpart to src/main/features/core/lyrics/* (Electron main
process IPC). The web/Docker build has no Electron main process, so the
renderer falls back to these endpoints when not running in Electron. The
lookup and its cache are lyrics/lookup.py.
"""

from typing import Any

from fastapi import APIRouter, Depends, HTTPException, Query

from core.auth import require_token
from core.session import require_authenticated_session
from lyrics import lookup

router = APIRouter(
    prefix="/lyrics", dependencies=[Depends(require_token), Depends(require_authenticated_session)]
)


def _answer(result: Any) -> Any:
    """Hands a real result back, and turns "could not be asked" into a plain
    failure. 503 rather than an empty 200 on purpose: the frontend stores
    what a 200 says (see stores/lyrics.ts), and what it must not store is a
    "no lyrics" that only means the providers were unreachable — a thrown
    request is exactly what it already treats as transient."""
    if result is lookup.UNAVAILABLE:
        raise HTTPException(status_code=503, detail="No lyrics provider could be reached")
    return result


@router.get("/search")
async def search(
    name: str | None = None,
    artist: str | None = None,
    album: str | None = None,
    duration: float | None = None,
    sources: str | None = None,
    isrc: list[str] | None = Query(None),
) -> dict[str, list[dict[str, Any]]]:
    params = {"album": album, "artist": artist, "duration": duration, "name": name, "isrc": isrc}
    return _answer(await lookup.search(params, lookup.parse_sources(sources)))


@router.get("/auto")
async def auto(
    name: str | None = None,
    artist: str | None = None,
    album: str | None = None,
    duration: float | None = None,
    sources: str | None = None,
    isrc: list[str] | None = Query(None),
    words: bool = False,
) -> dict[str, Any] | None:
    """`words` asks for the timing of single words ("<00:58.34>the"), which an
    app that does not know it would show as text."""
    params = {"album": album, "artist": artist, "duration": duration, "name": name, "isrc": isrc}
    return _answer(await lookup.auto(params, lookup.parse_sources(sources), words))


@router.get("/words-instead")
async def words_instead(
    source: str,
    id: str,
    name: str | None = None,
    artist: str | None = None,
    album: str | None = None,
    duration: float | None = None,
    sources: str | None = None,
    isrc: list[str] | None = Query(None),
) -> dict[str, Any] | None:
    """A sheet with the timing of single words for a song that so far shows
    the one named by `source` and `id`, if it fits that one. Where that one
    has no times at all, the timing of lines will do."""
    params = {"album": album, "artist": artist, "duration": duration, "name": name, "isrc": isrc}
    return _answer(await lookup.words_instead(params, lookup.parse_sources(sources), source, id))


@router.get("/by-remote-id")
async def by_remote_id(source: str, id: str, words: bool = False) -> str | None:
    return _answer(await lookup.by_remote_id(source, id, words))
