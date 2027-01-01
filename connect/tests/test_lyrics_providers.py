"""Tests for the individual lyrics providers' own request/parsing logic
(lyrics/lrclib.py, lyrics/lrcred.py, lyrics/netease.py, lyrics/simpmusic.py) — as opposed to
test_lyrics.py, which only exercises the lookup's dispatch (lyrics/lookup.py, routes/lyrics.py) against
mocked fetchers. See test_lyrics_live.py for the (opt-in, real-network)
end-to-end equivalent of these same providers."""

from unittest.mock import AsyncMock, patch

import httpx
import pytest

from lyrics import lastwave, lrclib, lrcred, netease, simpmusic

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


_LYRICSFILE = """\
version: '1.0'
lines:
- text: No, can''t stop
  start_ms: 19980
  end_ms: 22048
  words:
  - text: No,
    start_ms: 19980
  - text: 'can''t '
    start_ms: 20260
  - text: stop
    start_ms: 20420
- text: No
  start_ms: 24930
""".replace("No, can''t stop", "No, can't stop")


async def _lrclib_sheet(**song) -> str | None:
    body = {"syncedLyrics": "[00:19.98] No, can't stop\n[00:24.93] No", **song}
    response = _response(f"{lrclib.FETCH_URL}/1", body)
    with patch.object(lrclib._client, "get", AsyncMock(return_value=response)):
        return await lrclib.get_lyrics_by_song_id("1")


async def test_lrclib_times_the_words_where_it_can():
    sheet = await _lrclib_sheet(hasWordSync=True, lyricsfile=_LYRICSFILE)
    assert sheet.splitlines() == [
        "[00:19.980]<00:19.980>No, <00:20.260>can't <00:20.420>stop <00:22.048>",
        "[00:24.930]<00:24.930>No <00:24.930>",
    ]


@pytest.mark.parametrize(
    "lyricsfile",
    [
        "lines: [",
        "lines: 5",
        "other: 1",
        "- a",
        "lines:\n- text: a",
        "lines:\n- 5",
        "lines:\n- {text: a, start_ms: x}",
        "lines: []",
        "#" * 400_000,
        "words: &w [{start_ms: 1, text: a}]\nlines:\n- {start_ms: 1, text: a, words: *w}",
        "lines: " + "[" * 250_000,
        None,
    ],
)
async def test_lrclib_keeps_to_the_lines_where_the_words_are_not_readable(lyricsfile):
    sheet = await _lrclib_sheet(hasWordSync=True, lyricsfile=lyricsfile)
    assert sheet == "[00:19.98] No, can't stop\n[00:24.93] No"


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


async def test_netease_refusing_in_the_body_is_not_an_answer():
    refused = {"code": 405, "msg": "\u64cd\u4f5c\u9891\u7e41"}
    with _patch_async_client(netease, _response(netease.LYRICS_URL, refused)):
        with pytest.raises(httpx.HTTPError):
            await netease.get_lyrics_by_song_id("123")
        with pytest.raises(httpx.HTTPError):
            await netease.get_search_results({"name": "Song"})
    with _patch_async_client(netease, _response(netease.LYRICS_URL, {"code": 200})):
        assert await netease.get_lyrics_by_song_id("123") is None


async def test_netease_times_the_words_where_it_can():
    lrc = (
        "[00:00.00] 作词 : Somebody\n[00:31.00]I hear the drums\n[00:33.00]\n"
        "[00:50.00]Twelve (oh)\n[00:52.00]\n[00:52.50]now"
    )
    yrc = (
        '{"t":0,"c":[{"tx":"作词: "}]}\n'
        "[31280,3270](31280,240,0)I (31520,210,0)hear (31730,90,0)the (31820,750,0)drums\n"
        "[50000,2000](50000,900,0)Twelve (51000,500,0)(oh)\n"
        "[52500,500](52500,500,0)now"
    )
    body = {"lrc": {"lyric": lrc}, "yrc": {"lyric": yrc}}
    with _patch_async_client(netease, _response(netease.LYRICS_URL, body)):
        sheet = await netease.get_lyrics_by_song_id("123")
    assert sheet.splitlines() == [
        "[00:00.00] 作词 : Somebody",
        "[00:31.280]<00:31.280>I <00:31.520>hear <00:31.730>the <00:31.820>drums <00:34.550>",
        # The pause begins with the end of the line, and the second one is
        # none: the next line follows at once.
        "[00:34.550]",
        "[00:50.000]<00:50.000>Twelve <00:51.000>(oh) <00:52.000>",
        "[00:52.500]<00:52.500>now <00:53.000>",
    ]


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


