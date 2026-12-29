"""Tests for core/tag_match.py: the MusicBrainz releases an album's files could
be, which file is which track, and the tags that follow. MusicBrainz' answers
are made up in the shape it gives them."""

import asyncio
from dataclasses import replace

import pytest

from core import mb_ask, mb_release, recommendations, song_names, song_sound, tag_match
from core.mb_release import VARIOUS_ARTISTS
from core.song_sound import File


def uid(n: int) -> str:
    return f"{n:08x}-0000-4000-8000-000000000000"


RELEASE, OTHER, GROUP, BAND = uid(0xA1), uid(0xA2), uid(0xA3), uid(0xA4)


def credit(*parts):
    """(name, joinphrase) or (name, joinphrase, artist id, sort name)."""
    made = []
    for i, part in enumerate(parts):
        name, join, id, sort = (*part, *(None,) * (4 - len(part)))
        artist = {"id": id or uid(0xB0 + i), "name": name, "sort-name": sort or name}
        made.append({"name": name, "joinphrase": join, "artist": artist})
    return made


def track(n, title, seconds, position=None, **more):
    """Track `n` has the id uid(n) and the recording uid(1000 + n)."""
    recording = {"id": uid(1000 + n), "title": title, "video": False, **more.pop("recording", {})}
    position = n if position is None else position
    length = seconds and seconds * 1000
    return {
        "id": uid(n),
        "position": position,
        "number": str(position),
        "title": title,
        "length": length,
        "recording": recording,
        **more,
    }


def medium(position, tracks, **more):
    return {
        "position": position,
        "format": "CD",
        "title": "",
        "track-count": len(tracks),
        "tracks": tracks,
        **more,
    }


SONGS = [("Harbour", 200), ("Lanterns", 251), ("Old Glass", 180), ("Winter Coat", 305)]


def release(media=None, **more):
    return {
        "id": RELEASE,
        "title": "Low Tide",
        "status": "Official",
        "date": "2011-03-04",
        "country": "GB",
        "barcode": "0123456789012",
        "disambiguation": "",
        "artist-credit": credit(("The Piers", "", BAND, "Piers, The")),
        "label-info": [{"catalog-number": "PIER 1", "label": {"name": "Quay"}}],
        "release-group": {
            "id": GROUP,
            "primary-type": "Album",
            "secondary-types": [],
            "first-release-date": "2009",
            "genres": [],
        },
        "cover-art-archive": {"front": True},
        "genres": [],
        "media": media or [medium(1, [track(i, *s) for i, s in enumerate(SONGS, 1)])],
        **more,
    }


def two_discs(per_disc=3):
    """Titles nobody could mix up, and lengths far apart."""
    names = ["Amber", "Birch", "Copper", "Dune", "Ember", "Fjord"]
    tracks = [track(i, names[i - 1], 100 * i, (i - 1) % per_disc + 1) for i in range(1, 7)]
    return release([medium(1, tracks[:per_disc]), medium(2, tracks[per_disc:], title="Night")])


def file(id, title="", number="", seconds=0, **more):
    return File(id=str(id), title=title, track=str(number), duration=seconds, **more)


def album_files(**more):
    common = {"album": "Low Tide", "albumartist": "The Piers", "artist": "The Piers", **more}
    return [file(i, t, i, s, **common) for i, (t, s) in enumerate(SONGS, 1)]


def tracks_paired(pairs):
    return {id: p.track.id if p.track else None for id, p in pairs.items()}


# ── pairing ─────────────────────────────────────────────────────────────────


def test_files_that_agree_in_everything_are_certain():
    pairs = tag_match.pair(release(), album_files())
    assert tracks_paired(pairs) == {str(i): uid(i) for i in range(1, 5)}
    assert {p.confidence for p in pairs.values()} == {"high"}
    assert all(p.notes == [] for p in pairs.values())


def test_a_number_is_not_trusted_when_title_and_length_both_speak_against_it():
    files = [file("a", "Lanterns", 1, 251), file("b", "Harbour", 2, 200)]
    pairs = tag_match.pair(release(), files)
    assert tracks_paired(pairs) == {"a": uid(2), "b": uid(1)}
    # Right by its title, but its number says otherwise.
    assert (pairs["a"].confidence, pairs["a"].notes) == ("check", ["number"])


@pytest.mark.parametrize(
    ("title", "seconds", "note"),
    [("Something Else", 200, "title"), ("Harbour", 260, "length")],
)
def test_one_contradiction_keeps_the_number_but_marks_it(title, seconds, note):
    pairs = tag_match.pair(release(), [file("a", title, 1, seconds)])
    assert pairs["a"].track.id == uid(1)
    assert (pairs["a"].confidence, pairs["a"].notes) == ("check", [note])


@pytest.mark.parametrize(
    "songs",
    [
        [("Alpha", 200), ("Beta", 203)],
        [("Prelude in C major", 120), ("Prelude in G major", 124)],
        # Of two called the same the length says which one the title means.
        [("Interlude", 60), ("Interlude", 90)],
    ],
)
def test_a_title_that_names_another_track_goes_before_the_number(songs):
    made = release([medium(1, [track(i, *s) for i, s in enumerate(songs, 1)])])
    files = [file("a", songs[1][0], 1, songs[1][1]), file("b", songs[0][0], 2, songs[0][1])]
    pairs = tag_match.pair(made, files)
    assert tracks_paired(pairs) == {"a": uid(2), "b": uid(1)}
    assert all((p.confidence, p.notes) == ("check", ["number"]) for p in pairs.values())


def test_the_number_decides_where_another_file_has_the_track_the_title_names():
    songs = [("Harbour", 200), ("Lanterns", 201)]
    made = release([medium(1, [track(i, *s) for i, s in enumerate(songs, 1)])])
    files = [file("a", "Harbour", 2, 201), file("b", "Harbour", 1, 200)]
    pairs = tag_match.pair(made, files)
    assert tracks_paired(pairs) == {"a": uid(2), "b": uid(1)}
    assert pairs["a"].notes == ["title"]


def of_lengths(*seconds, title="Song {}"):
    tracks = [track(i, title.format(i), s) for i, s in enumerate(seconds, 1)]
    return release([medium(1, tracks)])


@pytest.mark.parametrize("title", ["", "Interlude"])
def test_files_with_only_a_length_get_the_nearest_track(title):
    made = of_lengths(215, 216.5, title=title or "Song {}")
    late, early = file("10", title, "", 216.5), file("2", title, "", 215)
    pairs = tag_match.pair(made, [late, early])
    assert tracks_paired(pairs) == {"10": uid(2), "2": uid(1)}
    assert {p.confidence for p in pairs.values()} == {"high"}
    # With a song missing as well.
    alone = tag_match.pair(made, [late])
    assert tracks_paired(alone) == {"10": uid(2)}


