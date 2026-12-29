"""Tests for routes/tagging.py and core/cover_art.py: who may ask, what is
passed on to MusicBrainz, AcoustID and the library, and how each refuses."""

# ruff: noqa: F811 - the shared fixtures imported below are named as parameters

import base64
import json
from types import SimpleNamespace

import httpx
import pytest
from fastapi import HTTPException

from core import acoustid, cover_art, mb_ask, recommendations
from routes import tagging
from routes.own_library import NOT_OWN_LIBRARY, UNREACHABLE

# A session signed in to the library, and the library itself stood in for.
from tests.test_own_library import library_api, own_library  # noqa: F401
from tests.test_shop_releases import itunes_album, itunes_song, sold  # noqa: F401
from tests.test_song_match import forget_recordings
from tests.test_tag_match import GROUP, RELEASE, hit, musicbrainz, release, uid  # noqa: F401

URL = "/own-library/tagging"
FILES = [{"id": "s1", "title": "Harbour", "album": "Low Tide", "track": "1", "duration": 200}]
JPEG = b"\xff\xd8\xff\xe0 a picture"
PNG = b"\x89PNG\r\n\x1a\n a picture"

ROUTES = [
    ("POST", "/match", {"files": FILES}),
    ("POST", "/release", {"files": FILES, "release": RELEASE}),
    ("POST", "/fit", {"files": FILES, "release": RELEASE}),
    ("POST", "/listen", {"songs": ["s1"]}),
    ("POST", "/songs", {"files": FILES, "sounds": {}}),
    ("POST", "/songs/search", {"title": "Harbour"}),
    ("POST", "/cover", {"release": RELEASE}),
    ("POST", "/cover-preview", {"release": RELEASE}),
    ("GET", "/acoustid", None),
    ("POST", "/edition-cover", {"release": RELEASE}),
    ("POST", "/acoustid", {}),
    ("DELETE", "/acoustid", None),
]


def sound(*recordings):
    return {"id": uid(5), "sure": True, "songs": [{"id": id} for id in recordings]}


@pytest.fixture
def outside(monkeypatch):
    """Fails the test when anything outside is asked."""

    async def asked(*args, **kwargs):
        raise AssertionError("asked outside")

    monkeypatch.setattr(recommendations, "mb_get", asked)
    monkeypatch.setattr(acoustid, "_ask", asked)
    monkeypatch.setattr(cover_art, "_get", asked)


# ── who may ─────────────────────────────────────────────────────────────────


@pytest.mark.parametrize(("method", "path", "body"), ROUTES)
def test_only_for_administrators_of_the_library(
    client, own_library, library_api, outside, method, path, body
):
    calls, answers = library_api
    acoustid._save("", {"key": "user-key", "state": "linked"})
    answers.append(httpx.Response(403, json={"error": "not_admin"}))
    r = client.request(method, URL + path, json=body)
    assert (r.status_code, r.json()["detail"]) == (403, "not_admin")
    assert [c["url"].rsplit("/v1/")[1] for c in calls] == ["settings"]
    assert acoustid._load("")["key"] == "user-key"


@pytest.mark.parametrize(("method", "path", "body"), ROUTES)
def test_only_for_beacons_own_library(client, own_library, library_api, method, path, body):
    own_library.media.server_software = "navidrome"
    r = client.request(method, URL + path, json=body)
    assert (r.status_code, r.json()["detail"]) == (404, NOT_OWN_LIBRARY)
    assert library_api[0] == []


def test_a_library_that_does_not_answer(client, own_library, library_api, outside):
    library_api[1].append(httpx.ConnectError("down"))
    r = client.post(f"{URL}/match", json={"files": FILES})
    assert (r.status_code, r.json()["detail"]) == (502, UNREACHABLE)


# ── MusicBrainz ─────────────────────────────────────────────────────────────


def test_match_and_release(client, own_library, library_api, musicbrainz):
    asked, answers = musicbrainz
    answers[f"release/{RELEASE}"] = release()
    link = f"https://musicbrainz.org/release/{RELEASE}"

    r = client.post(f"{URL}/match", json={"files": FILES, "release": link})
    assert [c["id"] for c in r.json()["candidates"]] == [RELEASE]

    body = {"files": FILES, "release": link, "sounds": {"s1": sound("junk", uid(1002))}}
    r = client.post(f"{URL}/release", json=body).json()
    assert set(r) == {"release", "tracks", "pairs", "fields", "there"}
    assert r["pairs"]["s1"]["track"] == uid(2)
    assert r["fields"]["s1"]["title"] == ["Lanterns"]
    assert r["pairs"]["s1"]["fit"] == "length"

    fits = client.post(f"{URL}/fit", json=body).json()
    assert fits == {"files": 1, "fits": 0, "off": 1}

    r = client.post(f"{URL}/release", json={**body, "chosen": {"s1": None}}).json()
    assert (r["pairs"]["s1"]["track"], r["fields"]["s1"]) == (None, {})
    # Asked for once, for all of them.
    assert len(asked) == 1


