"""Tests for core/take_in.py, routes/take_in.py and routes/library_take_in.py:
music on a linked server read for Beacon's own library, and its files handed
to the library, which fetches them back through connect."""

import json
from unittest.mock import MagicMock

import httpx
import pytest

from core import linked_servers, take_in
from core.linked_servers import LinkedServer
from media import linked_bridge
from routes import library_take_in

# A session signed in to the library, and the library itself stood in for.
from tests.test_own_library import library_api, own_library  # noqa: F401

LIBRARY = "http://127.0.0.1:7072"
TOKEN = "library-secret"


def song(id, **extra):
    return {"id": id, "title": f"T{id}", "artist": "A", "album": "X", "duration": 100, **extra}


class FakeServer:
    """A linked server through Subsonic: albums, artists and songs by id,
    and whether it lets the account download."""

    def __init__(self, albums=None, artists=None, songs=None, download=True):
        self.albums, self.artists, self.songs = albums or {}, artists or {}, songs or {}
        self.download = download
        self.asked: list[tuple[str, dict]] = []

    async def ask(self, linked, endpoint, params):
        params = dict(params)
        self.asked.append((endpoint, params))
        if endpoint == "getUser":
            return {"user": {"username": params["username"], "downloadRole": self.download}}
        table = {"getAlbum": self.albums, "getArtist": self.artists, "getSong": self.songs}[
            endpoint
        ]
        kind = endpoint.removeprefix("get").lower()
        return {kind: table[params["id"]]}


@pytest.fixture
def server(monkeypatch):
    def use(**kwargs):
        fake = FakeServer(**kwargs)
        monkeypatch.setattr(linked_bridge, "ask", fake.ask)
        return fake

    return use


# ── reading what was asked for ──────────────────────────────────────────────


async def test_artists_albums_and_songs_are_read_as_their_songs_each_once(server):
    album = {
        "id": "al1",
        "artist": "The Band",
        "year": 1999,
        "coverArt": "al-al1",
        "song": [
            song("s1", suffix="flac", size=1234, isrc="GB1", track=1, discNumber=1),
            song("s2", suffix="mp3", coverArt="mf-s2"),
        ],
    }
    server(
        artists={"ar1": {"id": "ar1", "album": [{"id": "al1"}]}},
        albums={"al1": album},
        songs={
            "s3": song("s3", displayAlbumArtist="Them", year=2001, suffix="ogg"),
            "s4": song("s4", albumArtists=[{"id": "x", "name": "Those"}]),
        },
    )

    got = await take_in.read(
        object(),
        *take_in.ids_of(
            "friend",
            ["srv:friend:ar1"],
            ["srv:friend:al1"],
            ["srv:friend:s3", "srv:friend:s1", "srv:friend:s4"],
        ),
    )

    assert [s["ref"] for s in got] == ["s1", "s2", "s3", "s4"]
    s1 = got[0]
    assert (s1["albumArtist"], s1["year"], s1["suffix"], s1["size"], s1["coverArt"]) == (
        "The Band",
        1999,
        "flac",
        1234,
        "al-al1",
    )
    assert (s1["isrc"], s1["track"], s1["disc"], s1["duration"]) == (["GB1"], 1, 1, 100.0)
    # A song's own cover before its album's; its own album artist and year.
    assert got[1]["coverArt"] == "mf-s2"
    assert (got[2]["albumArtist"], got[2]["year"]) == ("Them", 2001)
    assert got[3]["albumArtist"] == "Those"
    # Marks are moving in's business, not the library's here.
    assert "starredAt" not in s1


async def test_more_songs_than_one_request_takes_are_refused(server, monkeypatch):
    monkeypatch.setattr(take_in, "MAX_SONGS", 2)
    server(albums={"al": {"song": [song("1"), song("2"), song("3")]}})
    with pytest.raises(take_in.TooMany):
        await take_in.read(object(), [], ["al"], [])


@pytest.mark.parametrize("item", ["srv:other:al9", "al9", "srv:friend:"])
def test_an_id_of_another_server_is_refused_not_left_out(item):
    with pytest.raises(ValueError):
        take_in.ids_of("friend", [], ["srv:friend:al1", item], [])


