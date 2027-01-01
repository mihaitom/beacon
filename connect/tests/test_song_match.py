"""Tests for core/song_match.py: files that belong to no album together, each
found by its sound or its name."""

# ruff: noqa: F811 - the shared fixture is named as a parameter

import os
from dataclasses import replace

import pytest

from core import mb_ask, song_match, tag_match
from core.mb_release import VARIOUS_ARTISTS
from core.paths import cache_dir
from core.song_sound import Sound
from core.tag_match import Preferences
from tests.test_tag_match import credit, file, musicbrainz, uid  # noqa: F401


def on(n, title="Album", seconds=200, kind="Album", more=(), group=None, **release):
    track = {"id": uid(100 + n), "title": "Harbour", "length": seconds * 1000}
    return {
        "id": uid(n),
        "title": title,
        "status": "Official",
        "release-group": {
            "id": uid(group or 500 + n),
            "primary-type": kind,
            "secondary-types": list(more),
        },
        "media": [{"position": 1, "track": [track]}],
        **release,
    }


def recording(n, *releases, title="Harbour", artist="The Piers"):
    by = credit((artist, ""))
    return {"id": uid(n), "title": title, "artist-credit": by, "releases": list(releases)}


def sound(*songs, sure=True):
    listed = [
        {"id": uid(n), "title": title, "artists": [{"id": "", "name": artist}]}
        for n, title, artist in songs
    ]
    return Sound("x", sure, listed)


def listed(*releases, seconds=200, **preferences):
    found = song_match.options([recording(1, *releases)], seconds, Preferences(**preferences))
    return [option["release"] for option in found]


def test_the_artists_own_album_comes_before_a_compilation():
    various = {"artist-credit": credit(("Various Artists", "", VARIOUS_ARTISTS))}
    releases = [
        on(1, more=["Compilation"], date="1990"),
        on(2, date="1991", **various),
        on(3, kind="Single", date="1992"),
        on(4, date="1999"),
        on(5, date="1995"),
        on(6, date="1980", status="Bootleg"),
    ]
    assert listed(*releases) == [uid(n) for n in (5, 4, 3, 1, 2, 6)]


@pytest.mark.parametrize(
    ("preferences", "order"),
    [
        ({}, [1, 2, 3, 4, 5]),
        ({"avoid_types": ("Compilation",)}, [1, 2, 3, 4, 5]),
        ({"avoid_types": ("Album",)}, [2, 1, 3, 4, 5]),
        ({"types": ("Single", "Album")}, [2, 1, 3, 4, 5]),
        ({"types": ("Compilation",)}, [4, 5, 1, 2, 3]),
        ({"types": ("Album", "Compilation")}, [1, 3, 4, 5, 2]),
        ({"types": ("Live",)}, [3, 1, 2, 4, 5]),
        # Of one artist, and listed for itself.
        ({"types": ("Best-of",)}, [4, 1, 2, 3, 5]),
        ({"types": ("Compilation",), "avoid_types": ("Best-of",)}, [5, 1, 2, 3, 4]),
    ],
)
def test_the_librarys_settings_say_which_kind_comes_first(preferences, order):
    various = {"artist-credit": credit(("Various Artists", "", VARIOUS_ARTISTS))}
    releases = [
        on(5, more=["Compilation"], date="1995", **various),
        on(4, more=["Compilation"], date="1994"),
        on(3, more=["Live"], date="1993"),
        on(2, kind="Single", date="1992"),
        on(1, date="1999"),
    ]
    assert listed(*releases, **preferences) == [uid(n) for n in order]


def test_a_track_as_long_as_the_file_comes_before_all_others():
    assert listed(on(1, seconds=300), on(2, kind="Single"), seconds=203) == [uid(2), uid(1)]


def test_the_cut_nearest_to_the_file_comes_first():
    recordings = [
        recording(n, on(n, seconds=seconds, kind="Single", date=date), title="Harbour")
        for n, seconds, date in ((1, 195, "1990"), (2, 200, "1999"), (3, 200, "1998"))
    ]
    found = song_match.options(recordings, 200, Preferences())
    assert [option["release"] for option in found] == [uid(3), uid(2), uid(1)]


def test_of_an_albums_editions_one_is_enough():
    assert listed(on(1, group=9, date="2001"), on(2, group=9, date="1999")) == [uid(2)]


def test_what_is_avoided_comes_last():
    releases = [on(1, kind="Single"), on(2, kind="Album")]
    assert listed(*releases, avoid_types=("Album",)) == [uid(1), uid(2)]


HARBOURS = [(n, "Harbour", "The Piers") for n in range(1, 4)]


