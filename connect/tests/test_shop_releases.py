"""Tests for core/shop_releases.py: songs MusicBrainz does not know, from
Deezer and the iTunes Store, and the tags their albums give."""

# ruff: noqa: F811 - the shared fixture is named as a parameter

from unittest.mock import AsyncMock

import pytest

from core import cover_art, deezer, itunes, mb_ask, shop_releases, tag_match
from core.mb_release import VARIOUS_ARTISTS
from core.song_match import called
from core.tag_match import Preferences
from tests.test_song_match import on, recording
from tests.test_tag_match import file, musicbrainz, uid  # noqa: F401

ART = "https://is1-ssl.mzstatic.com/image/thumb/x/100x100bb.jpg"


def deezer_track(id, album, title="Harbour", artist="The Piers", seconds=200, **more):
    about = {"id": id, "title": title, "duration": seconds, "artist": {"name": artist}}
    place = {"track_position": 1, "disk_number": 1, "isrc": f"ISRC{id}"}
    return about | place | {"album": {"id": album}} | more


def deezer_album(id, title="Low Tide", artist="The Piers", kind="album", **more):
    about = {"id": id, "title": title, "artist": {"name": artist}, "record_type": kind}
    return about | {"nb_tracks": 1, "release_date": "2026-03-20"} | more


def itunes_song(id, album, title="Harbour", artist="The Piers", seconds=200, **more):
    names = {"trackId": id, "trackName": title, "artistName": artist, "collectionId": album}
    place = {"discNumber": 1, "trackNumber": 1, "trackTimeMillis": seconds * 1000}
    return {"kind": "song"} | names | place | more


def itunes_album(id, title="Low Tide", artist="The Piers", **more):
    about = {"collectionId": id, "collectionName": title, "artistName": artist}
    more = {"releaseDate": "2026-06-19T07:00:00Z", "trackCount": 1, "artworkUrl100": ART} | more
    return {"wrapperType": "collection"} | about | more


@pytest.fixture
def sold(monkeypatch):
    """What each has: `tracks` and `albums` of Deezer, `songs` and
    `collections` of the store. An exception in `away` is raised by it."""
    shop_releases._kept.clear()
    shop_releases._covers.clear()
    has = {"tracks": [], "albums": [], "songs": [], "collections": [], "away": {}, "asked": []}

    def ask(shop, what, answer):
        has["asked"].append((shop, what))
        if shop in has["away"]:
            raise has["away"][shop]
        return answer

    def of_id(entries, id):
        return next((e for e in entries if e["id"] == id), {})

    async def search_tracks(artist, title):
        return ask("deezer", "search", has["tracks"])

    async def get_track(id):
        return ask("deezer", f"track {id}", of_id(has["tracks"], id))

    async def get_release(id):
        return ask("deezer", f"album {id}", of_id(has["albums"], id))

    async def get_release_tracks(id):
        listed = [t for t in has["tracks"] if t["album"]["id"] == id]
        # A list does not say who else made a track.
        bare = [{k: v for k, v in t.items() if k != "contributors"} for t in listed]
        return ask("deezer", f"tracks {id}", bare)

    async def search_songs(artist, title, country):
        return ask("itunes", f"search {country}", has["songs"]), country or "us"

    async def search_albums(artist, title):
        return ask("deezer", "albums", has["albums"])

    async def find_albums(artist, title, country):
        return ask("itunes", "albums", has["collections"]), country or "us"

    async def lookup(albums, country, songs=False):
        found = [c for c in has["collections"] if c["collectionId"] in albums]
        if songs:
            found = found + [s for s in has["songs"] if s["collectionId"] in albums]
        return ask("itunes", f"lookup {albums}", found), country

    status = AsyncMock(return_value={"available": True, "previews": True})
    monkeypatch.setattr(deezer, "status", status)
    monkeypatch.setattr(itunes, "available", lambda: True)
    for stand_in in (search_tracks, search_albums, get_track, get_release, get_release_tracks):
        monkeypatch.setattr(deezer, stand_in.__name__, stand_in)
    for stand_in in (search_songs, find_albums, lookup):
        monkeypatch.setattr(itunes, stand_in.__name__, stand_in)
    yield has
    shop_releases._kept.clear()
    shop_releases._covers.clear()


async def search(title="Harbour", artist="The Piers", seconds=200, country="de"):
    found, answered = await called(title, artist, seconds, Preferences(), None, country)
    return found, answered


def releases(song):
    return [option["release"] for option in song["options"]]


