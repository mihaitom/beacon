"""Tests for core/move_in.py and routes/own_library.py's /move-in: an
account's marks read from a server it linked, in the shape the library
takes, checked first and moved in on confirmation."""

import asyncio
import json
import time
from types import SimpleNamespace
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


def song(id, **extra):
    return {"id": id, "title": f"T{id}", "artist": "A", "album": "X", "duration": 100, **extra}


class FakeServer:
    """Answers search3 page by page and the rest from `answers`; a missing
    endpoint fails as a bridge without it does."""

    def __init__(self, songs=(), albums=(), artists=(), cap=None, no_offset=False, **answers):
        self.lists = {"song": list(songs), "album": list(albums), "artist": list(artists)}
        # A server answering at most `cap` a page; one ignoring the offset.
        self.cap, self.no_offset = cap, no_offset
        self.answers = answers
        self.asked: list[tuple[str, dict]] = []

    async def ask(self, linked, endpoint, params):
        params = dict(params)
        self.asked.append((endpoint, params))
        if endpoint == "search3":
            for kind, items in self.lists.items():
                if params[f"{kind}Count"] != "0":
                    offset = 0 if self.no_offset else int(params[f"{kind}Offset"])
                    count = min(int(params[f"{kind}Count"]), self.cap or 10**9)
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
                    # Jellyfin's bridge: no owner, but not the account's to change.
                    {"id": "p3", "name": "Shared", "owned": False, "readonly": True},
                    # Cannot be read: left out, the rest still moves.
                    {"id": "p4", "name": "Broken", "owner": "thomas"},
                ]
            }
        },
        **{
            "playlist:p1": {"playlist": {"entry": [song("inlist"), song("fav")]}},
            "playlist:p2": {"playlist": {"entry": [song("theirs")]}},
            "playlist:p3": {"playlist": {"entry": [song("shared")]}},
        },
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
    # Paged until an empty page, every kind on its own.
    song_pages = [
        p["songOffset"] for e, p in fake.asked if e == "search3" and p["songCount"] != "0"
    ]
    assert song_pages == ["0", "2", "4", "5"]


async def test_every_page_is_read_from_a_server_that_answers_fewer(server):
    songs = [song(str(i), starred="true") for i in range(7)]
    server(songs=songs, cap=3)
    got = await move_in.read(object(), "thomas", now=NOW)
    assert len(got["songs"]) == 7

    # One ignoring the offset sends the same page again: read once.
    server(songs=songs, no_offset=True)
    got = await move_in.read(object(), "thomas", now=NOW)
    assert len(got["songs"]) == 7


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


async def test_another_beacons_smart_playlists_come_with_their_rules(server):
    server(
        getPlaylists={
            "playlists": {"playlist": [{"id": "smart", "name": "S"}, {"id": "plain", "name": "P"}]}
        },
        **{"playlist:smart": {"playlist": {}}, "playlist:plain": {"playlist": {}}},
    )
    linked = MagicMock(server_software="beacon", username="thomas")
    answers = {
        "playlists/smart": httpx.Response(200, json={"rules": {"all": [{"is": {"loved": True}}]}}),
        "playlists/plain": httpx.Response(200, json={"rules": None}),
    }
    linked.own_library_request.side_effect = lambda method, path: answers[path]

    # Without a password: the link's own sign-in reads them.
    got = await move_in.read(linked, "thomas", now=NOW)

    assert {p["ref"]: p["rules"] for p in got["playlists"]} == {
        "smart": {"all": [{"is": {"loved": True}}]},
        "plain": None,
    }
    linked.navidrome_login.assert_not_called()

    # An id that reaches for another path stays in its segment.
    asked = []
    linked.own_library_request.side_effect = lambda method, path: (
        asked.append(path) or httpx.Response(404)
    )
    odd = "../account?x=1"
    server(
        getPlaylists={"playlists": {"playlist": [{"id": odd, "name": "S"}]}},
        **{f"playlist:{odd}": {"playlist": {}}},
    )
    await move_in.read(linked, "thomas", now=NOW)
    assert asked == ["playlists/..%2Faccount%3Fx%3D1"]
    linked.own_library_request.side_effect = lambda method, path: answers[path]
    server(
        getPlaylists={
            "playlists": {"playlist": [{"id": "smart", "name": "S"}, {"id": "plain", "name": "P"}]}
        },
        **{"playlist:smart": {"playlist": {}}, "playlist:plain": {"playlist": {}}},
    )

    # One it cannot read comes as its songs, and the rest still with rules.
    answers["playlists/smart"] = httpx.Response(500)
    got = await move_in.read(linked, "thomas", now=NOW)
    assert [p["rules"] for p in got["playlists"]] == [None, None]


@pytest.fixture
def linked(own_library):  # noqa: F811
    own_library.media.linked = {
        "old": MagicMock(
            username="thomas", server_software="navidrome", link=SimpleNamespace(moved_in=0)
        )
    }
    own_library.authenticated = True
    own_library.account_server_type = "subsonic"
    own_library.account_server_url = "https://music.example"
    own_library.account_username = "thomas"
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


