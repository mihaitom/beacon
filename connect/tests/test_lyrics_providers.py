"""Tests for the individual lyrics providers' own request/parsing logic
(lyrics/lrclib.py, lyrics/lrcred.py, lyrics/netease.py, lyrics/simpmusic.py) — as opposed to
test_lyrics.py, which only exercises the lookup's dispatch (lyrics/lookup.py, routes/lyrics.py) against
mocked fetchers. See test_lyrics_live.py for the (opt-in, real-network)
end-to-end equivalent of these same providers."""

from unittest.mock import AsyncMock, patch

import httpx
import pytest

from lyrics import lrclib, lrcred, netease, simpmusic

# ── shared test doubles ──────────────────────────────────────────────────────


def _response(url: str, json_body, status: int = 200) -> httpx.Response:
    return httpx.Response(status, json=json_body, request=httpx.Request("GET", url))


class _FakeAsyncClient:
    """Stand-in for `async with httpx.AsyncClient(...) as client:` — netease.py
    and simpmusic.py build a fresh client per request rather than sharing a
    module-level one (unlike lrclib.py's `_client`), so patching `.get` on an
    instance doesn't reach them; the class itself has to be replaced."""

    def __init__(self, get_result):
        self._get_result = get_result

    def __call__(self, *args, **kwargs):
        return self

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc_info):
        return False

    async def get(self, *args, **kwargs):
        if isinstance(self._get_result, BaseException):
            raise self._get_result
        return self._get_result


def _patch_async_client(module, get_result):
    return patch.object(module.httpx, "AsyncClient", _FakeAsyncClient(get_result))


# ── lrclib.py ─────────────────────────────────────────────────────────────


async def test_lrclib_get_lyrics_prefers_synced_over_plain():
    body = {"syncedLyrics": "[00:01.00] la la", "plainLyrics": "la la"}
    with patch.object(lrclib, "_client") as client:
        client.get = AsyncMock(return_value=_response(lrclib.FETCH_URL, body))
        result = await lrclib.get_lyrics_by_song_id("123")
    assert result == "[00:01.00] la la"


async def test_lrclib_get_lyrics_falls_back_to_plain_when_unsynced():
    body = {"syncedLyrics": None, "plainLyrics": "la la"}
    with patch.object(lrclib, "_client") as client:
        client.get = AsyncMock(return_value=_response(lrclib.FETCH_URL, body))
        result = await lrclib.get_lyrics_by_song_id("123")
    assert result == "la la"


async def test_lrclib_get_lyrics_returns_none_when_neither_field_present():
    with patch.object(lrclib, "_client") as client:
        client.get = AsyncMock(return_value=_response(lrclib.FETCH_URL, {}))
        result = await lrclib.get_lyrics_by_song_id("123")
    assert result is None


async def test_lrclib_get_lyrics_raises_and_logs_on_request_failure(caplog):
    # Not None: that reads as "no lyrics" and is remembered as such.
    with patch.object(lrclib, "_client") as client:
        client.get = AsyncMock(side_effect=httpx.ConnectError("refused"))
        with pytest.raises(httpx.ConnectError):
            await lrclib.get_lyrics_by_song_id("123")
    assert "lrclib" in caplog.text


async def test_lrclib_get_lyrics_raises_on_http_error_status():
    with patch.object(lrclib, "_client") as client:
        client.get = AsyncMock(return_value=_response(lrclib.FETCH_URL, {}, status=503))
        with pytest.raises(httpx.HTTPStatusError):
            await lrclib.get_lyrics_by_song_id("123")


async def test_lrclib_get_lyrics_returns_none_for_an_id_lrclib_does_not_have():
    with patch.object(lrclib, "_client") as client:
        client.get = AsyncMock(return_value=_response(lrclib.FETCH_URL, {}, status=404))
        result = await lrclib.get_lyrics_by_song_id("123")
    assert result is None


