"""Tests for core/commons.py - artist photos from Wikimedia Commons."""

from unittest.mock import AsyncMock

import httpx
import pytest

from core import commons

THUMB = "https://thumb.wikimedia.org/c/thumb/a/960px-A.jpg"


def info(**more):
    return {
        "mime": "image/jpeg",
        "thumburl": f"{THUMB}?utm_source=commons",
        "descriptionurl": "https://commons.wikimedia.org/wiki/File:A.jpg",
        "extmetadata": {
            "Artist": {"value": '<a href="//x">Viktor\n Schanz</a>, <b>A &amp; B</b>'},
            "LicenseShortName": {"value": "CC BY-SA 4.0"},
            "LicenseUrl": {"value": "https://creativecommons.org/licenses/by-sa/4.0"},
        },
        **more,
    }


def claim(name, rank="normal"):
    return {"rank": rank, "mainsnak": {"datavalue": {"value": name}}}


@pytest.fixture
def wikimedia(monkeypatch):
    """One artist with photos; `state` is what each step answers."""
    state = {"items": [{"title": "Q1"}], "claims": [claim("A.jpg")], "info": info()}

    async def get(url, params):
        request = httpx.Request("GET", url)
        if params.get("list") == "search":
            data = {"query": {"search": state["items"]}}
        elif params["action"] == "wbgetclaims":
            data = {"claims": {"P18": state["claims"]} if state["claims"] else {}}
        else:
            state["file"] = params["titles"]
            data = {"query": {"pages": {"1": {"imageinfo": [state["info"]]}}}}
        return httpx.Response(200, json=state.get("refusal") or data, request=request)

    monkeypatch.setattr(commons._client, "get", AsyncMock(side_effect=get))
    return state


async def test_a_photo_comes_with_its_credit(wikimedia):
    assert await commons.photo("id") == {
        "url": THUMB,
        "small": "https://thumb.wikimedia.org/c/thumb/a/330px-A.jpg",
        "credit": {
            "author": "Viktor Schanz, A & B",
            "license": "CC BY-SA 4.0",
            "licenseUrl": "https://creativecommons.org/licenses/by-sa/4.0",
            "page": "https://commons.wikimedia.org/wiki/File:A.jpg",
        },
    }


async def test_the_preferred_photo_of_several(wikimedia):
    wikimedia["claims"] = [claim("Old.jpg"), claim("New.jpg", "preferred")]
    await commons.photo("id")
    assert wikimedia["file"] == "File:New.jpg"


async def test_no_artist_no_photo_and_no_logo(wikimedia):
    wikimedia["info"] = info(mime="image/svg+xml")
    assert await commons.photo("id") is None
    wikimedia["claims"] = []
    assert await commons.photo("id") is None
    wikimedia["items"] = []
    assert await commons.photo("id") is None


async def test_a_licence_link_is_a_web_address(wikimedia):
    wikimedia["info"]["extmetadata"]["LicenseUrl"] = {"value": "javascript:alert(1)"}
    assert (await commons.photo("id"))["credit"]["licenseUrl"] == ""


async def test_a_refusal_is_not_no_photo(wikimedia):
    wikimedia["refusal"] = {"error": {"code": "ratelimited"}}
    with pytest.raises(ValueError):
        await commons.photo("id")
