"""core/lyrics_offsets.py - the timing corrections a listener made per song.

Kept per song rather than as one list in the account settings: those are
written whole, so a device holding an older copy would take back a correction
made elsewhere in the meantime. A correction is an hour's handwork spread over
months, and this is what keeps it.

Each remembers the sheet it was made for and goes for no other; None is one
from before that was kept, or from a device that does not say.

Lives in the play-history database for the sake of its `accounts`.
"""

import sqlite3
import time
from typing import NamedTuple

from core import play_history
from core.lyrics_sheets import SheetRef
from core.play_history import Account

# Far beyond anybody's handwork; the bound is against a runaway script on a
# route a device key can reach.
MAX_PER_ACCOUNT = 20_000


# The lyrics in the song's own file.
FILE: SheetRef = {"source": "file", "id": ""}


class Correction(NamedTuple):
    seconds: float
    sheet: SheetRef | None = None


def _correction(row: sqlite3.Row) -> Correction:
    known = row["source"] is not None
    return Correction(
        row["seconds"], {"source": row["source"], "id": row["remote_id"]} if known else None
    )


def same_sheet(one: SheetRef, other: SheetRef) -> bool:
    return (one["source"], one["id"]) == (other["source"], other["id"])


def load(account: Account) -> dict[str, float]:
    return {song: found.seconds for song, found in corrections(account).items()}


def known_sheets(account: Account) -> dict[str, SheetRef]:
    return {song: found.sheet for song, found in corrections(account).items() if found.sheet}


def corrections(account: Account) -> dict[str, Correction]:
    """Every song this account ever corrected. Zero is a correction taken
    back, not an absence: a device still holding the old value needs to hear
    it."""
    with play_history.transaction() as conn:
        rows = conn.execute(
            "SELECT song_id, seconds, source, remote_id FROM lyrics_offsets"
            " JOIN accounts ON accounts.id = account_id"
            " WHERE server_type = ? AND server_url = ? AND username = ?",
            account,
        ).fetchall()
    return {row["song_id"]: _correction(row) for row in rows}


def find(account: Account, song_id: str) -> Correction | None:
    """The song's correction, None where none was ever made."""
    with play_history.transaction() as conn:
        row = conn.execute(
            "SELECT seconds, source, remote_id FROM lyrics_offsets"
            " JOIN accounts ON accounts.id = account_id"
            " WHERE server_type = ? AND server_url = ? AND username = ? AND song_id = ?",
            (*account, song_id),
        ).fetchone()
    return _correction(row) if row else None


def offset_for(
    account: Account, song_id: str, shown: SheetRef | None, settled: SheetRef | None
) -> float:
    """What to move the lines of `shown` by. `settled` is the sheet the
    account sees for the song: where another one is shown, a correction of
    unknown origin was not made for it."""
    found = find(account, song_id)
    if found is None:
        return 0.0
    made_for = found.sheet or settled
    if made_for and not (shown and same_sheet(made_for, shown)):
        return 0.0
    return found.seconds


def save(
    account: Account,
    offsets: dict[str, float],
    sheets: dict[str, SheetRef | None] | None = None,
) -> dict[str, float]:
    """Returns those taken. One made for another sheet than the one picked by
    hand is not."""
    taken: dict[str, float] = {}
    with play_history.transaction() as conn:
        account_id = play_history.account_row(conn, account)
        count = conn.execute(
            "SELECT COUNT(*) FROM lyrics_offsets WHERE account_id = ?", (account_id,)
        ).fetchone()[0]
        for song_id, seconds in offsets.items():
            sheet = (sheets or {}).get(song_id)
            if sheet and not _fits_pick(conn, account_id, song_id, sheet):
                continue
            row = conn.execute(
                "SELECT seconds, source, remote_id, at FROM lyrics_offsets"
                " WHERE account_id = ? AND song_id = ?",
                (account_id, song_id),
            ).fetchone()
            if row is None:
                if count >= MAX_PER_ACCOUNT:
                    continue
                count += 1
            elif sheet is None and row["seconds"] == seconds:
                # Our own, back from a side that does not keep the sheet.
                sheet = _correction(row).sheet
            # A copy of the same again is no newer choice.
            at = row["at"] if row and row["seconds"] == seconds else int(time.time())
            source, remote_id = (sheet["source"], sheet["id"]) if sheet else (None, None)
            conn.execute(
                "INSERT OR REPLACE INTO lyrics_offsets"
                " (account_id, song_id, seconds, source, remote_id, at)"
                " VALUES (?, ?, ?, ?, ?, ?)",
                (account_id, song_id, seconds, source, remote_id, at),
            )
            taken[song_id] = seconds
    return taken


def _fits_pick(conn: sqlite3.Connection, account_id: int, song_id: str, sheet: SheetRef) -> bool:
    pick = conn.execute(
        "SELECT source, remote_id FROM lyrics_sheets"
        " WHERE account_id = ? AND song_id = ? AND picked",
        (account_id, song_id),
    ).fetchone()
    return pick is None or same_sheet({"source": pick["source"], "id": pick["remote_id"]}, sheet)