async def test_lrclib_get_search_results_returns_none_without_name_or_artist():
    with patch.object(lrclib, "_client") as client:
        result = await lrclib.get_search_results({})
    assert result is None
    client.get.assert_not_called()


async def test_lrclib_get_search_results_maps_and_ranks_songs():
    songs = [
        {
            "artistName": "The Artist",
            "id": 42,
            "name": "Exact Song",
            "syncedLyrics": "[00:01.00] x",
            "duration": 180,
        }
    ]
    with patch.object(lrclib, "_client") as client:
        client.get = AsyncMock(return_value=_response(lrclib.SEARCH_URL, songs))
        result = await lrclib.get_search_results({"name": "Exact Song", "artist": "The Artist"})

    assert result[0] == {
        "artist": "The Artist",
        "id": "42",
        "isSync": True,
        "name": "Exact Song",
        "source": "lrclib.net",
        "duration": 180,
        "score": 0.0,
        "_lyrics": "[00:01.00] x",
    }


async def test_lrclib_get_search_results_carries_the_plain_sheet_when_unsynced():
    songs = [
        {
            "artistName": "The Artist",
            "id": 42,
            "name": "Song",
            "syncedLyrics": None,
            "plainLyrics": "la la",
            "duration": 180,
        }
    ]
    with patch.object(lrclib, "_client") as client:
        client.get = AsyncMock(return_value=_response(lrclib.SEARCH_URL, songs))
        result = await lrclib.get_search_results({"name": "Song"})

    # What the route seeds is the sheet a by-id fetch would return — synced
    # preferred, plain as the fallback.
    assert result[0]["_lyrics"] == "la la"
    assert result[0]["isSync"] is False


async def test_lrclib_get_search_results_carries_no_sheet_when_there_is_none():
    songs = [{"artistName": "A", "id": 1, "name": "Song", "duration": 180}]
    with patch.object(lrclib, "_client") as client:
        client.get = AsyncMock(return_value=_response(lrclib.SEARCH_URL, songs))
        result = await lrclib.get_search_results({"name": "Song"})

    assert result[0]["_lyrics"] is None


async def test_lrclib_get_search_results_returns_none_when_response_is_not_a_list():
    with patch.object(lrclib, "_client") as client:
        client.get = AsyncMock(return_value=_response(lrclib.SEARCH_URL, {"error": "nope"}))
        result = await lrclib.get_search_results({"name": "x"})
    assert result is None


async def test_lrclib_get_search_results_raises_and_logs_on_request_failure(caplog):
    # lrclib answered a search with 503 (2026-10-11); returned as None, that
    # was kept as "lrclib has nothing for this song" and its match went
    # missing from the picker.
    with patch.object(lrclib, "_client") as client:
        client.get = AsyncMock(
            return_value=_response(lrclib.SEARCH_URL, {"error": "busy"}, status=503)
        )
        with pytest.raises(httpx.HTTPStatusError):
            await lrclib.get_search_results({"name": "x"})
    assert "lrclib" in caplog.text


# ── netease.py ────────────────────────────────────────────────────────────


async def test_netease_get_lyrics_extracts_lrc_lyric():
    body = {"lrc": {"lyric": "[00:01.00] la la"}}
    with _patch_async_client(netease, _response(netease.LYRICS_URL, body)):
        result = await netease.get_lyrics_by_song_id("123")
    assert result == "[00:01.00] la la"


async def test_netease_get_lyrics_returns_none_when_lrc_is_explicitly_null():
    # NetEase returns "lrc": null (not an absent key) for songs with no
    # lyrics — `.get("lrc") or {}` guards against that reaching
    # `.get("lyric")` on a bare None and raising AttributeError.
    body = {"lrc": None}
    with _patch_async_client(netease, _response(netease.LYRICS_URL, body)):
        result = await netease.get_lyrics_by_song_id("123")
    assert result is None


