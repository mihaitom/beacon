"""Tests for core/artist_thumbs.py and routes/library_artist_picture.py -
artist photos from Fanart.tv where Deezer has none."""

from unittest.mock import AsyncMock

import httpx
import pytest

from core import artist_thumbs, commons, fanart, recommendations

A = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
B = "8f6bd1e4-fbe1-4f50-aa9b-94c450ec0f11"
PHOTO = "https://assets.fanart.tv/fanart/a.jpg"
SMALL = "https://assets.fanart.tv/preview/a.jpg"


@pytest.fixture(autouse=True)
def _cache(tmp_path, monkeypatch):
    """No cache, and nothing at Wikimedia Commons."""
    monkeypatch.setattr(commons, "photo", AsyncMock(return_value=None))
    monkeypatch.setattr(artist_thumbs, "_PATH", str(tmp_path / "artist-thumbs.json"))


@pytest.fixture
def ask(monkeypatch):
    listed = {
        "artistthumb": [
            {"url": "https://assets.fanart.tv/fanart/less.jpg", "likes": "3", "id": "9"},
            {"url": PHOTO, "likes": "12", "id": "1"},
        ]
    }
    mock = AsyncMock(return_value=listed)
    monkeypatch.setattr(fanart, "request_all", mock)
    return mock


async def test_only_artists_deezer_has_no_photo_of_are_asked_about(ask):
    images = {
        "Has": {"image": "https://cdn/x.jpg", "image_large": "l", "link": "d1"},
        "Placeholder": {
            "image": "https://cdn-images.dzcdn.net/images/artist//250x250-000000-80-0-0.jpg",
            "image_large": None,
            "link": "d2",
        },
    }
    got = await artist_thumbs.fill_in(images, {"Has": B, "Placeholder": A})

    assert got["Has"] == images["Has"]
    # The most liked one, and Deezer's page still linked.
    assert got["Placeholder"] == {
        "image": SMALL,
        "image_large": PHOTO,
        "credit": None,
        "link": "d2",
    }
    ask.assert_awaited_once_with(A)


async def test_an_answer_is_kept_a_photo_as_much_as_none(ask):
    ask.side_effect = [{"artistthumb": [{"url": PHOTO}]}, None]
    first = await artist_thumbs.fill_in({"A": None, "B": None}, {"A": A})
    shown = {"image": SMALL, "image_large": PHOTO, "credit": None, "link": None}
    assert first == {"A": shown, "B": None}
    await artist_thumbs.fill_in({"B": None}, {"B": B})

    ask.side_effect = AssertionError("asked again")
    again = await artist_thumbs.fill_in({"A": None, "B": None}, {"A": A, "B": B})
    assert again == first


async def test_a_failure_is_not_kept(ask):
    ask.side_effect = httpx.ConnectError("away")
    assert await artist_thumbs.fill_in({"A": None}, {"A": A}) == {"A": None}
    ask.side_effect = None
    assert (await artist_thumbs.fill_in({"A": None}, {"A": A}))["A"]["image"] == SMALL


async def test_the_photos_stay_in_the_image_folder(ask):
    await artist_thumbs.fill_in({"A": None}, {"A": A})
    kept = {url for urls in fanart._kept_for_others for url in urls()}
    assert {PHOTO, SMALL} <= kept


@pytest.mark.parametrize("mbid", ["../../etc", "x", f"{A}/../y"])
async def test_what_is_no_musicbrainz_id_is_not_put_into_an_address(ask, mbid):
    assert await artist_thumbs.fill_in({"A": None}, {"A": mbid}) == {"A": None}
    ask.assert_not_awaited()


async def test_a_photo_elsewhere_is_not_taken(ask):
    ask.return_value = {"artistthumb": [{"url": "https://elsewhere.example/a.jpg"}]}
    assert await artist_thumbs.fill_in({"A": None}, {"A": A}) == {"A": None}


def test_artist_images_ask_fanart_only_when_ids_come_along(client, ask, monkeypatch):
    monkeypatch.setattr(
        "routes.recommendations.get_artist_images", AsyncMock(return_value={"A": None})
    )
    assert client.get("/recommendations/artist-images?name=A").json() == {"images": {"A": None}}
    ask.assert_not_awaited()
    r = client.get("/recommendations/artist-images", params={"name": "A", "mbid": A})
    assert r.json()["images"]["A"]["image_large"] == PHOTO


COMMONS = {
    "url": "https://thumb.wikimedia.org/a/960px-A.jpg",
    "small": "https://thumb.wikimedia.org/a/330px-A.jpg",
    "credit": {"author": "Viktor Schanz", "license": "CC BY-SA 4.0"},
}


async def test_commons_fills_in_where_fanart_has_none(ask):
    ask.return_value = None
    commons.photo.return_value = COMMONS
    got = await artist_thumbs.fill_in({"A": None}, {"A": A})
    assert got["A"] == {
        "image": COMMONS["small"],
        "image_large": COMMONS["url"],
        "credit": COMMONS["credit"],
        "link": None,
    }
    kept = {url for urls in fanart._kept_for_others for url in urls()}
    assert {COMMONS["url"], COMMONS["small"]} <= kept