@pytest.mark.parametrize(
    ("heard", "clear"),
    [
        (sound((1, "Harbour", "The Piers"), (2, "Harbour (club mix)", "The Piers")), True),
        (sound((1, "Harbour", "The Piers"), (2, "Lanterns", "The Piers")), False),
        (sound((1, "Harbour", "The Piers"), (2, "Harbour", "Somebody")), False),
        (sound((1, "Harbour", "The Piers"), sure=False), False),
        # Whichever is named first.
        (sound((1, "Harbour (club mix)", "The Piers"), (2, "Harbour", "The Piers")), True),
        (sound((1, "One", "The Piers"), (2, "One More Time", "The Piers")), False),
        (sound((1, "One More Time", "The Piers"), (2, "One", "The Piers")), False),
        # What is in brackets is about the version, whatever it says.
        (sound((1, "Harbour", "The Piers"), (2, "Harbour (the vocals)", "The Piers")), True),
        # Strays are each another song, and a doubt is one filed again and again.
        (sound(*HARBOURS, (4, "Lanterns", "The Piers"), (5, "Gulls", "Somebody")), True),
        (sound(*HARBOURS, (4, "Lanterns", "The Piers"), (5, "Lanterns", "The Piers")), False),
        (sound(*HARBOURS, (4, "Harbour", "X"), (5, "Gulls", "Y"), (6, "Tide", "Z")), False),
        (sound(*HARBOURS[:2], (4, "Lanterns", "The Piers")), False),
        # One without a name says nothing against it.
        (sound((1, "Harbour", "The Piers"), (2, "", "")), True),
    ],
)
async def test_two_songs_under_one_sound_are_for_a_listener(musicbrainz, heard, clear):
    musicbrainz[1]["recording"] = {"recordings": [recording(1, on(1))]}
    found = await song_match.heard([file("a", seconds=200)], {"a": heard}, Preferences())
    assert found["a"]["clear"] is clear


async def test_a_single_stray_is_neither_a_doubt_nor_an_option(musicbrainz):
    asked, answers = musicbrainz
    # The stray's album would come first.
    stray = recording(1, on(1, date="1970"), artist="Somebody")
    answers["recording"] = {"recordings": [stray, recording(2, on(2, date="1999"))]}
    songs = [(n, "Harbour", "The Piers") for n in range(2, 21)]
    heard = {"a": sound((1, "Harbour", "Somebody"), *songs)}
    found = await song_match.heard([file("a", seconds=200)], heard, Preferences())
    assert found["a"]["clear"] is True
    assert uid(1) not in asked[0][1]["query"]


async def test_a_recording_listed_several_times_counts_once(musicbrainz):
    musicbrainz[1]["recording"] = {"recordings": [recording(n, on(n)) for n in (1, 2)]}
    # Three times as many as the other song only if counted again and again.
    songs = [(n, "Harbour", "The Piers") for n in (1, 2, 1, 1, 2, 2)]
    heard = {"a": sound(*songs, (11, "Lanterns", "Somebody"))}
    found = await song_match.heard([file("a", seconds=200)], heard, Preferences())
    assert found["a"]["clear"] is False


async def test_of_a_songs_versions_the_length_tells_which_it_is(musicbrainz):
    plain, remix = (
        "Only When the Harbour Sleeps",
        "Only When the Harbour Sleeps (Dan the Gull remix)",
    )
    album, single = on(1), on(2, seconds=300)
    album["media"][0]["track"][0]["title"] = plain
    single["media"][0]["track"][0]["title"] = remix
    recordings = [recording(1, album, title=plain), recording(2, single, title=remix)]
    musicbrainz[1]["recording"] = {"recordings": recordings}
    heard = sound((1, plain, "The Piers"), (2, remix, "The Piers"))
    for seconds, first in ((200, plain), (300, remix)):
        found = await song_match.heard([file("a", seconds=seconds)], {"a": heard}, Preferences())
        assert found["a"]["clear"] is True
        [song] = found["a"]["songs"]
        assert (song["song"], song["entries"]) == (f"The Piers - {plain}", 2)
        assert song["options"][0]["title"] == first


async def test_a_stray_is_not_taken_where_the_song_itself_has_no_album(musicbrainz):
    musicbrainz[1]["recording"] = {"recordings": [recording(4, on(4), title="Lanterns")]}
    heard = sound(*HARBOURS, (4, "Lanterns", "The Piers"))
    found = await song_match.heard([file("a", seconds=200)], {"a": heard}, Preferences())
    assert found["a"]["clear"] is False


async def test_all_files_are_asked_about_at_once(musicbrainz):
    asked, answers = musicbrainz
    answers["recording"] = {"recordings": [recording(1, on(1)), recording(2, on(2))]}
    sounds = {
        "a": sound((1, "Harbour", "The Piers")),
        "b": sound((2, "Harbour", "The Piers")),
        "c": Sound(),
    }
    files = [file(id, seconds=200) for id in "abc"]
    found = await song_match.heard(files, sounds, Preferences())
    assert {id: s["songs"][0]["options"][0]["release"] for id, s in found.items()} == {
        "a": uid(1),
        "b": uid(2),
    }
    [(_, params)] = asked
    assert params["query"] == f"rid:({uid(1)} OR {uid(2)})"