async def test_whether_a_server_hands_out_files_is_asked_of_it(server):
    fake = server(download=False)
    linked = MagicMock(username="thomas")
    assert await take_in.may_download(linked) is False
    assert fake.asked == [("getUser", {"username": "thomas"})]
    fake.download = True
    assert await take_in.may_download(linked) is True


# ── the app's routes ────────────────────────────────────────────────────────


@pytest.fixture
def linked(own_library):  # noqa: F811
    friend = MagicMock(username="thomas")
    friend.link.name = "Friend's server"
    own_library.media.linked = {"friend": friend}
    return own_library


def test_a_download_reads_the_server_and_asks_the_library(client, linked, library_api, server):  # noqa: F811
    calls, answers = library_api
    server(albums={"al1": {"artist": "B", "song": [song("s1", suffix="flac", size=10)]}})
    answers.append(httpx.Response(200, json={"songs": 1, "fetched": 1, "download": "d1"}))

    r = client.post(
        "/own-library/take-in",
        json={"server": "friend", "library": 2, "albums": ["srv:friend:al1"]},
    )

    assert r.status_code == 200, r.text
    assert r.json()["download"] == "d1"
    [call] = calls
    assert call["url"] == f"{LIBRARY}/library/v1/take-in"
    sent = json.loads(call["content"])
    assert (sent["library"], sent["server"], sent["serverName"]) == (2, "friend", "Friend's server")
    assert [(s["ref"], s["suffix"], s["albumArtist"]) for s in sent["songs"]] == [
        ("s1", "flac", "B")
    ]

    # One of the main server's ids, which could name anything there.
    r = client.post(
        "/own-library/take-in", json={"server": "friend", "library": 2, "albums": ["al1"]}
    )
    assert (r.status_code, r.json()["detail"]) == (400, "not_of_this_server")
    assert len(calls) == 1


def test_a_server_that_does_not_allow_downloads_is_not_read(client, linked, library_api, server):  # noqa: F811
    calls, _ = library_api
    fake = server(download=False, albums={"al1": {"song": [song("s1")]}})

    r = client.post(
        "/own-library/take-in",
        json={"server": "friend", "library": 1, "albums": ["srv:friend:al1"]},
    )

    assert r.status_code == 403 and r.json()["detail"] == "downloads_not_allowed"
    assert [e for e, _ in fake.asked] == ["getUser"]
    assert calls == []


def test_what_cannot_be_taken_in_is_said(client, linked, library_api, server):  # noqa: F811
    calls, answers = library_api
    server(albums={"empty": {"song": []}, "al1": {"song": [song("s1")]}})

    def check(server, album):
        return client.post(
            "/own-library/take-in",
            json={"library": 1, "server": server, "albums": [f"srv:{server}:{album}"]},
        )

    assert check("nobody", "al1").json()["detail"] == "unknown_server"
    assert check("friend", "empty").json()["detail"] == "nothing_found"
    assert check("friend", "gone").json()["detail"] == "server_unreadable"
    assert calls == []
    # The library's own refusals, by their key.
    answers.append(httpx.Response(409, json={"error": "no_space"}))
    r = check("friend", "al1")
    assert (r.status_code, r.json()["detail"]) == (409, "no_space")
    answers.append(httpx.Response(503, json={"error": "unavailable"}))
    r = check("friend", "al1")
    assert (r.status_code, r.json()["detail"]) == (503, "unavailable")


def test_only_a_session_on_the_own_library_takes_music_in(client, default_session):
    r = client.post("/own-library/take-in", json={"server": "x", "library": 1})
    assert r.status_code == 404 and r.json()["detail"] == "not_own_library"


def test_sources_say_which_servers_hand_out_files(client, own_library, monkeypatch):  # noqa: F811
    own_library.media.linked = {
        "yes": MagicMock(username="a"),
        "no": MagicMock(username="b"),
        "dead": MagicMock(username="c"),
    }

    async def ask(linked, endpoint, params):
        if linked.username == "c":
            raise httpx.ConnectError("down")
        return {"user": {"downloadRole": linked.username == "a"}}

    monkeypatch.setattr(linked_bridge, "ask", ask)

    r = client.get("/own-library/take-in/sources")

    assert r.json() == {"servers": {"yes": True, "no": False, "dead": False}}