async def test_lrcred_get_lyrics_keeps_the_per_word_timing():
    client = _lrcred_client({"/s/GBSTK0700004.lrc": httpx.Response(200, text=_WEIRD_FISHES)})
    with patch.object(lrcred, "_client", client):
        sheet = await lrcred.get_lyrics_by_song_id("GBSTK0700004")
    assert sheet == _WEIRD_FISHES.strip()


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


# ── lastwave.py ───────────────────────────────────────────────────────────

_LISTED = {
    "id": 7,
    "trackName": "Song",
    "artistName": "Artist",
    "albumName": None,
    "duration": 200.0,
    "syncedLyrics": "[00:01.00]Look, if\n[00:03.00]you",
}
_WORDS = {
    "id": 7,
    "syncType": "word",
    "lines": [
        {
            "start": 1000,
            "end": 2000,
            "text": "Look, if",
            # Some of its sheets have the words without what is between them.
            "words": [{"start": 1000, "text": "Look"}, {"start": 1500, "text": "if"}],
        },
        {"start": 3000, "end": 3500, "text": "you"},
    ],
}


def _lastwave(**answers: dict | int):
    """Answers by the first part of the path: api (by id), v1 (the rest)."""

    def respond(request: httpx.Request) -> httpx.Response:
        asked.append(request.url)
        answer = answers[request.url.path.split("/")[1]]
        if isinstance(answer, int):
            return httpx.Response(answer)
        return httpx.Response(200, json=answer)

    asked: list[httpx.URL] = []
    client = httpx.AsyncClient(transport=httpx.MockTransport(respond))
    return patch.object(lastwave, "_client", client), asked


async def test_lastwave_times_the_words_of_the_sheet_asked_for():
    client, asked = _lastwave(api=_LISTED, v1=_WORDS)
    with client:
        sheet = await lastwave.get_lyrics_by_song_id("7")
    assert sheet.splitlines() == [
        "[00:01.000]<00:01.000>Look, <00:01.500>if <00:02.000>",
        "[00:03.000]<00:03.000>you <00:03.500>",
    ]
    assert dict(asked[1].params) == {"title": "Song", "artist": "Artist", "duration": "200.0"}


@pytest.mark.parametrize("words", [404, {**_WORDS, "id": 8}, {**_WORDS, "syncType": "line"}])
async def test_lastwave_keeps_to_the_lines_without_words_for_that_very_sheet(words):
    client, _ = _lastwave(api=_LISTED, v1=words)
    with client:
        assert await lastwave.get_lyrics_by_song_id("7") == _LISTED["syncedLyrics"]


async def test_lastwave_tells_an_outage_from_there_being_nothing(caplog):
    client, _ = _lastwave(api=404)
    with client:
        assert await lastwave.get_lyrics_by_song_id("7") is None
    for answers in ({"api": 503}, {"api": _LISTED, "v1": 429}):
        client, _ = _lastwave(**answers)
        with client, pytest.raises(httpx.HTTPStatusError):
            await lastwave.get_lyrics_by_song_id("7")
    assert "lastwave" in caplog.text


async def test_lastwave_search_says_what_is_timed():
    hit = {"id": 7, "title": "Song", "artist": "Artist", "durationMs": 200000}
    results = [{**hit, "syncType": "word"}, {**hit, "id": 8, "syncType": "plain"}]
    client, asked = _lastwave(v1={"results": results})
    with client:
        found = await lastwave.get_search_results({"name": "Song", "artist": "Artist"})
    assert [(r["id"], r["isSync"], r["_times_words"]) for r in found] == [
        ("7", True, True),
        ("8", False, False),
    ]
    assert found[0]["duration"] == 200
    assert asked[0].params["q"] == "Artist Song"


async def test_lastwave_search_without_hits_or_anything_to_ask():
    client, asked = _lastwave(v1={"results": []})
    with client:
        assert await lastwave.get_search_results({}) is None
        assert asked == []
        assert await lastwave.get_search_results({"name": "Song"}) is None
