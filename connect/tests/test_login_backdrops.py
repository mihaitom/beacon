"""Tests for core/login_backdrops.py - the pictures behind the login page."""

import json
import os
from unittest.mock import AsyncMock

import pytest

from core import account_settings, deezer, fanart, listenbrainz, login_backdrops

IMAGE = "https://assets.fanart.tv/{}.jpg"


@pytest.fixture(autouse=True)
def _own_files(tmp_path, monkeypatch):
    monkeypatch.setattr(fanart, "_CACHE_PATH", str(tmp_path / "fanart_cache.json"))
    monkeypatch.setattr(fanart, "_IMAGE_DIR", str(tmp_path / "fanart_images"))
    monkeypatch.setattr(login_backdrops, "_PATH", str(tmp_path / "login_backdrops.json"))
    monkeypatch.setattr(login_backdrops, "_chart", None)
    monkeypatch.setattr(login_backdrops, "_task", None)
    monkeypatch.setattr(login_backdrops, "_retry_at", 0.0)
    fanart._cache.clear()
    yield
    fanart._cache.clear()


@pytest.fixture
def charts(monkeypatch):
    """Deezer's charts and Fanart.tv, with pictures for every artist but
    Nobody, and no logo for Logoless."""

    async def chart(genre, limit):
        return [{"artist": a} for a in ("Nobody", "Logoless", f"Star {genre}", "Everywhere")]

    async def look_up(name):
        if name == "Nobody":
            return None
        logo = [] if name == "Logoless" else [IMAGE.format(f"logo of {name}")]
        return {"background": [IMAGE.format(name), IMAGE.format("second")], "logo": logo}

    async def image(url, width=None):
        fanart.store_image(url, b"picture")
        return b"picture"

    mock = AsyncMock(side_effect=chart)
    monkeypatch.setattr(deezer, "get_chart", mock)
    monkeypatch.setattr(fanart, "look_up", look_up)
    monkeypatch.setattr(fanart, "image", image)
    return mock


def _urls(answer):
    return [image["url"] for image in answer["images"]]


def _own_artists(count, logos=0):
    cache = {}
    for i in range(count):
        urls = [IMAGE.format(f"own{i}-{n}") for n in range(3)]
        for url in urls:
            fanart.store_image(url, b"picture")
        cache[f"mbid{i}"] = {"fetched": 9e9, "used": 9e9, "art": {"background": urls}}
        if i < logos:
            cache[f"mbid{i}"]["art"]["logo"] = [IMAGE.format(f"logo{i}")]
    with open(fanart._CACHE_PATH, "w") as f:
        json.dump(cache, f)


CHART = {IMAGE.format(n) for n in ("Star 132", "Star 152", "Star 85", "Everywhere")}


async def test_shows_its_own_artists_once_each_and_asks_nobody(charts):
    _own_artists(6)
    answer = await login_backdrops.backdrops()
    artists = [url.rsplit("/", 1)[1].split("-")[0] for url in _urls(answer)]
    assert sorted(artists) == [f"own{i}" for i in range(6)]
    assert answer["more"] is False
    charts.assert_not_called()


async def test_a_new_installation_gets_the_charts(charts):
    assert await login_backdrops.backdrops() == {"images": [], "more": True}
    await login_backdrops._task
    answer = await login_backdrops.backdrops()
    assert set(_urls(answer)) == CHART
    assert {"url": IMAGE.format("Star 85"), "logo": IMAGE.format("logo of Star 85")} in answer[
        "images"
    ]
    assert answer["more"] is False


async def test_the_few_it_has_come_along(charts):
    _own_artists(2)
    await login_backdrops.backdrops()
    await login_backdrops._task
    images = _urls(await login_backdrops.backdrops())
    assert set(images) > CHART
    assert len(images) == len(CHART) + 2


async def test_the_charts_do_not_become_artists_of_this_installation(charts):
    await login_backdrops.backdrops()
    await login_backdrops._task
    assert fanart.stored_images() == []


async def test_their_pictures_outlive_a_restart_and_the_clean_up(charts, monkeypatch):
    await login_backdrops.backdrops()
    await login_backdrops._task
    monkeypatch.setattr(login_backdrops, "_chart", None)
    fanart._save_cache({})
    assert set(_urls(await login_backdrops.backdrops())) == CHART
    assert len(os.listdir(fanart._IMAGE_DIR)) == 2 * len(CHART)
    assert charts.await_count == len(login_backdrops._CHART_GENRES)


async def test_they_go_once_there_are_enough_of_its_own(charts):
    await login_backdrops.backdrops()
    await login_backdrops._task
    _own_artists(6)
    await login_backdrops.backdrops()
    fanart._save_cache(fanart._load_cache())
    assert len(os.listdir(fanart._IMAGE_DIR)) == 6 * 3


async def test_nobody_is_asked_where_fanart_is_switched_off(charts):
    account_settings.save("subsonic", "https://music.example", "a", {"fanartEnabled": True})
    account_settings.save("subsonic", "https://music.example", "b", {"fanartEnabled": False})
    assert await login_backdrops.backdrops() == {"images": [], "more": False}
    charts.assert_not_called()


async def test_a_failure_is_not_repeated_with_every_visit(charts, monkeypatch):
    charts.side_effect = deezer.DeezerError("down")
    down = AsyncMock(side_effect=listenbrainz.ListenbrainzError("down"))
    monkeypatch.setattr(listenbrainz, "get_sitewide_top_artists", down)
    await login_backdrops.backdrops()
    await login_backdrops._task
    assert await login_backdrops.backdrops() == {"images": [], "more": False}
    assert charts.await_count == 1


async def test_without_deezer_the_most_listened_artists_fill_in(charts, monkeypatch):
    charts.side_effect = deezer.DeezerError("closed")
    top = AsyncMock(return_value=["Nobody", "Radiohead", "Daft Punk"])
    monkeypatch.setattr(listenbrainz, "get_sitewide_top_artists", top)
    await login_backdrops.backdrops()
    await login_backdrops._task
    answer = await login_backdrops.backdrops()
    assert set(_urls(answer)) == {IMAGE.format("Radiohead"), IMAGE.format("Daft Punk")}


async def test_a_damaged_file_is_no_obstacle(charts):
    with open(login_backdrops._PATH, "w") as f:
        f.write("{broken")
    assert (await login_backdrops.backdrops())["more"] is True
    await login_backdrops._task


async def test_artists_with_a_logo_come_first(charts):
    _own_artists(20, logos=14)
    images = (await login_backdrops.backdrops())["images"]
    assert len(images) == 12
    assert all(image["logo"] for image in images)


async def test_a_logo_is_not_fetched_where_fanart_is_switched_off(charts):
    account_settings.save("subsonic", "https://music.example", "a", {"fanartEnabled": False})
    _own_artists(6, logos=2)
    fanart.store_image(IMAGE.format("logo1"), b"picture")
    images = (await login_backdrops.backdrops())["images"]
    assert [i["logo"] for i in images if i["logo"]] == [IMAGE.format("logo1")]


def test_needs_no_login(client, charts):
    _own_artists(6)
    assert len(client.get("/fanart/login-backdrops").json()["images"]) == 6
