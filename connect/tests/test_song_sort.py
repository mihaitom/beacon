"""Tests for core/song_sort.py: which album each song of an artist goes on."""

# ruff: noqa: F811 - the shared fixture is named as a parameter

import pytest

from core.mb_release import VARIOUS_ARTISTS
from core.song_sort import (
    Compilations,
    Fits,
    Shelf,
    Song,
    Why,
    has_home,
    heard_as,
    look_up,
    sort,
)
from core.song_sound import Sound
from core.tag_match import Preferences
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
    shelves = {uid(1): Shelf({"1"}), uid(2): Shelf({"x"}, {uid(102): {"x"}})}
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
    assert sorted_out({1: (1, [])}, {}) == {1: "unlisted"}
    assert sorted_out({1: (1, [album(2)])}, {}) == {1: "unlisted"}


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
    assert found.maybe["a"][0]["release"] == uid(2)
    assert not has_home(found.songs[0], found.recordings)


@pytest.mark.parametrize(("sure", "other"), [(True, True), (False, False)])
async def test_a_longer_version_says_whether_it_sounds_like_another(musicbrainz, sure, other):
    title = "Harbour (club version edit)"
    long = recording(2, titled(album(2, seconds=427), title), title=title)
    musicbrainz[1]["recording"] = by_name([recording(1, sampler(1)), long])
    heard = [{"id": uid(1), "title": "Harbour (extended mix)", "artists": []}]
    song = Song("a", uid(1), 200, (uid(1),), Sound(uid(9), sure, heard))
    found = await look_up([song], Preferences())
    assert found.maybe["a"][0]["otherSound"] is other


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
        uid(1): Shelf({"1"}, {uid(1000): {"1"}}),
        uid(2): Shelf({"a", "b"}, {uid(1000): {"a"}}),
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


async def test_a_live_recording_is_not_the_studio_one(musicbrainz):
    live = recording(1, sampler(1)) | {"disambiguation": "live, 1987"}
    studio = recording(2, album(2)) | {"length": 200_000}
    musicbrainz[1]["recording"] = lambda query: {"recordings": [live, studio]}
    found = await look_up([Song("a", uid(1), 200, (uid(1),))], Preferences())
    assert found.songs[0].recordings == (uid(1),)
    assert [option["release"] for option in found.maybe["a"]] == [uid(2)]


def test_another_version_is_only_named_where_its_track_is_free():
    recordings = {uid(1): recording(1, sampler(1))}
    asked = [Song("1", uid(1), 200, (uid(1),))]
    maybe = {"1": [{"release": uid(n), "track": uid(102), "at": (1, 0)} for n in (2, 3)]}

    def named(*taken):
        shelves = {uid(1): Shelf({"1"})} | {uid(n): Shelf({"x"}, {(1, 1): {"x"}}) for n in taken}
        [place] = sort(asked, recordings, shelves, Preferences(), DISSOLVE, maybe=maybe)
        return place.maybe and place.maybe["release"]

    assert (named(), named(2), named(2, 3)) == (uid(2), uid(3), None)


def test_a_song_follows_onto_a_track_its_holder_leaves():
    early, late = album(2, date="1990"), album(3, of=12)
    recordings = {
        uid(1): recording(1, sampler(1), track(early, 1)),
        uid(2): recording(2, track(early, 1), track(late, 2)),
    }
    shelves = {
        uid(1): Shelf({"1"}),
        uid(2): Shelf({"2", "a"}, {uid(1000): {"2"}}),
        uid(3): Shelf({"b", "c", "d"}),
    }
    asked = [Song("1", uid(1), 200, (uid(1),)), Song("2", uid(2), 200, (uid(2),))]
    places = sort(asked, recordings, shelves, Preferences(), DISSOLVE)
    assert [(p.why, p.option["release"]) for p in places] == [
        (Why.MOVES, uid(2)),
        (Why.MOVES, uid(3)),
    ]


def test_a_song_does_not_take_the_track_of_one_that_stays():
    both = track(sampler(1), 1)
    recordings = {uid(1): recording(1, both, sampler(2)), uid(2): recording(2, both)}
    shelves = {uid(1): Shelf({"b", "x"}, {uid(1000): {"b"}}), uid(2): Shelf({"a"})}
    asked = [Song("a", uid(2), 200, (uid(1),)), Song("b", uid(1), 200, (uid(2),))]
    places = {p.song: p for p in sort(asked, recordings, shelves, Preferences(), DISSOLVE)}
    assert places["b"].why is Why.BEST
    assert (places["a"].why, places["a"].there) == (Why.THERE, "b")


def test_a_kind_avoided_is_no_place_for_a_song():
    avoid = Preferences(avoid_types=("Compilation", "Live"))
    live = on(2, more=["Live"], **{"track-count": 10})
    songs = {1: (1, [sampler(1), live])}
    assert sorted_out(songs, {2: 3}, preferences=avoid) == {1: "best"}
    assert sorted_out(songs, {2: 3}) == {1: "best"}


def test_no_song_of_an_album_goes_onto_a_compilation_to_be_dissolved():
    # Both are avoided, so neither kind is the worse one.
    avoid = Preferences(avoid_types=("Compilation", "Live"))
    live = on(1, more=["Live"], **{"track-count": 10})
    songs = {1: (1, [live, sampler(2)])}
    assert sorted_out(songs, {2: 5}, preferences=avoid) == {1: "best"}


