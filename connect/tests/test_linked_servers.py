"""Tests for linked media servers: core/linked_servers.py, the routing in
media/linked_bridge.py and media/base.py, and what party guests, covers and
logins make of them.

The servers are real ones on this machine, and so is the part of connect
that talks to them: what matters here is what arrives on the other end."""

import asyncio
import base64
import json
import os
import re
import socket
import stat
import threading
import time
from pathlib import Path

import httpx
import pytest
import uvicorn
from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse, RedirectResponse, Response
from fastapi.testclient import TestClient

from core import (
    accounts,
    app_library,
    audiomuse,
    auth,
    cast_permissions,
    device_keys,
    linked_servers,
    media_gate,
    party_library,
    server_link,
)
from core.linked_servers import LinkedServer, LinkRefused
from core.session import SessionState, registry
from media import (
    JellyfinClient,
    PlexClient,
    ResolvedAccount,
    SubsonicClient,
    dispatch,
    jellyfin_bridge,
    linked_bridge,
    plex_bridge,
    server_ids,
)
from media.base import UnknownServer
from media.dispatch import subsonic_call
from media.login_errors import LoginFailed
from media.plex import PlexLogin

# conftest.py replaces them for everybody else.
_PINGS = {c: c.ping for c in (SubsonicClient, JellyfinClient, PlexClient)}

MAIN_LOGIN = "u=alice&t=maintoken&s=mainsalt&v=1.16.1&c=beacon"
LINKED_LOGIN = "u=bob&t=linkedtoken&s=linkedsalt&v=1.16.1&c=beacon"
MAIN_SECRETS = ("alice", "maintoken", "mainsalt", "mainpassword", "mainapikey", "test-session")


class Served:
    """An app on a port of its own, in a thread of its own."""

    def __init__(self, app, port: int = 0):
        self.socket = socket.socket()
        self.socket.bind(("127.0.0.1", port))
        self.port = self.socket.getsockname()[1]
        self.url = f"http://127.0.0.1:{self.port}"
        config = uvicorn.Config(app, log_level="critical", lifespan="off")
        self.server = uvicorn.Server(config)
        self.thread = threading.Thread(
            target=self.server.run, kwargs={"sockets": [self.socket]}, daemon=True
        )
        self.thread.start()
        while not self.server.started:
            time.sleep(0.005)

    def stop(self, wait: bool = True):
        self.server.should_exit = True
        self.server.force_exit = True
        # uvicorn looks at that ten times a second; three servers per test
        # add up.
        if wait:
            self.thread.join(5)
        self.socket.close()


class FakeNavidrome:
    """Answers every call with the same small library. Both servers in these
    tests have the same ids in it, as two Navidromes can."""

    def __init__(self, name: str, token: str):
        self.name = name
        self.token = token
        self.requests: list[tuple[str, list, dict, bytes]] = []
        self.answer = None
        # What it says it is: "beacon" for another Beacon's library.
        self.software = "navidrome"
        app = FastAPI()
        app.add_api_route("/{path:path}", self._handle, methods=["GET", "POST", "HEAD"])
        self.served = Served(app)
        self.url = self.served.url

    def asked(self, endpoint: str) -> list[list]:
        return [params for path, params, *_ in self.requests if path.startswith(f"rest/{endpoint}")]

    async def _handle(self, path: str, request: Request):
        params = request.query_params.multi_items()
        self.requests.append((path, params, dict(request.headers), await request.body()))
        if self.answer is not None:
            return self.answer(path)
        if ("t", self.token) not in params:
            return self._envelope(status="failed", error={"code": 40, "message": "wrong"})
        if path.startswith("library/v1/"):
            return JSONResponse({})
        if "stream" in path or "getCoverArt" in path:
            kind = "audio/mpeg" if "stream" in path else "image/png"
            return Response(f"{self.name}:{dict(params)['id']}".encode(), media_type=kind)
        song = {
            "id": "42",
            "parent": "7",
            "title": f"Song on {self.name}",
            "artist": "Artist",
            "albumId": "7",
            "artistId": "9",
            "coverArt": "al-7_abc",
            "duration": 100,
            "musicBrainzId": "mbid",
            "artists": [{"id": "9", "name": "Artist"}],
            "albumArtists": [{"id": "9", "name": "Artist"}],
            "contributors": [{"role": "composer", "artist": {"id": "10", "name": "C"}}],
            "genres": [{"name": "Rock"}],
        }
        album = {"id": "7", "name": "Album", "coverArt": "al-7_abc", "song": [song]}
        return self._envelope(
            status="ok",
            version="1.16.1",
            type=self.software,
            song=song,
            album=album,
            albumList2={"album": [album]},
            searchResult3={"song": [song], "album": [album]},
            playlists={"playlist": [{"id": "5", "name": "P", "coverArt": "pl-5"}]},
            playlist={"id": "5", "name": "P", "entry": [song]},
            musicFolders={"musicFolder": [{"id": 1, "name": "Music"}]},
            similarSongs2={"song": [song]},
            user={"username": "bob", "adminRole": True},
        )

    @staticmethod
    def _envelope(**body):
        return JSONResponse({"subsonic-response": body})


def _ids_in(answer, keys=("id", "parent", "albumId", "artistId", "coverArt")):
    if isinstance(answer, list):
        for item in answer:
            yield from _ids_in(item, keys)
    elif isinstance(answer, dict):
        for name, value in answer.items():
            if name in keys:
                yield value
            else:
                yield from _ids_in(value, keys)


@pytest.fixture
def main_server():
    server = FakeNavidrome("main", "maintoken")
    yield server
    server.served.stop(wait=False)


@pytest.fixture
def other_server():
    server = FakeNavidrome("other", "linkedtoken")
    yield server
    server.served.stop(wait=False)


@pytest.fixture
def beacon(monkeypatch):
    """The routes these tests are about, on a real port: the gate is only
    reached over the network."""
    from core.session import SessionRegistry
    from main import _login_failed
    from routes import coverart, proxy
    from routes import linked_servers as linked_routes
    from routes import media_gate as gate_routes

    for name in ("SERVER_LOCK", "LINKED_SERVER_URLS", "BEACON_OWN_LIBRARY"):
        monkeypatch.delenv(name, raising=False)
    for kind, ping in _PINGS.items():
        monkeypatch.setattr(kind, "ping", ping)
    for module in (linked_bridge, proxy, jellyfin_bridge, plex_bridge):
        monkeypatch.setattr(module, "_client", None)
    coverart._reset_cache()
    assert isinstance(registry, SessionRegistry)
    app = FastAPI()
    app.add_exception_handler(LoginFailed, _login_failed)
    for module in (linked_routes, coverart, gate_routes, proxy):
        app.include_router(module.router)
    served = Served(app)
    monkeypatch.setattr(media_gate, "_PORT", served.port)
    yield served
    served.stop()


@pytest.fixture
def session(main_server):
    state = SessionState("test-session")
    state.media = SubsonicClient(main_server.url, credential=MAIN_LOGIN)
    state.authenticated = True
    state.account_server_type = "subsonic"
    state.account_server_url = main_server.url
    state.account_username = "alice"
    registry._sessions["test-session"] = state
    registry.let_in("test-session", state)
    yield state
    registry._sessions.pop("test-session", None)