def test_how_far_a_download_got_is_the_librarys_own_api(client, own_library, library_api):  # noqa: F811
    calls, _ = library_api
    client.get("/own-library/take-in/d1")
    assert [c["url"] for c in calls] == [f"{LIBRARY}/library/v1/take-in/d1"]


# ── the files, for the library ──────────────────────────────────────────────


class Files(tuple):
    """upstream, seen, accounts; and the linked server's client, and
    whether it hands out files."""

    def __new__(cls, *items, client, allowed):
        made = super().__new__(cls, items)
        made.client, made.allowed = client, allowed
        return made


@pytest.fixture
def files(monkeypatch):
    """The library's routes with an account `ann` that linked `friend`, whose
    files come from `upstream` (url -> response)."""
    monkeypatch.setenv("BEACON_OWN_LIBRARY", "1")
    monkeypatch.setenv("BEACON_LIBRARY_URL", LIBRARY)
    monkeypatch.setenv("BEACON_LIBRARY_TOKEN", TOKEN)
    accounts = []

    def stored_for(account):
        accounts.append(account)
        if account != ("subsonic", LIBRARY, "ann"):
            return []
        return [
            LinkedServer(
                key="friend",
                name="Friend",
                server_type="subsonic",
                url="https://friend.example",
                credential="x",
            )
        ]

    client = MagicMock()
    client.get_download_url = lambda ref: f"https://gate/download/{ref}"
    client.get_cover_art_url = lambda id, internal, size: f"https://gate/cover/{id}?size={size}"
    client.auth_headers = lambda: {"x-auth": "secret"}
    monkeypatch.setattr(linked_servers, "stored_for", stored_for)
    monkeypatch.setattr(linked_servers, "build", lambda server: client)
    monkeypatch.setattr(linked_servers, "_address_allowed", lambda url: True)

    allowed = {"friend": True}

    async def may_download(linked):
        return allowed["friend"]

    monkeypatch.setattr(take_in, "may_download", may_download)
    monkeypatch.setattr(library_take_in, "_allowed", {})

    upstream: dict[str, httpx.Response] = {}
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        return upstream[str(request.url)]

    monkeypatch.setattr(
        linked_bridge, "_client", httpx.AsyncClient(transport=httpx.MockTransport(handler))
    )
    return Files(upstream, seen, accounts, client=client, allowed=allowed)


def fetch(client, kind="song", user="ann", id="s1", token=TOKEN):
    headers = {"X-Library-Token": token} if token is not None else {}
    return client.get(
        f"/library-take-in/{kind}",
        params={"user": user, "server": "friend", "id": id},
        headers=headers,
    )


def test_the_library_gets_the_original_file_with_its_length(client, files):
    upstream, seen, accounts = files
    body = b"fLaC" + b"\0" * 5000
    upstream["https://gate/download/s1"] = httpx.Response(
        200, content=body, headers={"content-type": "audio/flac"}
    )

    r = fetch(client)

    assert r.status_code == 200
    assert r.content == body
    assert r.headers["content-length"] == str(len(body))
    assert r.headers["content-type"] == "audio/flac"
    # As the account of that name on the library, with the server's login.
    assert accounts == [("subsonic", LIBRARY, "ann")]
    assert seen[0].headers["x-auth"] == "secret"


@pytest.mark.parametrize(
    "answer, status",
    [
        (httpx.Response(403), 403),
        # A Navidrome with downloads off: an error document, not a file.
        (httpx.Response(200, json={"subsonic-response": {"error": {"code": 50}}}), 403),
        (httpx.Response(200, json={"subsonic-response": {"error": {"code": 70}}}), 404),
        (httpx.Response(404), 404),
        (httpx.Response(500), 502),
        # Never a page, whatever comes back.
        (httpx.Response(200, text="<html>", headers={"content-type": "text/html"}), 502),
    ],
)
def test_what_is_no_file_is_not_passed_on(client, files, answer, status):
    upstream, _, _ = files
    upstream["https://gate/download/s1"] = answer
    r = fetch(client)
    assert r.status_code == status
    assert b"<html>" not in r.content