async def test_songs_of_one_album_get_the_same_edition(musicbrainz):
    # Each has an earlier one the other song is not on.
    both = [on(3, group=9, date="2003"), on(4, group=9, date="2002")]
    musicbrainz[1]["recording"] = {
        "recordings": [
            recording(1, on(1, group=9, date="1999"), *both),
            recording(2, on(2, group=9, date="1998"), *reversed(both)),
        ]
    }
    sounds = {id: sound((n, "Harbour", "The Piers")) for id, n in (("a", 1), ("b", 2))}
    files = [file(id, seconds=200) for id in "ab"]
    found = await song_match.heard(files, sounds, Preferences())
    assert {s["songs"][0]["options"][0]["release"] for s in found.values()} == {uid(4)}


async def test_an_edition_with_another_cut_is_not_taken_to_keep_songs_together(musicbrainz):
    musicbrainz[1]["recording"] = {
        "recordings": [
            recording(1, on(1, group=9), on(3, group=9, seconds=300)),
            recording(2, on(3, group=9)),
        ]
    }
    sounds = {id: sound((n, "Harbour", "The Piers")) for id, n in (("a", 1), ("b", 2))}
    files = [file(id, seconds=200) for id in "ab"]
    found = await song_match.heard(files, sounds, Preferences())
    assert found["a"]["songs"][0]["options"][0]["release"] == uid(1)


async def test_a_song_by_its_name_and_then_by_its_words(musicbrainz):
    asked, answers = musicbrainz
    wanted = {"recordings": [recording(1, on(1))]}
    answers["recording"] = lambda query: wanted if "~1" in query else {"recordings": []}
    [song], _ = await song_match.called("Harbuor", "Piers", 200, Preferences())
    [found] = song["options"]
    assert song["song"] == "The Piers - Harbour"
    assert (found["title"], found["artist"], found["track"]) == ("Harbour", "The Piers", uid(101))
    assert [params["query"] for _, params in asked[:2]] == [
        'recording:"Harbuor" AND artist:"Piers" AND dur:[193000 TO 207000]',
        'recording:"Harbuor" AND artist:"Piers"',
    ]
    before = len(asked)
    assert await song_match.called(" ", "Piers", 200, Preferences()) == ([], True)
    assert len(asked) == before


async def test_one_as_long_as_the_file_is_found_among_hundreds(musicbrainz):
    live = {"recordings": [recording(1, on(1, seconds=400))]}
    studio = {"recordings": [recording(2, on(2))]}
    musicbrainz[1]["recording"] = lambda query: studio if "dur:" in query else live
    [found], _ = await song_match.called("Harbour", "The Piers", 200, Preferences())
    assert [option["release"] for option in found["options"]] == [uid(2), uid(1)]


@pytest.mark.parametrize(("seconds", "clear"), [(200, True), (400, False), (0, True)])
async def test_another_cut_is_not_chosen_beforehand(musicbrainz, seconds, clear):
    musicbrainz[1]["recording"] = {"recordings": [recording(1, on(1, seconds=seconds))]}
    heard = {"a": sound((1, "Harbour", "The Piers"))}
    found = await song_match.heard([file("a", seconds=200)], heard, Preferences())
    assert found["a"]["clear"] is clear


def test_a_video_is_no_song_to_choose():
    video = recording(1, on(1)) | {"video": True}
    assert song_match.options([video], 200, Preferences()) == []


async def test_no_answer_is_not_no_song(musicbrainz):
    musicbrainz[1]["recording"] = None
    with pytest.raises(mb_ask.Unavailable):
        await song_match.called("Harbour", "", 0, Preferences())


async def test_each_song_a_sound_may_be_has_albums_of_its_own(musicbrainz):
    answers = musicbrainz[1]
    recordings = [recording(n, on(n, group=n)) for n in range(1, 4)]
    recordings.append(recording(4, on(4), title="Lanterns"))
    answers["recording"] = {"recordings": recordings}
    songs = [(n, "Harbour", "The Piers") for n in range(1, 4)]
    heard = {"a": sound((4, "Lanterns", "The Piers"), *songs)}
    found = await song_match.heard([file("a", seconds=200)], heard, Preferences())
    # The one filed by mistake can still be looked at.
    assert found["a"]["clear"] is True
    assert [(s["song"], s["entries"], len(s["options"])) for s in found["a"]["songs"]] == [
        ("The Piers - Harbour", 3, 3),
        ("The Piers - Lanterns", 1, 1),
    ]


def forget_recordings():
    """For a test in which MusicBrainz changes its mind."""
    os.unlink(os.path.join(cache_dir(), "musicbrainz-recordings.sqlite"))