async def test_a_song_musicbrainz_lacks_is_found_in_both_shops(musicbrainz, sold):
    sold["tracks"] = [deezer_track(1, 10)]
    sold["albums"] = [deezer_album(10, "Harbour", kind="single")]
    sold["songs"] = [itunes_song(5, 50), itunes_song(6, 60)]
    sold["collections"] = [itunes_album(50), itunes_album(60, "Harbour - Single")]
    [song], answered = await search()
    assert answered and song["song"] == "The Piers - Harbour"
    # The single both have is listed once, as Deezer says more about it.
    assert releases(song) == ["itunes:de:50", "deezer:10"]
    album, single = song["options"]
    assert (album["source"], album["types"], album["date"]) == ("itunes", ["Album"], "2026-06-19")
    assert (single["source"], single["types"], single["album"]) == ("deezer", ["Single"], "Harbour")


async def test_other_songs_and_cuts_of_the_shops_are_left_out(musicbrainz, sold):
    sold["songs"] = [
        itunes_song(1, 50, artist="Karaoke Kings"),
        itunes_song(2, 51, title="Lanterns"),
        itunes_song(3, 52, title="Harbour (Club Mix)", seconds=400),
        itunes_song(4, 53, artist="The Piers & Gull"),
    ]
    sold["collections"] = [itunes_album(n) for n in (50, 51, 52, 53)]
    [song], _ = await search()
    assert releases(song) == ["itunes:de:53"]
    # Another cut is better than nothing.
    del sold["songs"][3]
    [song], _ = await search()
    assert releases(song) == ["itunes:de:52"]
    assert song["fits"] is False


async def test_without_an_artist_the_shops_are_not_asked(musicbrainz, sold):
    assert await search(artist=" ") == ([], True)
    assert sold["asked"] == []


async def test_musicbrainz_comes_first_and_its_albums_once(musicbrainz, sold):
    # Neither has it in the length of the file.
    known = recording(1, on(1, "Low Tide", seconds=300))
    musicbrainz[1]["recording"] = {"recordings": [known]}
    sold["songs"] = [
        itunes_song(5, 50, seconds=300),
        itunes_song(6, 60, title="Harbour (feat. Gull)", seconds=300),
    ]
    sold["collections"] = [itunes_album(50), itunes_album(60, "Ebb")]
    [song], _ = await search()
    assert releases(song) == [uid(1), "itunes:de:60"]
    assert "source" not in song["options"][0]


async def test_the_shops_are_left_alone_where_musicbrainz_has_the_song(musicbrainz, sold):
    musicbrainz[1]["recording"] = {"recordings": [recording(1, on(1))]}
    [song], _ = await search()
    assert releases(song) == [uid(1)]
    assert sold["asked"] == []


async def test_a_shops_cut_stays_where_musicbrainz_has_another(musicbrainz, sold):
    musicbrainz[1]["recording"] = {"recordings": [recording(1, on(1, "Low Tide", seconds=300))]}
    sold["songs"] = [itunes_song(5, 50)]
    sold["collections"] = [itunes_album(50)]
    [song], _ = await search()
    assert releases(song) == ["itunes:de:50", uid(1)]
    assert song["fits"] is True


async def test_a_guest_in_the_title_tells_two_songs_apart(musicbrainz, sold):
    musicbrainz[1]["recording"] = {
        "recordings": [
            recording(n, on(n, f"Album {n}", seconds=300), artist=f"The Piers feat. {guest}")
            for n, guest in ((1, "Heron"), (2, "Gull"))
        ]
    }
    sold["songs"] = [itunes_song(5, 50, title="Harbour (feat. Gull)")]
    sold["collections"] = [itunes_album(50)]
    found, _ = await search()
    assert sorted(map(releases, found)) == [[uid(1)], ["itunes:de:50", uid(2)]]


async def test_the_song_asked_for_comes_before_musicbrainz_guesses(musicbrainz, sold):
    guess = {"recordings": [recording(1, on(1), artist="The Pears")]}
    musicbrainz[1]["recording"] = lambda query: guess if "~1" in query else {"recordings": []}
    sold["songs"] = [itunes_song(5, 50, artist="Pierside")]
    sold["collections"] = [itunes_album(50)]
    found, _ = await search(artist="Pierside")
    assert [song["song"] for song in found] == ["Pierside - Harbour", "The Pears - Harbour"]


async def test_the_shops_are_enough_while_musicbrainz_is_away(musicbrainz, sold):
    musicbrainz[1]["recording"] = None
    with pytest.raises(mb_ask.Unavailable):
        await search()
    sold["songs"] = [itunes_song(5, 50)]
    sold["collections"] = [itunes_album(50)]
    [song], answered = await search()
    assert (releases(song), answered) == (["itunes:de:50"], False)


async def test_one_shop_away_leaves_the_other(musicbrainz, sold):
    sold["songs"] = [itunes_song(5, 50)]
    sold["collections"] = [itunes_album(50)]
    sold["tracks"], sold["albums"] = [deezer_track(1, 10)], [deezer_album(10, "Ebb")]
    sold["away"] = {"deezer": deezer.DeezerError("closed")}
    assert releases((await search())[0][0]) == ["itunes:de:50"]
    sold["away"] = {"itunes": itunes.ItunesError("busy")}
    assert releases((await search())[0][0]) == ["deezer:10"]