def test_a_song_that_finds_its_better_place_taken_keeps_the_one_it_has():
    old = track(sampler(1), 1)
    recordings = {uid(1): recording(1, old, track(album(2), 1)), uid(2): recording(2, old)}
    shelves = {
        uid(1): Shelf({"a"}, {uid(1000): {"a"}}),
        uid(2): Shelf({"x"}, {uid(1000): {"x"}}),
        uid(5): Shelf({"b"}),
    }
    recordings[uid(2)]["releases"].append(sampler(5))
    asked = [Song("a", uid(1), 200, (uid(1),)), Song("b", uid(5), 200, (uid(2),))]
    places = sort(asked, recordings, shelves, Preferences(), DISSOLVE)
    assert [(p.why, p.there) for p in places] == [(Why.THERE, "x"), (Why.THERE, "a")]


def titled(release, title):
    """The release with the song under another name."""
    [medium] = release["media"]
    [one] = medium["track"]
    return release | {"media": [medium | {"track": [one | {"title": title}]}]}


def test_a_song_goes_to_no_other_sampler_that_takes_no_more():
    # Though that one is not filed as a compilation, which is avoided.
    other = album(2, date="1980", **VARIOUS)
    avoid = Preferences(avoid_types=("Compilation",))
    assert sorted_out({1: (1, [sampler(1), other])}, {}, preferences=avoid) == {1: "best"}


def test_a_best_of_the_artists_own_comes_before_a_sampler():
    songs = {1: (1, [sampler(1), best_of(2), sampler(3)])}
    assert sorted_out(songs, {3: 5}) == {1: uid(2)}
    assert sorted_out(songs, {3: 5}, GATHER) == {1: uid(3)}


@pytest.mark.parametrize("fresh", [False, True])
def test_a_best_of_is_an_album_of_its_artists(fresh):
    wanted = Preferences(types=("Album", "EP", "Single"), avoid_types=("Compilation",))

    def out(*releases, there=None, mode=DISSOLVE):
        songs = {1: (int(releases[0]["id"][:8]), list(releases))}
        return sorted_out(songs, there or {}, mode, wanted, fresh=fresh)[1]

    # Before EPs and singles, after the other albums, and no sampler's place.
    ep = on(3, kind="EP", **{"track-count": 4})
    assert out(sampler(1), best_of(2), ep, single(4)) == uid(2)
    assert out(sampler(1), best_of(2), album(5)) == uid(5)
    assert out(single(4), best_of(2), there={2: 3}) == uid(2)
    assert out(best_of(2), single(4)) == "best"
    assert out(single(4), sampler(1), there={1: 3}) == "best"


@pytest.mark.parametrize("mode", list(Compilations))
@pytest.mark.parametrize("fresh", [False, True])
def test_a_best_of_listed_for_itself_comes_where_it_is_put(fresh, mode):
    def out(types, *releases, avoid=("Compilation",), there=None):
        songs = {1: (int(releases[0]["id"][:8]), list(releases))}
        wanted = Preferences(types=types, avoid_types=avoid)
        return sorted_out(songs, there or {}, mode, wanted, fresh=fresh)[1]

    last, first = ("Album", "Single", "Best-of"), ("Best-of", "Album", "Single")
    assert out(last, single(4), best_of(2), there={2: 3}) == "best"
    assert out(last, single(4), album(5), there={5: 3}) == uid(5)
    assert out(first, single(4), best_of(2), there={2: 3}) == uid(2)
    # Avoided for itself, whatever is said about compilations.
    none = ("Compilation", "Best-of")
    assert out(("Album",), single(4), best_of(2), avoid=none, there={2: 3}) == "best"


def test_a_best_of_is_not_taken_apart_for_singles_that_come_first():
    wanted = Preferences(types=("Album", "Single", "Best-of"), avoid_types=("Compilation",))
    whole = best_of(9, of=4)
    songs = {n: (9, [track(whole, n), track(single(n), n)]) for n in range(1, 5)}
    assert set(sorted_out(songs, {}, preferences=wanted, fresh=True).values()) == {"best"}


def test_a_best_of_of_a_kind_avoided_is_no_place():
    remixes = on(2, more=["Compilation", "Remix"], **{"track-count": 10})
    songs = {1: (1, [sampler(1), remixes])}
    avoid = Preferences(avoid_types=("Compilation", "Remix"))
    assert sorted_out(songs, {}, preferences=avoid) == {1: "best"}
    assert sorted_out(songs, {}) == {1: uid(2)}


def test_a_song_of_a_film_goes_to_its_artist_but_to_no_sampler():
    film = on(1, more=["Soundtrack"], **{"track-count": 20}, **VARIOUS)
    assert sorted_out({1: (1, [film, sampler(2)])}, {2: 5}) == {1: "best"}
    assert sorted_out({1: (1, [film, sampler(2), album(3)])}, {2: 5}) == {1: uid(3)}


def placed(now, *others, there=(), about=""):
    """The place of one song that is on `now` and came out on others too."""
    recordings = {uid(1): recording(1, now, *others) | {"disambiguation": about}}
    shelves = {now["id"]: Shelf({"1"})} | dict(there)
    asked = [Song("1", now["id"], 200, (uid(1),))]
    [place] = sort(asked, recordings, shelves, Preferences(), DISSOLVE)
    return place