def shelves(heard=None, **songs):
    """The library with songs of releases, by their number: r1=[...], and
    with files of what was heard, by the id of the song asked about."""
    there = {uid(int(name[1:])): listed for name, listed in songs.items()}

    async def editions(releases, _groups):
        return [tag_match.There(id, len(there[id])) for id in releases if id in there]

    async def songs_of(release):
        return there[release]

    async def there_as(asked):
        return {song["id"]: heard[song["id"]] for song in asked if song["id"] in (heard or {})}

    return song_match.Shelves(editions, songs_of, there_as)


def song_there(n=0, track=9):
    return {"path": f"{n}.flac", "disc": 0, "track": track, "releaseTrack": n and uid(100 + n)}


async def heard_beside(library, *releases, seconds=200):
    heard = {"a": sound((1, "Harbour", "The Piers"))}
    files = [file("a", seconds=seconds)]
    found = await song_match.heard(files, heard, Preferences(), library)
    albums = [
        (o["release"], (o.get("there") or {}).get("double"))
        for o in found["a"]["songs"][0]["options"]
    ]
    return found["a"]["clear"], albums


async def test_an_album_the_library_has_part_of_comes_first(musicbrainz):
    releases = [on(1, date="1990"), on(2, kind="Single", **{"track-count": 12})]
    musicbrainz[1]["recording"] = {"recordings": [recording(1, *releases)]}
    assert await heard_beside(shelves()) == (True, [(uid(1), None), (uid(2), None)])
    assert await heard_beside(shelves(r2=[song_there(7)])) == (
        True,
        [(uid(2), ""), (uid(1), None)],
    )
    # But not for a cut of another length.
    forget_recordings()
    longer = [on(1), on(2, seconds=300)]
    musicbrainz[1]["recording"] = {"recordings": [recording(1, *longer)]}
    _, albums = await heard_beside(shelves(r2=[song_there(7)]))
    assert albums[0] == (uid(1), None)


async def test_an_album_there_in_another_length_does_not_push_others_off(musicbrainz):
    more = [on(n, date=str(1950 + n)) for n in range(2, 2 + song_match._MAX_OPTIONS)]
    releases = [on(1, seconds=300), *more]
    musicbrainz[1]["recording"] = {"recordings": [recording(1, *releases)]}
    _, albums = await heard_beside(shelves(r1=[song_there(7)]))
    assert uid(1) not in [release for release, _ in albums]


@pytest.mark.parametrize(("songs", "first"), [(1, 2), (6, 1)])
async def test_a_song_of_a_sampler_is_not_the_album(musicbrainz, songs, first):
    various = {"artist-credit": credit(("Various Artists", "", VARIOUS_ARTISTS))}
    hits = on(1, more=["Compilation"], **various, **{"track-count": 12})
    musicbrainz[1]["recording"] = {"recordings": [recording(1, hits, on(2))]}
    library = shelves(r1=[song_there(7)] * songs)
    assert (await heard_beside(library))[1][0][0] == uid(first)


async def test_one_song_of_an_artists_best_of_is_enough(musicbrainz):
    best = on(1, more=["Compilation"], **{"track-count": 20})
    musicbrainz[1]["recording"] = {"recordings": [recording(1, best, on(2))]}
    assert (await heard_beside(shelves(r1=[song_there(7)])))[1][0][0] == uid(1)


async def test_of_an_albums_editions_the_one_the_library_has_is_taken(musicbrainz):
    releases = [on(1, group=9, date="1990"), on(2, group=9, date="1999")]
    musicbrainz[1]["recording"] = {"recordings": [recording(1, *releases)]}
    assert (await heard_beside(shelves(r2=[song_there(7)])))[1] == [(uid(2), "")]


async def test_a_song_the_library_has_already_is_not_chosen_beforehand(musicbrainz):
    first = on(1)
    first["media"][0]["track-offset"] = 4
    musicbrainz[1]["recording"] = {"recordings": [recording(1, first, on(2))]}
    for song in (song_there(1), song_there(track=5)):
        clear, albums = await heard_beside(shelves(r1=[song]))
        assert (clear, albums[0]) == (False, (uid(1), song["path"]))
    # Where another album of it lacks the song, that one is taken.
    clear, albums = await heard_beside(shelves(r1=[song_there(1)], r2=[song_there(7)]))
    assert (clear, albums[0]) == (True, (uid(2), ""))


async def test_which_song_it_is_can_be_clear_where_its_album_is_not(musicbrainz):
    musicbrainz[1]["recording"] = {"recordings": [recording(1, on(1))]}
    there = shelves(r1=[song_there(1)])
    doubt = sound((1, "Harbour", "The Piers"), (2, "Lanterns", "The Piers"))
    for heard, seconds, one in (
        (sound((1, "Harbour", "The Piers")), 200, True),
        (sound((1, "Harbour", "The Piers")), 400, False),
        (doubt, 200, False),
    ):
        files = [file("a", seconds=seconds)]
        found = await song_match.heard(files, {"a": heard}, Preferences(), there)
        assert (found["a"]["one"], found["a"]["clear"]) == (one, False)


