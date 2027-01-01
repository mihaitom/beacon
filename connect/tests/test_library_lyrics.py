"""Tests for routes/library_lyrics.py - what other apps on the own library get
beyond the lyrics in a file."""

from unittest.mock import AsyncMock, patch

import pytest

from core import account_settings, lyrics_offsets, lyrics_sheets, play_history
from core.play_history import Account
from lyrics import LyricSource
from lyrics.lookup import GET_FETCHERS, SEARCH_FETCHERS, reset_cache

LIBRARY = "http://127.0.0.1:7072"
TOKEN = "library-secret"
ANN = Account("subsonic", LIBRARY, "ann")
FOUND = "[00:01.00]found"
PICKED = "[00:02.00]<00:02.00>picked <00:02.50>words <00:03.00>"


@pytest.fixture(autouse=True)
def _own_library(tmp_path, monkeypatch):
    monkeypatch.setenv("BEACON_OWN_LIBRARY", "1")
    monkeypatch.setenv("BEACON_LIBRARY_URL", LIBRARY)
    monkeypatch.setenv("BEACON_LIBRARY_TOKEN", TOKEN)
    reset_cache()
    with patch.object(play_history, "_DIR", str(tmp_path)):
        yield
    reset_cache()


@pytest.fixture
def services():
    """The search of every lyrics service: lrclib.net has the song."""
    hit = {"artist": "Artist", "id": "1", "isSync": True, "name": "Song", "_lyrics": FOUND}
    search = {source: AsyncMock(return_value=None) for source in SEARCH_FETCHERS}
    search[LyricSource.LRCLIB].return_value = [
        {**hit, "source": "lrclib.net", "duration": 200, "score": 0}
    ]
    fetch = {source: AsyncMock(return_value=PICKED) for source in GET_FETCHERS}
    with patch.dict(SEARCH_FETCHERS, search), patch.dict(GET_FETCHERS, fetch):
        yield search


def ask(client, token=TOKEN, **over) -> dict:
    song = {"username": "ann", "song_id": "s1", "title": "Song", "artist": "Artist"}
    answer = client.post(
        "/library-lyrics",
        json={**song, "duration": 200, **over},
        headers={"X-Library-Token": token},
    )
    assert answer.status_code == (200 if token == TOKEN else 401)
    return answer.json()


def pick(picked=True) -> None:
    lyrics_sheets.save(ANN, {"s1": {"source": "NetEase", "id": "9", "picked": picked}})
    lyrics_offsets.save(ANN, {"s1": 0.4})


def texts(answer: dict) -> list[str]:
    return [line["text"] for line in answer["lines"]]


def test_a_song_without_any_gets_what_the_services_have(client, services):
    assert ask(client) == {
        "synced": True,
        "lines": [{"time": 1.0, "text": "found"}],
        "offset": 0.0,
    }


def test_the_sheet_is_the_one_beacon_finds(client, services):
    """Which looks for one with word times, and may so end at another."""
    timed = "\n".join(
        f"[00:0{i}.20]<00:0{i}.20>line <00:0{i}.50>{i} <00:0{i}.90>" for i in range(1, 5)
    )
    plain = "\n".join(f"[00:0{i}.00]line {i}" for i in range(1, 5))
    hit = services[LyricSource.LRCLIB].return_value[0]
    hit["_lyrics"] = plain
    services[LyricSource.LRCRED].return_value = [{**hit, "source": "lrc.red", "_lyrics": timed}]

    lines = ask(client)["lines"]

    assert lines[0] == {"time": 1.2, "text": "line 1"}


def test_the_sheet_of_the_account_comes_with_its_correction(client, services):
    pick(picked=False)
    answer = ask(client)
    assert (answer["lines"], answer["offset"]) == ([{"time": 2.0, "text": "picked words"}], 0.4)
    assert texts(ask(client, username="bob")) == ["found"]


def test_the_files_own_give_way_only_to_a_match_picked_by_hand(client, services):
    assert ask(client, in_file=True)["lines"] == []
    pick(picked=False)
    answer = ask(client, in_file=True)
    assert (answer["lines"], answer["offset"]) == ([], 0.4)
    pick()
    assert texts(ask(client, in_file=True)) == ["picked words"]
    services[LyricSource.LRCLIB].assert_not_awaited()


def test_services_switched_off_are_not_asked(client, services):
    pick()
    account_settings.save(*ANN, {"lyricsProviders": []})
    assert ask(client)["lines"] == []
    for search in services.values():
        search.assert_not_awaited()


def test_a_correction_is_not_put_on_another_sheet(client, services):
    pick()
    account_settings.save(*ANN, {"lyricsProviders": ["lrclib.net"]})
    answer = ask(client)
    assert (texts(answer), answer["offset"]) == (["found"], 0.0)


@pytest.mark.parametrize("missing", ["title", "artist"])
def test_a_song_without_a_name_is_not_looked_for(client, services, missing):
    assert ask(client, **{missing: ""})["lines"] == []
    services[LyricSource.LRCLIB].assert_not_awaited()


def test_only_the_library_may_ask(client, services):
    assert "lines" not in ask(client, token="wrong")