@pytest.fixture
def browser(beacon, session):
    headers = {"X-Connect-Token": auth.TOKEN, "X-Connect-Session": "test-session"}
    with httpx.Client(base_url=beacon.url, headers=headers, timeout=20) as client:
        yield client


def _link(browser, url, **changes):
    body = {"server_type": "subsonic", "url": url, "credential": LINKED_LOGIN, "username": "bob"}
    return browser.post("/linked-servers", json={**body, **changes})


@pytest.fixture
def key(browser, other_server, main_server):
    answer = _link(browser, other_server.url, name="Other")
    assert answer.status_code == 200, answer.text
    main_server.requests.clear()
    other_server.requests.clear()
    return answer.json()["key"]


def _rest(browser, endpoint, method="GET", data=None, **params):
    login = dict(part.split("=") for part in MAIN_LOGIN.split("&"))
    extra = {"f": "json", "p": "mainpassword", "apiKey": "mainapikey"}
    return browser.request(
        method, f"/rest/{endpoint}.view", params={**login, **extra, **params}, data=data
    )


# ── ids ──────────────────────────────────────────────────────────────────────


@pytest.mark.parametrize("own_id", ["42", "al-7_abc", "a:b:c", "0f-9", "*"])
def test_an_id_survives_the_way_out_and_back(own_id):
    assert server_ids.split(server_ids.join("k3f9", own_id)) == ("k3f9", own_id)


@pytest.mark.parametrize("item_id", ["42", "ext:42", "srv:", "srv:k3f9:", "srv::42", "", None])
def test_everything_else_is_the_main_servers(item_id):
    assert server_ids.split(item_id) == ("", item_id)


# ── every endpoint ───────────────────────────────────────────────────────────

_CALLS = {
    "createPlaylist": {"name": "New", "songId": ["42", "43"]},
    "deletePlaylist": {"id": "5"},
    "getAlbum": {"id": "7"},
    "getAlbumList2": {"type": "newest", "musicFolderId": ["1", "2"]},
    "getArtist": {"id": "9"},
    "getArtistInfo2": {"id": "9", "count": "0"},
    "getArtists": {"musicFolderId": "1"},
    "getLyricsBySongId": {"id": "42"},
    "getMusicFolders": {},
    "getPlaylist": {"id": "5"},
    "getPlaylists": {},
    "getScanStatus": {},
    "getSimilarSongs2": {"id": "42", "count": "5"},
    "getSong": {"id": "42"},
    "getStarred2": {"musicFolderId": "1"},
    "ping": {},
    "scrobble": {"id": "42", "submission": "true"},
    "search3": {"query": "x", "musicFolderId": "1"},
    "setRating": {"id": "42", "rating": "5"},
    "star": {"albumId": "7"},
    "startScan": {"target": "1:"},
    "unstar": {"artistId": "9"},
    "updatePlaylist": {"playlistId": "5", "songIdToAdd": ["42", "43"]},
}


def test_every_endpoint_the_app_calls_is_decided_on():
    """A new one has to go into ENDPOINTS or MAIN_ONLY."""
    source = Path(__file__).parents[2] / "src/renderer/src/services/subsonic/client.ts"
    called = set(re.findall(r"(\w+)\.view\b", source.read_text(encoding="utf-8")))
    assert called - linked_bridge.ENDPOINTS - linked_bridge.MAIN_ONLY == set()
    assert not linked_bridge.ENDPOINTS & linked_bridge.MAIN_ONLY
    assert set(_CALLS) == linked_bridge.ENDPOINTS - {"stream", "getCoverArt"}


def _prefixed(key, params):
    def one(value):
        return server_ids.join(key, value)

    return {
        name: ([one(v) for v in value] if isinstance(value, list) else one(value))
        if name in linked_bridge.ID_PARAMS
        else value
        for name, value in params.items()
    }


@pytest.mark.parametrize("endpoint", sorted(_CALLS))
def test_a_call_reaches_only_its_server_and_comes_back_with_prefixes(
    browser, key, main_server, other_server, endpoint
):
    sent = _CALLS[endpoint]
    answer = _rest(browser, endpoint, server=key, **_prefixed(key, sent))
    assert answer.json()["subsonic-response"]["status"] == "ok"
    ids = list(_ids_in(answer.json()))
    assert ids and all(server_ids.server_of(i) == key for i in ids)

    assert main_server.requests == []
    (arrived,) = other_server.asked(endpoint)
    wanted = [(k, v) for k, vs in sent.items() for v in (vs if isinstance(vs, list) else [vs])]
    assert sorted(p for p in arrived if p[0] not in "utsvcf") == sorted(wanted)


@pytest.mark.parametrize("endpoint", [*sorted(_CALLS), "stream", "getCoverArt"])
def test_nothing_of_the_main_login_reaches_a_linked_server(browser, key, other_server, endpoint):
    browser.cookies.set("nd-player-alice", "cookie-of-alice")
    sent = _CALLS.get(endpoint, {"id": "42"})
    _rest(browser, endpoint, server=key, **_prefixed(key, sent))
    assert other_server.requests
    seen = repr(other_server.requests)
    assert "linkedtoken" in seen
    assert auth.TOKEN not in seen
    for secret in MAIN_SECRETS:
        assert secret not in seen


@pytest.mark.parametrize(
    ("bridge", "client"),
    [
        (jellyfin_bridge, JellyfinClient("http://jf", token="t", user_id="u")),
        (plex_bridge, PlexClient("http://px", token="t")),
    ],
)
async def test_the_bridges_get_their_own_ids_too(monkeypatch, bridge, client):
    async def answer(endpoint, params, media):
        assert media is client
        assert endpoint == "updatePlaylist.view"
        assert params.getlist("songIdToAdd") == ["1", "2"]
        assert params["playlistId"] == "5"
        return {"playlist": {"id": 5, "entry": [{"id": "1", "coverArt": ""}]}}

    monkeypatch.setattr(bridge, "call", answer)
    main = SubsonicClient("http://main")
    main.linked = {"k3f9": client}
    result = await subsonic_call(
        main,
        "updatePlaylist.view",
        playlistId="srv:k3f9:5",
        songIdToAdd=["srv:k3f9:1", "srv:k3f9:2"],
    )
    assert result == {
        "playlist": {"id": "srv:k3f9:5", "entry": [{"id": "srv:k3f9:1", "coverArt": ""}]}
    }


@pytest.mark.parametrize("endpoint", sorted(linked_bridge.MAIN_ONLY))
def test_what_is_the_main_servers_alone_is_not_asked_elsewhere(
    browser, key, main_server, other_server, endpoint
):
    answer = _rest(browser, endpoint, id=f"srv:{key}:42", server=key)
    assert answer.json()["subsonic-response"]["status"] == "failed"
    assert main_server.requests == other_server.requests == []


# ── two servers, the same ids ────────────────────────────────────────────────


def test_the_same_id_on_two_servers_is_two_songs(browser, key):
    for item_id, name in (("42", "main"), (f"srv:{key}:42", "other")):
        song = _rest(browser, "getSong", id=item_id).json()["subsonic-response"]["song"]
        assert song["title"] == f"Song on {name}"
        assert song["id"] == item_id
        assert _rest(browser, "stream", id=item_id).content == f"{name}:42".encode()
        assert _rest(browser, "getCoverArt", id=item_id).content == f"{name}:42".encode()


