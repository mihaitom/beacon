"""Tests for routes/downloads.py and core/zip_stream.py: music saved to the
listener's own device, one song as it is, several as a ZIP."""

import io
import zipfile
from unittest.mock import MagicMock

import httpx
import pytest

from core import zip_stream
from media import linked_bridge
from media.subsonic import SubsonicClient
from routes import downloads

MAIN = "http://main.example"
FRIEND = "http://friend.gate"


def song(id, title, **extra):
    return {
        "id": id,
        "title": title,
        "artist": "Band",
        "album": "First",
        "suffix": "flac",
        "duration": 100,
        **extra,
    }


class Servers:
    """A main and a linked server, through the calls connect makes of them."""

    def __init__(self):
        self.songs: dict[str, dict] = {}
        self.albums: dict[str, dict] = {}
        self.files: dict[str, bytes | int] = {}
        self.allowed = {MAIN: True, FRIEND: True}
        self.fetched: list[str] = []

    async def ask(self, media, endpoint, params):
        wanted = dict(params)
        if endpoint == "getUser":
            return {"user": {"downloadRole": self.allowed[media.internal_url]}}
        if endpoint == "getAlbum":
            return {"album": self.albums[wanted["id"]]}
        return {"song": self.songs[wanted["id"]]}

    def answer(self, request: httpx.Request) -> httpx.Response:
        assert request.url.path == "/rest/download.view"
        item = request.url.params["id"]
        self.fetched.append(f"{request.url.scheme}://{request.url.host}/{item}")
        content = self.files.get(item, 404)
        if isinstance(content, int):
            return httpx.Response(content)
        return httpx.Response(200, content=content, headers={"content-type": "audio/flac"})


@pytest.fixture
def servers(default_session, monkeypatch):
    fake = Servers()
    main = SubsonicClient(MAIN, credential="u=thomas&t=abc&s=xyz")
    friend = SubsonicClient(FRIEND, credential="u=guest&t=abc&s=xyz")
    friend.link = MagicMock()
    main.linked = {"friend": friend}
    default_session.media = main
    http = httpx.AsyncClient(transport=httpx.MockTransport(fake.answer))
    monkeypatch.setattr(linked_bridge, "ask", fake.ask)
    monkeypatch.setattr(linked_bridge, "_get_client", lambda: http)
    monkeypatch.setattr(downloads, "get_client", lambda: http)
    monkeypatch.setattr(downloads, "_downloads", {})
    return fake


def fetch(client, **asked) -> httpx.Response:
    r = client.post("/downloads", json=asked)
    assert r.status_code == 200, r.text
    return client.get(f"/downloads/{r.json()['download']}")


def unzipped(response) -> dict[str, bytes]:
    with zipfile.ZipFile(io.BytesIO(response.content)) as archive:
        assert archive.testzip() is None
        return {name: archive.read(name) for name in archive.namelist()}


def test_one_song_comes_as_its_own_file(client, servers):
    servers.songs["s1"] = song("s1", "Über/All")
    servers.files["s1"] = b"flac bytes"

    r = fetch(client, songs=["s1"])

    assert r.content == b"flac bytes"
    assert r.headers["content-length"] == "10"
    assert r.headers["content-disposition"] == (
        "attachment; filename*=UTF-8''Band%20-%20%C3%9Cber_All.flac"
    )


def test_an_album_comes_as_a_zip_of_its_folder(client, servers):
    servers.albums["al"] = {
        "id": "al",
        "year": 1999,
        "song": [
            song("s1", "One", track=1, discNumber=1),
            song("s2", "One", track=1, discNumber=2),
        ],
    }
    servers.files = {"s1": b"a" * 70_000, "s2": b"b"}

    r = fetch(client, albums=["al"], name="Band - First")

    assert r.headers["content-type"] == "application/zip"
    assert "Band%20-%20First.zip" in r.headers["content-disposition"]
    assert unzipped(r) == {
        "First (1999)/1-01 One.flac": b"a" * 70_000,
        "First (1999)/2-01 One.flac": b"b",
    }