def test_an_edition_says_which_songs_are_there(client, own_library, library_api, musicbrainz):
    calls, answers = library_api
    musicbrainz[1][f"release/{RELEASE}"] = release()

    def song(id, disc, track, release_track=""):
        about = {"id": id, "title": id, "path": f"{id}.mp3", "duration": 200}
        return about | {"disc": disc, "track": track, "releaseTrack": release_track}

    # By its id though the number is another, by its number, a second file
    # of one, and one the edition has no track for.
    songs = [song("a", 1, 9, uid(2)), song("b", 0, 1), song("c", 1, 1), song("d", 7, 7)]
    answers += [httpx.Response(200, json={}), httpx.Response(200, json={"songs": songs})]
    body = {"files": FILES, "release": RELEASE, "beside": ["s2"]}
    there = client.post(f"{URL}/release", json=body).json()["there"]
    assert {track: song["id"] for track, song in there.items()} == {uid(2): "a", uid(1): "b"}
    assert there[uid(1)] == {"id": "b", "title": "b", "path": "b.mp3", "duration": 200}
    assert json.loads(calls[1]["content"]) == {
        "songs": ["s1"],
        "library": 0,
        "release": RELEASE,
        "without": ["s1", "s2"],
    }

    answers += [httpx.Response(200, json={}), httpx.Response(500)]
    assert client.post(f"{URL}/release", json=body).json()["there"] == {}


def test_the_librarys_preferences_order_the_matches(client, own_library, library_api, musicbrainz):
    calls, answers = library_api
    kept = {"types": ["EP"], "avoidTypes": [], "countries": []}
    answers.append(httpx.Response(200, json={"externalInfo": True, "tagPreferences": kept}))
    musicbrainz[1]["release"] = {
        "releases": [
            {"id": uid(n), "title": "Low Tide", "release-group": {"primary-type": type}}
            for n, type in ((1, "Album"), (2, "EP"))
        ]
    }
    r = client.post(f"{URL}/match", json={"files": FILES})
    assert [c["id"] for c in r.json()["candidates"]] == [uid(2), uid(1)]
    # The question who is an administrator brought them along.
    assert [call["url"].rsplit("/", 1)[-1] for call in calls] == ["settings", "editions"]


async def test_many_editions_are_asked_about_in_parts(monkeypatch):
    asked = []

    async def library(_session, _method, _path, body):
        assert len(body) < 1 << 20
        asked.append(json.loads(body))
        some = asked[-1]["releases"][:1] + ["both"]
        return {"editions": [{"release": id, "songs": 2} for id in some]}

    monkeypatch.setattr(tagging, "_ask_library", library)
    releases = [uid(n) for n in range(27_000)]
    there = await tagging._library_of(None, [])(releases, [])
    assert [id for part in asked for id in part["releases"]] == releases
    assert sorted(edition.release for edition in there) == [
        *sorted(part["releases"][0] for part in asked),
        "both",
    ]


def test_a_match_says_what_the_library_has_of_it(client, own_library, library_api, musicbrainz):
    calls, answers = library_api
    musicbrainz[1]["release"] = {"releases": [hit(uid(1)), hit(uid(2))]}
    editions = [{"release": uid(2), "album": "al", "songs": 3}]
    answers += [httpx.Response(200, json={}), httpx.Response(200, json={"editions": editions})]
    found = client.post(f"{URL}/match", json={"files": FILES}).json()["candidates"]
    assert [(c["id"], c["there"]) for c in found] == [
        (uid(2), {"songs": 3, "completes": True}),
        (uid(1), None),
    ]
    asked = json.loads(calls[1]["content"])
    assert (sorted(asked["releases"]), asked["without"]) == ([uid(1), uid(2)], ["s1"])
    assert (asked["songs"], asked["library"]) == (["s1"], 0)

    # Not knowing it is no reason to show nothing.
    answers += [httpx.Response(200, json={}), httpx.Response(500)]
    found = client.post(f"{URL}/match", json={"files": FILES}).json()["candidates"]
    assert [c["there"] for c in found] == [None, None]