def test_covers_fetched_together_keep_their_servers_apart(browser, key):
    ids = ["al-7_abc", f"srv:{key}:al-7_abc"]
    results = browser.post("/cover-art/batch", json={"ids": ids}).json()["results"]
    assert set(results) == set(ids)
    assert results[ids[0]] != results[ids[1]]


def test_a_cover_of_a_server_no_longer_linked_is_not_remembered_as_missing(browser, session):
    answer = browser.post("/cover-art/batch", json={"ids": ["srv:gone0:1"]})
    assert answer.json()["results"] == {}


def test_connects_own_lookups_go_by_the_id(browser, key, session):
    media = session.media
    track = media.get_track(f"srv:{key}:42")
    assert track.id == f"srv:{key}:42"
    assert track.title == "Song on other"
    assert track.cover_art_id == f"srv:{key}:al-7_abc"
    assert media.get_track("42").title == "Song on main"
    assert [t.id for t in media.get_similar_songs2(f"srv:{key}:42")] == [f"srv:{key}:42"]
    assert httpx.get(media.get_stream_url(f"srv:{key}:42")).content == b"other:42"


def test_the_browser_never_gets_an_address_with_a_linked_login(browser, key, session):
    assert session.media.get_cover_art_url(f"srv:{key}:1") is None
    inside = session.media.get_cover_art_url(f"srv:{key}:1", internal=True)
    for_speaker = media_gate.cover_for_device(inside, "192.0.2.9")
    assert "linkedtoken" not in for_speaker


def test_an_unknown_server_is_never_the_main_one(session, browser, main_server):
    with pytest.raises(UnknownServer):
        session.media.get_track("srv:gone0:42")
    answer = _rest(browser, "getSong", id="srv:gone0:42").json()["subsonic-response"]
    assert answer["status"] == "failed"
    assert _rest(browser, "stream", id="srv:gone0:42").status_code == 404
    assert main_server.requests == []


# ── mixed requests ───────────────────────────────────────────────────────────


@pytest.mark.parametrize(
    ("endpoint", "params"),
    [
        ("createPlaylist", {"name": "Mixed", "songId": ["42", "srv:{key}:42"]}),
        ("updatePlaylist", {"playlistId": "5", "songIdToAdd": "srv:{key}:42"}),
        ("updatePlaylist", {"playlistId": "srv:{key}:5", "songIdToAdd": "42"}),
        ("savePlayQueue", {"id": ["42", "srv:{key}:42"], "current": "42"}),
    ],
)
def test_a_mixed_request_is_refused_as_a_whole(
    browser, key, main_server, other_server, endpoint, params
):
    params = {
        k: [i.format(key=key) for i in v] if isinstance(v, list) else v.format(key=key)
        for k, v in params.items()
    }
    for answer in (
        _rest(browser, endpoint, **params),
        _rest(browser, endpoint, method="POST", data=params),
    ):
        assert answer.json()["subsonic-response"]["status"] == "failed"
    assert main_server.requests == other_server.requests == []


def test_a_queue_of_the_main_server_is_still_saved_as_a_form(browser, main_server):
    _rest(browser, "savePlayQueue", method="POST", data={"id": ["1", "2"], "current": "1"})
    assert b"id=1&id=2" in main_server.requests[-1][3]


def test_the_server_parameter_is_beacons_own(browser, main_server):
    _rest(browser, "getPlaylists", server="")
    assert "server" not in dict(main_server.asked("getPlaylists")[0])


# ── a linked server in trouble ───────────────────────────────────────────────


def _state(browser):
    return browser.get("/linked-servers").json()["servers"][0]["state"]


@pytest.mark.parametrize(
    "answer",
    [
        lambda path: Response(status_code=401),
        lambda path: FakeNavidrome._envelope(status="failed", error={"code": 40, "message": "x"}),
    ],
)
def test_an_expired_login_never_looks_like_beacons_own(browser, key, other_server, answer):
    other_server.answer = answer
    for endpoint in ("getSong", "stream", "getCoverArt"):
        assert _rest(browser, endpoint, id=f"srv:{key}:42").status_code not in (401, 403)
    _rest(browser, "getSong", id=f"srv:{key}:42")
    assert _state(browser) == "sign_in"


def _too_many_tries(path):
    message = "too many wrong passwords - try again in a few minutes"
    return FakeNavidrome._envelope(status="failed", error={"code": 40, "message": message})


@pytest.mark.parametrize("how", ["getSong", "stream", "check"])
def test_a_server_checking_no_login_does_not_ask_for_a_new_one(browser, key, other_server, how):
    def ask():
        if how == "check":
            browser.get("/linked-servers", params={"check": True})
        else:
            _rest(browser, how, id=f"srv:{key}:42")

    other_server.answer = _too_many_tries
    ask()
    assert _state(browser) == "unreachable"
    # A login that is wrong brings this about itself, and stays the reason.
    other_server.answer = lambda path: Response(status_code=401)
    ask()
    other_server.answer = _too_many_tries
    ask()
    assert _state(browser) == "sign_in"


def test_a_server_that_comes_back_is_fine_again(browser, key, other_server):
    other_server.answer = lambda path: Response(status_code=500)
    assert _rest(browser, "getPlaylists", server=key).status_code == 502
    assert _state(browser) == "unreachable"
    other_server.answer = None
    assert _rest(browser, "getPlaylists", server=key).status_code == 200
    assert _state(browser) == "ok"


def test_the_list_can_ask_how_the_servers_are(browser, key, other_server):
    other_server.answer = lambda path: Response(status_code=503)
    assert _state(browser) == "ok"
    answer = browser.get("/linked-servers", params={"check": True}).json()
    assert answer["servers"][0]["state"] == "unreachable"


def _batch_cover(browser, key):
    return browser.post("/cover-art/batch", json={"ids": [f"srv:{key}:al-1"], "size": 100})


@pytest.mark.parametrize("how", ["stream", "getCoverArt", "batch"])
@pytest.mark.parametrize(
    ("answer", "state"),
    [
        (lambda path: Response(status_code=401), "sign_in"),
        (
            lambda path: FakeNavidrome._envelope(
                status="failed", error={"code": 40, "message": "x"}
            ),
            "sign_in",
        ),
        (lambda path: Response(status_code=503), "unreachable"),
        # One damaged file or missing cover says nothing about the server.
        (lambda path: Response(status_code=500), "ok"),
        (lambda path: Response(status_code=404), "ok"),
    ],
)
def test_streams_and_covers_tell_how_the_server_is(browser, key, other_server, how, answer, state):
    def ask():
        if how == "batch":
            return _batch_cover(browser, key)
        return _rest(browser, how, id=f"srv:{key}:42")

    other_server.answer = answer
    ask()
    assert _state(browser) == state
    other_server.answer = None
    ask()
    # Jellyfin hands out files without a login, so they do not prove one.
    assert _state(browser) == ("sign_in" if state == "sign_in" else "ok")


def test_a_stream_notices_a_server_that_is_gone(browser, key, other_server):
    other_server.served.stop()
    assert _rest(browser, "stream", id=f"srv:{key}:42").status_code == 502
    assert _state(browser) == "unreachable"


def test_a_dead_server_is_left_alone_for_a_while(browser, key, other_server, monkeypatch):
    tried = []
    send = media_gate.Gate._send

    async def counted(self, *args, **kwargs):
        tried.append(args)
        return await send(self, *args, **kwargs)

    monkeypatch.setattr(media_gate.Gate, "_send", counted)
    other_server.served.stop()
    for _ in range(6):
        assert _rest(browser, "getSong", id=f"srv:{key}:42").status_code == 502
    assert len(tried) == 3
    assert _rest(browser, "getSong", id="42").status_code == 200


