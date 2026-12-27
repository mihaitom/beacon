"""Tests for core/shop_match.py: albums MusicBrainz does not have, from the
shops, for the import folder and for the list of editions."""

# ruff: noqa: F811 - the shared fixtures imported below are named as parameters

import pytest

from core import cover_art, deezer, itunes, shop_match, tag_match
from tests.test_library_import import HEADERS, library, sent  # noqa: F401
from tests.test_own_library import library_api, own_library  # noqa: F401
from tests.test_shop_releases import (  # noqa: F401
    deezer_album,
    deezer_track,
    itunes_album,
    itunes_song,
    sold,
)
from tests.test_tag_match import (  # noqa: F401
    RELEASE,
    SONGS,
    album_files,
    file,
    hit,
    musicbrainz,
    release,
)

ARTIST = "The Piers"
TITLES = ["Harbour", "Lanterns", "Gulls", "Undertow"]


def files(n=4, album="Low Tide", artist=ARTIST):
    return [
        file(f"f{i}", title, i, 200 + 10 * i, artist=artist, album=album)
        for i, title in enumerate(TITLES[:n], 1)
    ]


def at_deezer(sold, album=10, title="Low Tide", n=4, **more):
    sold["albums"].append(deezer_album(album, title, nb_tracks=n, **more))
    sold["tracks"] += [
        deezer_track(album * 100 + i, album, name, seconds=200 + 10 * i, track_position=i)
        for i, name in enumerate(TITLES[:n], 1)
    ]


def in_the_store(sold, album=50, title="Low Tide", n=4, **more):
    sold["collections"].append(itunes_album(album, title, trackCount=n, **more))
    sold["songs"] += [
        itunes_song(album * 100 + i, album, name, seconds=200 + 10 * i, trackNumber=i)
        for i, name in enumerate(TITLES[:n], 1)
    ]


def kinds(found):
    return [doubt["kind"] for doubt in found["doubts"]]


async def test_an_album_only_a_shop_has_is_to_be_looked_at(sold):
    at_deezer(sold)
    found = await shop_match.best(None, files())
    assert found["release"]["id"] == "deezer:10"
    assert (found["clear"], found["incomplete"], kinds(found)) == (False, False, ["deezer"])
    assert found["fields"]["f2"]["title"] == ["Lanterns"]
    # Sure of it, so the store with its few questions is not asked.
    assert not [shop for shop, _ in sold["asked"] if shop == "itunes"]


async def test_the_store_steps_in_for_deezer(sold):
    at_deezer(sold, title="Another Album")
    in_the_store(sold)
    found = await shop_match.best(None, files())
    assert (found["release"]["id"], kinds(found)) == ("itunes:us:50", ["itunes"])
    # Also where that is gone.
    sold["away"] = {"deezer": deezer.DeezerError("closed")}
    assert (await shop_match.best(None, files()))["release"]["id"] == "itunes:us:50"
    sold["away"]["itunes"] = itunes.ItunesError("busy")
    assert await shop_match.best(None, files()) is None


async def test_the_album_is_found_behind_the_single_of_its_name(sold):
    at_deezer(sold, 11, n=1, kind="single")
    at_deezer(sold, 10)
    assert (await shop_match.best(None, files()))["release"]["id"] == "deezer:10"
    assert (await shop_match.best(None, files(1)))["release"]["id"] == "deezer:11"


async def test_a_song_missing_is_said_beside_the_shop(sold):
    at_deezer(sold)
    found = await shop_match.best(None, files(3))
    assert (found["incomplete"], kinds(found)) == (False, ["deezer", "missing"])


async def test_all_who_made_a_song_are_named(sold):
    at_deezer(sold)
    makers = [{"name": name, "role": "Main"} for name in (ARTIST, "Gull")]
    sold["tracks"][1]["contributors"] = makers
    found = await shop_match.best(None, files())
    assert found["fields"]["f2"]["artists"] == [ARTIST, "Gull"]


@pytest.mark.parametrize(("artist", "album"), [("", ""), (ARTIST, "")])
async def test_without_a_name_nobody_is_asked(sold, artist, album):
    assert await shop_match.best(None, files(album=album, artist=artist)) is None
    assert sold["asked"] == []


async def known(musicbrainz, of, **more):
    """What MusicBrainz' release is judged to be for the files."""
    _, answers = musicbrainz
    answers["release"] = {"releases": [hit(RELEASE, **more)]}
    answers[f"release/{RELEASE}"] = release(**more)
    return await tag_match.best(of)


async def test_an_album_musicbrainz_has_is_not_exchanged(musicbrainz, sold):
    own = album_files(album="Low Tide")
    clear = await known(musicbrainz, own)
    assert clear["clear"]
    assert await shop_match.best(clear, own) is clear
    # Nor one that only needs a look, whatever the shops have.
    doubtful = clear | {"clear": False, "doubts": [{"kind": "score", "have": 85, "of": 100}]}
    assert await shop_match.best(doubtful, own) is doubtful
    assert sold["asked"] == []


