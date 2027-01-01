"""Tests for core/itunes.py and core/previews.py - previews from the iTunes
Store once Deezer has none."""

from unittest.mock import AsyncMock

import httpx
import pytest

from core import deezer, itunes, previews


def song(id, title, artist="Massive Attack", **more):
    return {
        "kind": "song",
        "trackId": id,
        "trackName": title,
        "artistName": artist,
        "collectionName": "Mezzanine",
        "previewUrl": f"https://audio/{id}.m4a",
        **more,
    }


@pytest.fixture
def apple(monkeypatch):
    """The store: answers in turn, each a result list or a status to fail
    with. Deezer has no previews any more."""
    itunes._answers.clear()
    itunes._addresses.clear()
    monkeypatch.setattr(itunes, "_away_until", 0.0)
    monkeypatch.setattr(
        deezer, "status", AsyncMock(return_value={"available": False, "previews": False})
    )
    answers = []

    async def get(url, params):
        answer = answers.pop(0)
        request = httpx.Request("GET", url)
        if isinstance(answer, int):
            return httpx.Response(answer, request=request)
        return httpx.Response(200, json={"results": answer}, request=request)

    mock = AsyncMock(side_effect=get)
    mock.answers = answers
    monkeypatch.setattr(itunes._client, "get", mock)
    yield mock
    itunes._answers.clear()
    itunes._addresses.clear()


async def test_a_song_is_found_and_played_with_one_request(apple):
    apple.answers.append(
        [song(1, "Teardrop (Mazaruni Mix)"), song(2, "Teardrop", "Sandstorm"), song(3, "Teardrop")]
    )
    found = await previews.find("Massive Attack", "Teardrop", "", "DE")
    assert found == "itunes:de:3"
    # Mix, waveform, loudness and lights all ask for the audio.
    assert [await previews.stream_url(found) for _ in range(3)] == ["https://audio/3.m4a"] * 3
    assert apple.await_count == 1


async def test_an_id_from_before_a_restart_is_looked_up(apple):
    apple.answers.append([song(7, "Angel")])
    assert await previews.stream_url("itunes:de:7") == "https://audio/7.m4a"
    assert apple.await_args.kwargs["params"] == {"id": 7, "country": "de"}
    assert await previews.stream_url("itunes:nonsense") is None


async def test_a_deezer_id_is_of_no_use_without_deezers_previews(apple):
    apple.answers.append([song(3, "Teardrop")])
    assert await previews.find("Massive Attack", "Teardrop", "deezer:9", "de") == "itunes:de:3"


async def test_apple_is_not_asked_while_deezer_has_previews(apple, monkeypatch):
    deezer.status.return_value = {"available": True, "previews": True}
    monkeypatch.setattr(deezer, "get_preview", AsyncMock(return_value="deezer:9"))
    assert await previews.find("Massive Attack", "Teardrop", "", "de") == "deezer:9"
    apple.assert_not_awaited()


async def test_a_country_without_a_store_gets_the_american_one(apple):
    apple.answers.extend([400, [song(3, "Teardrop")]])
    assert await previews.find("Massive Attack", "Teardrop", "", "xx") == "itunes:us:3"
    assert await previews.available()


async def test_top_songs_are_the_artists_own_each_once(apple):
    apple.answers.extend(
        [
            [
                {"artistName": "Massive Attack Tribute", "artistId": 5},
                {"artistName": "massive attack", "artistId": 6},
            ],
            [
                {"wrapperType": "artist", "artistName": "Massive Attack"},
                song(1, "Teardrop"),
                song(2, "Teardrop (Remastered 2018)"),
                song(3, "Silent", previewUrl=None),
                song(4, "Angel [Live]"),
            ],
        ]
    )
    top = await previews.artist_top("Massive Attack", 6, "de")
    assert [(t["title"], t["previewId"]) for t in top] == [
        ("Teardrop", "itunes:de:1"),
        ("Angel", "itunes:de:4"),
    ]
    assert apple.await_args.kwargs["params"]["id"] == 6


async def test_an_artist_of_a_similar_name_is_not_taken(apple):
    apple.answers.append([{"artistName": "Massive Attack Tribute", "artistId": 5}])
    assert await previews.artist_top("Massive Attack", 6, "de") == []


async def test_the_largest_edition_with_its_songs(apple):
    def album(id, title, count):
        return {
            "collectionId": id,
            "collectionName": title,
            "artistName": "Massive Attack",
            "trackCount": count,
        }

    apple.answers.extend(
        [
            [
                album(1, "Mezzanine", 11),
                album(2, "Mezzanine (Deluxe)", 19),
                album(3, "Mezzanine - The Remixes", 40),
            ],
            [
                album(2, "Mezzanine (Deluxe)", 19),
                song(1, "Angel (Remastered)", trackTimeMillis=382667, discNumber=1, trackNumber=1),
                song(2, "Film", kind="music-video"),
                song(3, "Hidden", previewUrl=None, discNumber=2, trackNumber=1),
            ],
        ]
    )
    found = await itunes.get_album("Massive Attack", "Mezzanine", "de")
    assert found["title"] == "Mezzanine (Deluxe)"
    assert [(t["titleShort"], t["duration"], t["previewId"]) for t in found["tracks"]] == [
        ("Angel", 383, "itunes:de:1"),
        ("Hidden", 0, ""),
    ]


async def test_previews_go_away_when_apple_fails_but_not_when_it_is_busy(apple):
    apple.answers.append(403)
    with pytest.raises(previews.Unavailable):
        await previews.find("A", "B", "", "de")
    assert await previews.available()
    apple.answers.append(500)
    with pytest.raises(previews.Unavailable):
        await previews.find("A", "B", "", "de")
    assert not await previews.available()


def test_routes(client, apple):
    apple.answers.append([song(3, "Teardrop")])
    params = {"artist": "Massive Attack", "title": "Teardrop", "country": "de"}
    assert client.get("/previews/song", params=params).json() == {"id": "itunes:de:3"}
    assert client.get("/previews/song", params={"artist": "Cher"}).status_code == 422
    apple.answers.append(500)
    assert client.get("/previews/artist", params={"name": "Cher"}).status_code == 502
    assert client.get("/deezer/status").json() == {"available": False, "previews": False}


async def test_a_shared_name_is_the_artist_with_the_titles(apple):
    named = [{"artistName": "Massive Attack", "artistId": i} for i in (5, 6)]
    apple.answers.extend([named, [song(1, "Teardrop")], [song(2, "Angel"), song(3, "Risingson")]])
    top = await previews.artist_top("Massive Attack", 6, "de", ["Angel (Remix)"])
    assert [t["title"] for t in top] == ["Angel", "Risingson"]