def test_no_login_follows_a_redirect_to_another_address(browser, key, main_server, other_server):
    other_server.answer = lambda path: RedirectResponse(f"{main_server.url}/elsewhere")
    _rest(browser, "getSong", id=f"srv:{key}:42")
    _rest(browser, "stream", id=f"srv:{key}:42")
    assert main_server.requests == []


def test_a_covers_length_is_not_passed_on(browser, key):
    """Plex gets it wrong, and a cover cut to a wrong length does not load."""
    assert "content-length" not in _rest(browser, "getCoverArt", id=f"srv:{key}:42").headers
    assert "content-length" in _rest(browser, "stream", id=f"srv:{key}:42").headers


def test_an_address_is_settled_on_its_own_host_only(main_server, other_server):
    """The login is sent to the address this comes to, so a redirect may
    change the way there but never the host."""
    elsewhere = other_server.url.replace("127.0.0.1", "localhost")
    main_server.answer = lambda path: RedirectResponse(f"{elsewhere}/{path}")
    assert linked_servers._settled("subsonic", main_server.url) == main_server.url

    main_server.answer = lambda path: RedirectResponse(f"{other_server.url}/music/{path}")
    other_server.answer = lambda path: JSONResponse({})
    assert linked_servers._settled("subsonic", main_server.url) == f"{other_server.url}/music"


def test_a_linked_server_cannot_serve_a_page_from_beacons_address(browser, key, other_server):
    other_server.answer = lambda path: Response("<script>", media_type="text/html")
    answer = _rest(browser, "getCoverArt", id=f"srv:{key}:42")
    assert answer.status_code >= 400
    assert b"script" not in answer.content


# ── linking ──────────────────────────────────────────────────────────────────


def _secrets_of(session):
    return accounts.secrets(*linked_servers.account_of(session)).path


def test_a_linked_login_is_stored_for_its_owner_alone_and_never_sent_back(browser, key, session):
    assert stat.S_IMODE(os.stat(_secrets_of(session)).st_mode) == 0o600
    answer = browser.get("/linked-servers")
    assert "linkedtoken" not in answer.text
    (server,) = answer.json()["servers"]
    assert (server["name"], server["username"], server["is_admin"]) == ("Other", "bob", True)


def test_being_admin_there_is_not_being_admin_here(key, session):
    assert session.account_is_admin is False


def test_another_account_sees_nothing_of_it(browser, key, session):
    session.account_username = "carol"
    linked_servers.attach(session.media, linked_servers.account_of(session))
    assert browser.get("/linked-servers").json()["servers"] == []


def test_the_main_server_cannot_be_linked(browser, main_server):
    answer = _link(browser, main_server.url, credential=MAIN_LOGIN)
    assert (answer.status_code, answer.json()["reason"]) == (409, "main_server")


def test_the_same_server_is_linked_once(browser, key, other_server):
    assert _link(browser, other_server.url + "/").json()["reason"] == "already_linked"


def test_a_wrong_password_does_not_sign_out_of_beacon(browser, other_server):
    answer = _link(browser, other_server.url, credential=MAIN_LOGIN)
    assert (answer.status_code, answer.json()["reason"]) == (400, "rejected")


def test_signing_in_again_keeps_key_and_name(browser, key, other_server):
    moved = FakeNavidrome("moved", "linkedtoken")
    try:
        answer = _link(browser, moved.url, replaces=key).json()
        assert answer["key"] == key
        (server,) = answer["servers"]
        assert (server["name"], server["url"]) == ("Other", moved.url)
        assert _rest(browser, "stream", id=f"srv:{key}:42").content == b"moved:42"
    finally:
        moved.served.stop()


def test_signing_in_again_keeps_a_move_into_the_own_library(browser, key, session):
    linked_servers.mark_moved_in(linked_servers.account_of(session), key, 1234)
    moved = FakeNavidrome("moved", "linkedtoken")
    try:
        (server,) = _link(browser, moved.url, replaces=key).json()["servers"]
        assert server["moved_in"] == 1234
    finally:
        moved.served.stop()


# ── behind a login page ──────────────────────────────────────────────────────

APP_PASSWORD = {"kind": "basic", "username": "bob", "password": "apppassword"}
APP_HEADER = "Basic " + base64.b64encode(b"bob:apppassword").decode()


class GuardedNavidrome(FakeNavidrome):
    """Lets only requests with the app password past."""

    async def _handle(self, path: str, request: Request):
        if request.headers.get("authorization") != APP_HEADER:
            return RedirectResponse("https://login.example/")
        return await super()._handle(path, request)


@pytest.fixture
def guarded(browser):
    server = GuardedNavidrome("guarded", "linkedtoken")
    answer = _link(browser, server.url, access=APP_PASSWORD)
    assert answer.status_code == 200, answer.text
    server.key = answer.json()["key"]
    yield server
    server.served.stop(wait=False)


def test_signing_in_again_keeps_the_way_past_a_login_page(browser, guarded):
    guarded.token = "newtoken"
    answer = _link(
        browser,
        guarded.url,
        credential=LINKED_LOGIN.replace("linkedtoken", "newtoken"),
        replaces=guarded.key,
    )
    assert answer.status_code == 200, answer.text
    assert answer.json()["servers"][0]["has_access"] is True
    assert "apppassword" not in answer.text
    streamed = _rest(browser, "stream", id=f"srv:{guarded.key}:42")
    assert streamed.content == b"guarded:42"


@pytest.mark.parametrize("endpoint", ["getSong", "stream"])
def test_a_login_page_that_refuses_asks_for_a_new_login(browser, guarded, monkeypatch, endpoint):
    async def closed(self, path, request):
        return RedirectResponse("https://login.example/")

    guarded.answer = None
    monkeypatch.setattr(FakeNavidrome, "_handle", closed)
    _rest(browser, endpoint, id=f"srv:{guarded.key}:42")
    assert _state(browser) == "sign_in"


def test_the_stored_access_goes_to_no_other_address(browser, guarded, other_server):
    answer = _link(browser, other_server.url, replaces=guarded.key)
    assert answer.status_code == 200, answer.text
    assert other_server.requests
    assert all("authorization" not in headers for _, _, headers, _ in other_server.requests)
    assert answer.json()["servers"][0]["has_access"] is False


def test_a_new_access_takes_the_place_of_the_stored_one(browser, guarded):
    wrong = {**APP_PASSWORD, "password": "other"}
    answer = _link(browser, guarded.url, replaces=guarded.key, access=wrong)
    assert answer.json()["reason"] == "access_rejected"
    # And a failed attempt leaves what was there.
    assert _rest(browser, "stream", id=f"srv:{guarded.key}:42").content == b"guarded:42"


