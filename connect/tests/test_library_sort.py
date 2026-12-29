"""Tests for routes/library_sort.py: what the library is told about the songs
of an artist it puts in order."""

# ruff: noqa: F811 - the shared fixtures imported below are named as parameters

import asyncio
import sys

import pytest

from core import song_sort, sort_worker
from tests.test_library_import import HEADERS, library  # noqa: F401
from tests.test_song_match import recording
from tests.test_song_sort import album, sampler, titled, track
from tests.test_tag_match import (  # noqa: F401
    RELEASE,
    SONGS,
    album_files,
    musicbrainz,
    release,
    uid,
)

AVOIDED = {"avoidTypes": ["Compilation"]}


def song(n, on, **more):
    return {"id": f"s{n}", "release": uid(on), "recording": uid(n), "duration": 200, **more}


@pytest.fixture
def ask(client, library):
    def post(path, body, status=200):
        response = client.post(f"/library-sort/{path}", json=body, headers=HEADERS)
        assert response.status_code == status, response.text
        return response.json()

    return post


@pytest.mark.parametrize("path", ["look-up", "places", "fields"])
def test_only_for_the_library(client, library, path):
    body = {"songs": [{"id": "s1"}], "release": RELEASE, "files": [{"id": "s1"}], "chosen": {}}
    assert client.post(f"/library-sort/{path}", json=body).status_code == 401


def test_songs_looked_up_before_are_placed_without_asking_again(ask, musicbrainz):
    asked, answers = musicbrainz
    of = [
        recording(1, track(sampler(1), 1), track(album(2), 1)),
        recording(2, track(sampler(1), 2), title="Breakwater"),
        recording(3, track(album(2), 3)),
    ]
    answers["recording"] = {"recordings": of}
    songs = [song(1, on=1), song(2, on=1)]
    ask("look-up", {"songs": songs})
    before = len(asked)
    body = {
        "songs": songs,
        "there": [
            [uid(1), "", "s1", 1, 0],
            [uid(1), "", "s2", 1, 0],
            [uid(2), uid(3000), "s3", 1, 0],
        ],
        "tagPreferences": AVOIDED,
    }
    answer = ask("places", body)
    assert answer["compilations"] == "dissolve"
    assert answer["places"]["s1"]["to"]["release"] == uid(2)
    stays = answer["places"]["s2"]
    assert (stays["why"], stays["fits"], stays["now"]["release"]) == ("best", "listed", uid(1))
    alone = ask("places", body | {"alone": True})["places"]["s2"]
    assert (alone["why"], alone["by"]["name"]) == ("alone", "The Piers")
    equal = ask("places", body | {"compilations": "equal"})
    assert equal["compilations"] == "equal"
    assert len(asked) == before


def test_an_album_half_there_gives_its_song_only_when_all_is_put_together_anew(ask, musicbrainz):
    of = recording(1, track(album(8, of=2), 1), track(album(9, of=2), 1))
    musicbrainz[1]["recording"] = {"recordings": [of]}
    there = [[uid(8), "", "s1", 1, 0], [uid(9), "", "s2", 1, 0]]
    body = {"songs": [song(1, on=8)], "there": there}
    assert ask("places", body)["places"]["s1"]["why"] == "whole"
    assert ask("places", body | {"fresh": True})["places"]["s1"]["to"]["release"] == uid(9)


def test_editions_are_only_joined_when_asked_to(ask, musicbrainz):
    few, most = album(8, of=4, group=500), album(9, of=6, group=500)
    musicbrainz[1]["recording"] = {
        "recordings": [
            recording(1, track(few, 1), track(most, 1)),
            recording(2, track(most, 2), track(sampler(3), 2)),
            recording(3, track(sampler(3), 3), track(most, 3)),
        ]
    }
    there = [[uid(8), "", "s1", 1, 0], [uid(9), "", "s2", 1, 0], [uid(3), "", "s3", 1, 0]]
    songs = [song(1, on=8), song(2, on=9), song(3, on=3)]
    body = {"songs": songs, "there": there, "tagPreferences": AVOIDED}

    def moved(**how):
        places = ask("places", body | how)["places"]
        return {id for id, place in places.items() if place["why"] == "moves"}

    assert moved(join=True) == {"s1"}
    # Sorting takes the sampler apart as well.
    assert "s3" in moved()


def test_a_track_that_is_taken_is_named_with_its_song(ask, musicbrainz):
    musicbrainz[1]["recording"] = {
        "recordings": [recording(1, track(sampler(1), 1), track(album(2), 1))]
    }
    there = [[uid(1), "", "s1", 1, 0], [uid(2), uid(1000), "s9", 1, 0]]
    body = {"songs": [song(1, on=1)], "there": there, "tagPreferences": AVOIDED}
    place = ask("places", body)["places"]["s1"]
    assert (place["why"], place["there"]) == ("there", "s9")


def test_a_file_that_names_no_track_has_that_of_its_number(ask, musicbrainz):
    better = track(album(2), 1)
    better["media"][0] |= {"position": 1, "track-offset": 3}
    musicbrainz[1]["recording"] = {"recordings": [recording(1, track(sampler(1), 1), better)]}
    for disc, number, why in ((0, 4, "there"), (1, 4, "there"), (1, 3, "moves"), (2, 4, "moves")):
        there = [[uid(1), "", "s1", 1, 1], [uid(2), "", "s9", disc, number]]
        body = {"songs": [song(1, on=1)], "there": there, "tagPreferences": AVOIDED}
        assert ask("places", body)["places"]["s1"]["why"] == why