async def test_a_song_there_under_its_right_name_is_told(musicbrainz):
    musicbrainz[1]["recording"] = {"recordings": [recording(1, on(1)), recording(2, on(2))]}
    there = {"id": "x", "path": "Album/1.mp3"}
    one, two = (1, "Harbour", "The Piers"), (2, "Lanterns", "Somebody")
    files = [file("a", seconds=200), file("b", seconds=200)]
    # Which song "b" is nobody knows, so nothing is said to be it.
    sounds = {"a": sound(one), "b": sound(one, two)}
    library = shelves(heard={"a": there, "b": there})
    found = await song_match.heard(files, sounds, Preferences(), library)
    assert found["a"]["elsewhere"] == there
    assert "elsewhere" not in found["b"]


@pytest.mark.parametrize(
    ("rivals", "seconds", "title", "clear"),
    [
        ({"a": True}, 240, "Harbour (Ann remix)", True),
        # Nobody knows whose the tags are.
        ({"a": False}, 240, "Harbour (Ann remix)", False),
        # As long as neither, or a stray under the same sound.
        ({"a": True}, 246, "Harbour (Ann remix)", False),
        ({"a": True}, 240, "Lanterns", False),
    ],
)
async def test_a_file_with_the_tags_of_another_one_is_another_version(
    musicbrainz, rivals, seconds, title, clear
):
    remix = recording(2, on(2, seconds=240), title=title)
    remix["releases"][0]["media"][0]["track"][0]["title"] = title
    musicbrainz[1]["recording"] = {"recordings": [recording(1, on(1)), remix]}
    heard = sound((1, "Harbour", "The Piers"), (2, title, "The Piers"))
    files = [file("a", title="Harbour", seconds=seconds, mb_recording=uid(1))]
    found = await song_match.heard(files, {"a": heard}, Preferences(), rivals=rivals)
    assert found["a"]["clear"] is clear
    offered = {o["title"] for song in found["a"]["songs"] for o in song["options"]}
    assert ("Harbour" in offered) is not rivals["a"]


async def test_two_versions_as_long_as_the_file_are_for_a_listener(musicbrainz):
    versions = {2: "Harbour (Ann remix)", 3: "Harbour (Ben remix)"}
    found = [recording(1, on(1))]
    for n, title in versions.items():
        found.append(recording(n, on(n, seconds=240), title=title))
        found[-1]["releases"][0]["media"][0]["track"][0]["title"] = title
    musicbrainz[1]["recording"] = {"recordings": found}
    named = {1: "Harbour", **versions}
    heard = sound(*((n, title, "The Piers") for n, title in named.items()))
    files = [file("a", title="Harbour", seconds=240, mb_recording=uid(1))]
    answer = await song_match.heard(files, {"a": heard}, Preferences(), rivals={"a": True})
    assert not answer["a"]["clear"]


async def rival_clear(musicbrainz, *others, artist="The Piers", tagged=None, **preferences):
    """Whether the first option is chosen for a file of 240 s with another
    one's tags, whose sound is filed under these recordings too. `tagged` is how
    AcoustID credits the recording the tags name."""
    musicbrainz[1]["recording"] = {"recordings": [recording(1, on(1)), *others]}
    songs = [
        {
            "id": r["id"],
            "title": r["title"],
            "artists": [
                {"id": c["artist"]["id"], "name": c["artist"]["name"]} for c in r["artist-credit"]
            ],
        }
        for r in others
    ]
    own = {"id": uid(1), "title": "Harbour", "artists": tagged or []}
    files = [file("a", title="Harbour", artist=artist, seconds=240, mb_recording=uid(1))]
    heard = {"a": Sound("x", True, [own, *songs])}
    answer = await song_match.heard(files, heard, Preferences(**preferences), rivals={"a": True})
    return answer["a"]["clear"]


def version(n, comment="", artist=("The Piers", "", uid(0xA1)), seconds=240, **release):
    made = recording(n, on(n, seconds=seconds, **release))
    return made | {"artist-credit": credit(artist), "disambiguation": comment}


OTHER_BAND = ("Other Band", "", uid(0xA2))


async def test_a_song_of_the_same_name_by_somebody_else_is_not_chosen(musicbrainz):
    others = [version(2, artist=OTHER_BAND), version(3, artist=OTHER_BAND), version(4)]
    assert not await rival_clear(musicbrainz, *others)


@pytest.mark.parametrize(
    ("artist", "by", "tagged"),
    [
        ("The Piers feat. Ann", ("The Piers", "", uid(0xA1)), None),
        ("The Piers; Ann", ("The Piers", "", uid(0xA1)), None),
        ("Piers, The", ("The Piers", "", uid(0xA1)), None),
        # The same one under another name, by the id of the recording tagged.
        ("Die Molen", ("The Piers", "", uid(0xA1)), [{"id": uid(0xA1), "name": "The Piers"}]),
        ("", ("The Piers", "", uid(0xA1)), [{"id": uid(0xA1), "name": "The Piers"}]),
    ],
)
async def test_an_artist_written_in_another_way_is_the_same(musicbrainz, artist, by, tagged):
    other = version(2, artist=by)
    assert await rival_clear(musicbrainz, other, artist=artist, tagged=tagged)