def _guarded_jellyfin():
    """(server, what got past its login page)"""
    app, passed = FastAPI(), []

    async def handle(path: str, request: Request):
        if request.headers.get("x-access") != "secret":
            return RedirectResponse("https://login.example/")
        passed.append(path)
        answers = {
            "System/Info/Public": {"Id": "jf-1", "Version": "10.11.0"},
            "QuickConnect/Initiate": {"Code": "123456", "Secret": "sec"},
            "QuickConnect/Connect": {"Authenticated": True},
            "Users/AuthenticateWithQuickConnect": {
                "AccessToken": "jftoken",
                "User": {"Id": "u1", "Name": "bob"},
            },
        }
        return JSONResponse(answers.get(path, {}))

    app.add_api_route("/{path:path}", handle, methods=["GET", "POST"])
    return Served(app), passed


def test_quick_connect_uses_the_stored_access_too(browser, session, monkeypatch):
    jellyfin, passed = _guarded_jellyfin()
    try:
        stored = LinkedServer(
            key="jelly1",
            name="Jelly",
            server_type="jellyfin",
            url=jellyfin.url,
            credential="old",
            access={"kind": "headers", "headers": {"X-Access": "secret"}},
        )
        account = linked_servers.account_of(session)
        linked_servers._change(account, lambda servers: [*servers, stored])
        # An installation kept to one server, which names this one.
        monkeypatch.setenv("SERVER_LOCK", "true")
        monkeypatch.setenv("LINKED_SERVER_URLS", jellyfin.url)

        body = {"url": jellyfin.url, "replaces": "jelly1"}
        started = browser.post("/linked-servers/quickconnect/initiate", json=body)
        assert started.json() == {"code": "123456", "secret": "sec"}
        login = browser.post("/linked-servers/quickconnect/connect", json={**body, "secret": "sec"})
        assert login.json()["authenticated"] is True
        assert (login.json()["token"], login.json()["user_id"]) == ("jftoken", "u1")
        assert "QuickConnect/Initiate" in passed

        elsewhere = {"url": "http://127.0.0.1:1", "replaces": "jelly1"}
        refused = browser.post("/linked-servers/quickconnect/initiate", json=elsewhere)
        assert (refused.status_code, refused.json()["reason"]) == (409, "not_allowed")
    finally:
        jellyfin.stop()


def test_only_signing_in_again_takes_the_place_of_a_jellyfin_login(session):
    account = linked_servers.account_of(session)
    device = linked_servers._jellyfin_device
    assert device(account, "jelly1") == device(account, "jelly1")
    others = [
        device(account, "jelly2"),
        device((*account[:2], "somebody else"), "jelly1"),
        # Linked already, perhaps: that login has to go on working.
        device(account, ""),
        device(account, ""),
    ]
    assert len({device(account, "jelly1"), *others}) == 5


def test_a_refused_quick_connect_does_not_sign_out_of_beacon(browser, other_server):
    other_server.answer = lambda path: Response(status_code=401)
    answer = browser.post("/linked-servers/quickconnect/initiate", json={"url": other_server.url})
    assert answer.json()["reason"] == "quick_connect_disabled"
    assert answer.status_code not in (401, 403)


def test_removing_and_linking_anew_gives_the_same_key(browser, key, other_server):
    assert browser.delete(f"/linked-servers/{key}").json()["servers"] == []
    assert _rest(browser, "stream", id=f"srv:{key}:42").status_code == 404
    assert _link(browser, other_server.url).json()["key"] == key


# ── another Beacon's library ─────────────────────────────────────────────────
# Linked with a sign-in password of its own (LinkServerDialog.vue, as at the
# login), which is listed there and revoked once the link drops it.


def _sign_outs(server) -> list[list]:
    return [params for path, params, *_ in server.requests if path == "library/v1/sign-out"]


def test_removing_another_beacon_revokes_its_sign_in_there(browser, other_server):
    other_server.software = "beacon"
    key = _link(browser, other_server.url).json()["key"]
    [server] = browser.get("/linked-servers").json()["servers"]
    assert server["software"] == "beacon"
    assert _sign_outs(other_server) == []

    assert browser.delete(f"/linked-servers/{key}").json()["servers"] == []
    [params] = _sign_outs(other_server)
    assert ("t", "linkedtoken") in params


def test_signing_in_to_another_beacon_again_revokes_the_old_sign_in(browser, other_server, session):
    other_server.software = "beacon"
    key = _link(browser, other_server.url).json()["key"]
    other_server.token = "newtoken"
    new_login = LINKED_LOGIN.replace("linkedtoken", "newtoken")
    answer = _link(browser, other_server.url, credential=new_login, replaces=key)
    assert answer.status_code == 200, answer.text
    # The old password asks to sign out, and the library takes it as long
    # as it is valid; this fake only knows the new one.
    [params] = _sign_outs(other_server)
    assert ("t", "linkedtoken") in params
    account = linked_servers.account_of(session)
    assert [entry.credential for entry in linked_servers.stored_for(account)] == [new_login]


def test_a_fresh_sign_in_the_link_could_not_use_is_revoked_there(browser, other_server):
    other_server.software = "beacon"
    key = _link(browser, other_server.url).json()["key"]
    other_server.requests.clear()

    # Already linked: the password just made for this attempt goes again.
    answer = _link(browser, other_server.url, fresh_sign_in=True)
    assert answer.json()["reason"] == "already_linked"
    [params] = _sign_outs(other_server)
    assert ("t", "linkedtoken") in params
    # The link made before keeps its own.
    assert [s["key"] for s in browser.get("/linked-servers").json()["servers"]] == [key]


def test_a_sign_in_that_links_is_kept(browser, other_server):
    other_server.software = "beacon"
    assert _link(browser, other_server.url, fresh_sign_in=True).status_code == 200
    assert _sign_outs(other_server) == []


def test_removing_a_navidrome_asks_it_nothing(browser, key, other_server):
    browser.delete(f"/linked-servers/{key}")
    assert other_server.requests == []


def test_renaming(browser, key):
    answer = browser.patch(f"/linked-servers/{key}", json={"name": " Attic "}).json()
    assert answer["servers"][0]["name"] == "Attic"
    assert browser.patch("/linked-servers/gone", json={"name": "x"}).status_code == 409


def test_a_server_moved_from_says_so_and_keeps_it(browser, key, session):
    assert browser.get("/linked-servers").json()["servers"][0]["moved_in"] == 0
    account = linked_servers.account_of(session)
    linked_servers.mark_moved_in(account, key, 1234)
    linked_servers.mark_moved_in(account, "gone", 99)  # no such server: nothing
    assert browser.get("/linked-servers").json()["servers"][0]["moved_in"] == 1234
    # Renaming keeps it.
    browser.patch(f"/linked-servers/{key}", json={"name": "Old"})
    [server] = browser.get("/linked-servers").json()["servers"]
    assert (server["name"], server["moved_in"]) == ("Old", 1234)


def test_an_account_without_a_confirmed_name_links_nothing(browser, session, other_server):
    session.account_username = ""
    assert _link(browser, other_server.url).json()["reason"] == "account_unconfirmed"


def test_a_locked_installation_links_only_what_the_operator_names(
    browser, other_server, monkeypatch
):
    monkeypatch.setenv("SERVER_LOCK", "true")
    assert browser.get("/linked-servers").json()["allowed"] is False
    assert _link(browser, other_server.url).json()["reason"] == "not_allowed"
    assert other_server.requests == []
    monkeypatch.setenv("LINKED_SERVER_URLS", f"https://x.example, {other_server.url}/")
    assert _link(browser, other_server.url).status_code == 200
    assert _link(browser, "http://127.0.0.1:1").json()["reason"] == "not_allowed"