@pytest.mark.parametrize("path", ["/match", "/release"])
def test_songs_of_the_import_folder_say_where_they_go(
    client, own_library, library_api, musicbrainz, path
):
    calls, answers = library_api
    musicbrainz[1]["release"] = {"releases": [hit(RELEASE)]}
    musicbrainz[1][f"release/{RELEASE}"] = release()
    answers += [httpx.Response(200, json={}), httpx.Response(200, json={})]
    client.post(URL + path, json={"files": FILES, "release": RELEASE, "library": 2})
    assert json.loads(calls[1]["content"])["library"] == 2


async def test_songs_are_looked_up_with_those_of_their_library(monkeypatch):
    files = [SimpleNamespace(id=id) for id in ("a", "b", "c", "new")]

    async def library(_session, _method, path, body):
        assert (path, json.loads(body)) == ("tagging/libraries", {"songs": ["a", "b", "c", "new"]})
        return {"libraries": {"a": 1, "b": 2, "c": 1}}

    async def away(*_):
        raise HTTPException(status_code=502)

    monkeypatch.setattr(tagging, "_ask_library", library)
    parts = await tagging._by_library(None, files)
    assert [[f.id for f in part] for part in parts] == [["a", "c"], ["b"], ["new"]]
    monkeypatch.setattr(tagging, "_ask_library", away)
    assert await tagging._by_library(None, files) == [files]


@pytest.mark.parametrize("path", ["/match", "/release", "/fit"])
def test_how_musicbrainz_refuses(client, own_library, library_api, musicbrainz, path):
    asked, answers = musicbrainz
    body = {"files": FILES, "release": "../artist/x"}
    r = client.post(URL + path, json=body)
    assert (r.status_code, r.json()["detail"]) == (404, "release_not_found")
    assert asked == []

    body["release"] = RELEASE
    r = client.post(URL + path, json=body)
    assert (r.status_code, r.json()["detail"]) == (404, "release_not_found")

    answers[f"release/{RELEASE}"] = None
    r = client.post(URL + path, json=body)
    assert (r.status_code, r.json()["detail"]) == (502, "musicbrainz_unreachable")


@pytest.mark.parametrize(
    "body",
    [
        {"files": []},
        {"files": FILES * 501},
        {"files": [{"id": "x" * 201}]},
        {"files": [{"id": "s1", "duration": -1}]},
        {"files": FILES, "sounds": {"s1": {"songs": [{"id": RELEASE}] * 101}}},
    ],
)
def test_too_much_is_refused(client, own_library, library_api, outside, body):
    assert client.post(f"{URL}/match", json=body).status_code == 422


def test_an_endless_title_is_cut_not_refused(client, own_library, library_api, musicbrainz):
    asked, answers = musicbrainz
    answers["release"] = {"releases": []}
    files = [{"id": "s1", "title": "x" * 9000, "album": "y" * 9000, "track": None}]
    assert client.post(f"{URL}/match", json={"files": files}).json() == {"candidates": []}
    assert all(len(params["query"]) < 1200 for _, params in asked)


def test_songs_that_belong_to_no_album_together(client, own_library, library_api, musicbrainz):
    calls, library = library_api
    _, answers = musicbrainz
    on = {"position": 1, "track": [{"id": uid(1), "title": "Harbour", "length": 200_000}]}
    listed = {"id": RELEASE, "title": "Low Tide", "media": [on]}
    answers["recording"] = {"recordings": [{"id": uid(1001), "releases": [listed]}]}
    body = {"files": FILES, "sounds": {"s1": sound(uid(1001))}}
    editions = {"editions": [{"release": RELEASE, "album": "al", "songs": 3}]}
    there = {"path": "A/1.mp3", "disc": 1, "track": 1, "releaseTrack": uid(1)}
    body["beside"] = ["s1", "s2"]
    search = {"title": "Harbour", "duration": 200, "file": "s1", "beside": ["s2"]}
    for path, sent in (("/songs", body), ("/songs/search", search)):
        library += [
            httpx.Response(200, json=answer) for answer in ({}, editions, {"songs": [there]})
        ]
        found = client.post(URL + path, json=sent).json()["songs"]
        [song] = found["s1"]["songs"] if path == "/songs" else found
        [option] = song["options"]
        assert (option["release"], option["track"]) == (RELEASE, uid(1))
        assert option["there"] == {"songs": 3, "of": 0, "double": "A/1.mp3"}
        assert [json.loads(c["content"])["without"] for c in calls[-2:]] == [
            ["s1", "s2"],
            ["s1", "s2"],
        ]

    answers["recording"] = None
    forget_recordings()
    for path, sent in (("/songs", body), ("/songs/search", {"title": "Harbour"})):
        r = client.post(URL + path, json=sent)
        assert (r.status_code, r.json()["detail"]) == (502, "musicbrainz_unreachable")