@pytest.mark.parametrize(("other", "confidence"), [(200.5, "check"), (201.5, "high")])
def test_two_tracks_of_one_length_leave_a_doubt(other, confidence):
    pairs = tag_match.pair(of_lengths(200, other), [file("a", "", "", 200)])
    assert (pairs["a"].track.id, pairs["a"].confidence) == (uid(1), confidence)


def test_what_was_heard_goes_before_the_number_and_a_choice_before_both():
    files = [file("a", "Harbour", 1, 200)]
    heard = {"a": [uid(9999), uid(1003)]}
    pairs = tag_match.pair(release(), files, heard=heard)
    assert pairs["a"].track.id == uid(3)
    assert pairs["a"].confidence == "check"

    pairs = tag_match.pair(release(), files, chosen={"a": uid(4)}, heard=heard)
    assert pairs["a"].track.id == uid(4)


def test_the_files_own_ids_count_where_nothing_was_heard():
    by_track = file("a", mb_releasetrack=uid(3))
    by_recording = file("b", mb_recording=uid(1002).upper())
    pairs = tag_match.pair(release(), [by_track, by_recording])
    assert tracks_paired(pairs) == {"a": uid(3), "b": uid(2)}
    assert {p.confidence for p in pairs.values()} == {"high"}

    pairs = tag_match.pair(release(), [by_track], heard={"a": [uid(1001)]})
    assert pairs["a"].track.id == uid(1)


def test_of_several_recordings_heard_the_files_own_counts():
    heard = {"a": [uid(1001), uid(1003)]}
    pairs = tag_match.pair(release(), [file("a", mb_recording=uid(1003))], heard=heard)
    assert pairs["a"].track.id == uid(3)


def test_a_recording_that_is_there_twice_goes_by_the_number():
    twice = [
        track(1, "Harbour", 200),
        track(2, "Lanterns", 251),
        track(3, "Harbour", 200, recording={"id": uid(1001)}),
    ]
    files = [file("a", "Harbour", 3, 200), file("b", "Harbour", 1, 200)]
    heard = {"a": [uid(1001)], "b": [uid(1001)]}
    pairs = tag_match.pair(release([medium(1, twice)]), files, heard=heard)
    assert tracks_paired(pairs) == {"a": uid(3), "b": uid(1)}
    assert {p.confidence for p in pairs.values()} == {"high"}


def test_a_file_left_out_stays_out_and_frees_its_track():
    files = album_files()
    pairs = tag_match.pair(release(), files, chosen={"1": None, "2": uid(1)})
    assert pairs["1"].track is None and pairs["1"].confidence == "none"
    assert pairs["2"].track.id == uid(1)
    assert pairs["2"].notes == ["title", "length", "number"]


def test_a_choice_from_another_edition_is_ignored():
    pairs = tag_match.pair(release(), album_files(), chosen={"1": uid(777)})
    assert pairs["1"].track.id == uid(1)


def test_no_track_is_given_away_twice():
    files = [file("a", "Harbour", 1, 200), file("b", "Harbour", 1, 201)]
    pairs = tag_match.pair(release(), files)
    given = [p.track.id for p in pairs.values() if p.track]
    assert given == [uid(1)]
    assert pairs["b"].confidence == "none"


def test_a_second_file_of_a_song_says_which_track_the_first_one_has():
    files = album_files()
    second = replace(files[1], id="again", duration=files[1].duration + 0.5)
    stranger = file("x", "Something Else", "9", 77)
    pairs = tag_match.pair(release(), [*files, second, stranger])

    assert pairs["again"].track is None
    assert pairs["again"].given == pairs[files[1].id].track.id
    assert pairs["x"].given == ""
    # Left out on purpose, it is not missing its track.
    chosen = tag_match.pair(release(), [*files, second], {"again": None})
    assert chosen["again"].given == ""


def test_a_song_that_is_not_on_the_release_gets_no_track():
    pairs = tag_match.pair(release(), [file("a", "Somewhere Else", 9, 400)])
    assert pairs["a"].track is None


def test_files_without_a_number_go_by_title_then_by_length():
    files = [
        file("a", "Winter Coat (feat. Nobody)", "", 306),
        file("b", "Track 02", "", 180),
        file("c", "Unheard Of", "", 251),
    ]
    pairs = tag_match.pair(release(), files)
    assert tracks_paired(pairs) == {"a": uid(4), "b": uid(3), "c": None}
    assert pairs["a"].confidence == "high"


def test_a_number_alone_is_not_certain():
    pairs = tag_match.pair(release(), [file("a", "Track 02", 2)])
    assert pairs["a"].track.id == uid(2)
    assert pairs["a"].confidence == "check"


@pytest.mark.parametrize("disc", ["", "1"])
def test_discs_numbered_straight_through(disc):
    names = ["Amber", "Birch", "Copper", "Dune", "Ember", "Fjord"]
    files = [file(i, n, i, 100 * i, disc=disc) for i, n in enumerate(names, 1)]
    pairs = tag_match.pair(two_discs(), files)
    assert tracks_paired(pairs) == {str(i): uid(i) for i in range(1, 7)}
    assert {p.confidence for p in pairs.values()} == {"high"}


def test_numbers_running_on_with_the_right_disc():
    # Disc 2 has a track 4 of its own, which the number does not mean.
    tracks = [track(1, "Amber", 100, 1), track(2, "Birch", 200, 2)]
    tracks += [track(i, f"{w} Hill", 100 * i, i - 2) for i, w in enumerate("CDEF", 3)]
    two = release([medium(1, tracks[:2]), medium(2, tracks[2:])])
    files = [file(i, "", i, 100 * i, disc="1" if i < 3 else "2") for i in range(1, 7)]
    assert tracks_paired(tag_match.pair(two, files)) == {str(i): uid(i) for i in range(1, 7)}


def test_a_hidden_track_does_not_count_in_running_numbers():
    made = two_discs()
    made["media"][0]["pregap"] = track(8, "Before", 90, 0)
    files = [file(i, "", i, disc="1") for i in range(1, 7)]
    assert tracks_paired(tag_match.pair(made, files)) == {str(i): uid(i) for i in range(1, 7)}


def test_each_disc_numbered_from_one():
    numbers = [(1, 1), (1, 2), (1, 3), (2, 1), (2, 2), (2, 3)]
    files = [file(i, "", f"0{n}/03", 0, disc=f"{d}/2") for i, (d, n) in enumerate(numbers, 1)]
    pairs = tag_match.pair(two_discs(), files)
    assert tracks_paired(pairs) == {str(i): uid(i) for i in range(1, 7)}


def test_discs_without_a_disc_number_go_by_their_titles():
    names = ["Amber", "Birch", "Copper", "Dune", "Ember", "Fjord"]
    files = [file(i, n, (i - 1) % 3 + 1, 100 * i) for i, n in enumerate(names, 1)]
    pairs = tag_match.pair(two_discs(), files)
    assert tracks_paired(pairs) == {str(i): uid(i) for i in range(1, 7)}
    # Its place on its own disc is what the number says.
    assert {p.confidence for p in pairs.values()} == {"high"}