def test_beacons_own_library_links_any_server_unless_the_operator_names_some(
    browser, other_server, monkeypatch
):
    """The library locks nothing: linking is as free as without it."""
    monkeypatch.setenv("BEACON_OWN_LIBRARY", "1")
    assert browser.get("/linked-servers").json()["allowed"] is True
    assert _link(browser, other_server.url).status_code == 200
    monkeypatch.setenv("SERVER_LOCK", "true")
    monkeypatch.setenv("LINKED_SERVER_URLS", "https://x.example")
    assert _link(browser, other_server.url).json()["reason"] == "not_allowed"


def test_what_the_operator_no_longer_allows_is_not_attached(key, session, monkeypatch):
    monkeypatch.setenv("SERVER_LOCK", "true")
    linked_servers.attach(session.media, linked_servers.account_of(session))
    assert session.media.linked == {}


def test_a_damaged_file_is_kept_aside(browser, key, other_server):
    path = accounts.secrets("subsonic", "http://x", "a").path
    os.makedirs(os.path.dirname(path))
    Path(path).write_text("{broken", encoding="utf-8")
    server = LinkedServer("k3f9", "B", "subsonic", "https://b.example", LINKED_LOGIN)
    linked_servers._change(("subsonic", "http://x", "a"), lambda servers: [*servers, server])
    assert linked_servers.stored_for(("subsonic", "http://x", "a")) == [server]
    assert Path(f"{path}.corrupt").read_text(encoding="utf-8") == "{broken"


def test_a_server_that_cannot_be_stored_is_not_linked(monkeypatch, tmp_path):
    (tmp_path / "file").write_text("")
    monkeypatch.setenv("CONNECT_DATA_DIR", str(tmp_path / "file" / "data"))
    server = LinkedServer("k3f9", "B", "subsonic", "https://b.example", LINKED_LOGIN)
    with pytest.raises(OSError):
        linked_servers._change(("subsonic", "http://x", "a"), lambda servers: [server])


async def test_a_dead_linked_server_does_not_hold_up_a_login(client, monkeypatch):
    server = LinkedServer("k3f9", "B", "subsonic", "https://b.example", LINKED_LOGIN)
    account = ("subsonic", "http://nd", "alice")
    linked_servers._change(account, lambda servers: [server])
    monkeypatch.setattr(
        SubsonicClient, "get_user", lambda self, name: {"username": "alice", "adminRole": False}
    )
    answer = client.post(
        "/config", json={"credential": MAIN_LOGIN, "url": "http://nd", "username": "alice"}
    )
    assert answer.status_code == 200
    assert registry.get("default").media.linked["k3f9"].link.name == "B"


@pytest.mark.parametrize("server_type", ["jellyfin", "plex"])
async def test_jellyfin_and_plex_are_known_by_their_own_id(monkeypatch, session, server_type):
    """Whichever address they are reached at."""

    async def identity(media):
        return "server-1"

    async def account(client, username):
        raise LookupError

    monkeypatch.setattr(linked_servers, "_identity", identity)
    monkeypatch.setattr(linked_servers, "_settled", lambda kind, url: url)
    monkeypatch.setattr(linked_servers, "resolve_account", account)
    first = await linked_servers.link(
        session, LinkedServer("", "", server_type, "http://a.example", "token"), asked_by=""
    )
    with pytest.raises(LinkRefused, match="already_linked"):
        await linked_servers.link(
            session, LinkedServer("", "", server_type, "http://b.example", "token"), asked_by=""
        )
    again = await linked_servers.link(
        session,
        LinkedServer("", "", server_type, "http://b.example", "token"),
        first.key,
        asked_by="",
    )
    assert again.key == first.key

    main = JellyfinClient if server_type == "jellyfin" else PlexClient
    session.media = main("http://c.example", token="t")
    with pytest.raises(LinkRefused, match="main_server"):
        await linked_servers.link(
            session, LinkedServer("", "", server_type, "http://d.example", "token"), asked_by=""
        )


@pytest.mark.parametrize(("account_token", "remembered"), [("acct", "sam"), ("someone", "")])
async def test_a_plex_login_is_named_by_plex_tv(monkeypatch, session, account_token, remembered):
    """A server token does not name its account; moving in needs the name.
    Only the account plex.tv hands the token to may give it."""

    async def identity(media):
        return "server-1"

    async def account(client, username):
        return ResolvedAccount("", False, False, "plex://server-1")

    def at_plex_tv(account_token, server_token):
        known = (account_token, server_token) == ("acct", "token")
        return PlexLogin("sam", "server-1", False) if known else None

    monkeypatch.setattr(linked_servers, "_identity", identity)
    monkeypatch.setattr(linked_servers, "_settled", lambda kind, url: url)
    monkeypatch.setattr(linked_servers, "resolve_account", account)
    monkeypatch.setattr(linked_servers, "login_behind_server_token", at_plex_tv)
    await linked_servers.link(
        session,
        LinkedServer("", "", "plex", "http://a.example", "token"),
        plex_account_token=account_token,
        asked_by="",
    )
    assert cast_permissions.known_plex_account("token", "plex://server-1") == remembered


def test_wrong_passwords_are_limited_when_linking_too(browser, other_server, monkeypatch):
    def link(n, **login):
        browser.headers["X-Forwarded-For"] = f"192.0.2.{n}"
        return _link(browser, other_server.url, **login).json()

    def wrong(n):
        # Counted for the name in the login, whatever the request calls it.
        return link(n, credential=f"u=bob&t=wrong{n}&s=salt", username=f"name{n}")

    assert [wrong(n)["reason"] for n in range(12)] == ["rejected"] * 12
    monkeypatch.setattr(auth, "HOSTED", True)
    assert [wrong(n)["reason"] for n in range(12, 22)] == ["rejected"] * 10
    assert link(99)["reason"] == "too_many_tries"
    assert not any(("t", "linkedtoken") in params for params in other_server.asked("ping"))


def test_linking_a_jellyfin_limits_passwords_but_not_the_tokens_it_gave(
    browser, session, monkeypatch
):
    tokens = (f"token{n}" for n in range(100))

    def by_name(url, username, password, device):
        if password != "right":
            raise LoginFailed("rejected")
        return {"token": next(tokens), "user_id": "u"}

    async def identity(media):
        return "server-1"

    approved = {"token": "approved", "user_id": "u", "username": "bob"}
    for name, value in {
        "_settled": lambda kind, url: url,
        "_identity": identity,
        "authenticate_by_name": by_name,
        "check_quick_connect_authenticated": lambda url, secret: True,
        "authenticate_with_quick_connect": lambda url, secret: approved,
    }.items():
        monkeypatch.setattr(linked_servers, name, value)
    monkeypatch.setattr(auth, "HOSTED", True)
    monkeypatch.setattr(JellyfinClient, "ping", lambda self: True)
    url = "http://127.0.0.1:1"

    def link(**login):
        return _link(browser, url, server_type="jellyfin", **{"credential": "", **login})

    assert link(password="right").status_code == 200
    for n in range(10):
        assert link(password=f"wrong{n}").json()["reason"] == "rejected"
    assert link(password="another").json()["reason"] == "too_many_tries"
    assert link(credential="unknown").json()["reason"] == "too_many_tries"
    # Taken, and only then found to be linked already.
    assert link(password="right").json()["reason"] == "already_linked"
    browser.post("/linked-servers/quickconnect/connect", json={"url": url, "secret": "s"})
    assert link(credential="approved").json()["reason"] == "already_linked"


