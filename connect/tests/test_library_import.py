"""Tests for routes/library_import.py and tag_match.best(): what the library is
told about an album nobody has looked at yet."""

# ruff: noqa: F811 - the shared fixtures imported below are named as parameters

from dataclasses import replace

import pytest

from core import (
    acoustid,
    cover_art,
    mb_ask,
    mb_release,
    media_login,
    recommendations,
    recording_cache,
    song_match,
    song_sound,
    tag_match,
)
from tests.test_tag_match import (  # noqa: F401
    GROUP,
    RELEASE,
    SONGS,
    album_files,
    credit,
    file,
    hit,
    medium,
    musicbrainz,
    release,
    track,
    uid,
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


@pytest.mark.parametrize(
    "path", ["match", "listen", "judge", "lengths", "versions", "cover", "has-cover"]
)
def test_only_for_the_library(client, library, path):
    body = {"files": [{"id": "s1"}], "songs": [{"id": "s1"}], "release": RELEASE}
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


def test_an_album_looked_up_again_is_not_asked_about_again(client, library, musicbrainz):
    asked, answers = musicbrainz
    answers["release"] = {"releases": [hit(RELEASE)]}
    answers[f"release/{RELEASE}"] = release()
    body = {"files": sent(album_files(album="Low Tide"))}

    def match():
        # As after a restart: only what is on disk is left.
        mb_ask.releases_kept.clear()
        tag_match._searches.clear()
        return client.post("/library-import/match", json=body, headers=HEADERS).json()

    first = match()
    assert first["match"]["release"]["id"] == RELEASE
    requests = len(asked)
    assert match() == first
    assert len(asked) == requests


async def test_what_was_not_found_is_asked_about_again_the_next_day(musicbrainz, monkeypatch):
    asked, answers = musicbrainz
    answers["release"] = {"releases": []}
    with mb_ask.from_disk():
        assert await mb_ask.ask("release", {"query": "a"}) is None
        assert await mb_ask.ask("release", {"query": "a"}) is None
        assert len(asked) == 1
        now = recording_cache.time.time()
        monkeypatch.setattr(recording_cache.time, "time", lambda: now + 25 * 3600)
        answers["release"] = {"releases": [hit(RELEASE)]}
        assert await mb_ask.ask("release", {"query": "a"}) == answers["release"]


async def test_no_answer_is_not_kept(musicbrainz):
    _, answers = musicbrainz
    answers["release"] = None
    with mb_ask.from_disk():
        with pytest.raises(mb_ask.Unavailable):
            await mb_ask.ask("release", {"query": "a"})
        answers["release"] = {"releases": [hit(RELEASE)]}
        assert await mb_ask.ask("release", {"query": "a"}) == answers["release"]


async def test_a_search_by_hand_gets_what_musicbrainz_says_now(musicbrainz):
    asked, answers = musicbrainz
    answers["release"] = {"releases": [hit(RELEASE)]}
    with mb_ask.from_disk():
        await mb_ask.ask("release", {"query": "a"})
    await mb_ask.ask("release", {"query": "a"})
    assert len(asked) == 2


async def _verdict_on(musicbrainz, files, on=None):
    _, answers = musicbrainz
    answers["release"] = {"releases": [hit(RELEASE)]}
    answers[f"release/{RELEASE}"] = on or release()
    return await tag_match.best(files)


async def test_a_length_musicbrainz_does_not_know_is_no_doubt(musicbrainz):
    lengthless = release([medium(1, [track(i, t, None) for i, (t, _) in enumerate(SONGS, 1)])])
    found = await _verdict_on(musicbrainz, album_files(), lengthless)
    assert (found["clear"], found["release"]["score"]) == (True, 100)


def tagged(files):
    return [replace(f, mb_release=RELEASE, mb_releasetrack=uid(int(f.id))) for f in files]


async def test_another_length_is_no_doubt_where_the_tags_name_the_very_track(musicbrainz):
    # Half of them: that can still be the album.
    def longer(**more):
        return [
            replace(f, duration=f.duration + 40 * (i < 2), **more)
            for i, f in enumerate(album_files())
        ]

    assert not (await _verdict_on(musicbrainz, longer()))["clear"]
    assert (await _verdict_on(musicbrainz, tagged(longer())))["clear"]
    assert (await _verdict_on(musicbrainz, tagged(longer())[:1]))["incomplete"]
    # The id alone is not enough, nor is it for two files of one track.
    assert not (await _verdict_on(musicbrainz, tagged(longer(title="Something Else"))))["clear"]
    first = tagged(longer())[0]
    twice = await _verdict_on(musicbrainz, [first, replace(first, id="copy")])
    assert not twice["clear"] and not twice["incomplete"]
    untitled = [replace(f, title=f"Track 0{f.id}") for f in tagged(longer())]
    assert not (await _verdict_on(musicbrainz, untitled))["clear"]
    # It is still said to whoever looks.
    pairs = tag_match.pair(release(), tagged(longer()))
    assert {(p.confidence, *p.notes) for p in pairs.values()} == {("high", "length"), ("high",)}


@pytest.mark.parametrize(("off", "there", "doubted"), [(3, 4, True), (2, 4, False), (2, 2, False)])
async def test_most_songs_of_another_length_are_another_album(musicbrainz, off, there, doubted):
    """Whatever the tags say: they may be the album's, on other files."""
    files = [
        replace(f, duration=f.duration + 40 * (i < off))
        for i, f in enumerate(tagged(album_files())[:there])
    ]
    found = await _verdict_on(musicbrainz, files)
    lengths = [d for d in found["doubts"] if d["kind"] == "lengths"]
    assert lengths == ([{"kind": "lengths", "have": off, "of": there}] if doubted else [])
    assert (found["clear"] or found["incomplete"]) is not doubted


@pytest.mark.parametrize(("off", "doubted"), [(3, False), (4, True)])
def test_half_of_the_songs_is_not_most_of_them(off, doubted):
    songs = [(f"Song {'abcdef'[i]}", 200) for i in range(6)]
    on = release([medium(1, [track(i, t, s) for i, (t, s) in enumerate(songs, 1)])])
    files = [file(i, t, i, s + 40 * (i <= off)) for i, (t, s) in enumerate(songs, 1)]
    against = tag_match._against(files, tag_match.pair(on, files), {})
    assert bool(against) is doubted


# ── by their sound ──────────────────────────────────────────────────────────


def sound(id, title, artist="The Piers", artist_id="", sure=True):
    song = {"id": id, "title": title, "artists": [{"id": artist_id, "name": artist}]}
    return song_sound.Sound(id=uid(0xF1), sure=sure, songs=[song])


async def _heard_as(musicbrainz, heard, files=None, credited=True):
    _, answers = musicbrainz
    by = {"artist-credit": credit(("The Piers", "", uid(0xA4)))} if credited else {}
    tracks = [track(i, t, s, **by) for i, (t, s) in enumerate(SONGS, 1)]
    answers["release"] = {"releases": [hit(RELEASE)]}
    answers[f"release/{RELEASE}"] = release([medium(1, tracks)])
    return await tag_match.best(files or tagged(album_files()), sounds={"1": heard})


@pytest.mark.parametrize(
    ("heard", "agrees"),
    [
        (sound(uid(1001), "Anything", "Anybody"), True),  # the very recording
        (sound(uid(77), "Harbour"), True),  # the same song, filed twice
        (sound(uid(77), "Harbour (Live)"), True),
        (sound(uid(77), "Harbour", "Piers, T.", uid(0xA4)), True),
        (sound(uid(77), "Lover Lover Lover"), False),
        (sound(uid(77), "Harbour", "A Tribute Band"), False),
    ],
)
async def test_another_song_by_its_sound_is_a_doubt(musicbrainz, heard, agrees):
    found = await _heard_as(musicbrainz, heard)
    assert found["clear"] is agrees
    assert found["doubts"] == ([] if agrees else [{"kind": "sound", "have": 1, "of": 4}])
    # AcoustID's id is only written beside the song it is of.
    assert found["fields"]["1"].get("acoustid") == ([uid(0xF1)] if agrees else None)
    assert "acoustid" not in found["fields"]["2"]


@pytest.mark.parametrize(
    "heard",
    [
        song_sound.Sound(),
        sound(uid(77), "Lover Lover Lover", sure=False),
        sound(uid(77), ""),
    ],
)
async def test_a_sound_that_says_nothing_certain_is_no_doubt(musicbrainz, heard):
    found = await _heard_as(musicbrainz, heard)
    assert found["clear"] and "acoustid" not in found["fields"]["1"]


async def test_a_song_missing_does_not_hide_another_one_by_its_sound(musicbrainz):
    files = tagged(album_files())[:2]
    found = await _heard_as(musicbrainz, sound(uid(77), "Lover Lover Lover"), files)
    assert not found["clear"] and not found["incomplete"]


async def test_only_files_without_a_title_are_found_by_their_sound(musicbrainz):
    asked, answers = musicbrainz
    answers["recording"] = {"recordings": []}
    heard = {"1": sound(uid(1001), "Harbour")}
    answers["release"] = {"releases": [hit(RELEASE)]}
    answers[f"release/{RELEASE}"] = release()

    await tag_match.best(album_files(), sounds=heard)
    assert "recording" not in [path for path, _ in asked]
    untitled = [replace(f, title="Track 01") if f.id == "1" else f for f in album_files()]
    await tag_match.best(untitled, sounds=heard)
    assert "recording" in [path for path, _ in asked]


def test_the_library_has_songs_listened_to(client, library, monkeypatch):
    asked = []

    async def listen(url, songs):
        asked.append((url, songs))
        song = {"id": uid(1001), "title": "Harbour", "artists": []}
        return {"s1": acoustid.Heard(id=uid(0xF1), sure=True, songs=[song])}

    monkeypatch.setattr(acoustid, "listen", listen)
    songs = [{"id": "s1", "acoustid": uid(0xF1).upper()}, {"id": "s2", "acoustid": "no id"}]
    answer = client.post("/library-import/listen", json={"songs": songs}, headers=HEADERS)
    song = {"id": uid(1001), "title": "Harbour", "artists": []}
    assert answer.json() == {"sounds": {"s1": {"id": uid(0xF1), "sure": True, "songs": [song]}}}
    [(url, given)] = asked
    assert url == "http://127.0.0.1:7072"
    assert [s["acoustid"] for s in given] == [uid(0xF1), ""]


def test_the_library_has_a_sound_held_against_the_tags(client, library, monkeypatch):
    async def listen(url, songs):
        song = {"id": uid(1001), "title": "Harbour", "artists": [{"id": "", "name": "The Piers"}]}
        return {s["id"]: acoustid.Heard(id="x", sure=True, songs=[song]) for s in songs}

    monkeypatch.setattr(acoustid, "listen", listen)
    tags = {
        "right": {"title": "Harbour", "artist": "The Piers"},
        "wrong": {"title": "Low Tide", "artist": "The Piers"},
        "by its id": {"title": "Hafen", "artist": "Die Stege", "recording": uid(1001)},
        "untitled": {"artist": "The Piers"},
    }
    songs = [{"id": id, "fingerprint": "AQ", "duration": 200, **said} for id, said in tags.items()]
    answer = client.post("/library-import/listen", json={"songs": songs}, headers=HEADERS)
    said = {id: sound.get("tagged") for id, sound in answer.json()["sounds"].items()}
    assert said == {"right": "same", "wrong": "other", "by its id": "same", "untitled": None}


def test_a_sound_known_is_held_against_new_tags_without_acoustid(client, library, monkeypatch):
    monkeypatch.setattr(acoustid, "listen", None)
    heard = {"id": uid(1001), "title": "Harbour", "artists": [{"id": "", "name": "The Piers"}]}
    sound = {"id": "x", "sure": True, "songs": [heard]}
    new = {"title": "Harbour", "artist": "The Piers", "recording": uid(1002)}
    songs = [
        {"id": "another recording", **new, "sound": sound},
        {"id": "another song", **new, "title": "Low Tide", "sound": sound},
        {"id": "unsure", **new, "sound": {**sound, "sure": False}},
        {"id": "untitled", **new, "title": "", "sound": sound},
    ]
    answer = client.post("/library-import/judge", json={"songs": songs}, headers=HEADERS)
    assert answer.json() == {
        "tagged": {"another recording": "same", "another song": "other", "unsure": ""}
    }


@pytest.mark.parametrize(
    ("error", "status", "detail"),
    [
        (acoustid.KeyNeeded(), 409, "acoustid_key_needed"),
        (acoustid.Unavailable("away"), 503, "acoustid_unreachable"),
    ],
)
def test_the_library_learns_why_nothing_was_heard(
    client, library, monkeypatch, error, status, detail
):
    async def listen(url, songs):
        raise error

    monkeypatch.setattr(acoustid, "listen", listen)
    body = {"songs": [{"id": "s1", "fingerprint": "AQ", "duration": 200}]}
    answer = client.post("/library-import/listen", json=body, headers=HEADERS)
    assert (answer.status_code, answer.json()["detail"]) == (status, detail)


async def test_songs_missing_are_no_doubt_but_too_many_are(musicbrainz):
    _, answers = musicbrainz
    answers["release"] = {"releases": [hit(RELEASE)]}
    answers[f"release/{RELEASE}"] = release()
    files = album_files(album="Low Tide")
    few = await tag_match.best(files[:-1])
    n = len(files)
    assert (few["clear"], few["incomplete"]) == (False, True)
    assert few["doubts"] == [{"kind": "missing", "have": n - 1, "of": n}]
    one = await tag_match.best(files[2:3])
    assert one["incomplete"] and one["fields"]["3"]["track"] == ["3"]
    many = await tag_match.best([*files, file("more", "Something Else", "99", 30)])
    kinds = {d["kind"] for d in many["doubts"]}
    assert not many["clear"] and not many["incomplete"] and {"extra", "pairs"} <= kinds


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
        raise mb_ask.Unavailable("busy")

    body = {"files": [{"id": "s1", "title": "Harbour"}], "tagPreferences": {"types": ["Album"]}}
    monkeypatch.setattr(tag_match, "best", none)
    r = client.post("/library-import/match", json=body, headers=HEADERS)
    assert (r.status_code, r.json()) == (200, {"match": None, "shopsAway": False})
    monkeypatch.setattr(tag_match, "best", away)
    assert client.post("/library-import/match", json=body, headers=HEADERS).status_code == 503


def test_whether_there_is_a_cover(client, library, monkeypatch):
    answers = iter([True, False, cover_art.Unavailable("busy")])

    async def exists(*asked):
        assert asked == (GROUP, "Alpha", "One", "")
        answer = next(answers)
        if isinstance(answer, Exception):
            raise answer
        return answer

    monkeypatch.setattr(cover_art, "exists", exists)
    body = {"releaseGroup": GROUP, "artist": "Alpha", "album": "One"}

    def ask():
        return client.post("/library-import/has-cover", json=body, headers=HEADERS)

    assert ask().json() == {"cover": True}
    assert ask().json() == {"cover": False}
    assert ask().status_code == 503


def test_a_cover_comes_as_the_picture(client, library, monkeypatch):
    async def find(*args, with_thumbnail):
        assert not with_thumbnail  # it is not answered, and slow to get
        return b"picture", "", "archive"

    async def nobody(*args, **kwargs):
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
    with pytest.raises(mb_ask.Unavailable):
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
        assert shown["match"] == answer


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

    recommendations.mb_get = paged
    found = await tag_match.best_together([replace(f, mb_release=BARE) for f in album_files()[:3]])
    assert found["release"]["id"] == DELUXE


async def test_an_edition_merged_into_another_is_still_the_files_own(musicbrainz):
    _, answers = musicbrainz
    old = "01d00000-0000-4000-8000-000000000003"
    editions(answers, edition(BARE, SONGS), edition(DELUXE, [*SONGS, ("Afterglow", 222)]))
    answers[f"release/{old}"] = answers[f"release/{DELUXE}"]
    files = [replace(f, mb_release=old) for f in album_files()[:2]]
    found = await tag_match.best_together(files)
    assert (found["release"]["id"], found["release"]["own"]) == (DELUXE, True)


async def test_a_folders_names_count_to_the_end(musicbrainz):
    _, answers = musicbrainz
    one = edition(BARE, SONGS)
    editions(answers, one)
    files = [replace(f, album="", albumartist="", artist="") for f in album_files()]
    found = await tag_match.best(files, "The Piers", "Low Tide")
    named = await tag_match.best(album_files())
    assert found["release"]["score"] == named["release"]["score"]


# ── a few songs of an album ─────────────────────────────────────────────────

SINGLE, SAMPLER = uid(0xC1), uid(0xC2)


def of_group(id, primary="Album", *secondary):
    return {"id": id, "primary-type": primary, "secondary-types": list(secondary)}


def shelf(monkeypatch, *releases):
    """MusicBrainz with these releases: searched by name, listed by their
    release group, and found by the songs on them."""
    asked = []

    async def get(path, params, **_):
        asked.append((path, params))
        if path == "recording":
            title = params["query"].split('"')[1]
            on = [r for r in releases if any(t["title"] == title for t in songs_on(r))]
            return {"recordings": [{"id": uid(1), "title": title, "releases": on}]}
        if path == "release":
            group = params.get("release-group")
            on = [r for r in releases if group in (None, r["release-group"]["id"])]
            if group is None:
                on = [r for r in on if r["title"].lower() in params["query"].lower()]
            return {"releases": on, "release-count": len(on)}
        return next(r for r in releases if path == f"release/{r['id']}")

    monkeypatch.setattr(recommendations, "mb_get", get)
    monkeypatch.setattr(mb_ask, "releases_kept", {})
    monkeypatch.setattr(tag_match, "_searches", {})
    return asked


def songs_on(one):
    return [t for m in one["media"] for t in m["tracks"]]


def nameless(*numbers):
    return [replace(f, album="", track="") for f in album_files() if int(f.id) in numbers]


async def test_the_album_is_found_behind_the_single_of_its_name(monkeypatch):
    single = edition(SINGLE, [("Lanterns", 251)], **{"release-group": of_group(SINGLE, "Single")})
    shelf(monkeypatch, single, edition(BARE, SONGS))
    # Second on the album, first on the single.
    found = await tag_match.best(album_files()[1:2])
    assert (found["release"]["id"], found["incomplete"]) == (BARE, True)


async def test_songs_without_an_album_go_to_the_artists_own_not_a_compilation(monkeypatch):
    various = credit(("Various Artists", "", mb_release.VARIOUS_ARTISTS))
    sampler = edition(
        SAMPLER,
        SONGS[1:3],
        title="Summer Hits",
        date="1999",
        **{"artist-credit": various, "release-group": of_group(SAMPLER)},
    )
    best_of = edition(
        SINGLE,
        SONGS[1:3],
        title="Best Of",
        date="1999",
        **{"release-group": of_group(SINGLE, "Album", "Compilation")},
    )
    shelf(monkeypatch, sampler, best_of, edition(BARE, SONGS))
    found = await tag_match.best(nameless(2, 3))
    assert (found["release"]["id"], found["incomplete"]) == (BARE, True)
    assert found["fields"]["2"]["albumartist"] == ["The Piers"]
    # Without the album, a compilation is still nothing to decide alone.
    shelf(monkeypatch, sampler, best_of)
    assert await tag_match.best(nameless(2, 3)) is None


async def test_songs_of_two_albums_are_not_put_on_one(monkeypatch):
    other = edition(DELUXE, SONGS[2:], title="Ebb", **{"release-group": of_group(DELUXE)})
    shelf(monkeypatch, edition(BARE, SONGS[:2]), other)
    assert await tag_match.best(nameless(1, 4)) is None


async def test_an_album_the_files_name_is_not_exchanged_for_another(monkeypatch):
    shelf(monkeypatch, edition(BARE, SONGS))
    files = [replace(f, album="Summer Hits") for f in album_files()[:2]]
    assert await tag_match.best(files) is None


async def test_the_edition_the_files_name_stays_even_where_another_fits_better(monkeypatch):
    bigger = edition(DELUXE, [("Afterglow", 222), *SONGS])
    asked = shelf(monkeypatch, edition(BARE, SONGS), bigger)
    found = await tag_match.best([replace(f, mb_release=DELUXE) for f in album_files()[:2]])
    assert found["release"]["id"] == DELUXE and not found["incomplete"]
    assert [path for path, _ in asked] == [f"release/{DELUXE}"]


async def test_numbers_of_another_edition_are_no_doubt_about_an_incomplete_album(monkeypatch):
    shelf(monkeypatch, edition(BARE, SONGS))
    files = [replace(f, track="9") for f in album_files()[:1]]
    found = await tag_match.best(files)
    assert found["incomplete"] and found["fields"]["1"]["track"] == ["1"]
    # Where an edition counts as the files do, it is that one.
    shelf(monkeypatch, edition(BARE, SONGS), edition(DELUXE, [("Afterglow", 222), *SONGS]))
    found = await tag_match.best([replace(album_files()[0], track="2")])
    assert found["release"]["id"] == DELUXE


async def test_another_length_stays_a_doubt_with_songs_missing(monkeypatch):
    shelf(monkeypatch, edition(BARE, SONGS))
    found = await tag_match.best([replace(album_files()[0], duration=290)])
    assert not found["incomplete"] and "pairs" in {d["kind"] for d in found["doubts"]}


async def test_a_guest_on_the_song_does_not_hide_the_artists_album(monkeypatch):
    shelf(monkeypatch, edition(BARE, SONGS))
    for title, artist in (
        ("Lanterns (feat. Ines)", "The Piers"),
        ("Lanterns", "The Piers feat. Ines"),
    ):
        files = [replace(f, title=title, artist=artist, albumartist="") for f in nameless(2)]
        found = await tag_match.best(files)
        assert found and found["incomplete"], (title, artist)


async def test_the_same_album_by_somebody_else_is_not_sure(musicbrainz):
    _, answers = musicbrainz
    editions(answers, edition(BARE, SONGS))
    files = [replace(f, artist="Quinn", albumartist="Quinn") for f in album_files()[:2]]
    found = await tag_match.best(files)
    assert not found["incomplete"] and "score" in {d["kind"] for d in found["doubts"]}


async def test_the_album_comes_before_singles_that_came_out_first(monkeypatch):
    def single(n):
        id = uid(0xD0 + n)
        group = {"release-group": of_group(id, "Single")}
        return edition(id, [("Lanterns", 251)], date="2010", **group)

    shelf(monkeypatch, *(single(n) for n in range(3)), edition(BARE, SONGS))
    assert (await tag_match.best(nameless(2)))["release"]["id"] == BARE
    assert (await tag_match.best(album_files()[1:2]))["release"]["id"] == BARE
    # A song that only came out as one is still found.
    shelf(monkeypatch, single(0))
    assert (await tag_match.best(nameless(2)))["clear"]


async def test_files_without_an_artist_are_found_but_not_sure(monkeypatch):
    asked = shelf(monkeypatch, edition(BARE, SONGS))
    files = [replace(f, artist="", albumartist="") for f in album_files()]
    for some in (files, files[:2]):
        found = await tag_match.best(some)
        assert found["release"]["id"] == BARE
        assert not found["clear"] and not found["incomplete"]
    assert not any(mb_release.VARIOUS_ARTISTS in params.get("query", "") for _, params in asked)


async def test_an_edition_removed_since_leaves_the_next_one(monkeypatch):
    shelf(monkeypatch, edition(BARE, SONGS), edition(DELUXE, [*SONGS, ("Afterglow", 222)]))
    found = mb_ask.fetch_release

    async def removed(id):
        if id == BARE:
            raise mb_ask.ReleaseNotFound(id)
        return await found(id)

    monkeypatch.setattr(mb_ask, "fetch_release", removed)
    files = album_files()[:2]
    assert (await tag_match.best(files))["release"]["id"] == DELUXE
    assert (await tag_match.best_together(files))["release"]["id"] == DELUXE


async def test_a_whole_album_that_counts_differently_is_clear(monkeypatch):
    shelf(monkeypatch, edition(BARE, SONGS))
    files = [replace(f, track=str(int(f.track) + 20)) for f in album_files()]
    found = await tag_match.best(files)
    assert found["clear"] and found["fields"]["1"]["track"] == ["1"]


async def test_a_song_not_found_by_itself_is_compared_with_the_others_album(monkeypatch):
    shelf(monkeypatch, edition(BARE, SONGS))
    first, second, third = nameless(1, 2, 3)
    for odd in (replace(first, title="Harbuor"), replace(first, duration=0)):
        assert (await tag_match.best([odd, second, third]))["release"]["id"] == BARE
    other = replace(first, title="Something Else", duration=30)
    assert await tag_match.best([other, second, third]) is None


async def test_a_preferred_type_counts_for_songs_without_an_album(monkeypatch):
    ep = edition(DELUXE, SONGS[:3], title="Ebb", **{"release-group": of_group(DELUXE, "EP")})
    shelf(monkeypatch, edition(BARE, SONGS), ep)
    wanted = tag_match.Preferences(types=("EP",))
    assert (await tag_match.best(nameless(2)))["release"]["id"] == BARE
    assert (await tag_match.best(nameless(2), preferences=wanted))["release"]["id"] == DELUXE


async def test_the_edition_the_files_name_is_shown_however_little_fits(monkeypatch):
    shelf(monkeypatch, edition(BARE, SONGS))
    odd = [file(n, f"Unrelated {n}", "", 1000, album="Zzz", artist="Qqq") for n in range(9)]
    assert await tag_match.best(odd) is None
    found = await tag_match.best([replace(f, mb_release=BARE) for f in odd])
    assert found["release"]["id"] == BARE
    assert not found["clear"] and "score" in {d["kind"] for d in found["doubts"]}


async def test_the_search_by_name_is_asked_once(monkeypatch):
    asked = shelf(monkeypatch, edition(BARE, SONGS))
    await tag_match.best([replace(album_files()[0], track="9")])
    assert sum("query" in params for path, params in asked if path == "release") == 1


async def test_only_songs_that_can_be_told_by_length_are_looked_for(monkeypatch):
    asked = shelf(monkeypatch, edition(BARE, SONGS))
    files = nameless(1, 2, 3, 4)
    files[0] = replace(files[0], duration=0)
    assert (await tag_match.best(files))["release"]["id"] == BARE
    sought = [params["query"] for path, params in asked if path == "recording"]
    assert len(sought) == 3 and not any("Harbour" in query for query in sought)


async def test_the_edition_there_is_taken_only_where_the_files_surely_fit(musicbrainz):
    asked, answers = musicbrainz
    extra = ("Afterglow", 222)
    editions(answers, edition(BARE, SONGS), edition(DELUXE, [extra, *SONGS]))
    files = album_files()
    found = await tag_match.best_of([DELUXE], files)
    # Numbered differently there.
    assert (found["release"]["id"], found["incomplete"]) == (DELUXE, True)
    assert found["fields"]["1"]["track"] == ["2"]
    assert await tag_match.best_of([DELUXE], files, complete=True) is None
    either = await tag_match.best_of([DELUXE, BARE], files, complete=True)
    assert either["release"]["id"] == BARE
    more = [*files, file("x", extra[0], 5, extra[1])]
    assert await tag_match.best_of([BARE], more) is None
    assert await tag_match.best_of([uid(404)], files) is None  # gone from MusicBrainz
    assert "release" not in [path for path, _ in asked]  # nothing is searched for


def test_the_route_asks_about_the_editions_there(client, library, monkeypatch):
    asked = []

    async def best_of(editions, files, artist, album, complete):
        asked.append((editions, [f.id for f in files], complete))

    monkeypatch.setattr(tag_match, "best_of", best_of)
    body = {"files": [{"id": "s1"}], "editions": [BARE, "../x"], "complete": True}
    r = client.post("/library-import/match", json=body, headers=HEADERS)
    assert (r.status_code, r.json(), asked) == (
        200,
        {"match": None, "shopsAway": False},
        [([BARE], ["s1"], True)],
    )


def test_the_library_learns_how_long_a_track_is(client, library, monkeypatch):
    async def lengths(songs):
        assert songs == {"s1": (RELEASE, "")}
        return {"s1": 200.5}

    monkeypatch.setattr(song_match, "lengths", lengths)
    songs = [{"id": "s1", "recording": RELEASE, "track": "no id"}, {"id": "s2"}]
    answer = client.post("/library-import/lengths", json={"songs": songs}, headers=HEADERS)
    assert answer.json() == {"lengths": {"s1": 200.5}}

    async def away(songs):
        raise mb_ask.Unavailable("away")

    monkeypatch.setattr(song_match, "lengths", away)
    answer = client.post("/library-import/lengths", json={"songs": songs}, headers=HEADERS)
    assert answer.status_code == 503


def test_the_library_learns_which_songs_may_be_another_version(client, library, monkeypatch):
    async def versions(songs):
        tagged, sound = songs["s1"]
        assert (tagged.title, tagged.artist, tagged.duration) == ("Song", "Band", 240)
        assert (tagged.mb_recording, [s["id"] for s in sound.songs]) == (RELEASE, [BARE])
        return ["s1"]

    monkeypatch.setattr(song_match, "versions", versions)
    tags = {"id": "s1", "title": "Song", "artist": "Band", "recording": RELEASE, "duration": 240}
    songs = [tags | {"sound": {"id": BARE, "sure": True, "songs": [{"id": BARE, "title": "x"}]}}]
    answer = client.post("/library-import/versions", json={"songs": songs}, headers=HEADERS)
    assert answer.json() == {"songs": ["s1"]}

    async def away(songs):
        raise mb_ask.Unavailable("away")

    monkeypatch.setattr(song_match, "versions", away)
    answer = client.post("/library-import/versions", json={"songs": songs}, headers=HEADERS)
    assert answer.status_code == 503