def test_a_records_side_and_number():
    sides = [{**track(i, *s), "number": n} for i, (s, n) in enumerate(zip(SONGS, "ABCD"), 1)]
    sides = [{**t, "number": f"{t['number']}1"} for t in sides]
    pairs = tag_match.pair(release([medium(1, sides)]), [file("a", "", "b1")])
    assert pairs["a"].track.id == uid(2)


@pytest.mark.parametrize(
    ("a", "b", "same"),
    [
        ("Song", "Song (2009 Remaster)", True),
        ("Song (feat. Someone)", "Song", True),
        ("Café del Mar", "cafe del mar", True),
        ("Movement II", "Movement 2", True),
        ("A Rather Long Song Title (Live)", "A Rather Long Song Title", False),
        ("A Suite in Parts, Part 2", "A Suite in Parts, Part 3", False),
        ("( )", "( )", True),
        ("Song ()", "Song", True),
        ("!!!", "???", False),
    ],
)
def test_same_title(a, b, same):
    assert (song_names.similar(a, b) >= 0.75) is same


# ── tracks ──────────────────────────────────────────────────────────────────


def test_data_tracks_and_a_dvds_videos_are_no_tracks_but_a_hidden_one_is():
    cd = medium(
        1,
        [track(1, "Harbour", 200), track(2, "[data track]", 0)],
        pregap=track(8, "Before", 90, 0),
        **{"data-tracks": [track(9, "Film", 300)]},
    )
    dvd = medium(2, [track(3, "Harbour", 200, 1, recording={"video": True})], format="DVD-Video")
    mixed = release([cd, dvd])
    assert [(t.id, t.position) for t in mb_release.tracks_of(mixed)] == [(uid(8), 0), (uid(1), 1)]
    assert tag_match.candidate(mixed, 0, False)["trackCount"] == 1
    assert tag_match.candidate(mixed, 0, False)["formats"] == "CD + DVD-Video"
    # The hidden track does not move the others along.
    pairs = tag_match.pair(mixed, [file("a", "", 1, 200)])
    assert pairs["a"].track.id == uid(1)
    # With nothing else on it, the videos are what the files are.
    assert [t.id for t in mb_release.tracks_of(release([dvd]))] == [uid(3)]


# ── fields ──────────────────────────────────────────────────────────────────


def fields_of(made, index=0):
    return tag_match.fields(made, mb_release.tracks_of(made)[index])


def test_the_fields_of_a_track():
    song = track(
        4,
        "Dune",
        240,
        1,
        recording={"isrcs": ["GBAAA1100001", "GBAAA1100002"]},
        **{"artist-credit": credit(("Ann", " feat. ", uid(1), "Ann, A"), ("Bo", "", uid(2)))},
    )
    made = release(
        [
            medium(1, [track(1, "Amber", 100)]),
            medium(2, [song, track(5, "E", 1, 2)], title="Night"),
        ],
        disambiguation="deluxe",
    )
    made["release-group"].update({"secondary-types": ["Live"], "primary-type": "Album"})
    assert fields_of(made, 1) == {
        "title": ["Dune"],
        "artist": ["Ann feat. Bo"],
        "artists": ["Ann", "Bo"],
        "artistsort": ["Ann, A feat. Bo"],
        "mb_artist": [uid(1), uid(2)],
        "album": ["Low Tide"],
        "albumartist": ["The Piers"],
        "albumartists": ["The Piers"],
        "albumartistsort": ["Piers, The"],
        "mb_albumartist": [BAND],
        "track": ["1"],
        "tracktotal": ["2"],
        "disc": ["2"],
        "disctotal": ["2"],
        "discsubtitle": ["Night"],
        "date": ["2011-03-04"],
        "originaldate": ["2009"],
        "label": ["Quay"],
        "isrc": ["GBAAA1100001", "GBAAA1100002"],
        "albumversion": ["deluxe"],
        "releasetype": ["album", "live"],
        "media": ["CD"],
        "catalognumber": ["PIER 1"],
        "barcode": ["0123456789012"],
        "releasecountry": ["GB"],
        "releasestatus": ["official"],
        "mb_recording": [uid(1004)],
        "mb_releasetrack": [uid(4)],
        "mb_release": [RELEASE],
        "mb_releasegroup": [GROUP],
    }


def test_what_musicbrainz_does_not_have_is_no_field():
    bare = {
        "id": RELEASE,
        "title": "Low Tide",
        "barcode": None,
        "date": "",
        "media": [medium(1, [track(1, "Harbour", None)], format=None)],
    }
    assert set(fields_of(bare)) == {
        "title",
        "album",
        "track",
        "tracktotal",
        "disc",
        "disctotal",
        "mb_recording",
        "mb_releasetrack",
        "mb_release",
    }


def test_placeholders_never_become_values():
    made = release(
        [medium(1, [track(1, "[unknown]", 100)])],
        **{
            "artist-credit": credit(("Ann", " & "), ("[unknown]", "")),
            "label-info": [{"catalog-number": "[none]", "label": {"name": "[no label]"}}],
        },
    )
    fields = fields_of(made)
    assert not any(value.startswith("[") for values in fields.values() for value in values)
    assert not {"title", "label", "catalognumber"} & set(fields)
    # Names and ids stay the same number: none rather than one of two.
    assert not {"artist", "artists", "artistsort", "mb_artist"} & set(fields)


def test_a_compilation_by_various_artists():
    made = release(**{"artist-credit": credit(("Various Artists", "", VARIOUS_ARTISTS))})
    assert fields_of(made)["compilation"] == ["1"]
    assert "compilation" not in fields_of(release())


def test_genres_are_the_albums_most_voted_first():
    made = release(genres=[{"name": "noise", "count": 50}])
    votes = {"rock": 3, "contemporary r&b": 9, "uk garage": 5, "drum and bass": 4, "k-pop": 1}
    votes |= {"dream pop": 2, "folk": 0}
    made["release-group"]["genres"] = [{"name": n, "count": c} for n, c in votes.items()]
    assert fields_of(made)["genre"] == [
        "Contemporary R&B",
        "UK Garage",
        "Drum and Bass",
        "Rock",
        "Dream Pop",
    ]
    made["release-group"]["genres"] = [{"name": "folk", "count": 0}]
    assert fields_of(made)["genre"] == ["Noise"]


# ── the candidates ──────────────────────────────────────────────────────────


