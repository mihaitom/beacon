"""Tests for core/lyrics_shared.py - what others on the same media server
picked, for an account that has not chosen for itself."""

from unittest.mock import patch

import pytest

from core import lyrics_offsets, lyrics_shared, lyrics_sheets, play_history
from core.play_history import Account

URL = "https://music.example"
ANN, BOB, CAT, DAN = (Account("subsonic", URL, name) for name in ("ann", "bob", "cat", "dan"))
X = {"source": "NetEase", "id": "1"}
Y = {"source": "lrclib.net", "id": "2"}
FILE = lyrics_offsets.FILE
NOTHING = {"sheet": None, "offsets": []}


@pytest.fixture(autouse=True)
def _isolated(tmp_path):
    with patch.object(play_history, "_DIR", str(tmp_path)):
        yield


def pick(account, sheet, at=0, picked=True):
    with patch.object(lyrics_sheets.time, "time", return_value=at):
        lyrics_sheets.save(account, {"s1": {**sheet, "picked": picked}})


def correct(account, seconds, sheet=None, at=0):
    with patch.object(lyrics_offsets.time, "time", return_value=at):
        lyrics_offsets.save(account, {"s1": seconds}, {"s1": sheet} if sheet else None)


def shared(account=ANN):
    return lyrics_shared.for_song(account, "s1")


def test_a_pick_comes_with_its_timing_and_is_not_filed_as_ones_own():
    pick(BOB, X)
    correct(BOB, 0.5, X)
    assert shared() == {"sheet": X, "offsets": [{**X, "seconds": 0.5}]}
    assert lyrics_shared.sheet_to_show(ANN, "s1") == {**X, "picked": False}
    assert lyrics_shared.offset_for(ANN, "s1", X, None) == 0.5
    assert lyrics_shared.offset_for(ANN, "s1", Y, None) == 0.0
    assert lyrics_sheets.sheet_of(ANN, "s1") is None
    assert shared(BOB) == NOTHING


def test_only_from_the_same_media_server_and_only_what_was_picked():
    pick(BOB._replace(server_url="https://other.example"), X)
    pick(CAT._replace(server_type="jellyfin"), X)
    pick(DAN, X, picked=False)
    assert shared() == NOTHING


@pytest.mark.parametrize("source", ["none", "SimpMusic"])
def test_no_lyrics_and_what_nobody_can_fetch_are_not_passed_on(source):
    pick(BOB, {"source": source, "id": "none"})
    assert shared() == NOTHING


def test_most_count_and_among_equals_the_newest():
    pick(BOB, X, at=10)
    pick(CAT, Y, at=20)
    assert shared()["sheet"] == Y
    # Saved again as it was, by a paired desktop say: no newer choice.
    pick(BOB, X, at=30)
    assert shared()["sheet"] == Y
    pick(DAN, X, at=5)
    assert shared()["sheet"] == X


def test_of_several_timings_the_usual_one_and_zero_is_one():
    correct(BOB, 0.5, FILE, at=10)
    correct(CAT, 0.7, FILE, at=20)
    assert shared()["offsets"] == [{**FILE, "seconds": 0.7}]
    correct(BOB, 0.5, FILE, at=30)
    assert shared()["offsets"] == [{**FILE, "seconds": 0.7}]
    correct(DAN, 0.0, FILE, at=40)
    assert shared()["offsets"] == []


def test_a_timing_that_does_not_say_is_for_the_match_picked():
    correct(BOB, 0.5)
    assert shared()["offsets"] == []
    pick(BOB, X)
    assert shared()["offsets"] == [{**X, "seconds": 0.5}]


def test_ones_own_pick_stays_but_takes_the_timing_made_for_it():
    pick(ANN, Y)
    pick(BOB, X)
    correct(CAT, 0.3, Y)
    assert shared() == {"sheet": None, "offsets": [{**Y, "seconds": 0.3}]}
    assert lyrics_shared.sheet_to_show(ANN, "s1") == {**Y, "picked": True}


def test_no_lyrics_is_a_choice_until_taken_back():
    pick(BOB, X)
    pick(ANN, lyrics_sheets.NONE)
    assert shared()["sheet"] is None
    back = {**lyrics_sheets.NONE, "picked": False, "instead_of": lyrics_sheets.NONE}
    lyrics_sheets.save(ANN, {"s1": back})
    assert shared()["sheet"] == X


def test_who_corrected_other_lyrics_keeps_those():
    pick(BOB, X)
    correct(BOB, 0.5, X)
    correct(ANN, 0.2, Y)
    assert shared() == {"sheet": None, "offsets": [{**X, "seconds": 0.5}]}
    # Put back: nothing is held on to any more.
    correct(ANN, 0.0, Y)
    assert shared()["sheet"] == X


@pytest.mark.parametrize("seconds", [0.2, 0.0])
def test_ones_own_timing_beats_theirs_even_at_zero(seconds):
    pick(BOB, X)
    correct(BOB, 0.5, X)
    correct(ANN, seconds, X)
    assert shared() == {"sheet": X, "offsets": []}
    assert lyrics_shared.offset_for(ANN, "s1", X, None) == seconds


def test_a_timing_of_ones_own_that_does_not_say_keeps_theirs_out():
    pick(BOB, X)
    correct(BOB, 0.5, X)
    correct(ANN, 0.2)
    assert shared() == NOTHING


def test_choices_from_before_their_time_was_kept_still_count(tmp_path):
    pick(BOB, X, at=10)
    correct(BOB, 0.5, X, at=10)
    before = play_history._MIGRATIONS.index(play_history._add_lyrics_times)
    with play_history.transaction() as conn:
        for table in ("lyrics_sheets", "lyrics_offsets"):
            conn.execute(f"ALTER TABLE {table} DROP COLUMN at")
        conn.execute(f"PRAGMA user_version = {before}")
    assert shared() == {"sheet": X, "offsets": [{**X, "seconds": 0.5}]}
    pick(CAT, Y, at=20)
    assert shared()["sheet"] == Y