def test_a_check_reads_the_server_and_asks_the_library(
    client,
    linked,
    library_api,  # noqa: F811
    server,
    monkeypatch,
):
    calls, answers = library_api
    moved = []
    monkeypatch.setattr(
        own_library_route.linked_servers,
        "mark_moved_in",
        lambda account, key, at: moved.append(key),
    )
    assert client.get("/own-library/move-in/state").json()["state"] == "idle"
    fake = server(songs=[song("fav", starred="2023-11-14T22:13:20Z")])
    answers.append(httpx.Response(200, json={"songs": {"sent": 1, "matched": 1}, "doneAt": 0}))

    state = finished(client, client.post("/own-library/move-in/check", json={"server": "old"}))

    assert state["state"] == "checked" and state["report"]["songs"]["matched"] == 1
    assert moved == []  # a check moves nothing
    [call] = calls
    assert call["url"].endswith("/library/v1/account/move-in/check")
    sent = json.loads(call["content"])
    assert [s["ref"] for s in sent["songs"]] == ["fav"]
    assert (sent["server"], sent["movedBefore"]) == ("old", False)
    searched = len(fake.asked)

    # Confirmed, the same read goes to the library, the server not asked again.
    answers.append(httpx.Response(200, json={"doneAt": 5, "songIds": {"fav": "s1"}}))
    take = {"ratings": False, "playlists": ["p1"], "castRules": False}
    state = finished(
        client, client.post("/own-library/move-in", json={"server": "old", "take": take})
    )
    assert (state["state"], state["server"], state["failure"]) == ("done", "old", "")
    # The mapping is connect's own business, not the page's.
    assert set(state["report"]) == {"doneAt", "beacon"}
    assert calls[1]["url"].endswith("/library/v1/account/move-in")
    moved_payload = json.loads(calls[1]["content"])
    # Only what the library knows of: it refuses anything else.
    assert moved_payload.pop("take") == {
        "favourites": True,
        "ratings": False,
        "plays": True,
        "bookmarks": True,
        "queue": True,
        "radioStations": True,
        "playlists": ["p1"],
    }
    assert moved_payload == sent
    assert len(fake.asked) == searched
    # Its plays are the library's now: the stats leave the server out.
    assert moved == ["old"]

    # Once done, confirming again needs a check first.
    r = client.post("/own-library/move-in", json={"server": "old"})
    assert (r.status_code, r.json()["detail"]) == (409, own_library_route.MOVE_IN_CHECK_AGAIN)


def test_the_library_hears_of_an_earlier_move(client, linked, library_api, server):  # noqa: F811
    calls, answers = library_api
    server()
    linked.media.linked["old"].link.moved_in = 1
    answers.append(httpx.Response(200, json={"doneAt": 0, "songIds": {"o1": "s1"}}))
    state = finished(client, client.post("/own-library/move-in/check", json={"server": "old"}))
    assert json.loads(calls[0]["content"])["movedBefore"] is True
    assert set(state["report"]) == {"doneAt", "beacon"}


@pytest.mark.parametrize("where", ["mark_moved_in", "account_of"])
def test_a_move_not_noted_on_the_server_is_still_done(
    client,
    linked,
    library_api,  # noqa: F811
    server,
    monkeypatch,
    where,
):
    _calls, answers = library_api
    server()

    def broken(*_args):
        raise OSError("disk full")

    monkeypatch.setattr(own_library_route.linked_servers, where, broken)
    answers += [httpx.Response(200, json={}), httpx.Response(200, json={"doneAt": 5})]
    finished(client, client.post("/own-library/move-in/check", json={"server": "old"}))
    state = finished(client, client.post("/own-library/move-in", json={"server": "old"}))
    assert (state["state"], state["failure"]) == ("done", "")


def test_only_what_was_shown_is_moved_in(client, linked, library_api, server):  # noqa: F811
    calls, answers = library_api
    server()

    def confirm(target):
        r = client.post("/own-library/move-in", json={"server": target})
        return r.status_code, r.json().get("detail")

    check_again = (409, own_library_route.MOVE_IN_CHECK_AGAIN)
    assert confirm("old") == check_again  # never checked

    answers.append(httpx.Response(200, json={}))
    finished(client, client.post("/own-library/move-in/check", json={"server": "old"}))
    assert confirm("other") == check_again  # another server than checked

    # Kept a quarter of an hour, then forgotten: the dialog starts over.
    job = own_library_route._jobs[next(iter(own_library_route._jobs))]
    job["finished"] -= own_library_route._MOVE_IN_KEPT_SECONDS
    assert client.get("/own-library/move-in/state").json()["state"] == "idle"
    assert confirm("old") == check_again
    assert len(calls) == 1  # the library was never asked to move


def test_a_server_that_never_answers_is_given_up(
    client,
    linked,
    library_api,  # noqa: F811
    server,
    monkeypatch,
):
    server()

    async def hangs(*_args, **_kwargs):
        await asyncio.Event().wait()

    monkeypatch.setattr(move_in, "read", hangs)
    monkeypatch.setattr(own_library_route, "_MOVE_IN_READ_SECONDS", 0.05)
    state = finished(client, client.post("/own-library/move-in/check", json={"server": "old"}))
    assert (state["state"], state["failure"]) == ("failed", own_library_route.MOVE_IN_UNREADABLE)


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
        return state["failure"]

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
