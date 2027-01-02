"""core/lyrics_shared.py - what others on the same media server picked for a
song, for an account that has not chosen for itself.

The file is the same one for all of them, so a match one listener picked by
hand fits the others too, and so does the timing made for it. What most have
chosen counts, and among equals the newest. It is never filed under the
account it is offered to, or a guess would pass for its own choice, and who
it was stays unsaid. "No lyrics" is not passed on: somebody else may know a
match that fits.
"""

from collections.abc import Hashable
from typing import TypedDict

from core import lyrics_offsets, lyrics_sheets, play_history
from core.lyrics_offsets import same_sheet
from core.lyrics_sheets import Sheet, SheetRef
from core.play_history import Account


class SharedOffset(TypedDict):
    source: str
    id: str
    seconds: float


class Shared(TypedDict):
    sheet: SheetRef | None
    # At most one for each sheet.
    offsets: list[SharedOffset]


_OTHERS = (
    "JOIN accounts ON accounts.id = account_id"
    " WHERE server_type = ? AND server_url = ? AND username != ? AND song_id = ?"
)


def _favourite[T: Hashable](votes: list[tuple[T, int]]) -> T:
    """Of (choice, when it was made)."""
    tally: dict[T, tuple[int, int]] = {}
    for choice, at in votes:
        count, newest = tally.get(choice, (0, 0))
        tally[choice] = count + 1, max(newest, at)
    return max(tally, key=lambda choice: tally[choice])


def _from_others(account: Account, song_id: str) -> Shared:
    with play_history.transaction() as conn:
        sheets = conn.execute(
            f"SELECT account_id, source, remote_id, at FROM lyrics_sheets {_OTHERS} AND picked",
            (*account, song_id),
        ).fetchall()
        corrections = conn.execute(
            f"SELECT account_id, seconds, source, remote_id, at FROM lyrics_offsets {_OTHERS}",
            (*account, song_id),
        ).fetchall()
    picks = {row["account_id"]: (row["source"], row["remote_id"]) for row in sheets}
    votes = [
        ((row["source"], row["remote_id"]), row["at"])
        for row in sheets
        if lyrics_sheets.can_be_passed_on(row["source"])
    ]
    timings: dict[tuple[str, str], list[tuple[float, int]]] = {}
    for row in corrections:
        known = row["source"] is not None
        # One that does not say has been moving the match picked.
        made_for = (row["source"], row["remote_id"]) if known else picks.get(row["account_id"])
        if made_for:
            timings.setdefault(made_for, []).append((row["seconds"], row["at"]))
    settled = {sheet: _favourite(timing) for sheet, timing in timings.items()}
    best = _favourite(votes) if votes else None
    return {
        "sheet": {"source": best[0], "id": best[1]} if best else None,
        "offsets": [
            {"source": source, "id": id, "seconds": seconds}
            for (source, id), seconds in settled.items()
            if seconds
        ],
    }


def beside_own(account: Account, song_id: str, shared: Shared) -> Shared:
    """What is left of it next to the account's own choices. Having corrected
    the timing of a sheet is one too."""
    own = lyrics_sheets.sheet_of(account, song_id)
    sheet, offsets = shared["sheet"], shared["offsets"]
    if lyrics_sheets.pick_stands(own):
        sheet = None
    correction = lyrics_offsets.find(account, song_id)
    if correction:
        made_for = correction.sheet or own
        if correction.seconds and not (sheet and made_for and same_sheet(made_for, sheet)):
            sheet = None
        offsets = [
            offset
            for offset in offsets
            if not (same_sheet(made_for, offset) if made_for else correction.seconds)
        ]
    return {"sheet": sheet, "offsets": offsets}


def for_song(account: Account, song_id: str) -> Shared:
    return beside_own(account, song_id, _from_others(account, song_id))


def sheet_to_show(account: Account, song_id: str) -> Sheet | None:
    """The account's own, or what others picked, as one not picked: lyrics in
    the file come before it."""
    sheet = for_song(account, song_id)["sheet"]
    if sheet is None:
        return lyrics_sheets.sheet_of(account, song_id)
    return {"source": sheet["source"], "id": sheet["id"], "picked": False}


def offset_for(
    account: Account, song_id: str, shown: SheetRef | None, settled: SheetRef | None
) -> float:
    """lyrics_offsets.offset_for(), or else what others corrected `shown` by."""
    own = lyrics_offsets.offset_for(account, song_id, shown, settled)
    if own or shown is None:
        return own
    for offset in for_song(account, song_id)["offsets"]:
        if same_sheet(offset, shown):
            return offset["seconds"]
    return 0.0