def test_a_song_only_a_shop_knows(client, own_library, library_api, musicbrainz, sold, archive):
    calls, _ = library_api
    sold["songs"], sold["collections"] = [itunes_song(5, 50)], [itunes_album(50, artworkUrl100="")]
    search = {"title": "Harbour", "artist": "The Piers", "duration": 200, "country": "at"}
    r = client.post(f"{URL}/songs/search", json=search).json()
    [option] = r["songs"][0]["options"]
    assert (option["release"], option["source"]) == ("itunes:at:50", "itunes")
    assert r["musicbrainz"] is True
    assert ("itunes", "search at") in sold["asked"]

    body = {"files": FILES, "release": option["release"], "chosen": {"s1": option["track"]}}
    r = client.post(f"{URL}/release", json=body).json()
    assert (r["fields"]["s1"]["album"], r["there"]) == (["Low Tide"], {})
    # The library knows no such release.
    assert not [c for c in calls if "editions" in c["url"]]

    r = client.post(f"{URL}/cover", json={"release": option["release"]})
    assert (r.status_code, r.json()["detail"]) == (404, "no_cover")
    r = client.post(f"{URL}/release", json={**body, "release": "itunes:at:51"})
    assert (r.status_code, r.json()["detail"]) == (404, "shop_release_gone")
    sold["away"] = {"itunes": cover_art.itunes.ItunesError("busy")}
    r = client.post(f"{URL}/release", json={**body, "release": "itunes:at:52"})
    assert (r.status_code, r.json()["detail"]) == (502, "shop_unreachable")
    # A search that failed is no reason to have nothing from the others.
    r = client.post(f"{URL}/songs/search", json=search)
    assert (r.status_code, r.json()["songs"]) == (200, [])


# ── AcoustID ────────────────────────────────────────────────────────────────


@pytest.fixture
def heard(monkeypatch):
    """AcoustID by its calls' paths."""
    monkeypatch.setenv("ACOUSTID_CLIENT_KEY", "app-key")
    asked, answers = [], {}

    async def ask(path, user_key="", *, params=None, form=None):
        asked.append((path, user_key, form))
        answer = answers[path]
        if isinstance(answer, Exception):
            raise answer
        return answer

    monkeypatch.setattr(acoustid, "_ask", ask)
    return asked, answers


def test_listening(client, own_library, library_api, heard):
    calls, answers = library_api
    acoustid._save(own_library.account_server_url, {"key": "user-key", "state": "linked"})
    songs = [
        {"id": "s1", "fingerprint": "AQAB", "duration": 200},
        {"id": "s2", "fingerprint": "", "duration": 100},
    ]
    answers += [httpx.Response(200, json={}), httpx.Response(200, json={"songs": songs})]
    recording = {"id": uid(1001), "releases": [{"id": RELEASE}]}
    heard[1]["lookup"] = {"results": [{"id": uid(5), "score": 1.0, "recordings": [recording]}]}

    r = client.post(f"{URL}/listen", json={"songs": ["s1", "s2"]})

    songs = [{"id": uid(1001), "title": "", "artists": []}]
    assert r.json()["sounds"] == {
        "s1": {"id": uid(5), "sure": True, "songs": songs},
        "s2": {"id": "", "sure": False, "songs": []},
    }
    assert calls[1]["url"].endswith("/library/v1/tagging/fingerprints")
    assert json.loads(calls[1]["content"]) == {"songs": ["s1", "s2"]}
    # Kept by the library. That it has no answer here takes nothing away.
    assert calls[2]["url"].endswith("/library/v1/tagging/sounds")
    kept = json.loads(calls[2]["content"])["songs"]
    assert kept[0] == {"id": "s1", "duration": 200, "sound": r.json()["sounds"]["s1"]}
    assert [song["id"] for song in kept] == ["s1", "s2"]


def test_listening_to_more_songs_than_the_library_takes_at_once(
    client, own_library, library_api, heard
):
    calls, answers = library_api
    acoustid._save(own_library.account_server_url, {"key": "user-key", "state": "linked"})
    ids = [f"s{i}" for i in range(450)]
    songs = [{"id": id, "fingerprint": "", "duration": 100} for id in ids]
    answers += [httpx.Response(200, json={})]
    answers += [httpx.Response(200, json={"songs": songs[i : i + 200]}) for i in (0, 200, 400)]

    r = client.post(f"{URL}/listen", json={"songs": ids})

    assert list(r.json()["sounds"]) == ids
    asked = [json.loads(call["content"])["songs"] for call in calls[1:4]]
    assert [len(some) for some in asked] == [200, 200, 50]
    assert [id for some in asked for id in some] == ids


def test_listening_needs_a_key_before_the_library_works(client, own_library, library_api, heard):
    r = client.post(f"{URL}/listen", json={"songs": ["s1"]})
    assert (r.status_code, r.json()["detail"]) == (409, "acoustid_key_needed")
    assert len(library_api[0]) == 1