@pytest.mark.parametrize(
    ("title", "other", "same"),
    [
        ("Harbour", "Harbour (instrumental)", False),
        ("Harbour", "Harbour (Live at the Pier)", False),
        ("Harbour (live)", "Harbour (Live at the Pier)", True),
        ("Harbour (Ann remix)", "Harbour (Bob Remix)", False),
        ("Harbour (Ann Lee remix)", "Harbour (Ann Lee radio edit)", True),
        ("Harbour", "Harbour (Bob remix)", True),
        ("Harbour (radio edit)", "Harbour (Bob mix)", True),
        ("Harbour (Part One)", "Harbour (Bob mix)", True),
    ],
)
def test_what_may_be_another_version_is_only_suggested(title, other, same):
    place = placed(titled(sampler(1), title), titled(album(2), other))
    if same:
        assert (place.why, place.option["release"]) == (Why.MOVES, uid(2))
    else:
        assert (place.why, place.maybe["release"]) == (Why.BEST, uid(2))


def test_a_live_album_is_for_songs_said_to_be_live():
    live = on(2, more=["Live"], **{"track-count": 10})
    assert placed(sampler(1), live).maybe["release"] == uid(2)
    assert placed(sampler(1), live, about="live, 1987").why is Why.MOVES
    on_stage = on(1, more=["Compilation", "Live"], **{"track-count": 20}, **VARIOUS)
    assert placed(on_stage, live).why is Why.MOVES
    # The studio album is sure, whatever else there is.
    assert placed(sampler(1), live, album(3)).option["release"] == uid(3)


def also_heard(title, other, about=""):
    """The place of a song on a sampler, whose sound is a second recording's
    too, which is on an album."""
    recordings = {
        uid(1): recording(1, titled(sampler(1), title)),
        uid(2): recording(2, other) | {"disambiguation": about},
    }
    asked = [Song("1", uid(1), 200, (uid(1), uid(2)))]
    [place] = sort(asked, recordings, {uid(1): Shelf({"1"})}, Preferences(), DISSOLVE)
    return place.why


def test_a_live_recording_does_not_make_the_song_live():
    live = on(2, more=["Live"], **{"track-count": 10})
    assert also_heard("Harbour (1990 edit)", live, "live, Pier Tour") is Why.BEST
    assert also_heard("Harbour (1990 edit)", album(2), "live, Pier Tour") is Why.BEST
    assert also_heard("Harbour (live)", live, "live, Pier Tour") is Why.MOVES
    assert also_heard("Harbour (1990 edit)", album(2)) is Why.MOVES


def test_a_plain_radio_edit_is_not_the_one_somebody_made():
    remix = titled(album(2), "Harbour (Ann Lee radio edit)")
    assert also_heard("Harbour (radio edit)", remix) is Why.BEST
    assert also_heard("Harbour (Ann Lee edit)", remix) is Why.MOVES
    # Samplers often leave the mix out.
    assert also_heard("Harbour", remix) is Why.MOVES


def test_an_album_of_remixes_is_for_mixes():
    remixes = on(2, more=["Remix"], **{"track-count": 10})
    assert placed(sampler(1), remixes).why is Why.BEST
    assert placed(titled(sampler(1), "Harbour (Ann mix)"), remixes).why is Why.MOVES


def test_an_album_does_not_come_a_second_time_as_another_edition():
    first = {uid(9): Shelf({"x"}, group=uid(502))}
    place = placed(sampler(1), album(2), there=first.items())
    assert (place.why, place.maybe["release"]) == (Why.BEST, uid(2))
    # Unless that edition is there as well, or another album will do.
    both = first | {uid(2): Shelf({"y"})}
    assert placed(sampler(1), album(2), there=both.items()).why is Why.MOVES
    other = placed(sampler(1), album(2), single(3), there=first.items())
    assert other.option["release"] == uid(3)


async def test_one_with_only_a_live_album_is_looked_for_by_name(musicbrainz):
    live = on(2, more=["Live"], **{"track-count": 10})
    studio = recording(3, album(3)) | {"length": 200_000}
    musicbrainz[1]["recording"] = by_name([recording(1, sampler(1), live), studio])
    found = await look_up([Song("a", uid(1), 200, (uid(1),))], Preferences())
    assert found.songs[0].recordings == (uid(1), uid(3))


@pytest.mark.parametrize("order", [(1, 2), (2, 1)])
def test_a_song_looks_again_once_an_album_got_more_songs(order):
    # The album has as many songs as its own until the other one joins it.
    songs = {
        1: (2, [track(album(2), 1), track(album(3), 1)]),
        2: (4, [single(4), track(album(3), 2)]),
    }
    asked = {n: songs[n] for n in order}
    assert sorted_out(asked, {2: 1, 3: 2}) == {1: uid(3), 2: uid(3)}


def test_a_song_on_an_album_of_its_artists_gets_no_suggestion():
    live = on(2, more=["Live"], **{"track-count": 10})
    assert placed(album(1), live).maybe is None
    assert placed(sampler(1), live).maybe


def loose(*releases, there=(), mode=DISSOLVE, **options):
    """The place of a song whose tags name no release."""
    asked = [Song("1", "", 200, (uid(1),))]
    recordings = {uid(1): recording(1, *releases)}
    return sort(asked, recordings, dict(there), Preferences(), mode, **options)[0]


@pytest.mark.parametrize("mode", Compilations)
def test_a_song_without_an_album_goes_to_one_of_its_artists_only(mode):
    there = {uid(3): Shelf({"x"})}.items()
    assert loose(sampler(1), album(2), album(3), there=there, mode=mode).option["release"] == uid(3)
    assert loose(sampler(1), album(2), mode=mode).option["release"] == uid(2)
    # Set aside by an earlier run, as far as can be told: it stays so.
    assert loose(sampler(3), there=there, mode=mode, alone=True).why is Why.BEST


