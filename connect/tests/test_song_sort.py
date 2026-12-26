"""Tests for core/song_sort.py: which album each song of an artist goes on."""

# ruff: noqa: F811 - the shared fixture is named as a parameter

import pytest

from core.song_sort import Compilations, Shelf, Song, Why, has_home, look_up, sort
from core.tag_match import VARIOUS_ARTISTS, Preferences
from tests.test_song_match import on, recording
from tests.test_tag_match import credit, musicbrainz, uid  # noqa: F401

VARIOUS = {"artist-credit": credit(("Various Artists", "", VARIOUS_ARTISTS))}
DISSOLVE, EQUAL, GATHER = Compilations


def sampler(n, of=20, **more):
    return on(n, more=["Compilation"], **{"track-count": of}, **VARIOUS, **more)


def best_of(n, of=20, **more):
    return on(n, more=["Compilation"], **{"track-count": of}, **more)


def album(n, of=10, **more):
    return on(n, **{"track-count": of}, **more)


def single(n, of=2, **more):
    return on(n, kind="Single", **{"track-count": of}, **more)


def sorted_out(songs, there, mode=DISSOLVE, preferences=None, **options):
    """`songs`: by its number the release a song is on and all it came out on.
    `there`: how many other songs the library has of releases. Gives by song
    where it goes, or why it stays."""
    recordings = {uid(n): recording(n, *releases) for n, (_, releases) in songs.items()}
    shelves = {uid(r): Shelf({f"{r}-{i}" for i in range(n)}) for r, n in there.items()}
    for n, (now, _) in songs.items():
        shelf = shelves.setdefault(uid(now), Shelf())
        shelf.songs.add(str(n))
    asked = [Song(str(n), uid(now), 200, (uid(n),)) for n, (now, _) in songs.items()]
    places = sort(asked, recordings, shelves, preferences or Preferences(), mode, **options)
    return {int(p.song): p.option["release"] if p.why is Why.MOVES else p.why.value for p in places}


def track(release, n):
    """The release with a track of its own for this song."""
    [medium] = release["media"]
    [one] = medium["track"]
    return release | {"media": [medium | {"track": [one | {"id": uid(1000 * n)}]}]}


@pytest.mark.parametrize(
    ("preferences", "mode"),
    [
        (Preferences(), EQUAL),
        (Preferences(avoid_types=("Compilation",)), DISSOLVE),
        (Preferences(types=("Album", "Compilation")), GATHER),
    ],
)
def test_the_settings_say_what_becomes_of_compilations(preferences, mode):
    assert Compilations.of(preferences) is mode


def test_a_sampler_is_taken_apart_only_where_compilations_are_avoided():
    songs = {1: (1, [sampler(1), album(2), single(3)])}
    assert sorted_out(songs, {}) == {1: uid(2)}
    assert sorted_out(songs, {}, EQUAL) == {1: "best"}
    assert sorted_out(songs, {}, GATHER) == {1: "best"}


def test_a_song_completes_an_album_that_is_there_whatever_the_setting():
    songs = {1: (1, [best_of(1), album(2, date="1990"), album(3, date="1999")])}
    for mode in (DISSOLVE, EQUAL):
        assert sorted_out(songs, {3: 4}, mode) == {1: uid(3)}


def test_scattered_songs_gather_on_a_compilation_where_that_is_wanted():
    songs = {1: (2, [best_of(1), album(2)])}
    assert sorted_out(songs, {1: 5}, GATHER) == {1: uid(1)}
    assert sorted_out(songs, {1: 5}, DISSOLVE) == {1: "best"}


def test_songs_of_one_album_come_together_on_one_edition():
    early, late = album(2, date="1990"), album(3, date="1999")
    songs = {
        1: (1, [sampler(1), track(early, 1), track(late, 1)]),
        2: (1, [sampler(1), track(late, 2)]),
        3: (1, [sampler(1), track(late, 3)]),
    }
    assert set(sorted_out(songs, {}).values()) == {uid(3)}