@pytest.mark.parametrize(
    ("failure", "status", "detail"),
    [
        (acoustid.Refused(21), 409, "acoustid_key_needed"),
        (acoustid.Unavailable("down"), 502, "acoustid_unreachable"),
    ],
)
def test_how_acoustid_refuses(client, own_library, library_api, heard, failure, status, detail):
    acoustid._save(own_library.account_server_url, {"key": "user-key", "state": "linked"})
    songs = [{"id": "s1", "fingerprint": "AQAB", "duration": 200}]
    library_api[1].extend(
        [httpx.Response(200, json={}), httpx.Response(200, json={"songs": songs})]
    )
    heard[1]["lookup"] = failure
    r = client.post(f"{URL}/listen", json={"songs": ["s1"]})
    assert (r.status_code, r.json()["detail"]) == (status, detail)


def test_the_key_is_entered_and_forgotten_but_never_told(client, own_library, library_api, heard):
    _, answers = heard
    assert client.get(f"{URL}/acoustid").json()["state"] == "unlinked"

    answers["user/link_status"] = {"key": {"state": "unknown"}}
    r = client.post(f"{URL}/acoustid", json={"key": "user-key"})
    assert (r.status_code, r.json()["detail"]) == (400, "acoustid_key_rejected")

    answers["user/link_status"] = {"key": {"state": "approved"}}
    r = client.post(f"{URL}/acoustid", json={"key": "user-key"})
    assert r.json() == {"state": "linked", "url": "", "code": ""}
    assert client.get(f"{URL}/acoustid").json() == r.json()
    assert client.delete(f"{URL}/acoustid").json()["state"] == "unlinked"

    answers["user/request_link"] = acoustid.Unavailable("down")
    r = client.post(f"{URL}/acoustid", json={})
    assert (r.status_code, r.json()["detail"]) == (502, "acoustid_unreachable")


# ── covers ──────────────────────────────────────────────────────────────────


@pytest.fixture
def archive(monkeypatch):
    """The Cover Art Archive by URL; what is not there is a 404."""
    asked: list[str] = []
    answers: dict[str, httpx.Response | Exception] = {}

    def handle(request):
        url = str(request.url)
        asked.append(url)
        answer = answers.get(url, httpx.Response(404))
        if isinstance(answer, Exception):
            raise answer
        return httpx.Response(answer.status_code, headers=answer.headers, content=answer.content)

    client = httpx.AsyncClient(transport=httpx.MockTransport(handle), follow_redirects=False)
    monkeypatch.setattr(cover_art, "_client", client)
    cover_art._editions.clear()
    cover_art._found.clear()
    return asked, answers


def art(kind, id, size):
    return f"https://coverartarchive.org/{kind}/{id}/front-{size}"


def to(url):
    return httpx.Response(307, headers={"location": url})


def test_a_cover_is_handed_to_the_library(client, own_library, library_api, archive):
    calls, library_answers = library_api
    library_answers += [httpx.Response(200, json={}), httpx.Response(200, json={"id": "c1"})]
    _, answers = archive
    stored = "https://ia800.us.archive.org/1/front.jpg"
    answers[art("release", RELEASE, 1200)] = to(stored)
    answers[stored] = httpx.Response(200, content=JPEG)
    answers[art("release", RELEASE, 250)] = httpx.Response(200, content=PNG)

    r = client.post(f"{URL}/cover", json={"release": RELEASE})

    small = base64.b64encode(PNG).decode()
    assert r.json() == {
        "id": "c1",
        "thumbnail": f"data:image/png;base64,{small}",
        "source": "archive",
    }
    assert calls[1]["url"].endswith("/library/v1/tagging/covers")
    assert calls[1]["content"] == JPEG


def test_an_editions_own_small_cover_or_none(client, own_library, library_api, archive):
    asked, answers = archive
    url = art("release", RELEASE, 250)

    # Away is not the same as none: it is asked again.
    answers[url] = httpx.Response(503)
    r = client.post(f"{URL}/edition-cover", json={"release": RELEASE})
    assert (r.status_code, r.json()["detail"]) == (502, "cover_unreachable")

    answers[url] = httpx.Response(200, content=PNG)
    small = f"data:image/png;base64,{base64.b64encode(PNG).decode()}"
    for _ in range(2):
        r = client.post(f"{URL}/edition-cover", json={"release": RELEASE})
        assert r.json() == {"thumbnail": small}
    assert asked == [url, url]

    # The album's cover would not tell this edition from the next.
    cover_art._editions.clear()
    del answers[url]
    r = client.post(f"{URL}/edition-cover", json={"release": RELEASE})
    assert r.json() == {"thumbnail": ""}
    assert asked == [url] * 3