def test_a_song_without_an_album_follows_onto_a_track_that_gets_free():
    early, late = track(album(2), 1), track(album(3, of=12), 2)
    recordings = {uid(1): recording(1, early), uid(2): recording(2, early, late)}
    shelves = {
        uid(2): Shelf({"2", "a"}, {uid(1000): {"2"}}),
        uid(3): Shelf({"b", "c", "d"}),
    }
    asked = [Song("1", "", 200, (uid(1),)), Song("2", uid(2), 200, (uid(2),))]
    places = sort(asked, recordings, shelves, Preferences(), DISSOLVE)
    assert [p.option["release"] for p in places if p.why is Why.MOVES] == [uid(2), uid(3)]


def test_it_says_whether_a_song_is_right_where_it_is():
    here = placed(album(1))
    assert (here.fits, here.now["release"]) == (Fits.LISTED, uid(1))
    assert placed(album(1, seconds=300)).fits is Fits.OTHER_LENGTH
    assert loose(album(2)).fits is Fits.NO_ALBUM
    asked = [Song("1", uid(9), 200, (uid(1),)), Song("2", uid(9), 200, (uid(2),))]
    places = sort(asked, {uid(1): recording(1, album(2))}, {}, Preferences(), DISSOLVE)
    assert [(p.why, p.fits) for p in places] == [
        (Why.UNLISTED, Fits.UNLISTED),
        (Why.UNKNOWN, Fits.UNKNOWN),
    ]


def test_a_song_goes_where_it_makes_an_album_fuller():
    def goes(now, then):
        """From an album of so many songs to another, each as (there, of)."""
        (here, of), (others, of_other) = now, then
        came_out_on = [track(album(2, of=of), 1), track(album(3, of=of_other), 1)]
        return sorted_out({1: (2, came_out_on)}, {2: here - 1, 3: others})[1] == uid(3)

    # Not where most songs are: this one makes it complete.
    assert goes((5, 20), (4, 5))
    assert goes((2, 12), (9, 12))
    # As full as its own now, and fuller with it.
    assert goes((3, 12), (3, 12))
    assert not goes((4, 10), (3, 20))
    assert not goes((3, 12), (2, 12))
    # Half there, so it stays together.
    assert not goes((6, 12), (11, 12))


def test_a_song_off_a_compilation_fills_the_fuller_album():
    songs = {1: (1, [sampler(1), track(album(2, of=40), 1), track(album(3, of=8), 1)])}
    assert sorted_out(songs, {2: 9, 3: 7}) == {1: uid(3)}


def test_a_song_of_which_nothing_says_what_it_is_stays():
    [place] = sort([Song("1", uid(1), 200, ())], {}, {}, Preferences(), DISSOLVE)
    assert place.why is Why.UNHEARD