async def test_netease_get_lyrics_returns_none_when_lrc_key_missing_entirely():
    with _patch_async_client(netease, _response(netease.LYRICS_URL, {})):
        result = await netease.get_lyrics_by_song_id("123")
    assert result is None


async def test_netease_get_lyrics_raises_and_logs_on_request_failure(caplog):
    # Not None: /search drops a candidate whose sheet came back empty, and a
    # failed request must not be mistaken for that.
    with (
        _patch_async_client(netease, httpx.ConnectError("refused")),
        pytest.raises(httpx.ConnectError),
    ):
        await netease.get_lyrics_by_song_id("123")
    assert "netease" in caplog.text


async def test_netease_get_search_results_returns_none_without_name_or_artist():
    with _patch_async_client(netease, _response(netease.SEARCH_URL, {})) as _:
        result = await netease.get_search_results({})
    assert result is None


async def test_netease_get_search_results_maps_songs_and_converts_duration_to_seconds():
    body = {
        "result": {
            "songs": [
                {
                    "artists": [{"name": "A"}, {"name": "B"}],
                    "id": 7,
                    "name": "Song",
                    "duration": 4500,
                }
            ]
        }
    }
    with _patch_async_client(netease, _response(netease.SEARCH_URL, body)):
        result = await netease.get_search_results({"name": "Song"})

    assert result[0]["artist"] == "A, B"
    assert result[0]["id"] == "7"
    assert result[0]["source"] == "NetEase"
    assert result[0]["duration"] == 4.5


async def test_netease_get_search_results_handles_missing_duration():
    body = {"result": {"songs": [{"artists": [], "id": 1, "name": "Song"}]}}
    with _patch_async_client(netease, _response(netease.SEARCH_URL, body)):
        result = await netease.get_search_results({"name": "Song"})
    assert result[0]["duration"] is None


async def test_netease_get_search_results_returns_none_when_no_songs_found():
    body = {"result": {}}
    with _patch_async_client(netease, _response(netease.SEARCH_URL, body)):
        result = await netease.get_search_results({"name": "Song"})
    assert result is None


async def test_netease_get_search_results_raises_and_logs_on_request_failure(caplog):
    with (
        _patch_async_client(netease, httpx.ConnectError("refused")),
        pytest.raises(httpx.ConnectError),
    ):
        await netease.get_search_results({"name": "Song"})
    assert "netease" in caplog.text


# ── simpmusic.py ──────────────────────────────────────────────────────────


async def test_simpmusic_get_lyrics_prefers_synced_over_plain():
    body = {"data": [{"syncedLyrics": "[00:01.00] la la", "plainLyric": "la la"}]}
    with _patch_async_client(simpmusic, _response(simpmusic.API_URL, body)):
        result = await simpmusic.get_lyrics_by_song_id("abc")
    assert result == "[00:01.00] la la"


async def test_simpmusic_get_lyrics_falls_back_to_plain_lyric():
    body = {"data": [{"syncedLyrics": None, "plainLyric": "la la"}]}
    with _patch_async_client(simpmusic, _response(simpmusic.API_URL, body)):
        result = await simpmusic.get_lyrics_by_song_id("abc")
    assert result == "la la"


async def test_simpmusic_get_lyrics_returns_none_when_data_is_empty():
    with _patch_async_client(simpmusic, _response(simpmusic.API_URL, {"data": []})):
        result = await simpmusic.get_lyrics_by_song_id("abc")
    assert result is None


async def test_simpmusic_get_lyrics_returns_none_when_data_key_missing():
    with _patch_async_client(simpmusic, _response(simpmusic.API_URL, {})):
        result = await simpmusic.get_lyrics_by_song_id("abc")
    assert result is None


async def test_simpmusic_get_lyrics_returns_none_and_logs_on_request_failure(caplog):
    with _patch_async_client(simpmusic, httpx.ConnectError("refused")):
        result = await simpmusic.get_lyrics_by_song_id("abc")
    assert result is None
    assert "simpmusic" in caplog.text