async def test_the_albums_cover_where_the_edition_has_none(archive):
    asked, answers = archive
    answers[art("release-group", GROUP, 1200)] = httpx.Response(200, content=JPEG)
    assert await cover_art.front(RELEASE, GROUP) == (JPEG, "")
    assert asked[-1] == art("release-group", GROUP, 250)
    with pytest.raises(cover_art.NoCover):
        await cover_art.front(RELEASE)


@pytest.mark.parametrize(
    "location",
    [
        "http://archive.org/x.jpg",
        "https://archive.org.evil.example/x.jpg",
        "https://notarchive.org/x.jpg",
        "https://127.0.0.1/x.jpg",
        "https://archive.org@evil.example/x.jpg",
        "https://archive.org:8443/x.jpg",
    ],
)
async def test_a_redirect_elsewhere_is_not_followed(archive, location):
    asked, answers = archive
    answers[art("release", RELEASE, 1200)] = to(location)
    with pytest.raises(cover_art.Unavailable):
        await cover_art.front(RELEASE, GROUP)
    assert len(asked) == 1


async def test_redirects_come_to_an_end(archive):
    asked, answers = archive
    url = art("release", RELEASE, 1200)
    answers[url] = to(url)
    with pytest.raises(cover_art.Unavailable):
        await cover_art.front(RELEASE)
    assert len(asked) < 10


@pytest.mark.parametrize(
    "answer",
    [
        httpx.Response(200, content=b"<html>", headers={"content-type": "image/jpeg"}),
        httpx.Response(200, content=JPEG + b"x" * (20 << 20)),
        httpx.Response(503),
        httpx.ConnectError("down"),
    ],
)
async def test_what_is_no_cover_is_not_taken(archive, answer):
    archive[1][art("release", RELEASE, 1200)] = answer
    with pytest.raises(cover_art.Unavailable):
        await cover_art.front(RELEASE, GROUP)


def test_how_a_cover_is_refused(client, own_library, library_api, archive):
    asked, answers = archive

    def refused(release):
        r = client.post(f"{URL}/cover", json={"release": release})
        return r.status_code, r.json()["detail"]

    assert refused(RELEASE) == (404, "no_cover")
    answers[art("release", RELEASE, 1200)] = httpx.ConnectError("down")
    assert refused(RELEASE) == (502, "cover_unreachable")
    asked.clear()
    assert refused(f"{RELEASE}/../x") == (404, "release_not_found")
    assert asked == []


# ── covers from the shops ───────────────────────────────────────────────────

DEEZER_ART = "https://cdn-images.dzcdn.net/images/cover/abc"
ITUNES_ART = "https://is1-ssl.mzstatic.com/image/thumb/Music/x.png"


@pytest.fixture
def shops(monkeypatch):
    """What each shop's search finds, as (artist, title, picture); an
    exception instead for one that is away. The searches made are recorded."""
    found: dict = {"deezer": [], "itunes": []}
    asked: list[tuple] = []

    def answer(name, *args):
        asked.append((name, *args))
        if isinstance(found[name], Exception):
            raise found[name]
        return found[name]

    async def on_deezer(artist, title):
        return [
            {"artist": {"name": a}, "title": t, "cover_xl": p}
            for a, t, p in answer("deezer", artist, title)
        ]

    async def on_itunes(artist, title, country):
        return [
            {"artistName": a, "collectionName": t, "artworkUrl100": p}
            for a, t, p in answer("itunes", artist, title, country)
        ]

    monkeypatch.setattr(cover_art.deezer, "search_albums", on_deezer)
    monkeypatch.setattr(cover_art.itunes, "search_albums", on_itunes)
    return found, asked


def deezer_art(size, picture=DEEZER_ART):
    return f"{picture}/{size}x{size}-000000-80-0-0.jpg"


def itunes_art(size):
    return f"{ITUNES_ART}/{size}x{size}bb.jpg"


async def look():
    return await cover_art.find(RELEASE, GROUP, "Alpha", "One", "de")


@pytest.mark.parametrize("archive_answer", [None, httpx.ConnectError("down")])
async def test_deezer_steps_in_for_the_archive(archive, shops, archive_answer):
    if archive_answer:
        archive[1][art("release", RELEASE, 1200)] = archive_answer
    shops[0]["deezer"] = [("Alpha", "One", deezer_art(1000))]
    archive[1][deezer_art(1000)] = httpx.Response(200, content=JPEG)
    archive[1][deezer_art(250)] = httpx.Response(200, content=PNG)
    cover, thumbnail, source = await look()
    assert (cover, source) == (JPEG, "deezer")
    assert thumbnail.startswith("data:image/png")
    assert [name for name, *_ in shops[1]] == ["deezer"]


