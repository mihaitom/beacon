"""Tests for core/move_in.py and routes/own_library.py's /move-in: an
account's marks read from a server it linked, in the shape the library
takes, checked first and moved in on confirmation."""

import asyncio
import json
import time
from unittest.mock import MagicMock

import httpx
import pytest

from core import move_in
from media import linked_bridge
from routes import own_library as own_library_route

# The test_own_library fixtures: a session signed in to the library, and
# the library itself stood in for.
from tests.test_own_library import library_api, own_library  # noqa: F401

NOW = 1_700_000_000_000


@pytest.fixture(autouse=True)
def no_jobs_left():
    yield
    own_library_route._jobs.clear()
    own_library_route._read_for_move_in.clear()


def song(id, **extra):
    return {"id": id, "title": f"T{id}", "artist": "A", "album": "X", "duration": 100, **extra}


class FakeServer:
    """Answers search3 page by page and the rest from `answers`; a missing
    endpoint fails as a bridge without it does."""

    def __init__(self, songs=(), albums=(), artists=(), **answers):
        self.lists = {"song": list(songs), "album": list(albums), "artist": list(artists)}
        self.answers = answers
        self.asked: list[tuple[str, dict]] = []

    async def ask(self, linked, endpoint, params):
        params = dict(params)
        self.asked.append((endpoint, params))
        if endpoint == "search3":
            for kind, items in self.lists.items():
                if params[f"{kind}Count"] != "0":
                    offset = int(params[f"{kind}Offset"])
                    count = int(params[f"{kind}Count"])
                    return {"searchResult3": {kind: items[offset : offset + count]}}
        if endpoint == "getPlaylist":
            return self.answers["playlist:" + params["id"]]
        if endpoint not in self.answers:
            raise RuntimeError(f"{endpoint} is not there")
        return self.answers[endpoint]


@pytest.fixture
def server(monkeypatch):
    def use(**kwargs):
        fake = FakeServer(**kwargs)
        monkeypatch.setattr(linked_bridge, "ask", fake.ask)
        return fake

    return use


def test_dates_as_navidrome_and_jellyfin_send_them():
    assert move_in.millis("2023-11-14T22:13:20Z") == NOW
    assert move_in.millis("2023-11-14T22:13:20.0000000Z") == NOW
    assert move_in.millis("2023-11-14T22:13:20.123+00:00") == NOW + 123
    assert move_in.millis("") == move_in.millis(None) == move_in.millis("soon") == 0