# ── party guests ─────────────────────────────────────────────────────────────


def test_guests_do_not_get_a_linked_server_by_default(browser, key, session, other_server):
    media = session.media

    async def look():
        found = await party_library.search_songs(media, "x", 0, 10, [])
        album = await party_library.get_album(media, f"srv:{key}:7", [])
        return found, album, await party_library.song_allowed(media, f"srv:{key}:42", [])

    found, album, allowed = asyncio.run(look())
    assert [s["id"] for s in found["items"]] == ["42"]
    assert album["album"] is None
    assert allowed is False
    assert other_server.requests == []


def test_guests_get_the_linked_library_the_host_ticked(browser, key, session):
    media = session.media
    folders = ["1", f"srv:{key}:1"]

    async def look():
        found = await party_library.search_songs(media, "x", 0, 10, folders)
        second = await party_library.search_songs(media, "x", 1, 10, folders)
        allowed = await party_library.song_allowed(media, f"srv:{key}:42", folders)
        only_linked = await party_library.song_allowed(media, "42", [f"srv:{key}:1"])
        return found, second, allowed, only_linked

    # One loop for all of it, as the pooled clients are used in the app.
    found, second, allowed, only_linked = asyncio.run(look())
    assert [s["id"] for s in found["items"]] == ["42", f"srv:{key}:42"]
    assert [s["id"] for s in second["items"]] == [f"srv:{key}:42"]
    assert allowed is True
    assert only_linked is False


def test_guests_get_a_main_server_that_lists_no_libraries(browser, key, session, main_server):
    media = session.media
    folders = ["*", f"srv:{key}:*"]

    async def look():
        found = await party_library.search_songs(media, "x", 0, 10, folders)
        main = await party_library.song_allowed(media, "42", folders)
        only_main = await party_library.song_allowed(media, f"srv:{key}:42", ["*"])
        return found, main, only_main

    found, main, only_main = asyncio.run(look())
    assert [s["id"] for s in found["items"]] == ["42", f"srv:{key}:42"]
    assert main is True
    assert only_main is False
    assert not [r for r in main_server.requests if "musicFolderId" in str(r)]


def test_the_windows_answer_is_filtered_as_well():
    from routes.party import _only_released

    answer = {"items": [{"id": "1"}, {"id": "srv:k3f9:1"}], "total": 2}
    assert _only_released(answer, [])["items"] == [{"id": "1"}]
    assert len(_only_released(answer, ["1", "srv:k3f9:1"])["items"]) == 2
    album = {"album": {"id": "srv:k3f9:7"}, "songs": [{"id": "srv:k3f9:1"}]}
    assert _only_released(album, []) == {"album": None, "songs": []}


# ── AudioMuse ────────────────────────────────────────────────────────────────


async def test_audiomuse_is_asked_about_the_seeds_server(monkeypatch):
    main, other = SubsonicClient("http://main"), SubsonicClient("http://other")
    main.linked = {"k3f9": other}
    asked = {}

    async def server_for(media):
        assert media is other
        return {"id": "s2"}

    async def request(method, path, **kwargs):
        asked.update(kwargs["json"])
        return {"results": [{"item_id": "5"}, {"item_id": "6"}]}

    async def get_song(media, song_id):
        assert media is other
        return {"id": song_id, "title": song_id}

    monkeypatch.setattr(audiomuse, "server_for", server_for)
    monkeypatch.setattr(audiomuse, "_request", request)
    monkeypatch.setattr(audiomuse, "_get_song", get_song)
    songs = await audiomuse.mix(
        main,
        "blend",
        [{"id": "srv:k3f9:1", "type": "song"}, {"id": "2", "type": "song"}],
        [{"id": "3", "type": "song"}],
        5,
        ["srv:k3f9:5", "6"],
    )
    assert json.dumps(asked["items"]) == json.dumps([{"id": "1", "op": "ADD", "type": "song"}])
    assert [song["id"] for song in songs] == ["srv:k3f9:6"]
    with pytest.raises(audiomuse.AudioMuseError):
        await audiomuse.path(main, "srv:k3f9:1", "2")


# ── what the paired server has linked ────────────────────────────────────────


@pytest.fixture
def offer(monkeypatch, session, other_server):
    entry = {
        "key": "k3f9a0",
        "name": "Attic",
        "server_type": "subsonic",
        "url": "http://navidrome:4533",
        "username": "bob",
        "has_access": True,
    }
    offers = [entry]
    monkeypatch.setattr(server_link, "linked_servers_of", lambda account: offers)
    return offers


def test_an_offered_server_waits_for_its_login(browser, offer):
    answer = browser.get("/linked-servers").json()
    assert answer["servers"] == []
    assert [(s["key"], s["name"]) for s in answer["offered"]] == [("k3f9a0", "Attic")]
    assert answer["offered"][0]["has_access"] is True


def test_another_beacon_is_offered_as_one(browser, offer):
    offer[0]["software"] = "beacon"
    assert browser.get("/linked-servers").json()["offered"][0]["software"] == "beacon"


def test_signing_in_takes_over_key_and_name_at_another_address(browser, offer, other_server):
    """The server may know it by an address only Docker has; the key has to
    stay, the shared history is full of it."""
    answer = _link(browser, other_server.url, replaces="k3f9a0").json()
    assert (answer["key"], answer["servers"][0]["name"]) == ("k3f9a0", "Attic")
    assert answer["servers"][0]["moved_in"] == 0
    assert answer["offered"] == []
    assert _rest(browser, "getSong", id="srv:k3f9a0:42").status_code == 200


def test_a_move_made_on_the_paired_server_counts_here(browser, offer, other_server):
    offer[0]["moved_in"] = 4321
    _link(browser, other_server.url, replaces="k3f9a0")
    assert browser.get("/linked-servers").json()["servers"][0]["moved_in"] == 4321
    # Also when it was moved there after signing in here.
    offer[0]["moved_in"] = 9999
    assert browser.get("/linked-servers").json()["servers"][0]["moved_in"] == 9999


def test_only_what_can_be_linked_is_offered(browser, offer, main_server, monkeypatch):
    offer += [
        {**offer[0], "key": "k3f9a1", "url": main_server.url},
        {**offer[0], "key": "../../x"},
        {**offer[0], "key": "k3f9a2", "server_type": "ftp"},
    ]
    assert [s["key"] for s in browser.get("/linked-servers").json()["offered"]] == ["k3f9a0"]
    monkeypatch.setenv("SERVER_LOCK", "true")
    assert browser.get("/linked-servers").json()["offered"] == []


def test_offers_do_not_lift_the_limit(browser, offer, other_server, monkeypatch):
    monkeypatch.setattr(linked_servers, "MAX_SERVERS", 0)
    answer = _link(browser, other_server.url, replaces="k3f9a0")
    assert answer.json()["reason"] == "too_many"


# ── apps with the library right ──────────────────────────────────────────────


def test_an_unchanged_server_keeps_its_client(key, session):
    account = linked_servers.account_of(session)
    before = session.media.linked[key]
    linked_servers.attach(session.media, account)
    assert session.media.linked[key] is before
    linked_servers._change(account, lambda servers: [_renamed(s) for s in servers])
    linked_servers.attach(session.media, account)
    assert session.media.linked[key].link.name == "Renamed"