@pytest.mark.parametrize("deezer_answer", [[], cover_art.deezer.DeezerError("closed")])
async def test_itunes_steps_in_for_deezer(archive, shops, deezer_answer):
    shops[0]["deezer"] = deezer_answer
    shops[0]["itunes"] = [("Alpha", "One", itunes_art(100))]
    archive[1][itunes_art(1200)] = httpx.Response(200, content=PNG)
    assert await look() == (PNG, "", "itunes")
    assert shops[1][-1] == ("itunes", "Alpha", "One", "de")


@pytest.mark.parametrize("source", ["archive", "deezer", "itunes"])
async def test_a_thumbnail_nobody_wants_is_not_fetched(archive, shops, source):
    large, small = {
        "archive": (art("release", RELEASE, 1200), art("release", RELEASE, 250)),
        "deezer": (deezer_art(1000), deezer_art(250)),
        "itunes": (itunes_art(1200), itunes_art(250)),
    }[source]
    if source != "archive":
        found = deezer_art(1000) if source == "deezer" else itunes_art(100)
        shops[0][source] = [("Alpha", "One", found)]
    for url in (large, small):
        archive[1][url] = httpx.Response(200, content=JPEG)
    found = await cover_art.find(RELEASE, GROUP, "Alpha", "One", "de", with_thumbnail=False)
    assert found == (JPEG, "", source)
    assert large in archive[0] and small not in archive[0]


async def test_the_shops_are_not_asked_while_the_archive_has_it(archive, shops):
    archive[1][art("release", RELEASE, 1200)] = httpx.Response(200, content=JPEG)
    assert (await look())[2] == "archive"
    assert shops[1] == []


async def test_only_this_albums_picture_is_taken(archive, shops):
    other, deluxe, exact = (deezer_art(1000, f"{DEEZER_ART}{n}") for n in range(3))
    for url, content in ((other, b"\xff\xd8\xffother"), (deluxe, JPEG), (exact, PNG)):
        archive[1][url] = httpx.Response(200, content=content)
    wrong = [("Alpha", "Two", other), ("Beta", "One", other)]
    shops[0]["deezer"] = wrong
    with pytest.raises(cover_art.NoCover):
        await look()
    shops[0]["deezer"] = [*wrong, ("Alpha", "One (Deluxe Edition)", deluxe)]
    assert (await look())[0] == JPEG
    shops[0]["deezer"].append(("Alpha", "One", exact))
    assert (await look())[0] == PNG


async def test_deezers_empty_picture_is_none(archive, shops):
    blank = "https://cdn-images.dzcdn.net/images/cover//1000x1000-000000-80-0-0.jpg"
    archive[1][blank] = httpx.Response(200, content=JPEG)
    shops[0]["deezer"] = [("Alpha", "One", blank)]
    with pytest.raises(cover_art.NoCover):
        await look()


async def test_a_shops_picture_comes_from_its_own_host(archive, shops):
    elsewhere = "https://evil.example/1000x1000-1.jpg"
    archive[1][elsewhere] = httpx.Response(200, content=JPEG)
    shops[0]["deezer"] = [("Alpha", "One", elsewhere)]
    with pytest.raises(cover_art.Unavailable):
        await look()
    assert elsewhere not in archive[0]


async def test_no_cover_only_when_everybody_answered(archive, shops):
    with pytest.raises(cover_art.NoCover):
        await look()
    shops[0]["itunes"] = cover_art.itunes.ItunesError("down")
    with pytest.raises(cover_art.Unavailable):
        await look()


@pytest.fixture
def paused(monkeypatch):
    """The pauses made instead of being waited for."""
    now = [1000.0]
    waited: list[float] = []

    async def sleep(seconds):
        waited.append(max(seconds, 0.0))
        now[0] += waited[-1]

    monkeypatch.setattr(cover_art.asyncio, "sleep", sleep)
    monkeypatch.setattr(cover_art.time, "monotonic", lambda: now[0])
    monkeypatch.setattr(cover_art, "_next_at", {})
    return waited


async def there(title="One"):
    return await cover_art.exists(GROUP, "Alpha", title, "")


async def test_another_editions_cover_counts_before_a_shop_is_asked(archive, shops, paused):
    archive[1][art("release-group", GROUP, 250)] = httpx.Response(200, content=JPEG)
    assert await there()
    assert shops[1] == []


PREVIEWED = {"release": RELEASE, "releaseGroup": GROUP, "artist": "Alpha", "album": "One"}