class TestAfresh:
    """All songs taken off their albums, and the fullest made of them."""

    def afresh(self, songs, there=None, **options):
        songs = {n: (now, [track(r, n) for r in on]) for n, (now, on) in songs.items()}
        return sorted_out(songs, there or {}, fresh=True, **options)

    def test_scattered_songs_come_together_on_the_fullest_album(self):
        # Each on an album of its own, one of them half there.
        full = album(9, of=4)
        songs = {n: (n, [album(n, of=2), full]) for n in range(1, 5)}
        assert self.afresh(songs) == dict.fromkeys(songs, uid(9))
        assert sorted_out(songs, {}) != dict.fromkeys(songs, uid(9))

    def test_a_full_album_stays_as_it_is(self):
        songs = {n: (8, [album(8, of=4), album(9, of=12)]) for n in range(1, 5)}
        songs |= {n: (9, [album(9, of=12)]) for n in range(5, 9)}
        assert set(self.afresh(songs).values()) == {"best"}

    def test_a_large_album_nearly_full_beats_a_tiny_full_one(self):
        songs = {n: (8, [album(8, of=2), album(9, of=12)]) for n in (1, 2)}
        songs |= {n: (9, [album(9, of=12)]) for n in range(3, 12)}
        placed = self.afresh(songs)
        assert (placed[1], placed[2], placed[3]) == (uid(9), uid(9), "best")

    def test_an_album_comes_before_a_single(self):
        songs = {n: (8, [single(8), album(9, of=12)]) for n in (1, 2)}
        assert self.afresh(songs) == {1: uid(9), 2: uid(9)}

    def test_the_songs_of_others_there_count_and_keep_their_tracks(self):
        songs = {1: (7, [album(7, of=4), album(8, of=4), album(9, of=4)])}
        assert self.afresh(songs, {8: 1, 9: 3}) == {1: uid(9)}
        songs = {1: (7, [album(7, of=4), album(9, of=12)])}
        assert self.afresh(songs, {9: 8}) == {1: uid(9)}

    def test_an_album_counts_only_the_songs_no_fuller_one_took(self):
        first, second, third = (album(n, of=5) for n in (21, 22, 23))
        songs = {n: (n, [first]) for n in (1, 2)}
        songs |= {n: (n, [first, second]) for n in (3, 4, 5)}
        songs |= {6: (6, [second, third]), 7: (7, [third]), 8: (8, [third])}
        assert self.afresh(songs)[6] == uid(23)

    def test_a_song_on_no_album_goes_onto_no_compilation(self):
        one = recording(1, track(sampler(8, of=1), 1))
        songs = [Song("1", "", 200, (uid(1),))]
        [place] = sort(songs, {uid(1): one}, {}, Preferences(), EQUAL, fresh=True)
        assert place.why is Why.BEST

    def test_two_files_of_one_song_fill_one_track(self):
        one = recording(1, track(album(8, of=2), 1), track(album(9, of=2), 1))
        songs = [Song(id, uid(8), 200, (uid(1),)) for id in "ab"]
        shelves = {uid(8): Shelf({"a", "b"})}
        places = sort(songs, {uid(1): one}, shelves, Preferences(), DISSOLVE, fresh=True)
        # One on each album that has it, rather than both on one.
        assert sorted(p.why for p in places) == [Why.BEST, Why.MOVES]
        one = recording(1, track(album(8, of=2), 1))
        places = sort(songs, {uid(1): one}, shelves, Preferences(), DISSOLVE, fresh=True)
        assert sorted(p.why for p in places) == [Why.BEST, Why.THERE]

    def test_another_edition_only_for_what_the_first_lacks(self):
        def edition(n, of):
            return album(n, of=of, group=500)

        songs = {n: (0, [edition(8, 4), edition(9, 20)]) for n in range(1, 5)}
        songs[5] = (0, [edition(9, 20), album(7, of=20)])
        songs[6] = (0, [edition(9, 20)])
        placed = self.afresh(songs)
        assert {placed[n] for n in range(1, 5)} == {uid(8)}
        assert (placed[5], placed[6]) == (uid(7), uid(9))

    def test_a_bootleg_is_not_left_by_half_of_its_songs(self):
        bootleg = single(8, status="Bootleg")
        official = single(9, of=3)
        assert self.afresh({1: (8, [bootleg, official]), 2: (8, [bootleg])}) == {
            1: "best",
            2: "best",
        }
        # But by all of them, and for an album.
        both = {n: (8, [bootleg, official]) for n in (1, 2)}
        assert self.afresh(both) == {1: uid(9), 2: uid(9)}
        songs = {1: (8, [bootleg, album(7)]), 2: (8, [bootleg])}
        assert self.afresh(songs) == {1: uid(7), 2: "best"}

    def test_a_second_copy_starts_no_other_edition(self):
        def edition(n):
            return album(n, of=10, group=500)

        def out(*more):
            on = [track(r, 1) for r in (edition(8), edition(9), *more)]
            songs = [Song(id, uid(8), 200, (uid(1),)) for id in "ab"]
            shelves = {uid(8): Shelf({"a", "b"})}
            recordings = {uid(1): recording(1, *on)}
            places = sort(songs, recordings, shelves, Preferences(), DISSOLVE, fresh=True)
            return {p.option["release"] for p in places if p.why is Why.MOVES}

        assert out(best_of(7)) == {uid(7)}
        assert out(single(6)) == {uid(6)}
        # With nowhere else to go it does.
        assert out() == {uid(9)}

    def test_a_second_edition_mostly_there_stays_whole(self):
        def edition(n):
            return album(n, of=4, group=500)

        # Everything twice, on two editions, and all of it on a best-of too.
        on = {n: [track(r, n) for r in (edition(8), edition(9), best_of(7))] for n in range(1, 5)}
        songs = [Song(f"{r}-{n}", uid(r), 200, (uid(n),)) for n in on for r in (8, 9)]
        shelves = {uid(r): Shelf({f"{r}-{n}" for n in on}) for r in (8, 9)}
        recordings = {uid(n): recording(n, *releases) for n, releases in on.items()}
        places = sort(songs, recordings, shelves, Preferences(), DISSOLVE, fresh=True)
        assert {p.why for p in places} == {Why.BEST}

    def test_compilations_as_the_settings_say(self):
        songs = {n: (1, [sampler(1, of=4), album(n + 10, of=10)]) for n in range(1, 5)}
        assert self.afresh(songs) == {n: uid(n + 10) for n in songs}
        assert set(self.afresh(songs, mode=EQUAL).values()) == {"best"}
        assert set(self.afresh(songs, mode=GATHER).values()) == {"best"}

    def test_songs_out_on_compilations_only_are_packed_or_set_aside(self):
        songs = {1: (1, [sampler(1), sampler(2)]), 2: (2, [sampler(2)])}
        assert self.afresh(songs) == {1: uid(2), 2: "best"}
        assert self.afresh(songs, alone=True) == {1: "alone", 2: "alone"}

    def test_a_second_time_nothing_moves(self):
        songs = {
            n: (n, [album(20 + n % 3, of=6), album(30 + n % 4, of=5), sampler(40)])
            for n in range(1, 13)
        }
        first = self.afresh(songs)
        assert Why.MOVES not in first.values()
        now = {
            n: (next(r for r in range(20, 41) if uid(r) == first[n]), on)
            for n, (_, on) in songs.items()
        }
        assert set(self.afresh(now).values()) == {"best"}

    def test_a_single_of_one_track_joins_the_edition_with_all(self):
        one, all_ = single(8, of=1, group=500), single(9, of=3, group=500)
        both = [track(one, 1), track(all_, 1)]
        other = (9, [track(all_, 2)])
        assert self.afresh({1: (8, both), 2: other}) == {1: uid(9), 2: "best"}
        assert set(self.afresh({1: (9, both), 2: other}).values()) == {"best"}

    def test_editions_stay_two_where_one_has_no_room_for_a_song(self):
        one, other = single(8, of=2, group=500), single(9, of=3, group=500)
        songs = {
            1: (8, [track(one, 1), track(other, 1)]),
            2: (8, [track(one, 2)]),
            3: (9, [track(other, 3)]),
        }
        assert set(self.afresh(songs).values()) == {"best"}

    def test_a_full_edition_does_not_go_into_one_that_stays_mostly_empty(self):
        one, other = single(8, of=1, group=500), single(9, of=30, group=500)
        songs = {1: (8, [track(one, 1), track(other, 1)]), 2: (9, [track(other, 2)])}
        assert set(self.afresh(songs).values()) == {"best"}

    def test_two_starts_of_an_album_become_one_on_the_longer_edition(self):
        def edition(n, of):
            return album(n, of=of, group=500)

        # Emptier than the first was, 6 of 15 after 5 of 11: still one album.
        short, long = edition(8, 11), edition(9, 15)
        songs = {n: (8, [track(short, n), track(long, n)]) for n in range(1, 6)}
        songs[6] = (9, [track(long, 12)])
        assert self.afresh(songs) == {n: uid(9) for n in range(1, 6)} | {6: "best"}

    def test_a_file_of_another_length_does_not_keep_an_edition_of_its_own(self):
        few, most = album(8, of=4, group=500), album(9, of=4, group=500)
        recordings = {
            uid(1): recording(1, track(most, 1)),
            uid(2): recording(2, track(most, 2)),
            uid(3): recording(3, track(few, 3), track(most, 3)),
        }
        songs = [Song("1", uid(9), 200, (uid(1),)), Song("2", uid(9), 200, (uid(2),))]
        songs.append(Song("3", uid(8), 340, (uid(3),)))
        shelves = {uid(8): Shelf({"3"}), uid(9): Shelf({"1", "2"})}
        places = sort(songs, recordings, shelves, Preferences(), DISSOLVE, fresh=True)
        assert [p.why for p in places] == [Why.BEST, Why.BEST, Why.MOVES]
        assert places[2].option["release"] == uid(9)

    def test_an_album_does_not_go_into_a_bootleg_of_it(self):
        own = album(8, of=4, group=500)
        bootleg = album(9, of=4, group=500, status="Bootleg")
        recordings = {
            uid(1): recording(1, track(own, 1), track(bootleg, 1)),
            uid(2): recording(2, track(bootleg, 2)),
            uid(3): recording(3, track(bootleg, 3)),
        }
        songs = [Song("1", uid(8), 200, (uid(1),))]
        songs += [Song(str(n), uid(9), 200, (uid(n),)) for n in (2, 3)]
        shelves = {uid(8): Shelf({"1"}), uid(9): Shelf({"2", "3", "of others"})}
        places = sort(songs, recordings, shelves, Preferences(), DISSOLVE, fresh=True)
        assert Why.MOVES not in [p.why for p in places]

    @pytest.mark.parametrize(("title", "joins"), [("Harbour", True), ("Harbour (live)", False)])
    def test_the_other_edition_may_have_a_recording_of_its_own(self, title, joins):
        few, most = album(8, of=4, group=500), album(9, of=4, group=500)
        there = track(most, 3)
        there["media"][0]["track"][0]["title"] = title
        recordings = {
            uid(1): recording(1, track(most, 1)),
            uid(2): recording(2, track(most, 2)),
            uid(3): recording(3, track(few, 3)),
            uid(4): recording(4, there),
        }
        songs = [Song(str(n), uid(9), 200, (uid(n),)) for n in (1, 2)]
        songs.append(Song("3", uid(8), 340, (uid(3), uid(4))))
        shelves = {uid(8): Shelf({"3"}), uid(9): Shelf({"1", "2"})}
        places = sort(songs, recordings, shelves, Preferences(), DISSOLVE, fresh=True)
        assert (places[2].why is Why.MOVES) is joins

    def test_a_song_makes_room_for_one_that_fits_nowhere_else(self):
        """The first could be either track of the other edition."""
        few, most = single(8, of=2, group=500), single(9, of=4, group=500)
        [medium] = most["media"]
        [one] = medium["track"]
        two = [one | {"id": uid(1000)}, one | {"id": uid(2000), "length": 203_000}]
        recordings = {
            uid(1): recording(1, track(few, 1), most | {"media": [medium | {"track": two}]}),
            uid(2): recording(2, track(few, 2), track(most, 1)),
            uid(3): recording(3, track(most, 3)),
        }
        songs = [Song(str(n), uid(8), 200, (uid(n),)) for n in (1, 2)]
        songs.append(Song("3", uid(9), 200, (uid(3),)))
        shelves = {uid(8): Shelf({"1", "2"}), uid(9): Shelf({"3"})}
        places = sort(songs, recordings, shelves, Preferences(), DISSOLVE, fresh=True)
        assert [p.option and p.option["track"] for p in places] == [uid(2000), uid(1000), None]

    def test_a_second_file_does_not_bring_back_an_edition_that_was_joined(self):
        """It is on a release MusicBrainz does not list for the song."""
        one, all_ = single(8, of=1, group=500), single(9, of=3, group=500)
        recordings = {
            uid(1): recording(1, track(one, 1), track(all_, 1)),
            uid(2): recording(2, track(all_, 2)),
            # On the single only, as a recording of its own.
            uid(3): recording(3, track(one, 1)),
        }
        songs = [Song("1", uid(8), 200, (uid(1),)), Song("copy", uid(7), 200, (uid(3),))]
        songs.append(Song("2", uid(9), 200, (uid(2),)))
        shelves = {uid(7): Shelf({"copy"}), uid(8): Shelf({"1"}), uid(9): Shelf({"2"})}
        places = sort(songs, recordings, shelves, Preferences(), DISSOLVE, fresh=True)
        assert [p.option and p.option["release"] for p in places] == [uid(9), None, None]

    def test_a_remix_of_another_ones_song_goes_with_the_album_it_is_on(self):
        remixer = {"artist-credit": credit(("Ann", "", uid(77)))}
        few, most = album(8, of=4, group=500, **remixer), album(9, of=4, group=500, **remixer)
        recordings = {
            uid(1): recording(1, track(most, 1)) | remixer,
            uid(2): recording(2, track(most, 2)) | remixer,
            uid(3): recording(3, track(few, 3), track(most, 3))
            | {"artist-credit": credit(("The Piers", "", uid(78)))},
        }
        songs = [Song(str(n), uid(now), 200, (uid(n),)) for n, now in ((1, 9), (2, 9), (3, 8))]
        shelves = {uid(8): Shelf({"3"}), uid(9): Shelf({"1", "2"})}
        places = sort(songs, recordings, shelves, Preferences(), DISSOLVE, fresh=True)
        assert [p.why for p in places] == [Why.BEST, Why.BEST, Why.MOVES]

    def test_an_edition_a_second_file_stays_on_is_not_joined(self):
        one, all_ = single(8, of=1, group=500), single(9, of=3, group=500)
        recordings = {
            uid(1): recording(1, track(one, 1), track(all_, 1)),
            uid(2): recording(2, track(all_, 2)),
        }
        songs = [Song("1", uid(8), 200, (uid(1),)), Song("copy", uid(8), 90, (uid(1),))]
        songs.append(Song("2", uid(9), 200, (uid(2),)))
        shelves = {uid(8): Shelf({"1", "copy"}), uid(9): Shelf({"2"})}
        places = sort(songs, recordings, shelves, Preferences(), DISSOLVE, fresh=True)
        assert Why.MOVES not in [p.why for p in places]

    def test_an_album_is_not_taken_apart_onto_a_single_for_each_song(self):
        # A second edition, mostly empty, comes after all singles.
        first, second = (album(n, of=20, group=500) for n in (8, 9))
        songs = {n: (8, [first]) for n in range(1, 9)}
        songs |= {n: (9, [second, single(n, of=1)]) for n in (11, 12, 13)}
        assert set(self.afresh(songs).values()) == {"best"}

    def test_an_album_does_not_change_to_another_edition_for_nothing(self):
        few, most = album(8, of=4, group=500), album(9, of=20, group=500)
        songs = {n: (9, [few, most]) for n in (1, 2)}
        assert set(self.afresh(songs).values()) == {"best"}
        # With a song that is on the other one it does.
        assert self.afresh({**songs, 3: (8, [few])}) == {1: uid(8), 2: uid(8), 3: "best"}

    @pytest.mark.parametrize("status", ["Withdrawn", "Promotion"])
    def test_an_album_goes_back_together_with_songs_that_fill_others(self, status):
        """Most of it is on an album of its own, one song with another's."""
        whole = album(9, of=20, status=status)
        songs = {n: (9, [whole, album(8, of=4)]) for n in (1, 2, 3)}
        songs[4] = (9, [whole, album(7, of=4)])
        songs[5] = (6, [album(6, of=9), album(7, of=4)])
        placed = self.afresh(songs)
        if status == "Withdrawn":
            assert {placed[n] for n in range(1, 5)} == {"best"}
        else:
            assert placed == {**dict.fromkeys((1, 2, 3), uid(8)), 4: uid(7), 5: uid(7)}

    def test_what_stays_of_an_album_gets_back_what_would_be_alone(self):
        whole = album(9, of=20)
        songs = {n: (9, [whole]) for n in (1, 2)}
        songs[3] = (9, [whole, album(8, of=1)])
        songs[4] = (9, [whole, album(7, of=2)])
        placed = self.afresh(songs, {7: 1})
        # The other one completes an album.
        assert (placed[3], placed[4]) == ("best", uid(7))

    def test_an_album_of_a_kind_avoided_is_not_put_back_together(self):
        remixes = album(9, more=["Remix"])
        # Of various artists, but not filed as a compilation.
        various = album(9, **VARIOUS)
        for whole, kinds in ((remixes, ("Remix",)), (various, ())):
            songs = {n: (9, [whole, album(n + 10)]) for n in (1, 2, 3)}
            placed = self.afresh(songs, preferences=Preferences(avoid_types=kinds))
            assert placed == {n: uid(n + 10) for n in songs}

    def test_a_song_does_not_go_back_to_an_album_it_is_not_on(self):
        songs = {n: (9, [album(9, of=4)]) for n in (1, 2)} | {3: (9, [album(8)])}
        assert self.afresh(songs) == {1: "best", 2: "best", 3: uid(8)}

    def test_a_song_does_not_go_back_to_a_track_another_one_got(self):
        whole, other = album(9, of=20), album(8, of=1)
        recordings = {
            uid(1): recording(1, track(whole, 1), track(other, 1)),
            uid(2): recording(2, track(whole, 1)),
        }
        songs = [Song("1", uid(9), 200, (uid(1),)), Song("2", uid(7), 200, (uid(2),))]
        shelves = {uid(9): Shelf({"1"}), uid(7): Shelf({"2"})}
        places = sort(songs, recordings, shelves, Preferences(), DISSOLVE, fresh=True)
        assert [p.option and p.option["release"] for p in places] == [uid(8), uid(9)]


