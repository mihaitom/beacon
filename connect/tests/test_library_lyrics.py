"""Tests for routes/library_lyrics.py - what other apps on the own library get
beyond the lyrics in a file."""

import asyncio
from unittest.mock import AsyncMock, patch

import httpx
import pytest

from core import account_settings, lyrics_offsets, lyrics_sheets, play_history
from core.play_history import Account
from lyrics import LyricSource
from lyrics.lookup import GET_FETCHERS, SEARCH_FETCHERS, by_remote_id, reset_cache
from routes import library_lyrics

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


def ask(client, token=TOKEN, status=200, **over) -> dict:
    song = {"username": "ann", "song_id": "s1", "title": "Song", "artist": "Artist"}
    answer = client.post(
        "/library-lyrics",
        json={**song, "duration": 200, **over},
        headers={"X-Library-Token": token},
    )
    assert answer.status_code == (status if token == TOKEN else 401)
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
        "hidden": False,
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


@pytest.mark.parametrize(
    "fetch",
    [
        None,
        AsyncMock(side_effect=httpx.ConnectError("down")),
        AsyncMock(return_value=None),
    ],
    ids=["switched off", "down", "gone"],
)
def test_the_files_own_are_not_moved_for_a_match_that_cannot_be_had(client, services, fetch):
    pick()
    if fetch is None:
        account_settings.save(*ANN, {"lyricsProviders": ["lrclib.net"]})
    with patch.dict(GET_FETCHERS, {LyricSource.NETEASE: fetch}):
        answer = ask(client, in_file=True)
    assert (answer["lines"], answer["offset"]) == ([], 0.0)


@pytest.mark.parametrize(
    ("made_for", "offset"),
    [(lyrics_offsets.FILE, 0.4), ({"source": "NetEase", "id": "9"}, 0.0)],
)
def test_the_files_own_are_moved_by_a_correction_made_for_them(client, services, made_for, offset):
    lyrics_offsets.save(ANN, {"s1": 0.4}, {"s1": made_for})
    assert ask(client, in_file=True)["offset"] == offset


def test_services_that_cannot_be_reached_are_no_answer(client, services):
    for search in services.values():
        search.side_effect = httpx.ConnectError("down")
    ask(client, status=503)
    assert ask(client, in_file=True)["lines"] == []


def test_a_picked_match_that_cannot_be_reached_is_no_answer_either(client, services):
    pick()
    services[LyricSource.LRCLIB].return_value = None
    down = AsyncMock(side_effect=httpx.ConnectError("down"))
    with patch.dict(GET_FETCHERS, {LyricSource.NETEASE: down}):
        ask(client, status=503)


async def test_a_known_song_does_not_wait_for_the_others(services):
    pick()
    answered = asyncio.Event()
    most = running = 0

    async def slow(_params):
        nonlocal most, running
        running += 1
        most = max(most, running)
        await answered.wait()
        running -= 1

    def request(song_id: str):
        song = library_lyrics.LibrarySong(
            username="ann", song_id=song_id, title=song_id, artist="Artist"
        )
        return library_lyrics.library_lyrics(song, TOKEN)

    services[LyricSource.LRCLIB].side_effect = slow
    with patch.object(library_lyrics, "_lookups", asyncio.Semaphore(2)):
        await by_remote_id("NetEase", "9")
        queue = [asyncio.create_task(request(f"q{i}")) for i in range(5)]
        known = await asyncio.wait_for(request("s1"), timeout=5)
        # The known song may be through before the others have got that far.
        async with asyncio.timeout(5):
            while running < 2:
                await asyncio.sleep(0.01)
        answered.set()
        await asyncio.gather(*queue)
    assert texts(known) == ["picked words"]
    assert most == 2


@pytest.mark.parametrize("missing", ["title", "artist"])
def test_a_song_without_a_name_is_not_looked_for(client, services, missing):
    assert ask(client, **{missing: ""})["lines"] == []
    services[LyricSource.LRCLIB].assert_not_awaited()


def test_only_the_library_may_ask(client, services):
    assert "lines" not in ask(client, token="wrong")


@pytest.mark.parametrize("in_file", [True, False])
def test_lyrics_turned_off_hide_even_the_files_own(client, services, in_file):
    none = {**lyrics_sheets.NONE, "picked": True}
    lyrics_sheets.save(ANN, {"s1": none})
    answer = ask(client, in_file=in_file)
    assert (answer["hidden"], answer["lines"]) == (True, [])
    services[LyricSource.LRCLIB].assert_not_awaited()

    back = {**none, "picked": False, "instead_of": lyrics_sheets.NONE}
    lyrics_sheets.save(ANN, {"s1": back})
    answer = ask(client, in_file=in_file)
    assert answer["hidden"] is False
    assert texts(answer) == ([] if in_file else ["found"])


def test_what_another_listener_picked_gives_way_to_the_file(client, services):
    bob = ANN._replace(username="bob")
    lyrics_sheets.save(bob, {"s1": {"source": "NetEase", "id": "9", "picked": True}})
    lyrics_offsets.save(bob, {"s1": 0.4})
    answer = ask(client)
    assert (texts(answer), answer["offset"]) == (["picked words"], 0.4)
    answer = ask(client, in_file=True)
    assert (answer["lines"], answer["offset"]) == ([], 0.0)
    lyrics_offsets.save(bob, {"s1": 0.9}, {"s1": lyrics_offsets.FILE})
    # A match picked takes no timing made for other lyrics.
    assert ask(client, in_file=True)["offset"] == 0.0
    lyrics_offsets.save(ANN._replace(username="cat"), {"s1": 0.9}, {"s1": lyrics_offsets.FILE})
    assert ask(client, in_file=True)["offset"] == 0.9