@pytest.fixture
def musicbrainz(monkeypatch):
    """Answers by path, or by path and a part of the query; notes each
    request. An exception is raised, and what is not there is not found."""
    mb_ask.releases_kept.clear()
    tag_match._searches.clear()
    monkeypatch.setattr(mb_ask, "BUSY_PAUSES", (0, 0, 0))
    asked: list[tuple[str, dict]] = []
    answers: dict = {}

    async def mb_get(path, params, **_):
        asked.append((path, params))
        answer = answers.get(path, recommendations.MbNotFound(path))
        if callable(answer):
            answer = answer(params["query"])
        if isinstance(answer, Exception):
            raise answer
        return answer

    monkeypatch.setattr(recommendations, "mb_get", mb_get)
    yield asked, answers
    mb_ask.releases_kept.clear()
    tag_match._searches.clear()


def hit(id, title="Low Tide", tracks=4, **more):
    """A release as the search gives it: no tracks, only their number."""
    found = release(**more)
    return {
        **{k: found[k] for k in ("status", "date", "country", "artist-credit", "label-info")},
        "id": id,
        "title": title,
        "disambiguation": more.get("disambiguation", ""),
        "track-count": tracks,
        "media": [{"format": "CD", "track-count": tracks}],
    }


@pytest.mark.parametrize(
    ("text", "found"),
    [
        (RELEASE, True),
        (f" {RELEASE.upper()} ", True),
        (f"https://musicbrainz.org/release/{RELEASE}", True),
        (f"musicbrainz.org/release/{RELEASE}/disc/1#x", True),
        (f"https://beta.musicbrainz.org/release/{RELEASE}?tport=1", True),
        (f"https://musicbrainz.org/release-group/{RELEASE}", False),
        (f"https://evil.example/musicbrainz.org/release/{RELEASE}", False),
        (f"{RELEASE}/../artist", False),
        ("", False),
    ],
)
def test_the_release_a_link_names(text, found):
    assert mb_ask.release_id(text) == (RELEASE if found else "")


async def test_a_named_release_is_the_only_candidate(musicbrainz):
    asked, answers = musicbrainz
    answers[f"release/{RELEASE}"] = release()
    link = f"https://musicbrainz.org/release/{RELEASE}"
    [found] = await tag_match.candidates(album_files(mb_release=OTHER), release=link)
    assert found == {
        "id": RELEASE,
        "title": "Low Tide",
        "artist": "The Piers",
        "date": "2011-03-04",
        "country": "GB",
        "countries": ["GB"],
        "types": ["Album"],
        "formats": "CD",
        "label": "Quay",
        "catalogNumber": "PIER 1",
        "trackCount": 4,
        "disambiguation": "",
        "score": 100,
        "own": False,
        "source": "",
        "there": None,
    }
    assert [path for path, _ in asked] == [f"release/{RELEASE}"]


@pytest.mark.parametrize("name", ["nonsense", OTHER])
async def test_a_release_that_is_none(musicbrainz, name):
    with pytest.raises(mb_ask.ReleaseNotFound):
        await tag_match.candidates(album_files(), release=name)


async def test_the_files_own_release_needs_no_search(musicbrainz):
    asked, answers = musicbrainz
    answers[f"release/{RELEASE}"] = release()
    [found] = await tag_match.candidates(album_files(mb_release=RELEASE))
    assert found["own"] is True
    assert len(asked) == 1


async def test_beside_the_files_own_release_the_others_are_listed(musicbrainz):
    _, answers = musicbrainz
    answers[f"release/{RELEASE}"] = release()
    answers["release"] = {"releases": [hit(OTHER)]}
    files = album_files(mb_release=RELEASE)
    found = await tag_match.candidates(files, beside=True)
    assert [c["id"] for c in found] == [RELEASE, OTHER]
    # The search failing is no reason to show nothing.
    tag_match._searches.clear()
    answers["release"] = None
    found = await tag_match.candidates(files, beside=True)
    assert [c["id"] for c in found] == [RELEASE]


def library_with(asked=None, **songs):
    async def library(releases, groups):
        if asked is not None:
            asked.append((releases, groups))
        return [tag_match.There(id, n) for id, n in songs.items()]

    return library


async def test_an_album_the_files_would_complete_goes_first(musicbrainz):
    _, answers = musicbrainz
    answers["release"] = {"releases": [hit(uid(n), tracks=8) for n in (1, 2, 3)]}
    files = album_files()
    # Eight songs: with four files there is room for four more.
    for songs, first in ((4, uid(3)), (5, uid(1))):
        found = await tag_match.candidates(files, library=library_with(**{uid(3): songs}))
        assert found[0]["id"] == first
        there = {c["id"]: c["there"] for c in found}
        assert there == {
            uid(1): None,
            uid(2): None,
            uid(3): {"songs": songs, "completes": songs == 4},
        }


async def test_another_album_does_not_go_first_for_being_there(musicbrainz):
    _, answers = musicbrainz
    answers["release"] = {"releases": [hit(uid(1)), hit(uid(2), "Something Low", 8)]}
    found = await tag_match.candidates(album_files(), library=library_with(**{uid(2): 1}))
    assert [c["id"] for c in found] == [uid(1), uid(2)]


async def test_an_edition_that_is_there_is_listed_though_the_search_missed_it(musicbrainz):
    _, answers = musicbrainz
    answers["release"] = {"releases": [{**hit(uid(1)), "release-group": {"id": GROUP}}]}
    answers[f"release/{RELEASE}"] = release()
    answers[f"release/{uid(8)}"] = release(id=uid(9))  # merged into another
    told = []
    library = library_with(told, **{RELEASE: 2, uid(8): 1})
    found = await tag_match.candidates(album_files(), library=library)
    assert told == [([uid(1)], [GROUP])]
    assert {c["id"]: c["there"] and c["there"]["songs"] for c in found} == {
        uid(1): None,
        RELEASE: 2,
    }
    # One that cannot be had is left out.
    del answers[f"release/{RELEASE}"]
    mb_ask.releases_kept.clear()
    found = await tag_match.candidates(album_files(), library=library)
    assert [c["id"] for c in found] == [uid(1)]


async def test_a_typed_name_is_searched_for_beside_the_files_own_release(musicbrainz):
    asked, answers = musicbrainz
    answers[f"release/{RELEASE}"] = release(title="Wrong Album")
    answers["release"] = {"releases": [hit(OTHER, "High Tide")]}
    found = await tag_match.candidates(album_files(mb_release=RELEASE), album="High Tide")
    assert [(c["id"], c["own"]) for c in found] == [(RELEASE, True), (OTHER, False)]
    assert 'release:"High Tide"' in asked[-1][1]["query"]


async def test_what_was_heard_is_listed_beside_the_files_own_release(musicbrainz):
    asked, answers = musicbrainz
    answers[f"release/{RELEASE}"] = release(title="Wrong Album")
    on = {"id": OTHER, "title": "Low Tide", "track-count": 4}
    answers["recording"] = {"recordings": [{"id": uid(1001), "releases": [on]}]}
    files = album_files(mb_release=RELEASE)
    found = await tag_match.candidates(files, heard={"1": [uid(1001)]})
    assert [(c["id"], c["own"]) for c in found] == [(RELEASE, True), (OTHER, False)]
    assert len(asked) == 2