def test_a_cover_comes_large_and_without_a_length(client, files):
    upstream, _, _ = files
    upstream["https://gate/cover/al-1?size=1200"] = httpx.Response(
        200, content=b"\x89PNG", headers={"content-type": "image/png", "content-length": "99"}
    )
    r = fetch(client, kind="cover", id="al-1")
    assert r.status_code == 200 and r.content == b"\x89PNG"
    # Plex gets its covers' lengths wrong.
    assert r.headers.get("content-length") in (None, "4")


@pytest.mark.parametrize("kind", ["image/jpeg; charset=binary", "image/jpg", "IMAGE/PNG"])
def test_a_cover_type_is_read_without_its_parameters(client, files, kind):
    upstream, _, _ = files
    upstream["https://gate/cover/al-1?size=1200"] = httpx.Response(
        200, content=b"\xff\xd8", headers={"content-type": kind}
    )
    assert fetch(client, kind="cover", id="al-1").status_code == 200


@pytest.mark.parametrize(
    "kind", ["image/svg+xml", "image/x-anything", "text/html", "image/jpegx", "image/pngfoo"]
)
def test_a_cover_is_a_picture_the_library_can_show(client, files, kind):
    """SVG carries script; the library would refuse anything else anyway."""
    upstream, _, _ = files
    upstream["https://gate/cover/al-1?size=1200"] = httpx.Response(
        200, content=b"<svg onload=alert(1)>", headers={"content-type": kind}
    )
    r = fetch(client, kind="cover", id="al-1")
    assert r.status_code == 502 and b"<svg" not in r.content


def test_only_the_library_fetches_and_only_its_accounts_servers(client, files):
    from core.auth import TOKEN as CONNECT_TOKEN

    for token in (None, "wrong", CONNECT_TOKEN):
        assert fetch(client, token=token).status_code == 401
    assert fetch(client, user="bob").status_code == 404


def test_without_the_own_library_there_is_no_such_route(client, files, monkeypatch):
    monkeypatch.delenv("BEACON_OWN_LIBRARY")
    assert fetch(client).status_code == 404


def test_a_song_queued_before_downloads_were_switched_off_is_refused(client, files, monkeypatch):
    upstream, seen, _ = files
    upstream["https://gate/download/s1"] = httpx.Response(
        200, content=b"fLaC", headers={"content-type": "audio/flac"}
    )
    assert fetch(client).status_code == 200
    files.allowed["friend"] = False
    # A yes is held a minute, then asked again.
    assert fetch(client).status_code == 200
    monkeypatch.setattr(library_take_in, "_ALLOWED_SECONDS", -1)
    assert fetch(client).status_code == 403
    assert fetch(client, kind="cover", id="al-1").status_code == 403
    assert len(seen) == 2


def test_a_no_is_not_held(client, files):
    """The library takes a refusal as final: switched on a moment later,
    the next song is not refused from memory."""
    upstream, _, _ = files
    upstream["https://gate/download/s1"] = httpx.Response(
        200, content=b"fLaC", headers={"content-type": "audio/flac"}
    )
    files.allowed["friend"] = False
    assert fetch(client).status_code == 403
    assert fetch(client).status_code == 403
    files.allowed["friend"] = True
    assert fetch(client).status_code == 200


@pytest.mark.parametrize(
    "error, status",
    [
        (httpx.HTTPStatusError("gone", request=None, response=httpx.Response(404)), 404),
        (httpx.HTTPStatusError("no", request=None, response=httpx.Response(401)), 403),
        (httpx.HTTPStatusError("bad", request=None, response=httpx.Response(500)), 502),
        (httpx.ConnectError("down"), 502),
    ],
)
def test_plex_looking_the_file_up_fails_in_words(client, files, error, status):
    def lookup(ref):
        raise error

    files.client.get_download_url = lookup
    assert fetch(client).status_code == status


def test_a_redirect_is_not_followed_with_the_login(client, files):
    upstream, seen, _ = files
    upstream["https://gate/download/s1"] = httpx.Response(
        302, headers={"location": "https://elsewhere.example/file"}
    )
    assert fetch(client).status_code == 502
    assert [str(r.url) for r in seen] == ["https://gate/download/s1"]