async def test_commons_is_not_asked_where_fanart_has_one(ask):
    await artist_thumbs.fill_in({"A": None}, {"A": A})
    commons.photo.assert_not_awaited()


async def test_a_commons_that_is_away_is_no_answer_to_keep(ask):
    ask.return_value = None
    commons.photo.side_effect = httpx.ConnectError("away")
    assert await artist_thumbs.fill_in({"A": None}, {"A": A}) == {"A": None}
    commons.photo.side_effect = None
    commons.photo.return_value = COMMONS
    assert (await artist_thumbs.fill_in({"A": None}, {"A": A}))["A"]["image"] == COMMONS["small"]


# ── for the library ───────────────────────────────────────────────────────


@pytest.fixture
def library(monkeypatch):
    monkeypatch.setenv("BEACON_OWN_LIBRARY", "1")
    monkeypatch.setenv("BEACON_LIBRARY_URL", "http://127.0.0.1:7072")
    monkeypatch.setenv("BEACON_LIBRARY_TOKEN", "secret")


def picture(client, token="secret", **params):
    return client.get("/library-artist-picture", params=params, headers={"X-Library-Token": token})


def musicbrainz(monkeypatch, answer):
    mock = AsyncMock(return_value=answer)
    monkeypatch.setattr(recommendations, "mb_get", mock)
    return mock


def test_the_library_gets_a_photo_by_id_without_musicbrainz(client, library, ask, monkeypatch):
    asked = musicbrainz(monkeypatch, None)
    assert picture(client, name="Alpha", mbid=A).json() == {
        "url": PHOTO,
        "credit": None,
        "unknown": False,
    }
    asked.assert_not_awaited()


def test_an_artist_without_an_id_is_found_by_its_exact_name(client, library, ask, monkeypatch):
    musicbrainz(
        monkeypatch, {"artists": [{"id": B, "name": "Kate Bush"}, {"id": A, "name": "bush"}]}
    )
    assert picture(client, name="Bush").json() == {"url": PHOTO, "credit": None, "unknown": False}
    ask.assert_awaited_once_with(A)


def test_another_artists_photo_is_worse_than_none(client, library, ask, monkeypatch):
    musicbrainz(monkeypatch, {"artists": [{"id": B, "name": "Kate Bush"}]})
    assert picture(client, name="Bush").json() == {"url": None, "credit": None, "unknown": True}
    ask.assert_not_awaited()


def test_a_known_artist_without_a_photo_is_not_unknown(client, library, ask):
    ask.return_value = None
    assert picture(client, name="Alpha", mbid=A).json()["unknown"] is False


def test_a_busy_musicbrainz_is_asked_once_for_the_library(client, library, ask, monkeypatch):
    # The library waits minutes before the next one (similar/fanart.go).
    busy = httpx.Response(503, request=httpx.Request("GET", "https://musicbrainz.org"))
    get = AsyncMock(return_value=busy)
    monkeypatch.setattr(recommendations._client, "get", get)
    assert picture(client, name="Bush").status_code == 503
    assert get.await_count == 1


def test_nobody_answering_is_not_no_photo(client, library, ask, monkeypatch):
    musicbrainz(monkeypatch, None)
    assert picture(client, name="Bush").status_code == 503
    ask.side_effect = httpx.ConnectError("away")
    assert picture(client, name="Bush", mbid=A).status_code == 503


def test_only_the_library_may_ask(client, library, ask):
    assert picture(client, token="wrong", name="Alpha", mbid=A).status_code == 401
    ask.assert_not_awaited()


def test_the_library_finds_an_id_by_name(client, library, monkeypatch):
    def ask(token="secret"):
        headers = {"X-Library-Token": token}
        return client.get("/library-artist-id", params={"name": "Alpha"}, headers=headers)

    known = AsyncMock(return_value="mb-alpha")
    monkeypatch.setattr(recommendations, "mbid_of_exactly", known)
    assert ask("wrong").status_code == 401
    known.assert_not_awaited()
    assert ask().json() == {"mbid": "mb-alpha"}
    known.return_value = None
    assert ask().json() == {"mbid": ""}
    known.side_effect = recommendations.MusicBrainzUnavailable("Alpha")
    assert ask().status_code == 503


def test_the_library_finds_what_tells_namesakes_apart(client, library, monkeypatch):
    def ask(token="secret", mbid=A):
        headers = {"X-Library-Token": token}
        return client.get("/library-artist-note", params={"mbid": mbid}, headers=headers)

    get = AsyncMock(return_value={"name": "Fergie", "disambiguation": "American singer"})
    monkeypatch.setattr(recommendations, "mb_get", get)
    assert ask("wrong").status_code == 401
    assert ask(mbid="../release").json() == {"note": ""}
    get.assert_not_awaited()
    assert ask().json() == {"note": "American singer"}
    assert get.await_args.args[0] == f"artist/{A}"
    get.return_value = {"name": "Alpha"}
    assert ask().json() == {"note": ""}
    get.return_value = None  # busy
    assert ask().status_code == 503
    get.side_effect = recommendations.MbNotFound()
    assert ask().json() == {"note": ""}