async def test_a_release_musicbrainz_no_longer_has_leads_to_the_search(musicbrainz):
    _, answers = musicbrainz
    answers["release"] = {"releases": [hit(OTHER)]}
    found = await tag_match.candidates(album_files(mb_release=RELEASE))
    assert [c["id"] for c in found] == [OTHER]


async def test_the_search_drops_editions_and_discs_and_orders_by_score(musicbrainz):
    asked, answers = musicbrainz
    answers["release"] = {
        "releases": [
            hit(uid(1), tracks=40),
            hit(uid(2), "Something Low", 4),
            hit(uid(3)),
            hit(uid(4), **{"artist-credit": credit(("Tribute Band", ""))}),
        ]
    }
    files = album_files(album='Low "Tide" (Deluxe Edition) CD 1')
    found = await tag_match.candidates(files)
    [(_, params)] = asked
    assert params["query"] == 'release:"Low \\"Tide\\"" AND artist:"The Piers"'
    assert found[0]["id"] == uid(3)
    scores = [c["score"] for c in found]
    assert scores == sorted(scores, reverse=True) and scores[0] > scores[1]
    assert all(0 <= s <= 100 for s in scores)


async def test_the_edition_named_by_the_files_wins(musicbrainz):
    _, answers = musicbrainz
    answers["release"] = {
        "releases": [hit(uid(1)), hit(uid(2), disambiguation="deluxe edition")],
    }
    found = await tag_match.candidates(album_files(album="Low Tide (Deluxe Edition)"))
    assert [c["id"] for c in found] == [uid(2), uid(1)]


async def test_a_name_written_differently_is_searched_by_its_words(musicbrainz):
    asked, answers = musicbrainz
    answers["release"] = lambda query: {"releases": [hit(OTHER)] if "AND" in query[:20] else []}
    found = await tag_match.candidates(album_files(album="Tide: Low"))
    assert [c["id"] for c in found] == [OTHER]
    query = 'release:(tide~1 AND "low") AND artist:("the" AND piers~1)'
    assert asked[-1][1]["query"] == query
    assert len(asked) == 2


async def test_a_compilation_is_searched_as_one(musicbrainz):
    asked, answers = musicbrainz
    various = hit(uid(1), **{"artist-credit": credit(("Various Artists", "", VARIOUS_ARTISTS))})
    answers["release"] = {"releases": [hit(uid(2)), various]}
    files = [
        file(i, t, i, s, artist=f"Artist {i}", album="Low Tide")
        for i, (t, s) in enumerate(SONGS, 1)
    ]
    found = await tag_match.candidates(files)
    assert asked[0][1]["query"].endswith(f"AND arid:{VARIOUS_ARTISTS}")
    assert found[0]["id"] == uid(1)


async def test_releases_with_what_was_heard(musicbrainz):
    """One request for all recordings; a release's discs are put together,
    and the one with more of the songs comes first."""
    asked, answers = musicbrainz

    def on(id, disc, **more):
        media = [{"position": disc, "format": "CD", "track-count": 2, "track": [{}]}]
        return {"id": id, "title": "Low Tide", "track-count": 4, "media": media, **more}

    by = {"artist-credit": credit(("The Piers", "", BAND))}
    answers["recording"] = {
        "recordings": [
            {"id": uid(1001), **by, "releases": [on(uid(1), 1), on(uid(2), 1)]},
            {"id": uid(1002), **by, "releases": [on(uid(2), 2)]},
        ]
    }
    heard = {"1": [uid(1001), uid(1009)], "2": [uid(1002)]}
    found = await tag_match.candidates(album_files(album="")[:2], heard=heard)
    [(path, params)] = asked
    assert path == "recording"
    assert params["query"] == f"rid:({uid(1001)} OR {uid(1002)} OR {uid(1009)})"
    assert [(c["id"], c["formats"]) for c in found] == [(uid(2), "2×CD"), (uid(1), "CD")]
    assert found[0]["artist"] == "The Piers"


async def test_nothing_heard_that_musicbrainz_knows_leads_to_the_search(musicbrainz):
    _, answers = musicbrainz
    answers["recording"] = {"recordings": []}
    answers["release"] = {"releases": [hit(OTHER)]}
    found = await tag_match.candidates(album_files(), heard={"1": [uid(1001)]})
    assert [c["id"] for c in found] == [OTHER]


async def test_no_answer_is_not_no_match(musicbrainz):
    _, answers = musicbrainz
    answers["release"] = None
    with pytest.raises(mb_ask.Unavailable):
        await tag_match.candidates(album_files())


async def test_files_that_say_nothing_are_not_searched_for(musicbrainz):
    asked, _ = musicbrainz
    assert await tag_match.candidates([file("a", "Harbour")]) == []
    assert asked == []


async def test_a_release_is_asked_for_once_in_a_while(musicbrainz, monkeypatch):
    asked, answers = musicbrainz
    now = [1000.0]
    many = mb_ask.KEPT_RELEASES + 4
    monkeypatch.setattr(mb_ask.time, "monotonic", lambda: now[0])
    for n in range(many):
        answers[f"release/{uid(n)}"] = {**release(), "id": uid(n)}
    await mb_ask.fetch_release(uid(0))
    await mb_ask.fetch_release(uid(0))
    assert len(asked) == 1
    assert "genres" in asked[0][1]["inc"] and "isrcs" in asked[0][1]["inc"]
    assert mb_ask.kept_release_group(uid(0)) == GROUP

    now[0] += 3600
    assert mb_ask.kept_release_group(uid(0)) == ""
    await mb_ask.fetch_release(uid(0))
    assert len(asked) == 2

    for n in range(1, many):
        await mb_ask.fetch_release(uid(n))
    assert len(mb_ask.releases_kept) == mb_ask.KEPT_RELEASES
    assert uid(many - 1) in mb_ask.releases_kept and uid(0) not in mb_ask.releases_kept


async def test_a_release_that_did_not_come_is_not_kept(musicbrainz):
    _, answers = musicbrainz
    answers[f"release/{RELEASE}"] = None
    with pytest.raises(mb_ask.Unavailable):
        await mb_ask.fetch_release(RELEASE)
    answers[f"release/{RELEASE}"] = release()
    assert (await mb_ask.fetch_release(RELEASE))["id"] == RELEASE


def test_a_release_beside_the_files():
    files = [*album_files(mb_release=RELEASE), file("x", "Nothing Of It", 30, 999)]
    answer = tag_match.matched(release(), files)
    assert answer["release"]["releaseGroup"] == GROUP
    assert answer["release"]["hasCover"] is True and answer["release"]["own"] is True
    assert answer["tracks"][1] == {
        "id": uid(2),
        "disc": 1,
        "position": 2,
        "number": "2",
        "title": "Lanterns",
        "artist": "The Piers",
        "length": 251.0,
    }
    assert answer["pairs"]["2"] == {
        "track": uid(2),
        "confidence": "high",
        "notes": [],
        "given": None,
    }
    assert answer["fields"]["2"]["title"] == ["Lanterns"]
    assert answer["pairs"]["x"] == {
        "track": None,
        "confidence": "none",
        "notes": [],
        "given": None,
    }
    assert answer["fields"]["x"] == {}