async def test_only_songs_with_marks_or_named_somewhere_are_sent(server, monkeypatch):
    monkeypatch.setattr(move_in, "PAGE", 2)
    fake = server(
        songs=[
            song("plain"),
            song("fav", starred="2023-11-14T22:13:20Z"),
            # A bridge only says that it is a favourite.
            song("jf", starred="true"),
            song("played", playCount=4, played="2023-11-14T22:13:20Z"),
            song("rated", userRating=3, isrc="GB1", musicBrainzId="rec", path="/m/a.flac"),
        ],
        albums=[
            {"id": "al1", "name": "X", "artist": "A", "userRating": 5},
            {"id": "al2", "name": "Y"},
        ],
        artists=[
            {"id": "ar1", "name": "A", "starred": "2023-11-14T22:13:20Z"},
            {"id": "ar2", "name": "B"},
        ],
        getPlaylists={
            "playlists": {
                "playlist": [
                    {"id": "p1", "name": "Mine", "owner": "Thomas", "public": True, "comment": "c"},
                    {"id": "p2", "name": "Theirs", "owner": "other"},
                ]
            }
        },
        **{"playlist:p1": {"playlist": {"entry": [song("inlist"), song("fav")]}}},
        getPlayQueue={
            "playQueue": {"entry": [song("queued")], "current": "queued", "position": 99}
        },
        getInternetRadioStations={
            "internetRadioStations": {
                "internetRadioStation": [
                    {"name": "R", "streamUrl": "http://r", "homePageUrl": "http://h"}
                ]
            }
        },
    )

    got = await move_in.read(object(), "thomas", now=NOW)

    by_ref = {s["ref"]: s for s in got["songs"]}
    assert set(by_ref) == {"fav", "jf", "played", "rated", "inlist", "queued"}
    assert by_ref["fav"]["starredAt"] == NOW and by_ref["jf"]["starredAt"] == NOW
    assert by_ref["played"]["playCount"] == 4 and by_ref["played"]["playedAt"] == NOW
    rated = by_ref["rated"]
    assert (rated["rating"], rated["isrc"], rated["musicBrainzId"], rated["path"]) == (
        3,
        ["GB1"],
        "rec",
        "/m/a.flac",
    )
    assert [a["ref"] for a in got["albums"]] == ["al1"]
    assert [a["ref"] for a in got["artists"]] == ["ar1"]
    [playlist] = got["playlists"]
    assert (playlist["name"], playlist["public"], playlist["comment"], playlist["songs"]) == (
        "Mine",
        True,
        "c",
        ["inlist", "fav"],
    )
    assert playlist["rules"] is None
    assert got["queue"] == {"songs": ["queued"], "current": "queued", "position": 99}
    assert got["bookmarks"] == []  # not answered: left out
    assert got["radioStations"] == [
        {"name": "R", "streamUrl": "http://r", "homepageUrl": "http://h"}
    ]
    # Paged until a short page, every kind on its own.
    song_pages = [
        p["songOffset"] for e, p in fake.asked if e == "search3" and p["songCount"] != "0"
    ]
    assert song_pages == ["0", "2", "4"]


async def test_a_navidromes_smart_playlists_come_with_their_rules(server):
    server(
        getPlaylists={
            "playlists": {"playlist": [{"id": "smart", "name": "S"}, {"id": "plain", "name": "P"}]}
        },
        **{"playlist:smart": {"playlist": {}}, "playlist:plain": {"playlist": {}}},
    )
    linked = MagicMock(server_software="navidrome", username="thomas")
    linked.navidrome_login.return_value = "jwt"
    answers = {
        "playlist/smart": httpx.Response(200, json={"rules": {"all": [{"is": {"loved": True}}]}}),
        "playlist/plain": httpx.Response(200, json={"rules": None}),
    }
    linked.navidrome_request.side_effect = lambda method, path, token: answers[path]

    got = await move_in.read(linked, "thomas", password="pw", now=NOW)

    assert {p["ref"]: p["rules"] for p in got["playlists"]} == {
        "smart": {"all": [{"is": {"loved": True}}]},
        "plain": None,
    }
    linked.navidrome_login.assert_called_once_with("thomas", "pw")

    linked.navidrome_login.return_value = None
    with pytest.raises(move_in.WrongPassword):
        await move_in.read(linked, "thomas", password="wrong", now=NOW)
    # No password, no rules, and Navidrome is not asked.
    linked.navidrome_login.reset_mock()
    await move_in.read(linked, "thomas", now=NOW)
    linked.navidrome_login.assert_not_called()


@pytest.fixture
def linked(own_library):  # noqa: F811
    own_library.media.linked = {"old": MagicMock(username="thomas", server_software="navidrome")}
    return own_library


def finished(client, start=None) -> dict:
    """The job's state once it has stopped running."""
    if start is not None:
        assert start.status_code == 200, start.text
    for _ in range(200):
        state = client.get("/own-library/move-in/state").json()
        if state["state"] not in ("reading", "matching", "moving"):
            return state
        time.sleep(0.01)
    raise AssertionError("still running")