async def test_simpmusic_get_search_results_returns_none_without_name():
    result = await simpmusic.get_search_results({})
    assert result is None


async def test_simpmusic_get_search_results_maps_songs():
    # The real search response (verified 2026-09-21) carries only these
    # fields — no lyrics, and so no synced/plain signal at all.
    body = {
        "data": [
            {
                "artistName": "The Artist",
                "videoId": "vid1",
                "songTitle": "Song",
                "durationSeconds": 210,
            }
        ]
    }
    with _patch_async_client(simpmusic, _response(f"{simpmusic.API_URL}/search", body)):
        result = await simpmusic.get_search_results({"name": "Song"})

    assert result[0] == {
        "artist": "The Artist",
        "id": "vid1",
        # Unknown, not "untimed" — the by-id fetch is what settles it.
        "isSync": None,
        "name": "Song",
        "source": "SimpMusic",
        "duration": 210,
        "score": 0.0,
    }


async def test_simpmusic_get_search_results_returns_none_when_no_songs():
    with _patch_async_client(simpmusic, _response(f"{simpmusic.API_URL}/search", {"data": None})):
        result = await simpmusic.get_search_results({"name": "Song"})
    assert result is None


async def test_simpmusic_get_search_results_returns_none_and_logs_on_request_failure(caplog):
    with _patch_async_client(simpmusic, httpx.ConnectError("refused")):
        result = await simpmusic.get_search_results({"name": "Song"})
    assert result is None
    assert "simpmusic" in caplog.text


# ── lrcred.py ─────────────────────────────────────────────────────────────


def _lrcred_client(routes: dict[str, httpx.Response | Exception]) -> httpx.AsyncClient:
    """A real client over a fake transport, answering by path - the ISRC
    lookup and the search are different requests in one call, so a single
    canned answer does not cover it. Unlisted paths are lrc.red's 404."""
    requested: list[httpx.Request] = []

    def handle(request: httpx.Request) -> httpx.Response:
        requested.append(request)
        answer = routes.get(request.url.path, httpx.Response(404, text="Not found"))
        if isinstance(answer, Exception):
            raise answer
        return answer

    client = httpx.AsyncClient(transport=httpx.MockTransport(handle))
    client.requested = requested
    return client


_WEIRD_FISHES = (
    "[ti:Weird Fishes / Arpeggi]\n[ar:Radiohead]\n[al:In Rainbows]\n[length:05:18]\n\n"
    "[00:58.00]<00:58.00>In <00:58.34>the <00:58.55>deepest <00:59.32>ocean <01:00.54>\n"
)


def _hit(isrc: str, title: str, artist: str = "Radiohead", duration: float = 318.2) -> dict:
    return {"isrc": isrc, "title": title, "artist": artist, "duration": duration}


async def test_lrcred_get_lyrics_drops_the_per_word_timing():
    # Nothing in Beacon highlights single words, and both parsers would
    # show "<00:58.34>the" as text.
    client = _lrcred_client({"/s/GBSTK0700004.lrc": httpx.Response(200, text=_WEIRD_FISHES)})
    with patch.object(lrcred, "_client", client):
        sheet = await lrcred.get_lyrics_by_song_id("GBSTK0700004")
    assert "[00:58.00]In the deepest ocean" in sheet.splitlines()
    assert "<" not in sheet


async def test_lrcred_get_lyrics_returns_none_for_an_unknown_isrc():
    with patch.object(lrcred, "_client", _lrcred_client({})):
        assert await lrcred.get_lyrics_by_song_id("XX0000000000") is None


async def test_lrcred_get_lyrics_raises_when_lrcred_cannot_be_asked():
    # Not None: that would read as "no lyrics" and be remembered as such.
    client = _lrcred_client({"/s/A.lrc": httpx.Response(503, text="down")})
    with patch.object(lrcred, "_client", client), pytest.raises(httpx.HTTPStatusError):
        await lrcred.get_lyrics_by_song_id("A")


