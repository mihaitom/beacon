"""Tests for routes/library_import.py and tag_match.best(): what the library is
told about an album nobody has looked at yet."""

# ruff: noqa: F811 - the shared fixtures imported below are named as parameters

from dataclasses import replace

import pytest

from core import cover_art, media_login, tag_match
from tests.test_tag_match import (  # noqa: F401
    GROUP,
    RELEASE,
    SONGS,
    album_files,
    file,
    hit,
    medium,
    musicbrainz,
    release,
    track,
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


# ── parts that may be one album ─────────────────────────────────────────────

DELUXE = "de1a0000-0000-4000-8000-000000000001"
BARE = "ba4e0000-0000-4000-8000-000000000002"


def edition(id, songs, **more):
    tracks = [track(i, *song) for i, song in enumerate(songs, 1)]
    return release([medium(1, tracks)], id=id, **more)


def editions(answers, *of):
    answers["release"] = {"releases": list(of)}
    for one in of:
        answers[f"release/{one['id']}"] = one


async def test_parts_named_after_two_editions_get_the_one_that_holds_them_all(musicbrainz):
    asked, answers = musicbrainz
    extra = ("Afterglow", 222)
    # On the deluxe edition the extra song stands in front: other numbers.
    editions(answers, edition(BARE, SONGS), edition(DELUXE, [extra, *SONGS]))
    files = [
        *(replace(f, mb_release=BARE) for f in album_files()[:2]),
        file("x", extra[0], 1, extra[1], mb_release=DELUXE),
    ]
    found = await tag_match.best_together(files)
    assert (found["joins"], found["clear"], found["doubts"]) == (True, True, [])
    assert found["release"]["id"] == DELUXE
    assert [found["fields"][id]["track"] for id in ("1", "2", "x")] == [["2"], ["3"], ["1"]]
    assert {tuple(f["mb_release"]) for f in found["fields"].values()} == {(DELUXE,)}
    assert ("release", GROUP) in [(path, params.get("release-group")) for path, params in asked]


async def test_an_edition_the_files_name_comes_before_a_smaller_one(musicbrainz):
    _, answers = musicbrainz
    editions(answers, edition(BARE, SONGS), edition(DELUXE, [*SONGS, ("Afterglow", 222)]))
    files = [replace(album_files()[0], mb_release=DELUXE), album_files()[1]]
    assert (await tag_match.best_together(files))["release"]["id"] == DELUXE
    unnamed = await tag_match.best_together([replace(f, mb_release="") for f in files])
    assert unnamed["release"]["id"] == BARE


async def test_parts_without_ids_are_looked_for_by_name(musicbrainz):
    _, answers = musicbrainz
    editions(answers, edition(BARE, SONGS))
    found = await tag_match.best_together(album_files()[:2])
    assert found["release"]["id"] == BARE


async def test_a_song_no_edition_has_keeps_the_parts_apart(musicbrainz):
    _, answers = musicbrainz
    editions(answers, edition(BARE, SONGS))
    other = file("x", "Something Else", 9, 30, mb_release=BARE, album="Low Tide")
    assert await tag_match.best_together([*album_files()[:2], other]) is None
    # Nor is one song two tracks.
    twice = replace(album_files()[0], id="again")
    assert await tag_match.best_together([*album_files()[:2], twice]) is None


async def test_no_answer_about_parts_is_no_verdict(musicbrainz):
    _, answers = musicbrainz
    answers["release"] = None
    with pytest.raises(tag_match.Unavailable):
        await tag_match.best_together(album_files()[:2])


async def test_another_cut_counts_where_the_file_names_the_recording(musicbrainz):
    _, answers = musicbrainz
    editions(answers, edition(BARE, SONGS))
    first, second = album_files()[:2]
    radio = replace(first, duration=first.duration - 60)
    assert await tag_match.best_together([radio, second]) is None
    named = replace(radio, mb_recording=track(1, *SONGS[0])["recording"]["id"])
    assert (await tag_match.best_together([named, second]))["joins"]


async def test_numbers_of_another_edition_do_not_mislead(musicbrainz):
    _, answers = musicbrainz
    # What stands at the files' numbers here is about as long as they are.
    songs = [("Harbour", 200), ("Lanterns", 203), ("Old Glass", 206)]
    editions(answers, edition(BARE, songs))
    parts = [file("a", "Lanterns", 1, 203), file("b", "Harbour", 3, 200)]
    parts = [replace(f, album="Low Tide", albumartist="The Piers") for f in parts]
    assert (await tag_match.best_together(parts))["fields"]["a"]["track"] == ["2"]


def test_the_route_asks_for_parts_together(client, library, monkeypatch):
    async def alone(*args):
        return {"clear": True}

    async def together(*args):
        return {"joins": True}

    monkeypatch.setattr(tag_match, "best", alone)
    monkeypatch.setattr(tag_match, "best_together", together)
    for sent_as, answer in ((False, {"clear": True}), (True, {"joins": True})):
        body = {"files": [{"id": "s1"}], "together": sent_as}
        shown = client.post("/library-import/match", json=body, headers=HEADERS).json()
        assert shown == {"match": answer}


async def test_all_pages_of_editions_are_looked_through(musicbrainz):
    asked, answers = musicbrainz
    editions(answers, edition(BARE, SONGS[:2]), edition(DELUXE, SONGS))
    first, second = answers["release"]["releases"]
    # Fewer at once than asked for, as MusicBrainz does it.
    answers["release"] = None

    async def paged(path, params, **_):
        asked.append((path, params))
        if path != "release":
            return answers[path]
        page = [second] if params.get("offset") == "1" else [first]
        return {"releases": page, "release-count": 2}

    tag_match.recommendations.mb_get = paged
    found = await tag_match.best_together([replace(f, mb_release=BARE) for f in album_files()[:3]])
    assert found["release"]["id"] == DELUXE


async def test_an_edition_merged_into_another_is_still_the_files_own(musicbrainz):
    _, answers = musicbrainz
    old = "01d00000-0000-4000-8000-000000000003"
    editions(answers, edition(BARE, SONGS), edition(DELUXE, [*SONGS, ("Afterglow", 222)]))
    answers[f"release/{old}"] = answers[f"release/{DELUXE}"]
    files = [replace(f, mb_release=old) for f in album_files()[:2]]
    assert (await tag_match.best_together(files))["release"]["id"] == DELUXE


async def test_a_folders_names_count_to_the_end(musicbrainz):
    _, answers = musicbrainz
    one = edition(BARE, SONGS)
    editions(answers, one)
    files = [replace(f, album="", albumartist="", artist="") for f in album_files()]
    found = await tag_match.best(files, "The Piers", "Low Tide")
    named = await tag_match.best(album_files())
    assert found["release"]["score"] == named["release"]["score"]