async def test_without_an_artist_to_go_by_nothing_is_chosen(musicbrainz):
    assert not await rival_clear(musicbrainz, version(2), artist="")


@pytest.mark.parametrize(
    ("one", "other"),
    [
        (version(2, "live, 1999: Hamburg"), version(3, "live, 2003: Bern", seconds=239)),
        (version(2, "live"), version(3)),
        (version(2, more=["Live"]), version(3, kind="Single")),
        (version(2, more=["Live"]), version(3, more=["Live"])),
        (version(2, "single version"), version(3, "explicit album version")),
        (version(2, "re-recorded"), version(3)),
        (version(2, "2011 mix"), version(3, "2011 remaster")),
    ],
)
async def test_versions_of_one_title_are_told_apart(musicbrainz, one, other):
    assert not await rival_clear(musicbrainz, one, other)
    assert not await rival_clear(musicbrainz, one, other, avoid_types=("Single",))


@pytest.mark.parametrize(
    ("one", "other"),
    [
        (version(2, "explicit"), version(3, "clean")),
        (version(2, "clean edit"), version(3, "explicit album version")),
        (version(2, "original mix"), version(3, "remastered 2011 version")),
        (version(2, "℗ 1999 Harbour Records"), version(3)),
        # Alone, or said twice, a live one is the only one as long.
        (version(2, "live, 1999: Hamburg"), version(3, "live, 1999: Hamburg")),
        (version(2, "live"), version(3, seconds=260)),
        # Of a best-of nobody knows what its songs are.
        (version(2, more=["Compilation"]), version(3)),
    ],
)
async def test_a_comment_about_no_other_version_raises_no_doubt(musicbrainz, one, other):
    assert await rival_clear(musicbrainz, one, other)


async def test_no_version_as_long_is_overlooked_among_many(musicbrainz):
    # The one as long as the file comes last, or is on more albums than shown.
    named = {1: "Harbour", **dict.fromkeys(range(2, 9), "Harbour (Ann remix)")}
    named[9] = "Harbour (Ben remix)"
    found = [recording(1, on(1))]
    for n, title in list(named.items())[1:]:
        found.append(recording(n, on(n, seconds=240), title=title))
        found[-1]["releases"][0]["media"][0]["track"][0]["title"] = title
    files = [file("a", title="Harbour", seconds=240, mb_recording=uid(1))]
    for last, clear in ((9, False), (8, True)):
        musicbrainz[1]["recording"] = {"recordings": found[:last]}
        heard = sound(*((n, t, "The Piers") for n, t in named.items() if n <= last))
        answer = await song_match.heard(files, {"a": heard}, Preferences(), rivals={"a": True})
        assert answer["a"]["clear"] is clear


async def test_the_length_of_what_the_tags_name(musicbrainz):
    known = recording(1, on(1, seconds=200)) | {"length": 210_000}
    musicbrainz[1]["recording"] = {"recordings": [known]}
    asked = {"on it": (uid(1), uid(101)), "elsewhere": (uid(1), ""), "gone": (uid(2), "")}
    assert await song_match.lengths(asked) == {"on it": 200, "elsewhere": 210}


@pytest.mark.parametrize(
    ("known", "better"),
    [
        (recording(2, on(2, seconds=241), title="Harbour (Ann remix)"), True),
        (recording(2, on(2, seconds=241, kind="Single")), True),
        (recording(2, on(2, seconds=242)), False),
        # A best-of is an album of the artist's own.
        (recording(2, on(2, seconds=240, more=["Compilation"])), True),
        (recording(2, on(2, seconds=240, more=["DJ-mix"])), False),
        (recording(2, on(2, seconds=240, more=["DJ-mix"]), on(3, seconds=240)), True),
        (recording(2, on(2, seconds=240), artist="Somebody Else"), False),
        (recording(2), False),
    ],
)
async def test_a_version_is_worth_asking_about_if_the_file_may_be_it(musicbrainz, known, better):
    for release in known["releases"]:
        release["media"][0]["track"][0]["title"] = known["title"]
    musicbrainz[1]["recording"] = {"recordings": [recording(1, on(1, seconds=240)), known]}
    tagged = file("a", title="Harbour", artist="The Piers", seconds=240, mb_recording=uid(1))
    heard = sound((1, "Harbour", "The Piers"), (2, known["title"], "The Piers"))
    assert await song_match.versions({"a": (tagged, heard)}) == (["a"] if better else [])