def test_an_album_mostly_there_stays_together():
    songs = {1: (1, [sampler(1, of=20), album(2)])}
    assert sorted_out(songs, {1: 8}) == {1: uid(2)}
    assert sorted_out(songs, {1: 9}) == {1: "whole"}
    assert sorted_out(songs, {1: 9}, whole_too=True) == {1: uid(2)}


def test_a_single_gives_its_song_to_an_album_that_lacks_it():
    songs = {1: (1, [single(1, of=1), album(2)])}
    assert sorted_out(songs, {2: 1}) == {1: uid(2)}
    assert sorted_out(songs, {}) == {1: "best"}
    before_albums = Preferences(types=("Single", "Album"))
    assert sorted_out(songs, {2: 1}, preferences=before_albums) == {1: "best"}


def test_the_song_there_already_is_named():
    songs = {1: (1, [sampler(1), album(2)])}
    shelves = {uid(1): Shelf({"1"}), uid(2): Shelf({"x"}, {uid(102): "x"})}
    recordings = {uid(1): recording(1, *songs[1][1])}
    asked = [Song("1", uid(1), 200, (uid(1),))]
    [place] = sort(asked, recordings, shelves, Preferences(), DISSOLVE)
    assert (place.why, place.there) == (Why.THERE, "x")


def test_two_copies_do_not_get_one_place():
    songs = {n: (n, [sampler(n), album(9)]) for n in (1, 2)}
    assert sorted(sorted_out(songs, {}).values()) == sorted([uid(9), "there"])


def test_never_on_an_album_of_somebody_else_or_in_another_length():
    another = {"artist-credit": credit(("Somebody", "", uid(0xD0)))}
    songs = {1: (1, [sampler(1), album(2, **another), album(3, seconds=300)])}
    assert sorted_out(songs, {2: 5, 3: 5}) == {1: "best"}


def test_what_musicbrainz_does_not_know_stays():
    assert sorted_out({1: (1, [])}, {}) == {1: "unknown"}


def test_songs_out_on_samplers_only_go_on_as_few_as_possible():
    big, small, other = sampler(1), sampler(2, date="1980"), sampler(3, date="1970")
    songs = {
        1: (2, [track(small, 1), track(big, 1)]),
        2: (3, [track(other, 2), track(big, 2)]),
        3: (1, [track(big, 3)]),
        4: (3, [track(other, 4)]),
    }
    assert sorted_out(songs, {}) == {1: uid(1), 2: uid(1), 3: "best", 4: "best"}


def test_a_sampler_that_stays_anyway_is_filled_first():
    songs = {
        1: (2, [track(sampler(2), 1), track(sampler(1), 1), track(sampler(3), 1)]),
        2: (2, [track(sampler(2), 2), track(sampler(3), 2)]),
    }
    assert sorted_out(songs, {1: 15}) == {1: uid(1), 2: "best"}


def test_a_song_out_on_samplers_only_can_be_set_aside_for_its_artist():
    songs = {1: (1, [sampler(1), sampler(2)]), 2: (1, [sampler(1), album(3)])}
    assert sorted_out(songs, {}, alone=True) == {1: "alone", 2: uid(3)}
    # Only where compilations are to go at all.
    assert sorted_out(songs, {}, EQUAL, alone=True)[1] == "best"


def by_name(recordings):
    """MusicBrainz, answering for ids and for names."""

    def answer(query):
        found = [
            r
            for r in recordings
            if r["id"] in query or (f"arid:{r['artist-credit'][0]['artist']['id']}" in query)
        ]
        return {"recordings": found}

    return answer