def test_songs_of_several_servers_come_from_each_and_keep_their_names_apart(client, servers):
    servers.songs = {"s1": song("s1", "Same"), "x1": song("x1", "same")}
    servers.files = {"s1": b"main", "x1": b"friend"}

    r = fetch(client, songs=["s1", "srv:friend:x1"])

    assert unzipped(r) == {"Band - Same.flac": b"main", "Band - same (2).flac": b"friend"}
    assert servers.fetched == [f"{MAIN}/s1", f"{FRIEND}/x1"]


def test_a_song_not_handed_out_is_named_and_the_rest_comes(client, servers):
    servers.songs = {"s1": song("s1", "Here"), "s2": song("s2", "Gone")}
    servers.files = {"s1": b"main"}

    files = unzipped(fetch(client, songs=["s2", "s1"]))

    assert files == {"Band - Here.flac": b"main", "not-downloaded.txt": b"Band - Gone.flac"}


def test_a_server_that_allows_no_downloads_is_refused(client, servers):
    servers.songs["x1"] = song("x1", "Mine")
    servers.allowed[FRIEND] = False

    r = client.post("/downloads", json={"songs": ["srv:friend:x1"]})

    assert (r.status_code, r.json()["detail"]) == (403, "downloads_not_allowed")
    assert client.get("/downloads/sources").json() == {"servers": {"": True, "friend": False}}


@pytest.mark.parametrize(
    "asked, status, detail",
    [
        ({"songs": ["ext:a:b"]}, 400, "downloads_not_allowed"),
        ({"songs": ["srv:other:x1"]}, 404, "unknown_server"),
        ({}, 404, "nothing_found"),
    ],
)
def test_what_cannot_be_downloaded_is_said_why(client, servers, asked, status, detail):
    r = client.post("/downloads", json=asked)
    assert (r.status_code, r.json()["detail"]) == (status, detail)


def test_a_download_is_its_sessions_alone_and_not_for_ever(client, servers, monkeypatch):
    servers.songs["s1"] = song("s1", "One")
    servers.files["s1"] = b"x"
    made = client.post("/downloads", json={"songs": ["s1"]}).json()["download"]
    held = downloads._downloads[made]

    held.session = "somebody-else"
    assert client.get(f"/downloads/{made}").status_code == 204
    held.session = "default"
    assert client.get(f"/downloads/{made}").status_code == 200
    # Browsers may ask twice.
    assert client.get(f"/downloads/{made}").status_code == 200
    held.until = 0
    assert client.get(f"/downloads/{made}").status_code == 204


@pytest.mark.parametrize(
    "text, name",
    [("..", "_"), ("a/b\\c:d", "a_b_c_d"), ("Vol. 1.", "Vol. 1"), ("", "_"), ("ü" * 200, "ü" * 90)],
)
def test_names_fit_any_file_system(text, name):
    assert downloads.file_name(text) == name


async def test_a_file_that_breaks_off_ends_the_zip_unfinished():
    closed = []

    async def broken():
        try:
            yield b"half"
            raise httpx.ReadError("gone")
        finally:
            closed.append(True)

    async def files():
        yield "a.flac", 100, broken()

    sent = b""
    with pytest.raises(httpx.ReadError):
        async for piece in zip_stream.stream(files()):
            sent += piece
    assert closed and not zipfile.is_zipfile(io.BytesIO(sent))


async def test_the_main_server_is_asked_through_its_own_client(monkeypatch):
    media = SubsonicClient(MAIN, credential="u=thomas&t=abc&s=xyz")
    monkeypatch.setattr(media, "_get", lambda endpoint, **p: {"asked": (endpoint, p)})
    answer = await linked_bridge.ask(media, "getUser", [("username", "thomas")])
    assert answer == {"asked": ("getUser.view", {"username": "thomas"})}