def on_an_album(query):
    return "primarytype" in query


@pytest.mark.parametrize(
    ("title", "other", "seconds", "found"),
    [
        ("Harbour (Ann remix)", "Harbour (Ann radio edit)", 201, "sure"),
        ("Harbour (club mix)", "Harbour", 201, "sure"),
        ("Harbour (Ann remix)", "Harbour (Ann radio edit)", 300, "maybe"),
        ("Harbour (Ann remix)", "Harbour (Ben remix)", 201, None),
        ("Harbour (DJ Ann remix)", "Harbour (DJ Ben remix)", 201, None),
        ("Harbour (Ann’s mix)", "Harbour (Ben’s mix)", 201, None),
        ("Harbour (Ann & De Donnatis mix)", "Harbour (De Donatis mix)", 201, "sure"),
        ("Harbour (Ann & Ben Page Dub remix)", "Harbour (Ben & Zero Gravity remix)", 201, None),
        ("Harbour (Ann 2010 remix)", "Harbour (Ann 2014 remix)", 201, None),
        ("Harbour (Ann remix)", "Harbour", 201, None),
        ("Harbour (Part 1)", "Harbour (Part 2)", 201, None),
        ("Harbour", "Harbour (live)", 201, None),
    ],
)
async def test_the_same_mix_is_found_however_it_is_written(
    musicbrainz, title, other, seconds, found
):
    own = recording(2, titled(album(2, seconds=seconds), other), title=other)
    own |= {"length": seconds * 1000}
    of = recording(1, titled(sampler(1), title), title=title)
    musicbrainz[1]["recording"] = lambda query: {
        "recordings": [of] if "rid:(" in query else [own] if on_an_album(query) else []
    }
    answer = await look_up([Song("a", uid(1), 200, (uid(1),))], Preferences())
    assert has_home(answer.songs[0], answer.recordings) == (found == "sure")
    [place] = sort(answer.songs, answer.recordings, {}, Preferences(), DISSOLVE, maybe=answer.maybe)
    assert (place.why is Why.MOVES) == (found == "sure")
    assert bool(place.maybe) == (found == "maybe")