@pytest.mark.parametrize("source", ["release", "group", "deezer", "itunes"])
def test_the_preview_is_what_would_be_written(
    client, own_library, library_api, archive, shops, source
):
    small, large = {
        "release": (art("release", RELEASE, 250), art("release", RELEASE, 1200)),
        "group": (art("release-group", GROUP, 250), art("release-group", GROUP, 1200)),
        "deezer": (deezer_art(250), deezer_art(1000)),
        "itunes": (itunes_art(250), itunes_art(1200)),
    }[source]
    if source in shops[0]:
        found = large if source == "deezer" else itunes_art(100)
        shops[0][source] = [("Alpha", "One", found)]
    archive[1][small] = httpx.Response(200, content=PNG)
    r = client.post(f"{URL}/cover-preview", json=PREVIEWED)
    thumbnail, of = r.json()["thumbnail"], r.json()["source"]
    assert thumbnail.startswith("data:image/png;base64,")
    assert of == (source if source in shops[0] else "archive")
    # Only the small one is fetched, and nothing goes to the library.
    assert large not in archive[0]
    assert not [c for c in library_api[0] if c["url"].endswith("/covers")]
    # Writing does not search for it again.
    asked = len(shops[1])
    client.post(f"{URL}/cover-preview", json=PREVIEWED)
    assert len(shops[1]) == asked


def test_how_a_preview_is_refused(client, own_library, library_api, archive, shops):
    def refused():
        r = client.post(f"{URL}/cover-preview", json=PREVIEWED)
        return r.status_code, r.json()["detail"]

    assert refused() == (404, "no_cover")
    shops[0]["itunes"] = cover_art.itunes.ItunesError("busy")
    assert refused() == (502, "cover_unreachable")


@pytest.mark.parametrize("shop", ["deezer", "itunes"])
async def test_a_shops_cover_is_not_searched_for_twice(archive, shops, paused, shop):
    large = {"deezer": deezer_art(1000), "itunes": itunes_art(1200)}[shop]
    shops[0][shop] = [("Alpha", "One", large if shop == "deezer" else itunes_art(100))]
    archive[1][large] = httpx.Response(200, content=JPEG)
    assert await there()
    asked = len(shops[1])
    assert await there()
    found = await cover_art.find(RELEASE, GROUP, "Alpha", "One", "", with_thumbnail=False)
    assert found == (JPEG, "", shop)
    assert len(shops[1]) == asked


async def test_nobody_has_a_cover_only_when_everybody_answered(archive, shops, paused):
    shops[0]["deezer"] = [("Alpha", "One (burnt)", deezer_art(1000))]
    assert not await there()
    shops[0]["deezer"] = cover_art.deezer.DeezerError("busy")
    with pytest.raises(cover_art.Unavailable):
        await there()
    # One that has it is enough.
    shops[0]["itunes"] = [("Alpha", "One", itunes_art(100))]
    assert await there()


async def test_the_shops_are_asked_slowly(archive, shops, paused):
    for title in ("One", "Two", "Three"):
        assert not await there(title)
    assert [name for name, *_ in shops[1]] == ["deezer", "itunes"] * 3
    # Twenty a minute is Apple's limit.
    assert sum(paused) >= 2 * 60 / 20


def test_a_cover_says_where_it_is_from(client, own_library, library_api, archive, shops):
    library_api[1].extend([httpx.Response(200, json={}), httpx.Response(200, json={"id": "c1"})])
    shops[0]["itunes"] = [("Alpha", "One", itunes_art(100))]
    archive[1][itunes_art(1200)] = httpx.Response(200, content=PNG)
    body = {"release": RELEASE, "artist": "Alpha", "album": "One", "country": "at"}
    r = client.post(f"{URL}/cover", json=body)
    assert r.json() == {"id": "c1", "thumbnail": "", "source": "itunes"}
    assert shops[1][-1] == ("itunes", "Alpha", "One", "at")


def test_the_release_group_is_known_from_the_release(
    client, own_library, library_api, archive, musicbrainz
):
    musicbrainz[1][f"release/{RELEASE}"] = release()
    client.post(f"{URL}/release", json={"files": FILES, "release": RELEASE})
    client.post(f"{URL}/cover", json={"release": RELEASE})
    assert archive[0][-1] == art("release-group", GROUP, 1200)
    assert mb_ask.kept_release_group(RELEASE) == GROUP


async def test_a_redirect_to_nowhere_is_no_cover(monkeypatch):
    client = httpx.AsyncClient(transport=httpx.MockTransport(lambda _: httpx.Response(302)))
    monkeypatch.setattr(cover_art, "_client", client)
    with pytest.raises(cover_art.Unavailable):
        await cover_art.front("11111111-1111-4111-8111-111111111111")
