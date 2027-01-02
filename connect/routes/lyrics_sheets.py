"""routes/lyrics_sheets.py - which lyrics sheet the account sees for a song.
The account comes from the verified session. See core/lyrics_sheets.py."""

from typing import Annotated

from fastapi import APIRouter, Depends, Query
from pydantic import BaseModel, Field

from core import lyrics_offsets, lyrics_shared, lyrics_sheets, server_link
from core.auth import require_token
from core.play_history import Account
from core.session import SessionState, require_authenticated_session, session_account
from routes.lyrics_offsets import SongId

router = APIRouter(prefix="/lyrics-sheets", dependencies=[Depends(require_token)])

SongIdQuery = Annotated[str, Query(min_length=1, max_length=200)]


class SheetRef(BaseModel):
    source: str = Field(min_length=1, max_length=50)
    id: str = Field(min_length=1, max_length=500)


class SheetRow(SheetRef):
    picked: bool = False
    instead_of: SheetRef | None = None
    unless_picked: bool = False

    def sheet(self) -> lyrics_sheets.Sheet:
        sheet: lyrics_sheets.Sheet = {"source": self.source, "id": self.id, "picked": self.picked}
        if self.instead_of:
            sheet["instead_of"] = {"source": self.instead_of.source, "id": self.instead_of.id}
        if self.unless_picked:
            sheet["unless_picked"] = True
        return sheet


class SheetsPatch(BaseModel):
    sheets: dict[SongId, SheetRow] = Field(max_length=100)

    def rows(self) -> dict[str, lyrics_sheets.Sheet]:
        return {song: row.sheet() for song, row in self.sheets.items()}


class SheetReport(SheetRow):
    song_id: SongId


@router.get("")
def get_sheet(
    song_id: SongIdQuery, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    """With the timing correction made for it (None where there never was
    one), so a device does not show the new sheet with the old correction.
    `shared` is what others on the media server picked, None where the paired
    server did not say."""
    account = session_account(session)
    if account is None:
        return {"sheet": None, "offset": None, "offset_sheet": None, "shared": None}
    linked, correction, shared = server_link.pull_lyrics_sheet(account, song_id)
    if linked:
        # A mirror, so the choice is still there with the server away.
        lyrics_sheets.save(account, {song_id: linked}, replace=True)
    if correction is not None:
        # After its sheet, which decides whether it is taken.
        lyrics_offsets.save(account, {song_id: correction.seconds}, {song_id: correction.sheet})
    if not server_link.links(account):
        return answer(account, song_id)
    # The others are on the server, not on this desktop.
    if shared:
        shared = lyrics_shared.beside_own(account, song_id, shared)
    return _answer(account, song_id, shared)


def answer(account: Account, song_id: str) -> dict:
    return _answer(account, song_id, lyrics_shared.for_song(account, song_id))


def _answer(account: Account, song_id: str, shared: lyrics_shared.Shared | None) -> dict:
    correction = lyrics_offsets.find(account, song_id)
    return {
        "sheet": lyrics_sheets.sheet_of(account, song_id),
        "offset": correction.seconds if correction else None,
        "offset_sheet": correction.sheet if correction else None,
        "shared": shared,
    }


@router.put("")
def put_sheet(
    report: SheetReport, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    """Answers with the sheet that stands, which for one found by itself can
    be another device's."""
    account = session_account(session)
    if account is None:
        return {"sheet": None}
    sheet = report.sheet()
    lyrics_sheets.save(account, {report.song_id: sheet})
    standing = lyrics_sheets.sheet_of(account, report.song_id)
    if standing == {"source": report.source, "id": report.id, "picked": report.picked}:
        server_link.note_lyrics_sheets(account, {report.song_id: sheet})
    return {"sheet": standing}
