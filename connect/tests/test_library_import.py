"""Tests for routes/library_import.py and tag_match.best(): what the library is
told about an album nobody has looked at yet."""

# ruff: noqa: F811 - the shared fixtures imported below are named as parameters

import pytest

from core import cover_art, media_login, tag_match
from tests.test_tag_match import (  # noqa: F401
    RELEASE,
    album_files,
    file,
    hit,
    musicbrainz,
    release,
)

HEADERS = {"X-Library-Token": "library-token"}


@pytest.fixture
def library(monkeypatch):
    monkeypatch.setattr(media_login, "own_library_url", lambda: "http://127.0.0.1:7072")
    monkeypatch.setenv("BEACON_LIBRARY_TOKEN", "library-token")


def sent(files):
    return [
        {k: getattr(f, k) for k in ("id", "title", "artist", "album", "track", "duration")}
        for f in files
    ]


@pytest.mark.parametrize("path", ["match", "cover"])
def test_only_for_the_library(client, library, path):
    body = {"files": [{"id": "s1"}], "release": RELEASE}
    assert client.post(f"/library-import/{path}", json=body).status_code == 401
    wrong = {"X-Library-Token": "guessed"}
    assert client.post(f"/library-import/{path}", json=body, headers=wrong).status_code == 401


async def test_a_complete_album_is_a_clear_match(musicbrainz):
    _, answers = musicbrainz
    answers["release"] = {"releases": [hit(RELEASE)]}
    answers[f"release/{RELEASE}"] = release()
    found = await tag_match.best(album_files(album="Low Tide"))
    assert (found["clear"], found["doubts"]) == (True, [])
    assert found["release"]["id"] == RELEASE
    assert all(fields["album"] == ["Low Tide"] for fields in found["fields"].values())


async def test_a_song_missing_or_too_many_is_a_doubt(musicbrainz):
    _, answers = musicbrainz
    answers["release"] = {"releases": [hit(RELEASE)]}
    answers[f"release/{RELEASE}"] = release()
    files = album_files(album="Low Tide")
    few = await tag_match.best(files[:-1])
    assert not few["clear"]
    n = len(files)
    assert {"kind": "missing", "have": n - 1, "of": n} in few["doubts"]
    many = await tag_match.best([*files, file("more", "Something Else", "99", 30)])
    kinds = {d["kind"] for d in many["doubts"]}
    assert not many["clear"] and {"extra", "pairs"} <= kinds


async def test_another_album_altogether_is_no_match(musicbrainz):
    _, answers = musicbrainz
    answers["release"] = {"releases": [hit(RELEASE)]}
    answers[f"release/{RELEASE}"] = release()
    files = [
        file(f"x{n}", f"Unrelated {n}", "", 1000 + n, album="Zzz", artist="Qqq") for n in range(30)
    ]
    assert await tag_match.best(files) is None


def test_the_route_says_none_and_away_apart(client, library, monkeypatch):
    async def none(*args, **kwargs):
        return None

    async def away(*args, **kwargs):
        raise tag_match.Unavailable("busy")

    body = {"files": [{"id": "s1", "title": "Harbour"}], "tagPreferences": {"types": ["Album"]}}
    monkeypatch.setattr(tag_match, "best", none)
    r = client.post("/library-import/match", json=body, headers=HEADERS)
    assert (r.status_code, r.json()) == (200, {"match": None})
    monkeypatch.setattr(tag_match, "best", away)
    assert client.post("/library-import/match", json=body, headers=HEADERS).status_code == 503


def test_a_cover_comes_as_the_picture(client, library, monkeypatch):
    async def find(*args):
        return b"picture", "data:", "archive"

    async def nobody(*args):
        raise cover_art.NoCover("none")

    body = {"release": RELEASE, "artist": "A", "album": "B"}
    monkeypatch.setattr(cover_art, "find", find)
    r = client.post("/library-import/cover", json=body, headers=HEADERS)
    assert (r.status_code, r.content) == (200, b"picture")
    monkeypatch.setattr(cover_art, "find", nobody)
    assert client.post("/library-import/cover", json=body, headers=HEADERS).status_code == 404