async def test_a_busy_musicbrainz_is_asked_again(monkeypatch):
    answers = [None, None, {"id": RELEASE}, None]
    waited: list[float] = []

    async def mb_get(path, params):
        return answers.pop(0)

    async def sleep(seconds):
        waited.append(seconds)

    monkeypatch.setattr(recommendations, "mb_get", mb_get)
    monkeypatch.setattr(mb_ask.asyncio, "sleep", sleep)
    assert await mb_ask.ask("release/x", {}) == {"id": RELEASE}
    assert len(answers) == 1
    assert waited == sorted(waited) and waited[0] >= 1


async def test_of_two_editions_alike_the_cd_comes_before_the_vinyl(musicbrainz):
    def edition(id, format, date):
        tracks = [track(n, *song) for n, song in enumerate(SONGS, 1)]
        return release([medium(1, tracks, format=format)], id=id, date=date)

    vinyl, cd = edition(OTHER, '12" Vinyl', "1975"), edition(RELEASE, "CD", "1994")
    musicbrainz[1]["release"] = {"releases": [vinyl, cd]}
    files = [File(str(n), *song[:1], "The Piers", "Low Tide") for n, song in enumerate(SONGS, 1)]
    assert [c["id"] for c in await tag_match.candidates(files)] == [RELEASE, OTHER]


# ── preferred editions ──────────────────────────────────────────────────────


def edition(n, *, types=("Album",), countries=(), **more):
    """A search hit of the release group's types, out in the countries."""
    group = {"id": GROUP}
    if types:
        group |= {"primary-type": types[0], "secondary-types": list(types[1:])}
    events = [{"date": "2011", "area": {"iso-3166-1-codes": [code]}} for code in countries]
    found = hit(uid(n), **{k: more.pop(k) for k in ("title", "tracks") if k in more})
    return {**found, "release-group": group, "release-events": events, **more}


async def listed(musicbrainz, editions, files=None, **preferences):
    tag_match._searches.clear()
    musicbrainz[1]["release"] = {"releases": editions}
    chosen = tag_match.Preferences(**{k: tuple(v) for k, v in preferences.items()})
    found = await tag_match.candidates(files or album_files(), preferences=chosen)
    return [int(c["id"][:8], 16) for c in found]


async def test_the_preferred_country_decides_between_editions_alike(musicbrainz):
    editions = [
        edition(1, countries=["US"]),
        edition(2, countries=["GB"]),
        # Several at once: the best of them counts.
        edition(3, countries=["FR", "XE"]),
        edition(4, countries=[], country="DE"),
        edition(5, countries=[], country=None),
    ]
    assert await listed(musicbrainz, editions) == [1, 2, 3, 4, 5]
    found = await listed(musicbrainz, editions, countries=["DE", "XE", "GB"])
    assert found == [4, 3, 2, 1, 5]
    # The one that counted is named first.
    chosen = tag_match.Preferences(countries=("XE",))
    found = await tag_match.candidates(album_files(), preferences=chosen)
    assert found[0]["countries"] == ["XE", "FR"]


async def test_the_preferred_types_come_first_and_the_avoided_last(musicbrainz):
    editions = [
        edition(1, types=["Album", "Live"]),
        edition(2, types=["Single"]),
        edition(3, types=[]),
        edition(4, types=["Album"]),
        edition(5, types=["EP"]),
    ]
    found = await listed(musicbrainz, editions, types=["EP", "Album"], avoid_types=["Live"])
    # "Album + Live" is avoided although an album is preferred.
    assert found == [5, 4, 2, 3, 1]


async def test_no_preference_beats_a_clearly_better_match(musicbrainz):
    editions = [
        edition(1, tracks=8, countries=["DE"]),
        edition(2, countries=["US"], types=["Single"]),
    ]
    found = await listed(musicbrainz, editions, countries=["DE"], types=["Album"])
    assert found == [2, 1]
    # One song too many is worse already.
    files = [file(str(n), album="Low Tide", artist="The Piers") for n in range(26)]
    editions = [
        edition(1, tracks=27, countries=["DE"]),
        edition(2, tracks=26, countries=["US"], types=["Single"]),
    ]
    found = await listed(musicbrainz, editions, files, countries=["DE"], types=["Album"])
    assert found == [2, 1]
    # Who tags a soundtrack finds it above another album that fits badly.
    editions = [edition(1, title="High Water"), edition(2, types=["Album", "Soundtrack"])]
    assert await listed(musicbrainz, editions, avoid_types=["Soundtrack"]) == [2, 1]


async def test_with_compilations_avoided_the_artists_own_comes_before_various(musicbrainz):
    def by(n, artist, id, title):
        credit = [{"name": artist, "artist": {"id": id, "name": artist}}]
        types = ["Album", "Compilation"]
        return edition(n, types=types, title=title, **{"artist-credit": credit})

    various = by(1, "Various Artists", mb_release.VARIOUS_ARTISTS, "Harbour Hits")
    own = by(2, "The Piers", uid(77), "The Very Best of The Piers")
    editions = [various, own]
    # The album's name is of no help.
    taken = {"album": "0123456789", "albumartist": "[Various Artists]"}
    one = [file("1", artist="The Piers feat. Somebody", **taken)]
    assert await listed(musicbrainz, editions, one) == [1, 2]
    assert await listed(musicbrainz, editions, one, avoid_types=["Compilation"]) == [2, 1]
    # A compilation that is there with its songs stays one, and so does the
    # one a song names.
    many = [*one, file("2", artist="Somebody Else", **taken)]
    assert await listed(musicbrainz, editions, many, avoid_types=["Compilation"]) == [1, 2]
    named = [file("1", artist="The Piers", **{**taken, "album": "Harbour Hits"})]
    assert await listed(musicbrainz, editions, named, avoid_types=["Compilation"]) == [1, 2]


async def test_preferences_come_before_the_list_is_cut(musicbrainz):
    editions = [edition(n, countries=["US"]) for n in range(1, 40)]
    editions.append(edition(40, countries=["DE"]))
    found = await listed(musicbrainz, editions, countries=["DE"])
    assert (found[0], len(found)) == (40, 25)


async def test_the_files_own_release_stays_first(musicbrainz):
    own = release(**{"release-group": {"id": GROUP, "primary-type": "Live"}})
    musicbrainz[1][f"release/{RELEASE}"] = own
    musicbrainz[1]["release"] = {"releases": [edition(1, countries=["DE"])]}
    chosen = tag_match.Preferences(countries=("DE",), avoid_types=("Live",))
    found = await tag_match.candidates(
        album_files(mb_release=RELEASE), album="Low Tide", preferences=chosen
    )
    assert [c["id"] for c in found] == [RELEASE, uid(1)]