def _renamed(server):
    server.name = "Renamed"
    return server


async def test_an_app_finds_what_is_on_every_server(key, session):
    media = session.media
    songs = await app_library.songs(media, "song", 0, 10)
    assert [s["id"] for s in songs["items"]] == ["42", f"srv:{key}:42"]
    found = await app_library.albums(media, "album", 0, 10)
    assert [a["id"] for a in found["items"]] == ["7", f"srv:{key}:7"]
    lists = await app_library.playlists(media)
    assert [p["id"] for p in lists["items"]] == ["5", f"srv:{key}:5"]
    album = await app_library.album(media, f"srv:{key}:7")
    assert album["songs"][0]["title"] == "Song on other"


async def test_an_app_gets_the_rest_with_a_linked_server_off(key, session, other_server):
    other_server.served.stop()
    assert [p["id"] for p in (await app_library.playlists(session.media))["items"]] == ["5"]
    assert [a["id"] for a in (await app_library.albums(session.media, "", 0, 9))["items"]] == ["7"]


async def test_a_list_does_not_wait_for_a_server_that_hangs(monkeypatch):
    async def hangs(media, endpoint, **params):
        await asyncio.sleep(30)

    monkeypatch.setattr(dispatch, "subsonic_call", hangs)
    monkeypatch.setattr(dispatch, "LINKED_PATIENCE_SECONDS", 0.01)
    assert await dispatch.subsonic_list(None, "k3f9", "getPlaylists.view") == {}


@pytest.fixture
def catalogues(monkeypatch):
    """Two servers' albums, each sorted by name, behind a server's own limit."""
    names = {
        "": [f"{n:04} main" for n in range(0, 2400, 2)],
        "k3f9": [f"{n:04} other" for n in range(1, 1201, 2)],
    }
    asked = []

    async def page(media, server, offset, limit):
        asked.append((server, offset))
        rows = names[server][offset : offset + min(limit, 500)]
        return [{"id": server_ids.join(server, name), "name": name} for name in rows]

    monkeypatch.setattr(app_library, "_albums_by_name", page)
    media = SubsonicClient("http://main")
    media.linked = {"k3f9": object()}
    return media, names, asked


@pytest.mark.parametrize("limit", [70, 500])
async def test_paging_gives_every_album_once_and_by_name(catalogues, limit):
    media, names, asked = catalogues
    listed = []
    while True:
        page = (await app_library.albums(media, "", len(listed), limit))["items"]
        listed += [album["name"] for album in page]
        if len(page) < limit:
            break
    assert listed == sorted(names[""] + names["k3f9"])
    assert len(asked) == len(set(asked))


@pytest.mark.parametrize("fails_at", [0, 500])
async def test_a_server_away_for_a_moment_is_not_taken_for_finished(
    catalogues, monkeypatch, fails_at
):
    media, names, asked = catalogues
    page_of = app_library._albums_by_name

    async def flaky(media, server, offset, limit):
        if (server, offset) == ("k3f9", fails_at) and (server, offset) not in asked:
            asked.append((server, offset))
            return None
        return await page_of(media, server, offset, limit)

    monkeypatch.setattr(app_library, "_albums_by_name", flaky)
    listed = []
    while page := (await app_library.albums(media, "", len(listed), 100))["items"]:
        listed += [album["name"] for album in page]
    assert sorted(listed) == sorted(names[""] + names["k3f9"])


async def test_a_failed_page_is_told_apart_from_an_empty_one(monkeypatch):
    answers = [RuntimeError("away"), {"albumList2": {}}]

    async def call(media, endpoint, **params):
        answer = answers.pop(0)
        if isinstance(answer, Exception):
            raise answer
        return answer

    monkeypatch.setattr("media.dispatch.subsonic_call", call)
    media = SubsonicClient("http://main")
    assert await app_library._albums_by_name(media, "k3f9", 0, 10) is None
    assert await app_library._albums_by_name(media, "k3f9", 0, 10) == []


async def test_a_server_that_stays_away_is_given_up(catalogues, monkeypatch):
    media, names, asked = catalogues
    page_of = app_library._albums_by_name

    async def gone(media, server, offset, limit):
        page = await page_of(media, server, offset, limit)
        return None if server else page

    monkeypatch.setattr(app_library, "_albums_by_name", gone)
    await app_library.albums(media, "", 0, 100)
    assert asked.count(("k3f9", 0)) == 1
    asked.clear()
    listed = []
    while page := (await app_library.albums(media, "", len(listed), 100))["items"]:
        listed += [album["name"] for album in page]
    assert listed == names[""]
    assert asked.count(("k3f9", 0)) == app_library._LISTING_ATTEMPTS


async def test_the_first_page_does_not_read_whole_libraries(catalogues):
    media, _, asked = catalogues
    await app_library.albums(media, "", 0, 50)
    assert sorted(asked) == [("", 0), ("k3f9", 0)]


async def test_a_listing_starts_over_from_the_front_and_after_unlinking(catalogues):
    media, names, _ = catalogues
    await app_library.albums(media, "", 0, 50)
    names[""].insert(0, "0000 a new one")
    first = (await app_library.albums(media, "", 0, 50))["items"][0]
    assert first["name"] == "0000 a new one"
    names["bbbb"] = ["0000 third"]
    media.linked = {"bbbb": object()}
    page = (await app_library.albums(media, "", 1, 50))["items"]
    assert all("other" not in album["name"] for album in page)


@pytest.fixture
def app(browser, session, main_server, monkeypatch):
    from routes import device_link

    device_link._library_clients.clear()
    app = FastAPI()
    app.include_router(device_link.v1_router)
    made = device_keys.create(
        linked_servers.account_of(session),
        "App",
        None,
        scopes=("control", "library"),
        login={"server_type": "subsonic", "url": main_server.url, "credential": MAIN_LOGIN},
    )
    headers = {server_link.KEY_HEADER: made["key"]}
    with TestClient(app, headers=headers) as client:
        yield client


def test_an_apps_key_follows_what_is_linked(browser, app, other_server):
    def ids():
        listed = app.get("/device-link/v1/library/playlists").json()["items"]
        return [playlist["id"] for playlist in listed]

    assert ids() == ["5"]
    key = _link(browser, other_server.url).json()["key"]
    assert ids() == ["5", f"srv:{key}:5"]
    cover = app.get(f"/device-link/v1/library/cover/srv:{key}:al-7")
    assert cover.content == b"other:al-7"
    browser.delete(f"/linked-servers/{key}")
    assert ids() == ["5"]
    assert app.get(f"/device-link/v1/library/albums/srv:{key}:7").status_code == 404


def test_a_linked_login_gone_bad_is_not_the_keys_fault(app, key, other_server):
    other_server.token = "changed"
    assert app.get(f"/device-link/v1/library/albums/srv:{key}:7").status_code == 502


def test_playing_from_a_server_that_is_gone_is_no_crash(app, key, other_server, monkeypatch):
    monkeypatch.setattr(server_link, "AVAILABLE", False)

    def play(album):
        body = {
            "type": "play_album",
            "album_id": album,
            "devices": [{"type": "sonos", "name": "room A"}],
        }
        return app.post("/device-link/v1/player/commands", json=body).status_code

    assert play("srv:aaaa:7") == 404
    other_server.token = "changed"
    assert play(f"srv:{key}:7") == 502
