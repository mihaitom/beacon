"""routes/library_plays.py - plays other apps reported to Beacon's own library.

  POST /library-plays    from the library only (library/internal/playreport)

Beacon writes its own plays into the play history itself; an app like
Symfonium, or a Beacon signed in from outside (a desktop app, another
Beacon), reports only to the library, which hands its plays on here so the
Stats page counts them too. Filed under the account
of that name on the own library, which every session signs in to at the
same address. A play already there, from this or another path, is not
stored twice (play_history.receive_listens).

Not behind CONNECT_TOKEN: nginx adds that one to every request from
outside, and this route files plays under any account. start.sh hands the
library and connect a token of their own instead, BEACON_LIBRARY_TOKEN.
"""

import logging
import os
import secrets
from collections import defaultdict

from fastapi import APIRouter, Header, HTTPException
from pydantic import BaseModel, Field

from core import media_login, play_history
from core.play_history import Account
from routes.play_history import Listen

logger = logging.getLogger("connect.library_plays")

router = APIRouter()

# The library sends 200 at a time.
_MAX_PLAYS = 1000


class LibraryPlay(Listen):
    id: str = Field(min_length=1, max_length=100)
    username: str = Field(min_length=1, max_length=200)
    ts: int = Field(ge=0)


class LibraryPlays(BaseModel):
    plays: list[LibraryPlay] = Field(max_length=_MAX_PLAYS)


def _expected_token() -> str:
    if not media_login.own_library_url():
        return ""
    return os.getenv("BEACON_LIBRARY_TOKEN", "")


def check_library_token(x_library_token: str | None) -> None:
    """The library's own routes: not there without a library, refused
    without its token."""
    expected = _expected_token()
    if not expected:
        raise HTTPException(status_code=404, detail="Not Found")
    if not x_library_token or not secrets.compare_digest(x_library_token, expected):
        raise HTTPException(status_code=401, detail="Unauthorized")


@router.post("/library-plays")
def receive_library_plays(
    body: LibraryPlays, x_library_token: str | None = Header(default=None)
) -> dict:
    check_library_token(x_library_token)
    by_account: dict[Account, list[dict]] = defaultdict(list)
    for play in body.plays:
        account = Account("subsonic", media_login.own_library_url(), play.username)
        by_account[account].append(play.model_dump(exclude={"username"}))
    stored = 0
    for account, listens in by_account.items():
        stored += play_history.receive_listens(account, listens)
    if stored:
        logger.debug(f"[library-plays] {stored} plays from other apps added to the play history")
    return {"stored": stored}