def test_the_same_song_under_another_recording_counts(ask, musicbrainz):
    musicbrainz[1]["recording"] = {"recordings": [recording(1, sampler(1)), recording(2, album(2))]}
    heard = [
        {"id": uid(n), "title": "Harbour", "artists": [{"id": "", "name": "The Piers"}]}
        for n in (1, 2)
    ]
    sound = {"id": uid(9), "sure": True, "songs": heard}
    body = {"songs": [song(1, on=1, sound=sound)], "there": [], "tagPreferences": AVOIDED}
    assert ask("places", body)["places"]["s1"]["to"]["release"] == uid(2)
    # Its tags name no recording at all, or one the sound is not.
    body["songs"] = [song(1, on=1, sound=sound, recording="", release="")]
    assert ask("places", body)["places"]["s1"]["to"]["release"] == uid(2)
    body["songs"] = [song(1, on=1, sound=sound, recording=uid(7))]
    assert ask("places", body)["places"]["s1"]["why"] == "unknown"


@pytest.mark.parametrize(
    ("title", "artist", "other"),
    [
        ("Harbour (extended mix)", ("The Piers", uid(50)), True),
        ("Harbour (radio edit)", ("The Piers", uid(50)), False),
        # By another name, but the same one at MusicBrainz.
        ("Harbour (radio edit)", ("Piers & Friends", "same"), False),
    ],
)
def test_what_sounds_like_another_version_is_only_suggested(ask, musicbrainz, title, artist, other):
    sampled = recording(1, track(sampler(1), 1), title=title)
    named = "Harbour (club version edit)" if other else "Harbour"
    mixed = recording(2, titled(track(album(2), 1), named), title=named)
    musicbrainz[1]["recording"] = lambda query: {"recordings": [sampled, mixed]}
    name, of = artist
    if of == "same":
        of = sampled["artist-credit"][0]["artist"]["id"]
    heard = [{"id": uid(1), "title": title, "artists": [{"id": of, "name": name}]}]
    sound = {"id": uid(9), "sure": True, "songs": heard}
    body = {"songs": [song(1, on=1, sound=sound)], "there": [], "tagPreferences": AVOIDED}
    place = ask("places", body)["places"]["s1"]
    if other:
        assert (place["why"], place["maybe"]["release"]) == ("best", uid(2))
        assert place["maybe"]["otherSound"]
    else:
        assert (place["why"], place["to"]["release"]) == ("moves", uid(2))
    # Nothing is known of a sound that is not sure.
    body["songs"][0]["sound"]["sure"] = False
    place = ask("places", body)["places"]["s1"]
    assert not (place.get("maybe") or place.get("to"))["otherSound"]


def test_musicbrainz_away_is_asked_again_later(ask, musicbrainz):
    musicbrainz[1]["recording"] = lambda query: None
    ask("look-up", {"songs": [song(1, on=1)]}, status=503)


def test_the_tags_are_those_of_the_track_chosen(ask, musicbrainz):
    musicbrainz[1][f"release/{RELEASE}"] = release()
    files = [{"id": f.id, "title": f.title, "duration": f.duration} for f in album_files()[:2]]
    first = ask("fields", {"release": RELEASE, "files": files, "chosen": {}})
    assert first["fields"] == {}
    ids = [t["id"] for t in release()["media"][0]["tracks"]]
    chosen = {files[0]["id"]: ids[2], files[1]["id"]: uid(999)}
    answer = ask("fields", {"release": RELEASE, "files": files, "chosen": chosen})
    assert list(answer["fields"]) == [files[0]["id"]]
    assert answer["fields"][files[0]["id"]]["track"] == ["3"]
    assert answer["release"]["id"] == RELEASE


def test_another_edition_of_an_album_that_is_there_is_only_suggested(ask, musicbrainz):
    musicbrainz[1]["recording"] = {
        "recordings": [recording(1, track(sampler(1), 1), track(album(2), 1))]
    }
    there = [[uid(1), "", "s1", 1, 0], [uid(9), "", "s9", 1, 0]]
    body = {"songs": [song(1, on=1)], "there": there, "tagPreferences": AVOIDED}
    assert ask("places", body)["places"]["s1"]["why"] == "moves"
    place = ask("places", body | {"groups": {uid(9): uid(502)}})["places"]["s1"]
    assert (place["why"], place["maybe"]["release"]) == ("best", uid(2))


def test_a_busy_musicbrainz_is_reported_from_the_worker(ask, musicbrainz):
    musicbrainz[1]["recording"] = None
    assert ask("places", {"songs": [song(1, on=1)]}, status=503)["detail"] == (
        "musicbrainz_unreachable"
    )


async def test_a_worker_that_dies_is_an_error_and_not_a_wait(monkeypatch):
    monkeypatch.setattr(
        sort_worker, "_command", lambda: [sys.executable, "-c", "raise SystemExit(3)"]
    )
    with pytest.raises(RuntimeError, match="exit 3"):
        await asyncio.wait_for(sort_worker.places(b"{}"), 20)


def test_the_places_are_not_worked_out_in_connect_itself(ask, musicbrainz, monkeypatch):
    """On a thread as well it would hold up every speaker."""
    monkeypatch.setattr(song_sort, "sort", None)
    monkeypatch.setattr(song_sort, "look_up", None)
    musicbrainz[1]["recording"] = {"recordings": [recording(1, track(album(2), 1))]}
    assert ask("places", {"songs": [song(1, on=2)]})["places"].keys() == {"s1"}
