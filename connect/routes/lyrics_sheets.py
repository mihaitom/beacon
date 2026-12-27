"""routes/lyrics_sheets.py - which lyrics sheet the account sees for a song.
The account comes from the verified session. See core/lyrics_sheets.py."""

from typing import Annotated

from fastapi import APIRouter, Depends, Query
from pydantic import BaseModel, Field

from core import lyrics_sheets, server_link
from core.auth import require_token
from core.session import SessionState, require_authenticated_session, session_account
from routes.lyrics_offsets import SongId

router = APIRouter(prefix="/lyrics-sheets", dependencies=[Depends(require_token)])

SongIdQuery = Annotated[str, Query(min_length=1, max_length=200)]


class SheetRow(BaseModel):
    source: str = Field(min_length=1, max_length=50)
    id: str = Field(min_length=1, max_length=500)
    picked: bool = False


class SheetsPatch(BaseModel):
    sheets: dict[SongId, SheetRow] = Field(max_length=100)

    def rows(self) -> dict[str, lyrics_sheets.Sheet]:
        return {
            song: {"source": row.source, "id": row.id, "picked": row.picked}
            for song, row in self.sheets.items()
        }


class SheetReport(SheetRow):
    song_id: SongId


@router.get("")
def get_sheet(
    song_id: SongIdQuery, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    account = session_account(session)
    if account is None:
        return {"sheet": None}
    linked = server_link.pull_lyrics_sheet(account, song_id)
    if linked:
        # A mirror, so the choice is still there with the server away.
        lyrics_sheets.save(account, {song_id: linked}, replace=True)
    return {"sheet": lyrics_sheets.sheet_of(account, song_id)}


@router.put("")
def put_sheet(
    report: SheetReport, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    """Answers with the sheet that stands, which for one found by itself can
    be another device's."""
    account = session_account(session)
    if account is None:
        return {"sheet": None}
    sheet: lyrics_sheets.Sheet = {
        "source": report.source,
        "id": report.id,
        "picked": report.picked,
    }
    lyrics_sheets.save(account, {report.song_id: sheet})
    standing = lyrics_sheets.sheet_of(account, report.song_id)
    if standing == sheet:
        server_link.note_lyrics_sheets(account, {report.song_id: sheet})
    return {"sheet": standing}
