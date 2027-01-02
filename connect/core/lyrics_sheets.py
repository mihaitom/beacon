"""core/lyrics_sheets.py - which lyrics sheet an account sees for a song.

Every device looks lyrics up by itself and keeps what it found, and two
lookups can end at different sheets, timed for different versions of the
song: the same song was then in time on one device and seconds off on the
other. The timing corrections (core/lyrics_offsets.py) are per song as well
and only fit the sheet they were made for.

The first sheet found stands, and one picked by hand replaces any other. One
found by itself only replaces the very sheet it names in `instead_of`: how a
sheet with word times comes in for the one a song had.
Only the source and its id are kept, not the words.

A listener can also pick that a song shows none (NONE). Taking that back is
NONE again, not picked and with `instead_of` naming it: it stays as a row, so
that other devices hear of it, and gives way to whatever is found.

Lives in the play-history database for the sake of its `accounts`.
"""

import sqlite3
import time
from typing import NotRequired, TypedDict

from core import play_history
from core.play_history import Account
from lyrics import ACTIVE_SOURCES, NO_LYRICS

# One row per song ever shown with lyrics; as in core/lyrics_offsets.py, the
# bound is against a runaway script.
MAX_PER_ACCOUNT = 100_000

_ACCOUNT = "server_type = ? AND server_url = ? AND username = ?"


class SheetRef(TypedDict):
    source: str
    id: str


class Sheet(TypedDict):
    source: str
    id: str
    picked: bool
    # Only on the way in, never kept.
    instead_of: NotRequired[SheetRef]
    # A pick from before the pairing: no newer word than a pick made here.
    unless_picked: NotRequired[bool]


NONE: SheetRef = {"source": NO_LYRICS, "id": NO_LYRICS}


def _sheet(row: sqlite3.Row) -> Sheet:
    return {"source": row["source"], "id": row["remote_id"], "picked": bool(row["picked"])}


def load(account: Account) -> dict[str, Sheet]:
    with play_history.transaction() as conn:
        rows = conn.execute(
            "SELECT song_id, source, remote_id, picked FROM lyrics_sheets"
            f" JOIN accounts ON accounts.id = account_id WHERE {_ACCOUNT}",
            account,
        ).fetchall()
    return {row["song_id"]: _sheet(row) for row in rows}


def sheet_of(account: Account, song_id: str) -> Sheet | None:
    with play_history.transaction() as conn:
        row = conn.execute(
            "SELECT source, remote_id, picked FROM lyrics_sheets"
            f" JOIN accounts ON accounts.id = account_id WHERE {_ACCOUNT} AND song_id = ?",
            (*account, song_id),
        ).fetchone()
    return _sheet(row) if row else None


def pick_stands(sheet: Sheet | None) -> bool:
    return bool(sheet and sheet["picked"]) and _can_be_had(sheet)


def shows_none(sheet: Sheet | None) -> bool:
    return bool(sheet and sheet["picked"]) and sheet["source"] == NO_LYRICS


def takes_back_none(sheet: Sheet | None) -> bool:
    return bool(sheet and not sheet["picked"]) and sheet.get("instead_of") == NONE


def can_be_passed_on(source: str) -> bool:
    """Whether a pick from there is any use to others (core/lyrics_shared.py)."""
    return source in {active.value for active in ACTIVE_SOURCES}


def _can_be_had(sheet: Sheet) -> bool:
    if sheet["source"] == NO_LYRICS:
        return sheet["picked"]
    return can_be_passed_on(sheet["source"])


def _stands(current: Sheet, new: Sheet) -> bool:
    if new["picked"]:
        return bool(new.get("unless_picked")) and pick_stands(current)
    if shows_none(current) and takes_back_none(new):
        return False
    if not current["picked"] and new.get("instead_of") == {
        "source": current["source"],
        "id": current["id"],
    }:
        return False
    # A source Beacon no longer asks cannot give its sheet to anybody.
    return _can_be_had(current)


def save(account: Account, sheets: dict[str, Sheet], replace: bool = False) -> None:
    """`replace` for a copy of what the paired server has, whose word it is."""
    with play_history.transaction() as conn:
        account_id = play_history.account_row(conn, account)
        count = conn.execute(
            "SELECT COUNT(*) FROM lyrics_sheets WHERE account_id = ?", (account_id,)
        ).fetchone()[0]
        for song_id, sheet in sheets.items():
            row = conn.execute(
                "SELECT source, remote_id, picked, at FROM lyrics_sheets"
                " WHERE account_id = ? AND song_id = ?",
                (account_id, song_id),
            ).fetchone()
            if row is None:
                if count >= MAX_PER_ACCOUNT:
                    continue
                count += 1
            elif not replace and _stands(_sheet(row), sheet):
                continue
            kept: Sheet = {
                "source": sheet["source"],
                "id": sheet["id"],
                "picked": sheet["picked"],
            }
            # A copy of the same again is no newer choice.
            at = row["at"] if row and _sheet(row) == kept else int(time.time())
            conn.execute(
                "INSERT OR REPLACE INTO lyrics_sheets"
                " (account_id, song_id, source, remote_id, picked, at)"
                " VALUES (?, ?, ?, ?, ?, ?)",
                (account_id, song_id, sheet["source"], sheet["id"], sheet["picked"], at),
            )
