"""routes/library_lyrics.py - the lyrics of a song, for other apps on the own library.

  POST /library-lyrics    from the library only (library/internal/onlinelyrics)

The library knows the lyrics in the file. This adds what the account sees in
Beacon beyond those: a match picked by hand, by this account or others, or what the lyrics services it
has switched on find, and its timing correction.

Behind the library's own token, as /library-plays: it answers for any account.
"""

import asyncio

from fastapi import APIRouter, Header, HTTPException
from pydantic import BaseModel, Field

from core import lookups_allowed, lyrics_offsets, lyrics_shared, lyrics_sheets, media_login
from core.play_history import Account
from lyrics.lookup import Unavailable, in_turns, lyrics_for_apps, sheet_for_apps
from routes.library_plays import check_library_token

router = APIRouter()

# Apps ask for a whole queue or album at once, and each song not known yet is
# a request to every lyrics service.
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
    none. `hidden` where not even the file's are wanted. `offset` in seconds goes for the file's own too. 503 where there may
    be some that could not be asked for."""
    check_library_token(x_library_token)
    account = Account("subsonic", media_login.own_library_url(), song.username)
    sheet = await asyncio.to_thread(lyrics_shared.sheet_to_show, account, song.song_id)
    if lyrics_sheets.shows_none(sheet):
        return {"synced": False, "lines": [], "offset": 0.0, "hidden": True}
    if song.in_file and sheet and not sheet["picked"]:
        sheet = None
    sources = await asyncio.to_thread(lookups_allowed.lyric_sources, tuple(account))
    try:
        with in_turns(_lookups):
            if song.in_file:
                found = await sheet_for_apps(sheet, sources)
            else:
                found = await lyrics_for_apps(sheet, _asked(song), sources)
    except Unavailable as e:
        if not song.in_file:
            raise HTTPException(status_code=503, detail="No lyrics provider reached") from e
        found = None
    shown = found["sheet"] if found else lyrics_offsets.FILE
    offset = await asyncio.to_thread(lyrics_shared.offset_for, account, song.song_id, shown, sheet)
    return {
        "synced": bool(found and found["synced"]),
        "lines": [
            {"time": line["time"], "text": line["text"]}
            for line in (found or {"lines": []})["lines"]
        ],
        "offset": offset,
        "hidden": False,
    }


def _asked(song: LibrarySong) -> dict:
    return {
        "title": song.title,
        "artist": song.artist,
        "album": song.album or None,
        "duration": song.duration or None,
        "isrc": song.isrc or None,
    }