async def test_a_version_named_as_another_song_or_on_a_sampler_is_none(musicbrainz):
    various = {"artist-credit": credit(("Various Artists", "", VARIOUS_ARTISTS))}
    other = recording(3, on(3, seconds=240), title="Lighthouse")
    other["releases"][0]["media"][0]["track"][0]["title"] = "Lighthouse"
    found = [recording(2, on(2, seconds=240, **various)), other]
    musicbrainz[1]["recording"] = {"recordings": found}
    tagged = file("a", title="Harbour", artist="The Piers", seconds=240, mb_recording=uid(1))
    heard = sound((2, "Harbour", "The Piers"), (3, "Lighthouse", "The Piers"))
    assert await song_match.versions({"a": (tagged, heard)}) == []


def anniversary(count, seconds=lambda n: 200 + n, title="Song {n} (anniversary)", **edition):
    """Files of an album whose tags other files have too, each as long as its
    track of the anniversary edition: what musicbrainz, and heard(), take."""
    found, files, sounds = [], [], {}
    for n in range(1, count + 1):
        name, other = f"Song {n}", title.format(n=n)
        release = on(90, title="Album (anniversary)", seconds=200 + n, **edition)
        release["media"][0]["track"] = [
            {"id": uid(300 + n), "title": other, "length": (200 + n) * 1000}
        ]
        found += [recording(n, on(80), title=name), recording(20 + n, release, title=other)]
        files.append(
            file(
                f"f{n}",
                title=name,
                artist="The Piers",
                album="Album",
                albumartist="The Piers",
                seconds=seconds(n),
                mb_recording=uid(n),
            )
        )
        sounds[f"f{n}"] = sound((n, name, "The Piers"), (20 + n, other, "The Piers"))
    return {"recordings": found}, files, sounds


async def chosen(musicbrainz, album, library=None, sure=False):
    """The files whose track of the anniversary edition is chosen unasked."""
    musicbrainz[1]["recording"], files, sounds = album
    rivals = {f.id: sure for f in files}
    answer = await song_match.heard(files, sounds, Preferences(), library, rivals)
    return [
        id
        for id, found in answer.items()
        if found["clear"] and found["songs"][0]["options"][0]["release"] == uid(90)
    ]


async def test_songs_exactly_as_long_as_another_editions_are_from_it(musicbrainz):
    assert await chosen(musicbrainz, anniversary(4)) == ["f1", "f2", "f3", "f4"]


@pytest.mark.parametrize(
    "album",
    [
        anniversary(3),
        anniversary(4, seconds=lambda n: 200 + n + (n == 1) * 0.6),
        anniversary(
            4,
            more=["Compilation"],
            **{"artist-credit": credit(("Various Artists", "", VARIOUS_ARTISTS))},
        ),
        anniversary(4, more=["Compilation"], **{"artist-credit": credit(("A Disc Jockey", ""))}),
        anniversary(4, title="Song {n} (instrumental)"),
        anniversary(4, title="Another {n}"),
    ],
    ids=[
        "too few",
        "one is longer",
        "a sampler",
        "a DJ's sampler",
        "a version hardly anybody has",
        "other songs",
    ],
)
async def test_nothing_is_chosen_unasked_where_an_edition_is_less_sure(musicbrainz, album):
    assert await chosen(musicbrainz, album) == []


async def test_two_files_of_one_track_are_no_two_songs_of_an_edition(musicbrainz):
    known, files, sounds = anniversary(4)
    copy = replace(files[0], id="copy")
    copied = sounds | {"copy": sounds["f1"]}
    assert await chosen(musicbrainz, (known, [*files, copy], copied)) == ["f2", "f3", "f4"]
    assert await chosen(musicbrainz, (known, [*files[:3], copy], copied)) == []


async def test_files_of_other_albums_say_nothing_about_an_edition(musicbrainz):
    known, files, sounds = anniversary(4)
    files[0] = replace(files[0], album="Another")
    assert await chosen(musicbrainz, (known, files, sounds)) == []


@pytest.mark.parametrize(("version", "clear"), [("remix", ["f1"]), ("a cappella", [])])
async def test_a_version_hardly_anybody_has_is_never_chosen_unasked(musicbrainz, version, clear):
    album = anniversary(1, title="Song {n} (" + version + ")")
    assert await chosen(musicbrainz, album, sure=True) == clear


async def test_a_track_the_library_has_is_not_chosen_again(musicbrainz):
    there = {"path": "1.flac", "disc": 1, "track": 1, "releaseTrack": uid(301)}
    library = shelves(r90=[there])
    assert await chosen(musicbrainz, anniversary(4), library) == ["f2", "f3", "f4"]


async def test_files_nobody_else_has_the_tags_of_keep_their_album(musicbrainz):
    musicbrainz[1]["recording"], files, sounds = anniversary(4)
    found = await song_match.heard(files, sounds, Preferences(), rivals={})
    # The others are too far off its length to come first there.
    assert [found[id]["songs"][0]["options"][0]["release"] for id in ("f1", "f2")] == [uid(80)] * 2