async def test_preferences_do_not_show_in_the_score(musicbrainz):
    editions = [edition(1, types=["Album", "Live"], countries=["DE", "AT"]), edition(2)]
    musicbrainz[1]["release"] = {"releases": editions}
    plain = await tag_match.candidates(album_files())
    chosen = tag_match.Preferences(("Album",), ("Live",), ("DE",))
    ordered = await tag_match.candidates(album_files(), preferences=chosen)
    assert plain != ordered
    assert sorted(plain, key=lambda c: c["id"]) == sorted(ordered, key=lambda c: c["id"])
    assert (plain[0]["types"], plain[0]["countries"]) == (["Album", "Live"], ["DE", "AT"])


@pytest.mark.parametrize(
    "settings",
    [{}, {"tagPreferences": None}, {"tagPreferences": {"types": "Album", "countries": [None, 1]}}],
)
def test_settings_without_preferences(settings):
    assert tag_match.Preferences.of(settings) == tag_match.Preferences()


async def test_one_release_that_hangs_holds_up_no_other(musicbrainz, monkeypatch):
    _, answers = musicbrainz
    answers[f"release/{uid(1)}"] = {**release(), "id": uid(1)}
    known, hangs = recommendations.mb_get, asyncio.Event()

    async def mb_get(path, params, **more):
        if path == f"release/{uid(0)}":
            await hangs.wait()
        return await known(path, params, **more)

    monkeypatch.setattr(recommendations, "mb_get", mb_get)
    slow = asyncio.create_task(mb_ask.fetch_release(uid(0)))
    await asyncio.sleep(0)
    other = await asyncio.wait_for(mb_ask.fetch_release(uid(1)), 1)
    assert other["id"] == uid(1)
    slow.cancel()


def _longer_release():
    more = [track(n, f"Bonus {n}", 100 + n) for n in range(5, 9)]
    songs = [track(n, title, seconds) for n, (title, seconds) in enumerate(SONGS, 1)]
    return release([medium(1, songs + more)])


def test_an_album_there_in_two_formats_is_not_taken_for_a_longer_one():
    files = album_files()
    twice = files + [replace(f, id=f"{f.id}-mp3", duration=f.duration + 0.5) for f in files]
    want = tag_match.wanted(twice)
    short, long = release(), _longer_release()

    assert tag_match.score(short, twice, want) > tag_match.score(long, twice, want)
    assert tag_match.score(short, twice, want) == tag_match.score(
        short, files, tag_match.wanted(files)
    )


@pytest.mark.parametrize("change", [{"track": "9"}, {"disc": "2"}, {"duration": 230}])
def test_songs_of_one_title_that_differ_otherwise_are_two(change):
    one = file("a", "Harbour", "1", 200, disc="1")
    assert len(tag_match._songs([one, replace(one, id="b", **change)])) == 2
    assert len(tag_match._songs([one, replace(one, id="b")])) == 1


# ── what a file itself says ─────────────────────────────────────────────────


def heard_as(title, artist="The Piers", recording=9999, sure=True):
    song = {"id": uid(recording), "title": title, "artists": [{"id": "", "name": artist}]}
    return song_sound.Sound("a", sure, [song])


@pytest.mark.parametrize(
    ("title", "seconds", "sound", "fit"),
    [
        ("Harbour", 204, None, "fits"),
        # The tags may be all right, and on another song.
        ("Harbour", 260, None, "length"),
        ("Harbour", 200, heard_as("Somewhere"), "other"),
        ("Harbour", 200, heard_as("Somewhere", sure=False), "fits"),
        ("Harbour", 0, None, "fits"),
        ("Something", 0, None, "unsure"),
        ("Track 1", 0, None, "unsure"),
        ("Track 1", 0, heard_as("Harbour"), "fits"),
        # A misspelt title is no other song.
        ("Something", 200, None, "fits"),
    ],
)
def test_what_a_file_says_about_its_track(title, seconds, sound, fit):
    files = [file("a", title, 1, seconds, mb_releasetrack=uid(1))]
    shown = tag_match.compared(release(), files, sounds={"a": sound} if sound else {})
    assert shown["pairs"]["a"]["track"] == uid(1)
    assert shown["pairs"]["a"]["fit"] == fit


def test_a_second_file_of_a_song_is_no_other_song():
    files = [
        file("a", "Harbour", 1, 200),
        file("b", "Harbour", 1, 201),
        file("c", "Harbour", 1, 90),
    ]
    pairs = tag_match.compared(release(), files)["pairs"]
    assert [pairs[id]["fit"] for id in "abc"] == ["fits", "double", "none"]
    assert tag_match.fitting(release(), files, {}) == {"files": 3, "fits": 2, "off": 0}


def test_the_id_acoustid_has_goes_with_the_tags_it_confirms():
    sounds = {"1": heard_as("Harbour"), "2": heard_as("Somewhere")}
    fields = tag_match.compared(release(), album_files(), sounds=sounds)["fields"]
    assert fields["1"]["acoustid"] == ["a"]
    assert "acoustid" not in fields["2"]


def test_a_sound_two_songs_are_filed_under_is_named_after_the_track():
    stray, ours = heard_as("Bliss", "Somebody").songs, heard_as("Harbour").songs
    sounds = {"1": song_sound.Sound("a", True, stray + ours), "2": heard_as("Somewhere")}
    pairs = tag_match.compared(release(), album_files(), sounds=sounds)["pairs"]
    assert (pairs["1"]["fit"], pairs["1"]["heard"]) == ("fits", "The Piers - Harbour")
    assert "heard" not in pairs["2"] and "heard" not in pairs["3"]


def filed(**songs):
    """A sound with so many recordings of each song."""
    entries = [
        {
            "id": uid(8000 + 100 * i + n),
            "title": title,
            "artists": [{"id": "", "name": "The Piers"}],
        }
        for i, (title, times) in enumerate(songs.items())
        for n in range(times)
    ]
    return song_sound.Sound("a", True, entries)


def test_a_song_hardly_ever_filed_under_the_sound_is_said_to_be_doubtful():
    def of(sound):
        return tag_match.compared(release(), album_files(), sounds={"1": sound})["pairs"]["1"]

    doubtful = of(filed(Harbour=1, Bliss=3))
    assert (doubtful["heard"], doubtful["stray"]) == ("The Piers - Bliss", True)
    assert doubtful["sounds"] == [
        {"song": "The Piers - Bliss", "entries": 3},
        {"song": "The Piers - Harbour", "entries": 1},
    ]
    either = of(filed(Harbour=1, Bliss=2))
    assert (either["heard"], either["stray"]) == ("The Piers - Harbour", False)
    assert "sounds" not in of(filed(Harbour=3))
    # Listed by two sounds alike, it is still one recording.
    twice = filed(Harbour=1, Bliss=1)
    twice.songs.extend(twice.songs[1:] * 3)
    assert not of(twice)["stray"]