async def test_a_title_is_asked_for_as_it_is_written(musicbrainz):
    asked = []

    def answer(query):
        asked.append(query)
        return {"recordings": [recording(1, sampler(1), title="Can’t Get Over (Ann remix)")]}

    musicbrainz[1]["recording"] = answer
    await look_up([Song("a", uid(1), 200, (uid(1),))], Preferences())
    assert len(asked) == 3
    assert all('recording:"Can’t Get Over"' in query for query in asked[1:])


def test_a_sound_names_the_other_recordings_of_the_same_version():
    def said(n, title, artist="The Piers"):
        return {"id": uid(n), "title": title, "artists": [{"id": "", "name": artist}]}

    sound = [
        said(1, "Harbour (Ann remix)"),
        said(2, "Harbour (Ann radio edit)"),
        said(3, "Harbour (Ben remix)"),
        said(4, "Harbour (Ann remix)", "Somebody"),
    ]
    assert heard_as(sound, uid(1)) == {uid(1), uid(2)}
    assert heard_as(sound, uid(9)) == set()


class TestJoin:
    """Only editions of one album put together."""

    def join(self, songs, there=None, **options):
        songs = {n: (now, [track(r, n) for r in on]) for n, (now, on) in songs.items()}
        return sorted_out(songs, there or {}, join=True, **options)

    def test_the_smaller_edition_goes_into_the_one_with_room_for_all(self):
        few, most = album(8, of=4, group=500), album(9, of=6, group=500)
        songs = {1: (8, [few, most])} | {n: (9, [most]) for n in range(2, 5)}
        assert self.join(songs) == {1: uid(9), 2: "best", 3: "best", 4: "best"}

    def test_every_other_song_stays_where_it_is(self):
        songs = {
            # Off a sampler, and off a single: only sorting does that.
            1: (1, [sampler(1), album(2)]),
            2: (3, [single(3), album(2)]),
            3: (2, [album(2)]),
        }
        assert set(self.join(songs).values()) == {"best"}
        assert set(self.join(songs, fresh=True, whole_too=True).values()) == {"best"}
        assert sorted_out(songs, {})[1] == uid(2)

    def test_an_edition_with_a_song_nobody_knows_stays(self):
        few, most = album(8, of=4, group=500), album(9, of=6, group=500)
        recordings = {
            uid(1): recording(1, track(few, 1), track(most, 1)),
            uid(2): recording(2, track(most, 2)),
        }
        songs = [Song("1", uid(8), 200, (uid(1),)), Song("2", uid(9), 200, (uid(2),))]
        songs += [Song("3", uid(8), 200, (uid(3),)), Song("4", uid(8), 200, ())]
        songs += [Song("5", uid(7), 200, (uid(2),))]
        shelves = {uid(8): Shelf({"1", "3", "4"}), uid(9): Shelf({"2"}), uid(7): Shelf({"5"})}
        places = sort(songs, recordings, shelves, Preferences(), DISSOLVE, join=True)
        assert [p.why.value for p in places] == ["best", "best", "unknown", "unheard", "unlisted"]

    def test_no_setting_keeps_editions_apart(self):
        kinds = [
            (sampler, DISSOLVE, Preferences(avoid_types=("Compilation",))),
            (album, EQUAL, Preferences(avoid_types=("Live",))),
        ]
        for kind, mode, preferences in kinds:
            more = {} if kind is sampler else {"more": ["Live"]}
            few, most = kind(8, of=4, group=500, **more), kind(9, of=6, group=500, **more)
            songs = {1: (8, [few, most])} | {n: (9, [most]) for n in range(2, 5)}
            for whole_too in (False, True):
                joined = self.join(songs, mode=mode, preferences=preferences, whole_too=whole_too)
                assert joined[1] == uid(9)