async def test_a_recording_of_its_own_on_a_sampler_is_found_by_its_name(musicbrainz):
    asked, answers = musicbrainz
    same = recording(2, album(2)) | {"length": 201_000}
    live = recording(3, album(3)) | {"length": 200_000, "disambiguation": "live, 1987"}
    answers["recording"] = by_name([recording(1, sampler(1)), same, live])
    for _ in range(2):  # and asked for only once
        found = await look_up([Song("a", uid(1), 200, (uid(1),))], Preferences())
        assert found.songs[0].recordings == (uid(1), uid(2))
        assert found.maybe == {}
        assert len(asked) == 2


async def test_another_version_is_only_named(musicbrainz):
    long = recording(2, album(2, seconds=427))
    musicbrainz[1]["recording"] = by_name([recording(1, sampler(1)), long])
    found = await look_up([Song("a", uid(1), 200, (uid(1),))], Preferences())
    assert found.maybe["a"]["release"] == uid(2)
    assert not has_home(found.songs[0], found.recordings)


async def test_one_with_a_home_is_not_looked_for_by_name(musicbrainz):
    asked, answers = musicbrainz
    answers["recording"] = by_name([recording(1, sampler(1), album(2))])
    await look_up([Song("a", uid(1), 200, (uid(1),))], Preferences())
    assert len(asked) == 1


async def test_names_with_too_many_answers_together_are_asked_one_by_one(musicbrainz):
    _, answers = musicbrainz
    of = [recording(n, sampler(n), title=f"Song {word}") for n, word in ((1, "One"), (2, "Other"))]
    home = recording(3, album(3), title="Song Other") | {"length": 200_000}

    def answer(query):
        if "rid:(" in query:
            return {"recordings": of}
        if " OR (" in query:
            return {"count": 101, "recordings": []}
        return {"count": 1, "recordings": [home] if "other" in query.casefold() else []}

    answers["recording"] = answer
    songs = [Song(str(n), uid(n), 200, (uid(n),)) for n in (1, 2)]
    found = await look_up(songs, Preferences())
    assert found.songs[1].recordings == (uid(2), uid(3))


def test_an_album_that_is_there_comes_before_a_better_kind_that_is_not():
    songs = {
        n: (1, [track(sampler(1), n), track(album(2), n), track(single(3, of=9), n)])
        for n in (1, 2)
    }
    assert sorted_out(songs, {3: 1}) == {1: uid(3), 2: uid(3)}


def test_what_stays_there_is_filled_before_a_sampler_that_takes_more():
    songs = {
        1: (4, [track(sampler(4), 1), track(sampler(1), 1), track(sampler(2), 1)]),
        2: (5, [track(sampler(5), 2), track(sampler(2), 2)]),
        3: (6, [track(sampler(6), 3), track(sampler(2), 3)]),
    }
    assert sorted_out(songs, {1: 1})[1] == uid(1)


def test_a_song_that_may_stay_goes_neither_to_a_taken_track_nor_to_a_worse_kind():
    both = [track(single(1), 1), track(album(2), 1)]
    shelves = {
        uid(1): Shelf({"1"}, {uid(1000): "1"}),
        uid(2): Shelf({"a", "b"}, {uid(1000): "a"}),
    }
    recordings = {uid(1): recording(1, *both)}
    asked = [Song("1", uid(1), 200, (uid(1),))]
    [place] = sort(asked, recordings, shelves, Preferences(), DISSOLVE)
    assert place.why is Why.BEST
    # From an album it has alone, to a single there with more songs.
    assert sorted_out({1: (2, [album(2), single(1, of=9)])}, {1: 3}) == {1: "best"}


async def test_the_same_title_by_somebody_else_is_another_song(musicbrainz):
    of = [recording(1, sampler(1)), recording(2, album(2)) | {"length": 200_000}]
    # A guest on it, so that the search finds it.
    of[1]["artist-credit"] = credit(("Others", " feat. ", uid(50))) + of[0]["artist-credit"]
    musicbrainz[1]["recording"] = lambda query: {"recordings": of}
    found = await look_up([Song("a", uid(1), 200, (uid(1),))], Preferences())
    assert found.songs[0].recordings == (uid(1),)
    assert found.maybe == {}