async def test_lrcred_get_search_results_returns_none_with_nothing_to_ask():
    client = _lrcred_client({})
    with patch.object(lrcred, "_client", client):
        assert await lrcred.get_search_results({}) is None
    assert client.requested == []


async def test_lrcred_get_search_results_puts_the_isrc_match_first():
    # The ISRC names the very recording, so it leads however differently the
    # tags title it (see order_search_results for the ranking itself).
    client = _lrcred_client(
        {
            "/s/GBSTK0700004.lrc": httpx.Response(200, text=_WEIRD_FISHES),
            "/search.json": httpx.Response(
                200,
                json={
                    "hits": [
                        _hit("COVER", "Weird Fishes (Remastered)", artist="Radiohead"),
                        _hit("GBSTK0700004", "Weird Fishes / Arpeggi"),
                    ]
                },
            ),
        }
    )
    params = {"name": "Weird Fishes (Remastered)", "artist": "Radiohead", "duration": 318.0}
    with patch.object(lrcred, "_client", client):
        results = await lrcred.get_search_results({**params, "isrc": ["GBSTK0700004"]})

    exact = results[0]
    assert exact["id"] == "GBSTK0700004"
    assert exact["name"] == "Weird Fishes / Arpeggi"
    assert exact["artist"] == "Radiohead"
    assert exact["duration"] == 318.0
    assert exact["isSync"] is True
    assert exact["_lyrics"].startswith("[ti:Weird Fishes / Arpeggi]")
    # What /auto's ranking across all providers goes by.
    assert exact["_exact"] is True
    # Listed once, though the search found it too.
    assert [r["id"] for r in results] == ["GBSTK0700004", "COVER"]


async def test_lrcred_get_search_results_searches_when_the_isrc_is_unknown():
    client = _lrcred_client(
        {"/search.json": httpx.Response(200, json={"hits": [_hit("A", "Song", "Artist")]})}
    )
    with patch.object(lrcred, "_client", client):
        results = await lrcred.get_search_results(
            {"name": "Song", "artist": "Artist", "isrc": ["UNKNOWN00000"]}
        )

    assert [r["id"] for r in results] == ["A"]
    # Unknown until fetched - the search carries no sheet.
    assert results[0]["isSync"] is None
    assert "_lyrics" not in results[0]
    search = next(r for r in client.requested if r.url.path == "/search.json")
    assert search.url.params["q"] == "Artist Song"


async def test_lrcred_get_search_results_keeps_only_the_closest_hits():
    # The picker fetches every listed candidate's sheet, so the list is
    # bounded - by closeness, not by the order lrc.red answered in.
    hits = [_hit(f"C{i}", f"Song (Karaoke {i})", "Someone Else") for i in range(30)]
    hits.append(_hit("REAL", "Song", "Artist"))
    client = _lrcred_client({"/search.json": httpx.Response(200, json={"hits": hits})})
    with patch.object(lrcred, "_client", client):
        results = await lrcred.get_search_results({"name": "Song", "artist": "Artist"})

    assert len(results) == lrcred.MAX_SEARCH_RESULTS
    assert results[0]["id"] == "REAL"


async def test_lrcred_get_search_results_returns_none_without_hits():
    client = _lrcred_client({"/search.json": httpx.Response(200, json={"hits": []})})
    with patch.object(lrcred, "_client", client):
        assert await lrcred.get_search_results({"name": "Instrumental"}) is None


async def test_lrcred_get_search_results_raises_when_the_search_fails():
    # The route counts that as "could not ask" (503, nothing remembered),
    # where returning None would be cached as "nothing found".
    client = _lrcred_client({"/search.json": httpx.ConnectError("refused")})
    with patch.object(lrcred, "_client", client), pytest.raises(httpx.ConnectError):
        await lrcred.get_search_results({"name": "Song"})
