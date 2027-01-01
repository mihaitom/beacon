"""routes/library_lyrics.py - the lyrics of a song, for other apps on the own library.

  POST /library-lyrics    from the library only (library/internal/onlinelyrics)

The library knows the lyrics in the file. This adds what the account sees in
Beacon beyond those: a match picked by hand, or what the lyrics services it
has switched on find, and its timing correction.

Behind the library's own token, as /library-plays: it answers for any account.
"""

import asyncio

from fastapi import APIRouter, Header
from pydantic import BaseModel, Field

from core import lookups_allowed, lyrics_offsets, lyrics_sheets, media_login
from core.play_history import Account
from lyrics.lookup import auto_for_party, sheet_for_apps
from routes.library_plays import check_library_token

router = APIRouter()

# Apps ask for a whole queue or album at once, and each song is a request to
# every lyrics service.
_lookups = asyncio.Semaphore(2)


class LibrarySong(BaseModel):
    username: str = Field(min_length=1, max_length=200)
    song_id: str = Field(min_length=1, max_length=200)
    title: str = ""
    artist: str = ""
    album: str = ""
    duration: float = 0
    isrc: list[str] = []
    # The file has lyrics, which only a match picked by hand replaces.
    in_file: bool = False


@router.post("/library-lyrics")
async def library_lyrics(
    song: LibrarySong, x_library_token: str | None = Header(default=None)
) -> dict:
    """No `lines` where the file's own are the ones to show, or there are
    none. `offset` in seconds goes for the file's own too."""
    check_library_token(x_library_token)
    account = Account("subsonic", media_login.own_library_url(), song.username)
    sheet = await asyncio.to_thread(lyrics_sheets.sheet_of, account, song.song_id)
    offset = await asyncio.to_thread(lyrics_offsets.offset_of, account, song.song_id)
    if song.in_file and not (sheet and sheet["picked"]):
        return {"synced": False, "lines": [], "offset": offset}
    sources = await asyncio.to_thread(lookups_allowed.lyric_sources, tuple(account))
    async with _lookups:
        found = await sheet_for_apps(sheet, sources)
        if found is None and not song.in_file:
            found = await _search(song, sources)
            # It was made for the sheet that cannot be had.
            offset = 0.0 if sheet else offset
    return {
        "synced": bool(found and found["synced"]),
        "lines": [
            {"time": line["time"], "text": line["text"]}
            for line in (found or {"lines": []})["lines"]
        ],
        "offset": offset,
    }


async def _search(song: LibrarySong, sources: list) -> dict | None:
    if not song.title or not song.artist:
        return None
    return await auto_for_party(
        {
            "title": song.title,
            "artist": song.artist,
            "album": song.album or None,
            "duration": song.duration or None,
            "isrc": song.isrc or None,
        },
        sources,
    )