def test_songs_of_one_name_by_different_artists_are_different_songs():
    by = {"artist-credit": credit(("The Piers", "", BAND))}
    edition = release([medium(1, [track(1, "Harbour", 200, **by)])])
    files = [file("1", "Harbour", 1, 200)]

    def of(*artists):
        songs = [
            {"id": uid(8000 + i), "title": "Harbour", "artists": [{"id": "", "name": artist}]}
            for i, artist in enumerate(artists)
        ]
        sounds = {"1": song_sound.Sound("a", True, songs)}
        return tag_match.compared(edition, files, sounds=sounds)["pairs"]["1"]

    other = of("Somebody", "Madonna", "Madonna")
    assert other["fit"] == "other"
    assert other["sounds"] == [
        {"song": "Madonna - Harbour", "entries": 2},
        {"song": "Somebody - Harbour", "entries": 1},
    ]
    assert of("The Piers", "Madonna", "Madonna", "Madonna")["stray"]
    assert "sounds" not in of("The Piers", "ThePiers")


@pytest.mark.parametrize(("seconds", "track"), [(200, uid(1)), (394, None)])
def test_a_stray_recording_pairs_only_a_file_of_its_length(seconds, track):
    recording = mb_release.tracks_of(release())[0].recording
    sound = filed(Bliss=3)
    sound.songs.append({"id": recording, "title": "Harbour", "artists": []})
    files = [file("a", "Another Song", "", seconds)]
    pairs = tag_match.compared(release(), files, sounds={"a": sound})["pairs"]
    assert pairs["a"]["track"] == track
    # The administrator knows better.
    chosen = tag_match.compared(release(), files, {"a": uid(1)}, {"a": sound})["pairs"]
    assert (chosen["a"]["track"], chosen["a"]["stray"]) == (uid(1), True)


def judged(made, files, sounds):
    return tag_match._verdict(made, files, tag_match.wanted(files, "The Piers", "Low Tide"), sounds)


def test_an_unsure_sound_pairs_nothing_by_itself():
    made = of_lengths(230, 200)
    sound = song_sound.Sound("s", False, [{"id": uid(1001), "title": "Song 1", "artists": []}])
    fields = judged(made, [file("a", "", "", 200)], {"a": sound})["fields"]
    assert fields["a"]["title"] == ["Song 2"]
    sure = replace(sound, sure=True)
    fields = judged(made, [file("a", "", "", 200)], {"a": sure})["fields"]
    assert fields["a"]["title"] == ["Song 1"]


def test_a_song_hardly_ever_filed_under_the_sound_is_not_taken_for_it():
    # The stray one is first on the album, and fits as well.
    made = release([medium(1, [track(1, "Beta", 200), track(2, "Alpha", 204)])])
    alpha = [{"id": uid(1002 if n == 0 else 5000 + n), "title": "Alpha"} for n in range(9)]
    sound = song_sound.Sound("s", True, [{"id": uid(1001), "title": "Beta"}, *alpha])
    files = [file("a", "", "", 200)]
    assert judged(made, files, {"a": sound})["fields"]["a"]["title"] == ["Alpha"]
    pairs = tag_match.compared(made, files, sounds={"a": sound})["pairs"]
    assert pairs["a"]["track"] == uid(2)
    # Where it is not on the album, the stray one is at least doubtful.
    made = release([medium(1, [track(1, "Beta", 200)])])
    assert {"kind": "sound", "have": 1, "of": 1} in judged(made, files, {"a": sound})["doubts"]


def test_a_second_file_surely_heard_as_another_song_is_no_copy():
    tracks = release()
    files = [file("a", "Harbour", 1, 200), file("b", "Harbour", 1, 200)]
    other = heard_as("Somewhere")
    for sounds, fits in (({}, 2), ({"b": other}, 1)):
        assert tag_match.fitting(tracks, files, sounds)["fits"] == fits


def test_a_second_file_of_a_song_can_be_tagged_as_another():
    files = [
        *album_files(),
        song_sound.File("z", "Somewhere", "The Piers", track="1", duration=200),
    ]
    sounds = {"z": heard_as("Harbour")}
    pairs = tag_match.compared(release(), files, sounds=sounds)["pairs"]
    assert pairs["z"]["tagged"] == "other"
    assert "tagged" not in pairs["1"]


def heard_by(artist):
    song = {"id": "r", "title": "Harbour", "artists": [{"id": "", "name": artist}]}
    return song_sound.Sound(id="a", sure=True, songs=[song])


@pytest.mark.parametrize(
    ("title", "artist", "sound", "verdict"),
    [
        ("Harbour", "The Piers", heard_as("Harbour"), "same"),
        ("Harbor", "Somebody; The Piers", heard_as("Harbour"), "same"),
        ("Harbour", "", heard_as("Harbour"), "same"),
        ("Harbour", "Somebody presents The Piers", heard_as("Harbour"), "same"),
        ("Harbour", "The Piers vs. Somebody", heard_as("Harbour"), "same"),
        ("Low Tide / Harbour / Sails", "The Piers", heard_as("Harbour"), "same"),
        ("Low Tide / Sails", "The Piers", heard_as("Harbour"), "other"),
        ("Harbour (Live at the Pier)", "The Piers", heard_as("Harbour"), "same"),
        ("Harbour", "The Piers", heard_as("Harbour: II. Low Tide, slowly"), "same"),
        ("Harbour Live Acoustic Instrumental", "The Piers", heard_as("Harbour"), "same"),
        # Only begins like it.
        ("One", "The Piers", heard_as("One More Time"), "other"),
        ("I / Going Home", "The Piers", heard_as("Imagine"), "other"),
        # The name of one of several artists has an "&" in it.
        ("Harbour", "Mumford & Sons; Baaba Maal", heard_by("Mumford & Sons"), "same"),
        ("Harbour", "2Eivissa", heard_by("2 Eivissa"), "same"),
        ("Harbour", "2 Eivissa", heard_by("3 Eivissa"), "other"),
        ("Harbour", "Somebody feat. Else; The Piers", heard_as("Harbour"), "same"),
        ("Harbour", "The Piers", heard_as("Somewhere"), "other"),
        # The same title is not the same song.
        ("Harbour", "Somebody", heard_as("Harbour"), "other"),
        ("Harbour", "The Piers", heard_as("Somewhere", sure=False), ""),
        ("Track 1", "The Piers", heard_as("Harbour"), ""),
        ("", "", heard_as("Harbour"), ""),
        ("Harbour", "The Piers", song_sound.Sound(), ""),
    ],
)
def test_a_sound_against_what_the_tags_say(title, artist, sound, verdict):
    assert song_sound.heard_against_tags(file("a", title, artist=artist), sound) == verdict