async def test_two_remixes_equally_long_are_for_a_listener(musicbrainz):
    known, files, sounds = anniversary(5)
    other = recording(40, on(90), title="Song 1 (Ben remix)")
    other["releases"][0]["media"][0]["track"][0] |= {
        "id": uid(340),
        "title": "Song 1 (Ben remix)",
        "length": 201_200,
    }
    known["recordings"].append(other)
    sounds["f1"] = sound(
        *((n, "Song 1", "The Piers") for n in (1, 21)), (40, "Song 1 (Ben remix)", "The Piers")
    )
    assert await chosen(musicbrainz, (known, files, sounds)) == ["f2", "f3", "f4", "f5"]


@pytest.mark.parametrize(
    "edition",
    [
        {"status": "Bootleg"},
        {"title": "Album (Instrumentals)"},
        {"disambiguation": "5.1 surround"},
    ],
)
async def test_an_unusual_edition_is_never_chosen_unasked(musicbrainz, edition):
    known, files, sounds = anniversary(4)
    for found in known["recordings"]:
        for release in found["releases"]:
            if release["id"] == uid(90):
                release |= edition
    assert await chosen(musicbrainz, (known, files, sounds)) == []


async def test_an_unusual_recording_is_never_chosen_unasked(musicbrainz):
    known, files, sounds = anniversary(1)
    assert await chosen(musicbrainz, (known, files, sounds), sure=True) == ["f1"]
    forget_recordings()
    known["recordings"][1]["disambiguation"] = "5.1 mix"
    assert await chosen(musicbrainz, (known, files, sounds), sure=True) == []


async def test_of_two_editions_that_fit_the_settings_say_which(musicbrainz):
    known, files, sounds = anniversary(4, date="2001")
    for found in known["recordings"]:
        first = found["releases"][0]
        if first["id"] == uid(90):
            live = first | {"id": uid(91), "date": "1999"}
            live["release-group"] = {"id": uid(591), "primary-type": "Album"}
            live["release-group"]["secondary-types"] = ["Live"]
            found["releases"].append(live)
    musicbrainz[1]["recording"] = known
    rivals = {f.id: False for f in files}
    for avoided, wanted in (((), 91), (("Live",), 90)):
        preferences = Preferences(avoid_types=avoided)
        answer = await song_match.heard(files, sounds, preferences, rivals=rivals)
        firsts = {f["songs"][0]["options"][0]["release"] for f in answer.values()}
        assert firsts == {uid(wanted)}


async def test_a_single_of_the_albums_name_stays_among_the_options(musicbrainz):
    known, files, sounds = anniversary(4)
    single = on(95, title="Album (anniversary)", kind="Single", seconds=201)
    single["media"][0]["track"][0] |= {"title": "Song 1 (anniversary)"}
    known["recordings"][1]["releases"].append(single)
    musicbrainz[1]["recording"] = known
    answer = await song_match.heard(
        files, sounds, Preferences(), rivals={f.id: False for f in files}
    )
    offered = [o["release"] for o in answer["f1"]["songs"][0]["options"]]
    assert offered[0] == uid(90) and uid(95) in offered


async def other_edition(musicbrainz, count, only=(), avoided=(), **edition):
    """Which release is chosen for so many files of an anniversary edition, where
    an older one has their songs too, and those of `only` alone."""
    known, files, sounds = anniversary(count, date="2001")
    kind = {"primary-type": "Album", "secondary-types": edition.pop("more", [])}
    for n, found in enumerate(known["recordings"]):
        first = found["releases"][0]
        if first["id"] != uid(90):
            continue
        more = first | {"id": uid(91), "date": "1999", "release-group": {"id": uid(591), **kind}}
        found["releases"].append(more | edition)
        if (n + 1) // 2 in only:
            found["releases"].remove(first)
    musicbrainz[1]["recording"] = known
    rivals = {f.id: False for f in files}
    preferences = Preferences(avoid_types=avoided)
    answer = await song_match.heard(files, sounds, preferences, rivals=rivals)
    chosen = {f["songs"][0]["options"][0]["release"] for f in answer.values() if f["clear"]}
    assert len(chosen) == 1
    return {uid(90): "anniversary", uid(91): "other"}[chosen.pop()]


async def test_an_edition_of_a_kind_to_avoid_comes_after_all_others(musicbrainz):
    # It has one song more than the other edition.
    assert await other_edition(musicbrainz, 5, only=(5,), more=["Live"]) == "other"
    forget_recordings()
    found = await other_edition(musicbrainz, 5, only=(5,), avoided=("Live",), more=["Live"])
    assert found == "anniversary"


async def test_an_artists_best_of_is_an_edition_like_any_other(musicbrainz):
    assert await chosen(musicbrainz, anniversary(4, more=["Compilation"])) == [
        "f1",
        "f2",
        "f3",
        "f4",
    ]
    # Their album comes first, though it is younger.
    forget_recordings()
    assert await other_edition(musicbrainz, 4, more=["Compilation"]) == "anniversary"