@pytest.mark.parametrize(
    "against",
    [
        {"doubts": [{"kind": "extra", "have": 4, "of": 1}]},
        {"doubts": [{"kind": "lengths", "have": 4, "of": 4}]},
        {"doubts": [{"kind": "pairs", "have": 3, "of": 4}]},
        {"title": "High Tide Blues"},
    ],
)
async def test_the_single_musicbrainz_has_makes_way_for_the_album(musicbrainz, sold, against):
    shown = {"title": "Low Tide", "artist": ARTIST, "own": False, "score": 60}
    title = against.get("title", "Low Tide")
    wrong = {
        "release": shown | {"title": title},
        "clear": False,
        "incomplete": False,
        "doubts": against.get("doubts", []),
    }
    # Nothing better there: MusicBrainz' stays.
    assert await shop_match.best(wrong, files()) is wrong
    at_deezer(sold)
    assert (await shop_match.best(wrong, files()))["release"]["id"] == "deezer:10"
    # One the files name is theirs.
    named = wrong | {"release": wrong["release"] | {"own": True}}
    assert await shop_match.best(named, files()) is named


# ── the list of editions ────────────────────────────────────────────────────


async def test_the_shops_albums_are_listed_where_musicbrainz_has_none(sold):
    at_deezer(sold)
    at_deezer(sold, 11, "Another Album")
    in_the_store(sold)
    in_the_store(sold, 51, "Low Tide (Deluxe Edition)", n=3)
    listed = await shop_match.beside([], files(), country="at")
    # One both have is Deezer's.
    assert [(c["id"], c["source"]) for c in listed] == [
        ("deezer:10", "deezer"),
        ("itunes:at:51", "itunes"),
    ]
    sold["away"] = {"deezer": deezer.DeezerError("closed")}
    listed = await shop_match.beside([], files(), country="at")
    assert [c["id"] for c in listed] == ["itunes:at:50", "itunes:at:51"]


async def test_the_shops_are_asked_unless_musicbrainz_may_have_it(sold):
    at_deezer(sold)
    shape = {"title": "Low Tide", "artist": ARTIST, "trackCount": 4, "own": False}
    assert await shop_match.beside([shape], files()) == []
    assert await shop_match.beside([shape | {"title": "X", "own": True}], files()) == []
    assert sold["asked"] == []
    for other in ({"title": "Ebb"}, {"artist": "Gull"}, {"trackCount": 1}):
        assert await shop_match.beside([shape | other], files())


async def test_a_sampler_is_found_among_samplers(sold):
    songs = [
        file(f"f{i}", title, i, artist=f"Singer {i}", album="Quays")
        for i, title in enumerate(TITLES, 1)
    ]
    at_deezer(sold, 10, "Quays")
    at_deezer(sold, 11, "Quays", artist="Verschiedene Interpreten")
    assert [c["id"] for c in await shop_match.beside([], songs)] == ["deezer:11"]
    known = {"title": "Quays", "artist": "Various Artists", "trackCount": 4, "own": False}
    assert await shop_match.beside([known], songs) == []


def test_the_page_lists_and_opens_a_shops_album(
    client, own_library, library_api, musicbrainz, sold
):
    in_the_store(sold)
    body = {"files": sent(files()), "country": "at"}
    url = "/own-library/tagging"
    [found] = client.post(f"{url}/match", json=body).json()["candidates"]
    assert (found["id"], found["there"]) == ("itunes:at:50", None)
    assert client.post(f"{url}/fit", json={**body, "release": found["id"]}).json()["fits"] == 4
    shown = client.post(f"{url}/release", json={**body, "release": found["id"]}).json()
    assert [shown["fields"][f"f{n}"]["track"] for n in (1, 4)] == [["1"], ["4"]]
    # A release named by a link is that one.
    musicbrainz[1][f"release/{RELEASE}"] = release(title="Another Album")
    r = client.post(f"{url}/match", json={**body, "release": RELEASE}).json()
    assert [c["id"] for c in r["candidates"]] == [RELEASE]


# ── the import folder ───────────────────────────────────────────────────────


def test_the_import_asks_the_shops_only_where_told(client, library, musicbrainz, sold):
    at_deezer(sold)
    body = {"files": sent(files())}

    def match(**more):
        r = client.post("/library-import/match", json=body | more, headers=HEADERS)
        return r.status_code, r.json().get("match")

    assert match() == (200, None)
    assert match(shops=True, together=True) == (200, None)
    assert sold["asked"] == []
    assert match(shops=True)[1]["release"]["source"] == "deezer"


def test_an_album_waits_while_musicbrainz_is_away(client, library, musicbrainz, sold):
    at_deezer(sold)
    musicbrainz[1]["release"] = None
    body = {"files": sent(files()), "shops": True}
    r = client.post("/library-import/match", json=body, headers=HEADERS)
    assert r.status_code == 503
    assert sold["asked"] == []


def test_the_import_gets_a_shops_cover(client, library, sold, monkeypatch):
    in_the_store(sold)

    async def get(url, limit, hosts):
        assert "1200x1200" in url
        return b"\xff\xd8\xff picture"

    monkeypatch.setattr(cover_art, "_get", get)
    r = client.post("/library-import/cover", json={"release": "itunes:us:50"}, headers=HEADERS)
    assert (r.status_code, r.content) == (200, b"\xff\xd8\xff picture")