def test_a_check_reads_the_server_and_asks_the_library(client, linked, library_api, server):  # noqa: F811
    calls, answers = library_api
    assert client.get("/own-library/move-in/state").json()["state"] == "idle"
    fake = server(songs=[song("fav", starred="2023-11-14T22:13:20Z")])
    answers.append(httpx.Response(200, json={"songs": {"sent": 1, "matched": 1}, "doneAt": 0}))

    state = finished(client, client.post("/own-library/move-in/check", json={"server": "old"}))

    assert state["state"] == "checked" and state["report"]["songs"]["matched"] == 1
    [call] = calls
    assert call["url"].endswith("/library/v1/account/move-in/check")
    assert [s["ref"] for s in json.loads(call["content"])["songs"]] == ["fav"]
    searched = len(fake.asked)

    # Confirmed, the same read goes to the library, the server not asked again.
    answers.append(httpx.Response(200, json={"doneAt": 5, "songIds": {"fav": "s1"}}))
    state = finished(client, client.post("/own-library/move-in", json={"server": "old"}))
    assert state == {"state": "done", "server": "old", "report": {"doneAt": 5}, "error": ""}
    assert calls[1]["url"].endswith("/library/v1/account/move-in")
    assert calls[1]["content"] == calls[0]["content"]
    assert len(fake.asked) == searched

    # Once done, a second confirmation reads afresh.
    answers.append(httpx.Response(200, json={"doneAt": 6}))
    finished(client, client.post("/own-library/move-in", json={"server": "old"}))
    assert len(fake.asked) > searched


def test_another_server_is_read_afresh(client, linked, library_api, server):  # noqa: F811
    _, answers = library_api
    linked.media.linked["other"] = MagicMock(username="thomas")
    fake = server()
    answers.extend([httpx.Response(200, json={}), httpx.Response(200, json={})])
    finished(client, client.post("/own-library/move-in/check", json={"server": "old"}))
    asked = len(fake.asked)
    finished(client, client.post("/own-library/move-in", json={"server": "other"}))
    assert len(fake.asked) > asked


def test_one_job_at_a_time(client, linked, library_api, server, monkeypatch):  # noqa: F811
    server()
    gate = asyncio.Event()

    async def slow(*_args, **_kwargs):
        await gate.wait()
        return {}

    monkeypatch.setattr(move_in, "read", slow)
    assert client.post("/own-library/move-in/check", json={"server": "old"}).status_code == 200
    r = client.post("/own-library/move-in", json={"server": "old"})
    assert (r.status_code, r.json()["detail"]) == (409, own_library_route.MOVE_IN_RUNNING)
    assert client.get("/own-library/move-in/state").json()["state"] == "reading"
    client.portal.call(gate.set)
    assert finished(client)["state"] == "checked"


def test_what_goes_wrong_is_said(client, linked, library_api, server, monkeypatch):  # noqa: F811
    _, answers = library_api

    def failed(body) -> str:
        state = finished(client, client.post("/own-library/move-in/check", json=body))
        assert state["state"] == "failed"
        return state["error"]

    assert failed({"server": "unknown"}) == own_library_route.MOVE_IN_NOT_LINKED

    async def broken(*_args, **_kwargs):
        raise RuntimeError("down")

    monkeypatch.setattr(linked_bridge, "ask", broken)
    assert failed({"server": "old"}) == own_library_route.MOVE_IN_UNREADABLE

    async def wrong(*_args, **_kwargs):
        raise move_in.WrongPassword()

    read = move_in.read
    monkeypatch.setattr(move_in, "read", wrong)
    assert failed({"server": "old", "password": "x"}) == "navidrome_password_rejected"

    monkeypatch.setattr(move_in, "read", read)
    server()
    answers.append(httpx.Response(400, json={"error": "bad_request"}))
    assert failed({"server": "old"}) == "bad_request"

    answers.append(httpx.Response(500, json={}))
    assert failed({"server": "old"}) == "http_500"


def test_only_a_session_of_the_library_moves_in(client, default_session):
    default_session.media = MagicMock()
    r = client.post("/own-library/move-in/check", json={"server": "old"})
    assert (r.status_code, r.json()["detail"]) == (404, own_library_route.NOT_OWN_LIBRARY)