async def fields_of(release, track):
    found = await shop_releases.fetch(release, [track])
    return tag_match.compared(found, [file("a", seconds=200)], {"a": track})["fields"]["a"]


async def test_the_tags_of_a_deezer_album(sold):
    makers = [("The Piers", "Main"), ("Gull", "Main"), ("Heron", "Featured")]
    contributors = [{"name": name, "role": role} for name, role in makers]
    sold["tracks"] = [
        deezer_track(2, 10, "Lanterns", track_position=2),
        deezer_track(1, 10, contributors=contributors),
        deezer_track(3, 10, "Gulls", disk_number=2),
    ]
    genres = {"data": [{"name": "Techno/House"}, {"name": "Pop"}]}
    album = deezer_album(10, label="Quay", upc="123", genres=genres)
    sold["albums"] = [album]
    assert await fields_of("deezer:10", "deezer:1") == {
        "title": ["Harbour"],
        "artist": ["The Piers & Gull"],
        "artists": ["The Piers", "Gull"],
        "album": ["Low Tide"],
        "albumartist": ["The Piers"],
        "albumartists": ["The Piers"],
        "track": ["1"],
        "tracktotal": ["2"],
        "disc": ["1"],
        "disctotal": ["2"],
        "date": ["2026-03-20"],
        "genre": ["House", "Pop", "Techno"],
        "label": ["Quay"],
        "barcode": ["123"],
        "isrc": ["ISRC1"],
        "releasetype": ["album"],
    }


@pytest.mark.parametrize("name", ["Various Artists", "Verschiedene Interpret:innen"])
async def test_the_tags_of_a_sampler_in_the_store(sold, name):
    sold["songs"] = [itunes_song(5, 50, trackNumber=7)]
    sold["collections"] = [itunes_album(50, "Quays - EP", name, primaryGenreName="Hip-Hop/Rap")]
    fields = await fields_of("itunes:de:50", "itunes:de:5")
    assert (fields["album"], fields["releasetype"]) == (["Quays"], ["ep", "compilation"])
    assert (fields["albumartist"], fields["compilation"]) == (["Various Artists"], ["1"])
    assert (fields["track"], fields["genre"]) == (["7"], ["Hip-Hop", "Rap"])
    assert VARIOUS_ARTISTS not in str(fields)


async def test_an_album_is_asked_for_once_and_says_why_it_is_missing(sold):
    sold["songs"], sold["collections"] = [itunes_song(5, 50)], [itunes_album(50)]
    for _ in range(2):
        await shop_releases.fetch("itunes:de:50", ["itunes:de:5"])
    assert len(sold["asked"]) == 1
    for unknown in ("itunes:de:51", "itunes:../x:1", "deezer:x"):
        with pytest.raises(shop_releases.NotFound):
            await shop_releases.fetch(unknown)
    sold["away"] = {
        "deezer": deezer.DeezerError("gone", not_found=True),
        "itunes": itunes.ItunesError("busy"),
    }
    with pytest.raises(shop_releases.NotFound):
        await shop_releases.fetch("deezer:10")
    with pytest.raises(shop_releases.Unavailable):
        await shop_releases.fetch("itunes:de:52")


async def test_a_picture_comes_from_the_shop_the_album_is_from(sold, monkeypatch):
    sold["songs"], sold["collections"] = [itunes_song(5, 50)], [itunes_album(50)]
    fetched = []

    async def get(url, limit, hosts):
        fetched.append((url, hosts))
        return b"\xff\xd8\xff"

    monkeypatch.setattr(cover_art, "_get", get)
    cover_art._editions.clear()
    assert (await cover_art.of_shop_release("itunes:de:50"))[2] == "itunes"
    assert (await cover_art.of_edition("itunes:de:50")).startswith("data:image/jpeg")
    sizes = [url.rsplit("/", 1)[1] for url, _ in fetched]
    assert sizes == ["1200x1200bb.jpg", "250x250bb.jpg", "250x250bb.jpg"]
    assert {hosts for _, hosts in fetched} == {("mzstatic.com",)}

    sold["collections"] = [itunes_album(51, artworkUrl100="")]
    sold["songs"] = [itunes_song(5, 51)]
    with pytest.raises(cover_art.NoCover):
        await cover_art.of_shop_release("itunes:de:51")
    assert await cover_art.of_edition("itunes:de:51") == ""
    cover_art._editions.clear()


def test_only_a_shops_ids_are_taken_for_one():
    assert shop_releases.shop_of("deezer:10") == "deezer"
    assert shop_releases.shop_of("itunes:de:50") == "itunes"
    for other in (uid(1), "", "deezer:", "deezer:1/tracks", "itunes:50"):
        assert shop_releases.shop_of(other) == ""
