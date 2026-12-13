"""Tests for routes/library_plays.py - the plays other apps reported to Beacon's
own library, handed to the play history by the library itself."""

from unittest.mock import patch

import pytest

from core import play_history
from core.play_history import Account

LIBRARY = "http://127.0.0.1:7072"
TOKEN = "library-secret"
ANN = Account("subsonic", LIBRARY, "ann")
BOB = Account("subsonic", LIBRARY, "bob")


@pytest.fixture(autouse=True)
def _own_library(tmp_path, monkeypatch):
    monkeypatch.setenv("BEACON_OWN_LIBRARY", "1")
    monkeypatch.setenv("BEACON_LIBRARY_URL", LIBRARY)
    monkeypatch.setenv("BEACON_LIBRARY_TOKEN", TOKEN)
    play_history._last_recorded.clear()
    with patch.object(play_history, "_DIR", str(tmp_path)):
        yield


def play(play_id: str, username="ann", ts=1_790_000_000, song_id="s1", **over) -> dict:
    return {
        "id": play_id,
        "username": username,
        "ts": ts,
        "song_id": song_id,
        "title": f"Title {song_id}",
        "artist": "Alpha",
        "artist_id": "ar1",
        "album": "First",
        "album_id": "al1",
        "cover_art_id": "al-al1_1",
        "genre": "Rock",
        "duration": 181.5,
        **over,
    }


def send(client, plays, token=TOKEN):
    headers = {"X-Library-Token": token} if token is not None else {}
    return client.post("/library-plays", json={"plays": plays}, headers=headers)


def history(account: Account) -> list[dict]:
    return play_history.history_page(account, limit=100)["items"]


def test_plays_are_filed_under_each_account_on_the_library(client):
    r = send(client, [play("p1"), play("p2", username="bob", song_id="s2")])

    assert r.status_code == 200
    assert r.json() == {"stored": 2}
    [ann] = history(ANN)
    assert ann["id"] == "p1" and ann["ts"] == 1_790_000_000 and ann["source"] == "beacon"
    assert (ann["title"], ann["album_id"], ann["genre"], ann["duration"]) == (
        "Title s1",
        "al1",
        "Rock",
        181.5,
    )
    assert [entry["song_id"] for entry in history(BOB)] == ["s2"]


def test_a_play_sent_again_is_stored_once(client):
    send(client, [play("p1")])
    r = send(client, [play("p1")])

    assert r.json() == {"stored": 0}
    assert len(history(ANN)) == 1


def test_a_play_beacon_already_logged_is_not_counted_twice(client):
    """A paired desktop reports to the library and syncs its own log too."""
    play_history.record(ANN, {"song_id": "s1", "title": "Title s1"}, now=1_790_000_000)

    r = send(client, [play("p1", ts=1_790_000_010)])

    assert r.json() == {"stored": 0}
    assert len(history(ANN)) == 1


@pytest.mark.parametrize("token", [None, "", "wrong"])
def test_only_the_library_may_file_plays(client, token):
    r = send(client, [play("p1")], token=token)

    assert r.status_code == 401
    assert history(ANN) == []


def test_without_the_own_library_there_is_no_such_route(client, monkeypatch):
    monkeypatch.delenv("BEACON_OWN_LIBRARY")
    assert send(client, [play("p1")]).status_code == 404

    monkeypatch.setenv("BEACON_OWN_LIBRARY", "1")
    monkeypatch.delenv("BEACON_LIBRARY_TOKEN")
    assert send(client, [play("p1")]).status_code == 404
    assert history(ANN) == []


def test_the_connect_token_alone_is_not_enough(client):
    """nginx adds CONNECT_TOKEN to every request from outside."""
    from core.auth import TOKEN as CONNECT_TOKEN

    r = send(client, [play("p1")], token=CONNECT_TOKEN)

    assert r.status_code == 401
