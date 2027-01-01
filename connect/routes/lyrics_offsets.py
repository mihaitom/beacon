"""routes/lyrics_offsets.py - the per-song lyrics timing corrections that
follow an account. The account comes from the verified session. See
core/lyrics_offsets.py."""

from typing import Annotated

from fastapi import APIRouter, Depends
from pydantic import BaseModel, Field, StringConstraints

from core import lyrics_offsets, lyrics_sheets, server_link
from core.auth import require_token
from core.play_history import Account
from core.session import SessionState, require_authenticated_session, session_account

router = APIRouter(prefix="/lyrics-offsets", dependencies=[Depends(require_token)])

SongId = Annotated[str, StringConstraints(min_length=1, max_length=200)]
# Longer than any song; only keeps a hand-made request out.
Seconds = Annotated[float, Field(ge=-86_400, le=86_400, allow_inf_nan=False)]


class OffsetSheet(BaseModel):
    source: str = Field(min_length=1, max_length=50)
    # Empty for the file's own lyrics.
    id: str = Field(default="", max_length=500)


class OffsetsPatch(BaseModel):
    offsets: dict[SongId, Seconds] = Field(max_length=500)
    # The sheet each was made for, as far as the sender knows.
    sheets: dict[SongId, OffsetSheet | None] | None = Field(default=None, max_length=500)

    def made_for(self) -> dict[str, lyrics_sheets.SheetRef | None]:
        return {
            song: {"source": sheet.source, "id": sheet.id}
            for song, sheet in (self.sheets or {}).items()
            if sheet
        }


def answer(account: Account) -> dict:
    return {
        "offsets": lyrics_offsets.load(account),
        "sheets": lyrics_offsets.known_sheets(account),
    }


@router.get("")
def get_offsets(session: SessionState = Depends(require_authenticated_session)) -> dict:
    account = session_account(session)
    if account is None:
        return {"offsets": {}, "sheets": {}}
    linked = server_link.pull_lyrics_offsets(account)
    if linked:
        # A mirror, so the corrections are still there with the server away.
        lyrics_offsets.save(account, *linked)
    return answer(account)


@router.put("")
def put_offsets(
    patch: OffsetsPatch, session: SessionState = Depends(require_authenticated_session)
) -> dict:
    account = session_account(session)
    if account is not None and patch.offsets:
        taken = lyrics_offsets.save(account, patch.offsets, patch.made_for())
        server_link.note_lyrics_offsets(account, taken)
    return {"status": "ok"}
