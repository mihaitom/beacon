"""Tests for core/listenbrainz.py and routes/listenbrainz.py — the stats,
LB Radio (genre and artist) and collaborative-filtering queries, the batched
metadata resolve, and the route's mapping of failures onto status codes."""

import asyncio
from unittest.mock import AsyncMock, patch

import httpx
import pytest

from core import listenbrainz
from core.recommendations import MusicBrainzUnavailable


@pytest.fixture(autouse=True)
def _disable_throttle():
    # Two calls in the recommendation path would otherwise sleep a real
    # 1.1s. Nothing here tests the limit itself.
    with patch.object(listenbrainz, "_MIN_INTERVAL", 0.0):
        yield


@pytest.fixture(autouse=True)
def _no_playlists_kept():
    listenbrainz._playlists_kept.clear()
    yield
    listenbrainz._playlists_kept.clear()


def _response(status: int, payload: object = None) -> httpx.Response:
    if payload is None:
        return httpx.Response(status, request=httpx.Request("GET", listenbrainz._BASE_URL))
    return httpx.Response(
        status, json=payload, request=httpx.Request("GET", listenbrainz._BASE_URL)
    )


def _patch_request(status: int, payload: object = None):
    return patch.object(
        listenbrainz._client, "request", AsyncMock(return_value=_response(status, payload))
    )


# ── parsing ──────────────────────────────────────────────────────────────────


def test_recordings_from_stats_reads_the_payload_array():
    data = {
        "payload": {
            "recordings": [
                {
                    "track_name": "Strangers",
                    "artist_name": "Portishead",
                    "recording_mbid": "abc",
                    "release_name": "Dummy",
                }
            ]
        }
    }
    assert listenbrainz._recordings_from_stats(data) == [
        {
            "title": "Strangers",
            "artist": "Portishead",
            "mbid": "abc",
            "album": "Dummy",
            "coverArtUrl": "",
            "duration": 0,
        }
    ]


def test_recordings_from_stats_tolerates_a_missing_or_odd_shape():
    assert listenbrainz._recordings_from_stats(None) == []
    assert listenbrainz._recordings_from_stats({}) == []
    assert listenbrainz._recordings_from_stats({"payload": {}}) == []
    assert listenbrainz._recordings_from_stats({"payload": {"recordings": "nonsense"}}) == []


def test_recordings_from_stats_drops_entries_without_a_title_or_artist():
    data = {
        "payload": {
            "recordings": [
                {"track_name": "Teardrop", "artist_name": "Massive Attack"},
                {"track_name": "", "artist_name": "Massive Attack"},
                {"track_name": "Angel", "artist_name": "  "},
                {"track_name": "Risingson"},
                "not a dict",
            ]
        }
    }
    titles = [track["title"] for track in listenbrainz._recordings_from_stats(data)]
    assert titles == ["Teardrop"]


def test_recordings_from_stats_drops_the_apis_own_duplicates():
    """Measured live: 16 of 50 sitewide entries were the same recording
    twice. Left in, the matcher looks each one up and the dialog shows the
    same song twice."""
    data = {
        "payload": {
            "recordings": [
                {"track_name": "SWIM", "artist_name": "BTS", "recording_mbid": "m1"},
                {"track_name": "SWIM", "artist_name": "BTS", "recording_mbid": "m1"},
            ]
        }
    }
    assert len(listenbrainz._recordings_from_stats(data)) == 1


def test_recordings_from_stats_dedupes_by_name_when_there_is_no_mbid():
    data = {
        "payload": {
            "recordings": [
                {"track_name": "SWIM", "artist_name": "BTS"},
                {"track_name": "swim", "artist_name": "bts"},
            ]
        }
    }
    assert len(listenbrainz._recordings_from_stats(data)) == 1


def test_recordings_from_stats_caps_how_many_one_artist_contributes():
    data = {
        "payload": {
            "recordings": [
                {"track_name": "One", "artist_name": "BTS", "recording_mbid": "1"},
                {"track_name": "Two", "artist_name": "BTS", "recording_mbid": "2"},
                {"track_name": "Three", "artist_name": "BTS", "recording_mbid": "3"},
                {"track_name": "Four", "artist_name": "Other", "recording_mbid": "4"},
            ]
        }
    }
    tracks = listenbrainz._recordings_from_stats(data, max_per_artist=2)
    assert [track["title"] for track in tracks] == ["One", "Two", "Four"]


def test_recordings_from_stats_has_no_cap_by_default():
    """A listener's own history is allowed to be one artist — see
    get_user_top_recordings()."""
    data = {
        "payload": {
            "recordings": [
                {"track_name": "One", "artist_name": "BTS", "recording_mbid": "1"},
                {"track_name": "Two", "artist_name": "BTS", "recording_mbid": "2"},
                {"track_name": "Three", "artist_name": "BTS", "recording_mbid": "3"},
            ]
        }
    }
    assert len(listenbrainz._recordings_from_stats(data)) == 3


def test_cover_art_url_is_empty_without_both_fields():
    assert listenbrainz._cover_art_url(None, "rel") == ""
    assert listenbrainz._cover_art_url(123, None) == ""
    assert listenbrainz._cover_art_url(0, "rel") == ""


def test_limit_is_clamped_to_what_the_api_accepts():
    assert listenbrainz._clamp(99999) == listenbrainz._MAX_LIMIT
    assert listenbrainz._clamp(0) == 1


# ── queries ──────────────────────────────────────────────────────────────────


@pytest.mark.asyncio
async def test_sitewide_query_fetches_a_larger_pool_than_the_limit():
    """The chart is capped per artist (_MAX_PER_ARTIST), so the pool has to
    be big enough that `limit` tracks survive the cap."""
    with _patch_request(200, {"payload": {"recordings": []}}) as request:
        await listenbrainz.get_sitewide_top_recordings("month", 25)

    args = request.await_args
    assert args.args[1].endswith("/1/stats/sitewide/recordings")
    assert args.kwargs["params"] == {"range": "month", "count": 250}


@pytest.mark.asyncio
async def test_user_query_names_the_user_in_the_path():
    with _patch_request(200, {"payload": {"recordings": []}}) as request:
        await listenbrainz.get_user_top_recordings("listener", "year", 10)

    assert request.await_args.args[1].endswith("/1/stats/user/listener/recordings")


@pytest.mark.asyncio
async def test_artist_query_resolves_the_name_to_an_mbid():
    with (
        patch.object(listenbrainz, "find_mbid", AsyncMock(return_value="artist-mbid")),
        _patch_request(200, {}) as request,
    ):
        await listenbrainz.get_artist_top_recordings("Portishead", 10)

    # The popularity endpoint is token-gated now, so LB Radio's public
    # artist endpoint is the one used.
    assert request.await_args.args[1].endswith("/1/lb-radio/artist/artist-mbid")


@pytest.mark.asyncio
async def test_artist_query_sorts_by_listen_count_and_caps_to_the_limit():
    payload = {
        "artist-mbid": [
            {"recording_mbid": "b", "total_listen_count": 5},
            {"recording_mbid": "a", "total_listen_count": 50},
            {"recording_mbid": "c", "total_listen_count": 1},
        ]
    }
    metadata = {
        "a": {"recording": {"name": "A"}, "artist": {"name": "Act"}},
        "b": {"recording": {"name": "B"}, "artist": {"name": "Act"}},
    }

    async def fake_request(method, path, **kwargs):
        return _response(200, payload if "lb-radio/artist" in path else metadata)

    with (
        patch.object(listenbrainz, "find_mbid", AsyncMock(return_value="artist-mbid")),
        patch.object(listenbrainz._client, "request", AsyncMock(side_effect=fake_request)),
    ):
        tracks = await listenbrainz.get_artist_top_recordings("Act", 2)

    # "a" (50 listens) first, then "b" (5); "c" falls past the limit.
    assert [track["title"] for track in tracks] == ["A", "B"]


@pytest.mark.asyncio
async def test_tag_recordings_resolve_the_lb_radio_mbids():
    tags = [{"recording_mbid": "a"}, {"recording_mbid": "a"}, {"recording_mbid": "b"}]
    metadata = {
        "a": {"recording": {"name": "Song A"}, "artist": {"name": "Artist A"}},
        "b": {"recording": {"name": "Song B"}, "artist": {"name": "Artist B"}},
    }

    async def fake_request(method, path, **kwargs):
        return _response(200, tags if "lb-radio/tags" in path else metadata)

    with patch.object(
        listenbrainz._client, "request", AsyncMock(side_effect=fake_request)
    ) as request:
        tracks = await listenbrainz.get_tag_recordings("rock", 10)

    assert [track["title"] for track in tracks] == ["Song A", "Song B"]
    # The required LB Radio params the endpoint 400s without.
    params = request.await_args_list[0].kwargs["params"]
    assert params["tag"] == "rock"
    assert params["count"] == 10
    assert params["mode"] == "easy"


@pytest.mark.asyncio
async def test_tag_is_lowercased_before_the_lookup():
    """MusicBrainz tags are lower-case and LB Radio matches literally:
    measured live, "Rock" returns nothing where "rock" returns a list. The
    builder's suggestions are capitalised."""
    with _patch_request(200, []) as request:
        await listenbrainz.get_tag_recordings("Rock", 10)

    assert request.await_args.kwargs["params"]["tag"] == "rock"


@pytest.mark.asyncio
async def test_an_unresolvable_artist_is_not_found():
    with patch.object(listenbrainz, "find_mbid", AsyncMock(return_value=None)):
        with pytest.raises(listenbrainz.ListenbrainzError) as excinfo:
            await listenbrainz.get_artist_top_recordings("nobody", 10)

    assert excinfo.value.not_found is True


@pytest.mark.asyncio
async def test_recommendation_mbids_are_extracted_in_order():
    payload = {
        "payload": {
            "mbids": [
                {"recording_mbid": "a", "score": 0.9},
                {"recording_mbid": "b", "score": 0.5},
                {"score": 0.4},
            ]
        }
    }
    with _patch_request(200, payload):
        assert await listenbrainz.get_recommendation_mbids("someone", 3) == ["a", "b"]


@pytest.mark.asyncio
async def test_recommendation_mbids_dedupe():
    payload = {
        "payload": {
            "mbids": [
                {"recording_mbid": "a"},
                {"recording_mbid": "a"},
                {"recording_mbid": "b"},
            ]
        }
    }
    with _patch_request(200, payload):
        assert await listenbrainz.get_recommendation_mbids("someone", 3) == ["a", "b"]


@pytest.mark.asyncio
async def test_resolve_recordings_batches_one_call_and_keeps_order():
    metadata = {
        "a": {
            "recording": {"name": "First", "length": 100000},
            "artist": {"name": "Artist A"},
            "release": {"name": "Album", "caa_id": 1, "caa_release_mbid": "rel"},
        },
        "b": {"recording": {"name": "Second"}, "artist": {"name": "Artist B"}},
    }
    with _patch_request(200, metadata) as request:
        tracks = await listenbrainz.resolve_recordings(["b", "a", "missing"])

    assert [t["title"] for t in tracks] == ["Second", "First"]
    assert request.await_count == 1
    body = request.await_args.kwargs["json"]
    assert body["recording_mbids"] == ["b", "a", "missing"]
    assert body["inc"] == "artist release"


@pytest.mark.asyncio
async def test_resolve_recordings_drops_entries_with_no_title():
    metadata = {"a": {"recording": {"name": ""}, "artist": {"name": "Artist"}}}
    with _patch_request(200, metadata):
        assert await listenbrainz.resolve_recordings(["a"]) == []


@pytest.mark.asyncio
async def test_recommendations_compose_the_feed_and_the_resolve():
    feed = {"payload": {"mbids": [{"recording_mbid": "a"}]}}
    metadata = {"a": {"recording": {"name": "Song"}, "artist": {"name": "Artist"}}}

    async def fake_request(method, path, **kwargs):
        return _response(200, feed if "cf/recommendation" in path else metadata)

    with patch.object(listenbrainz._client, "request", AsyncMock(side_effect=fake_request)):
        tracks = await listenbrainz.get_recommendations("someone", 5)

    assert tracks[0]["title"] == "Song"


@pytest.mark.asyncio
async def test_recommended_artists_rank_by_how_many_recordings_they_account_for():
    feed = {
        "payload": {
            "mbids": [
                {"recording_mbid": "a"},
                {"recording_mbid": "b"},
                {"recording_mbid": "c"},
            ]
        }
    }
    metadata = {
        "a": {
            "artist": {
                "name": "Portishead",
                "artists": [{"name": "Portishead", "artist_mbid": "p"}],
            }
        },
        "b": {
            "artist": {
                "name": "Portishead",
                "artists": [{"name": "Portishead", "artist_mbid": "p"}],
            }
        },
        "c": {
            "artist": {
                "name": "Massive Attack",
                "artists": [{"name": "Massive Attack", "artist_mbid": "m"}],
            }
        },
    }

    async def fake_request(method, path, **kwargs):
        return _response(200, feed if "cf/recommendation" in path else metadata)

    with patch.object(listenbrainz._client, "request", AsyncMock(side_effect=fake_request)):
        artists = await listenbrainz.get_recommended_artists("someone", 10)

    assert artists == [
        {"name": "Portishead", "mbid": "p", "score": 2},
        {"name": "Massive Attack", "mbid": "m", "score": 1},
    ]


@pytest.mark.asyncio
async def test_recommended_artists_dedupe_by_mbid_not_by_spelling():
    feed = {"payload": {"mbids": [{"recording_mbid": "a"}, {"recording_mbid": "b"}]}}
    metadata = {
        "a": {"artist": {"name": "A Band", "artists": [{"name": "A Band", "artist_mbid": "x"}]}},
        "b": {
            "artist": {
                "name": "A Band (2)",
                "artists": [{"name": "A Band (2)", "artist_mbid": "x"}],
            }
        },
    }

    async def fake_request(method, path, **kwargs):
        return _response(200, feed if "cf/recommendation" in path else metadata)

    with patch.object(listenbrainz._client, "request", AsyncMock(side_effect=fake_request)):
        artists = await listenbrainz.get_recommended_artists("someone", 10)

    assert artists == [{"name": "A Band", "mbid": "x", "score": 2}]


@pytest.mark.asyncio
async def test_recommended_artists_fall_back_to_the_name_without_an_mbid():
    feed = {"payload": {"mbids": [{"recording_mbid": "a"}, {"recording_mbid": "b"}]}}
    metadata = {
        "a": {"artist": {"name": "No MBID", "artists": []}},
        "b": {"artist": {"name": "No MBID", "artists": []}},
    }

    async def fake_request(method, path, **kwargs):
        return _response(200, feed if "cf/recommendation" in path else metadata)

    with patch.object(listenbrainz._client, "request", AsyncMock(side_effect=fake_request)):
        artists = await listenbrainz.get_recommended_artists("someone", 10)

    assert artists == [{"name": "No MBID", "mbid": "", "score": 2}]


@pytest.mark.asyncio
async def test_recommended_artists_split_a_collaboration_credit():
    """ListenBrainz credits "David Guetta & Bebe Rexha" as one string plus
    the artists on it. The individuals are what the shelf can actually use -
    each has a photo and matches a library artist by name - so they are
    counted separately, not as one unrecognisable string."""
    feed = {"payload": {"mbids": [{"recording_mbid": "a"}]}}
    metadata = {
        "a": {
            "artist": {
                "name": "David Guetta & Bebe Rexha",
                "artists": [
                    {"name": "David Guetta", "artist_mbid": "d"},
                    {"name": "Bebe Rexha", "artist_mbid": "b"},
                ],
            }
        }
    }

    async def fake_request(method, path, **kwargs):
        return _response(200, feed if "cf/recommendation" in path else metadata)

    with patch.object(listenbrainz._client, "request", AsyncMock(side_effect=fake_request)):
        artists = await listenbrainz.get_recommended_artists("someone", 10)

    assert artists == [
        {"name": "David Guetta", "mbid": "d", "score": 1},
        {"name": "Bebe Rexha", "mbid": "b", "score": 1},
    ]


# ── error handling ───────────────────────────────────────────────────────────


@pytest.mark.asyncio
async def test_204_is_an_empty_answer_not_a_failure():
    with _patch_request(204):
        assert await listenbrainz.get_sitewide_top_recordings("month", 10) == []


@pytest.mark.asyncio
async def test_user_stats_not_computed_yet_is_named_clearly():
    """A 204 on the user stats means the account's statistics have not been
    computed yet (routine for a new account), which reads better than an
    empty result — the user stats path says so instead of returning []."""
    with _patch_request(204):
        with pytest.raises(listenbrainz.ListenbrainzError) as excinfo:
            await listenbrainz.get_user_top_recordings("newbie", "month", 10)

    assert "statistics" in str(excinfo.value)
    assert excinfo.value.not_found is False


@pytest.mark.asyncio
async def test_a_401_names_the_login_requirement():
    """ListenBrainz keeps moving endpoints behind a token; a 401 should read
    as that, not as an unreachable server."""
    with _patch_request(401):
        with pytest.raises(listenbrainz.ListenbrainzError) as excinfo:
            await listenbrainz.get_sitewide_top_recordings("month", 10)

    assert "login" in str(excinfo.value)
    assert excinfo.value.not_found is False


@pytest.mark.asyncio
async def test_a_404_is_reported_as_not_found():
    with _patch_request(404):
        with pytest.raises(listenbrainz.ListenbrainzError) as excinfo:
            await listenbrainz.get_user_top_recordings("nobody", "month", 10)

    assert excinfo.value.not_found is True


@pytest.mark.asyncio
async def test_a_server_error_is_not_reported_as_not_found():
    with _patch_request(500):
        with pytest.raises(listenbrainz.ListenbrainzError) as excinfo:
            await listenbrainz.get_sitewide_top_recordings("month", 10)

    assert excinfo.value.not_found is False


@pytest.mark.asyncio
async def test_a_transport_error_becomes_a_listenbrainz_error():
    failing = AsyncMock(side_effect=httpx.ConnectError("no route to host"))
    with patch.object(listenbrainz._client, "request", failing):
        with pytest.raises(listenbrainz.ListenbrainzError):
            await listenbrainz.get_sitewide_top_recordings("month", 10)


# ── routes/listenbrainz.py ───────────────────────────────────────────────────


def test_charts_reads_the_sitewide_stats(client):
    payload = {"payload": {"recordings": [{"track_name": "T", "artist_name": "A"}]}}
    with _patch_request(200, payload) as request:
        resp = client.get("/listenbrainz/songs", params={"op": "charts", "period": "year"})

    assert resp.status_code == 200
    assert resp.json()["tracks"][0]["title"] == "T"
    assert request.await_args.kwargs["params"] == {"range": "year", "count": 500}


@pytest.mark.parametrize("params", [{"op": "artist"}, {"op": "mytop"}, {"op": "recommended"}])
def test_ops_that_need_an_argument_reject_an_empty_one(client, params):
    assert client.get("/listenbrainz/songs", params=params).status_code == 422


def test_an_unknown_period_is_rejected_before_reaching_listenbrainz(client):
    resp = client.get("/listenbrainz/songs", params={"op": "charts", "period": "last-tuesday"})
    assert resp.status_code == 422


def test_an_unknown_user_becomes_a_404(client):
    with _patch_request(404):
        resp = client.get("/listenbrainz/songs", params={"op": "mytop", "username": "nobody"})
    assert resp.status_code == 404


def test_an_upstream_failure_becomes_a_502(client):
    with _patch_request(500):
        resp = client.get("/listenbrainz/songs", params={"op": "charts"})
    assert resp.status_code == 502


def test_genre_without_a_tag_is_a_422(client):
    assert client.get("/listenbrainz/songs", params={"op": "genre"}).status_code == 422


def test_genre_returns_the_resolved_tag_recordings(client):
    tags = [{"recording_mbid": "a"}]
    metadata = {"a": {"recording": {"name": "Song"}, "artist": {"name": "Artist"}}}

    async def fake_request(method, path, **kwargs):
        return _response(200, tags if "lb-radio/tags" in path else metadata)

    with patch.object(listenbrainz._client, "request", AsyncMock(side_effect=fake_request)):
        resp = client.get("/listenbrainz/songs", params={"op": "genre", "tag": "rock"})

    assert resp.status_code == 200
    assert resp.json()["tracks"][0]["title"] == "Song"


def test_recommended_returns_resolved_tracks(client):
    feed = {"payload": {"mbids": [{"recording_mbid": "a"}]}}
    metadata = {"a": {"recording": {"name": "Song"}, "artist": {"name": "Artist"}}}

    async def fake_request(method, path, **kwargs):
        return _response(200, feed if "cf/recommendation" in path else metadata)

    with patch.object(listenbrainz._client, "request", AsyncMock(side_effect=fake_request)):
        resp = client.get(
            "/listenbrainz/songs", params={"op": "recommended", "username": "someone"}
        )

    assert resp.status_code == 200
    assert resp.json()["tracks"][0] == {
        "title": "Song",
        "artist": "Artist",
        "mbid": "a",
        "album": "",
        "coverArtUrl": "",
        "duration": 0,
    }


def test_artists_route_returns_the_ranking(client):
    feed = {"payload": {"mbids": [{"recording_mbid": "a"}, {"recording_mbid": "b"}]}}
    metadata = {
        "a": {
            "artist": {
                "name": "Portishead",
                "artists": [{"name": "Portishead", "artist_mbid": "p"}],
            }
        },
        "b": {
            "artist": {
                "name": "Massive Attack",
                "artists": [{"name": "Massive Attack", "artist_mbid": "m"}],
            }
        },
    }

    async def fake_request(method, path, **kwargs):
        return _response(200, feed if "cf/recommendation" in path else metadata)

    with patch.object(listenbrainz._client, "request", AsyncMock(side_effect=fake_request)):
        resp = client.get("/listenbrainz/artists", params={"username": "someone"})

    assert resp.status_code == 200
    assert resp.json() == {
        "artists": [
            {"name": "Portishead", "mbid": "p", "score": 1},
            {"name": "Massive Attack", "mbid": "m", "score": 1},
        ]
    }


def test_artists_route_needs_a_username(client):
    assert client.get("/listenbrainz/artists").status_code == 422


# ── Answers of the wrong shape ──────────────────────────────────────────────


async def test_a_body_that_is_not_json_is_an_error():
    garbage = httpx.Response(
        200, content=b"<html>", request=httpx.Request("GET", listenbrainz._BASE_URL)
    )
    with patch.object(listenbrainz._client, "request", AsyncMock(return_value=garbage)):
        with pytest.raises(listenbrainz.ListenbrainzError):
            await listenbrainz.get_sitewide_top_recordings("week", 10)


@pytest.mark.parametrize(
    "call",
    [
        lambda: listenbrainz.get_tag_recordings("jazz", 10),
        lambda: listenbrainz.get_recommendation_mbids("someone", 10),
        lambda: listenbrainz.resolve_recordings(["a"]),
    ],
)
@pytest.mark.parametrize("payload", ["a string", {"payload": {"mbids": "nope"}}])
async def test_an_answer_of_the_wrong_shape_is_nothing(call, payload):
    with _patch_request(200, payload):
        assert await call() == []


async def test_recommended_artists_skip_what_is_not_an_artist():
    feed = {"payload": {"mbids": [{"recording_mbid": m} for m in "abcd"]}}
    metadata = {
        "a": "not a recording",
        "b": {"artist": {"artists": ["not a credit", {"name": "  "}]}},
        "c": {"artist": {"name": "Portishead", "artists": [{"name": "Portishead"}]}},
    }
    answers = iter([_response(200, feed), _response(200, metadata)])
    with patch.object(
        listenbrainz._client, "request", AsyncMock(side_effect=lambda *a, **k: next(answers))
    ):
        artists = await listenbrainz.get_recommended_artists("someone", 10)
    assert artists == [{"name": "Portishead", "mbid": "", "score": 1}]


@pytest.mark.parametrize("metadata", [["not", "a", "dict"], None])
async def test_recommended_artists_are_nothing_without_usable_metadata(metadata):
    feed = {"payload": {"mbids": [{"recording_mbid": "a"}]}}
    answers = iter([_response(200, feed), _response(200, metadata if metadata else [])])
    with patch.object(
        listenbrainz._client, "request", AsyncMock(side_effect=lambda *a, **k: next(answers))
    ):
        assert await listenbrainz.get_recommended_artists("someone", 10) == []


async def test_recommended_artists_without_recommendations_ask_no_further():
    with _patch_request(200, {"payload": {"mbids": []}}) as request:
        assert await listenbrainz.get_recommended_artists("someone", 10) == []
    assert request.await_count == 1


async def test_calls_are_spaced_out(monkeypatch):
    slept = []

    async def fake_sleep(seconds):
        slept.append(seconds)

    monkeypatch.setattr(listenbrainz, "_MIN_INTERVAL", 1.0)
    monkeypatch.setattr(listenbrainz.asyncio, "sleep", fake_sleep)
    monkeypatch.setattr(listenbrainz, "_last_call", listenbrainz.time.monotonic())
    await listenbrainz._throttle()
    assert len(slept) == 1 and 0 < slept[0] <= 1.0


_ONE_ARTIST_FEED = {"payload": {"mbids": [{"recording_mbid": "a"}]}}
_ONE_ARTIST_METADATA = {
    "a": {"artist": {"name": "Portishead", "artists": [{"name": "Portishead", "artist_mbid": "p"}]}}
}


def _recommendation_server():
    async def fake_request(method, path, **kwargs):
        return _response(
            200, _ONE_ARTIST_FEED if "cf/recommendation" in path else _ONE_ARTIST_METADATA
        )

    return AsyncMock(side_effect=fake_request)


@pytest.mark.asyncio
async def test_recommended_artists_are_asked_for_once_while_fresh():
    server = _recommendation_server()
    with patch.object(listenbrainz._client, "request", server):
        first = await listenbrainz.get_recommended_artists("someone", 10)
        again = await listenbrainz.get_recommended_artists("someone", 10)

    assert again == first
    assert server.await_count == 2  # the feed and its metadata, once


@pytest.mark.asyncio
async def test_recommended_artists_are_asked_for_again_once_stale(monkeypatch):
    server = _recommendation_server()
    with patch.object(listenbrainz._client, "request", server):
        await listenbrainz.get_recommended_artists("someone", 10)
        monkeypatch.setattr(listenbrainz, "_RECOMMENDED_TTL", 0.0)
        await listenbrainz.get_recommended_artists("someone", 10)

    assert server.await_count == 4


@pytest.mark.asyncio
async def test_concurrent_asks_for_recommended_artists_share_one_lookup():
    server = _recommendation_server()
    with patch.object(listenbrainz._client, "request", server):
        results = await asyncio.gather(
            *(listenbrainz.get_recommended_artists("someone", 10) for _ in range(5))
        )

    assert all(result == results[0] for result in results)
    assert server.await_count == 2


@pytest.mark.asyncio
async def test_a_failed_recommendation_lookup_is_not_remembered():
    failing = AsyncMock(side_effect=httpx.ConnectError("down"))
    with patch.object(listenbrainz._client, "request", failing):
        with pytest.raises(listenbrainz.ListenbrainzError):
            await listenbrainz.get_recommended_artists("someone", 10)

    server = _recommendation_server()
    with patch.object(listenbrainz._client, "request", server):
        artists = await listenbrainz.get_recommended_artists("someone", 10)

    assert artists == [{"name": "Portishead", "mbid": "p", "score": 1}]


async def test_artist_radio_draws_anew_from_the_artist_and_acts_like_it():
    around = {
        artist: [{"recording_mbid": f"{artist}{i}"} for i in range(20)] for artist in ("a", "b")
    }
    request = AsyncMock(return_value=around)
    with (
        patch.object(listenbrainz, "find_mbid", AsyncMock(return_value="a")),
        patch.object(listenbrainz, "_request", request),
        patch.object(listenbrainz, "resolve_recordings", AsyncMock(side_effect=lambda m: m)),
    ):
        first = await listenbrainz.get_artist_radio("A", 20)
        second = await listenbrainz.get_artist_radio("A", 20)

    assert len(first) == len(set(first)) == 20
    assert {mbid[0] for mbid in first} == {"a", "b"}
    assert first != second
    assert request.await_args.kwargs["params"]["max_similar_artists"] > 0


async def _top_params(recordings: int, wanted: int) -> list[tuple[int, int]]:
    """(pop_begin, count) of every LB Radio request for an artist's top."""
    entries = [{"recording_mbid": str(i), "total_listen_count": i} for i in range(recordings)]
    request = AsyncMock(return_value={"a": entries})
    with (
        patch.object(listenbrainz, "find_mbid", AsyncMock(return_value="a")),
        patch.object(listenbrainz, "_request", request),
        patch.object(listenbrainz, "resolve_recordings", AsyncMock(side_effect=lambda m: m)),
    ):
        await listenbrainz.get_artist_top_recordings("A", wanted)
    params = [call.kwargs["params"] for call in request.await_args_list]
    return [(p["pop_begin"], p["count"]) for p in params]


async def test_the_top_is_asked_for_whole_since_lb_radio_draws_at_random():
    # Far more than wanted, or it would be any 10 of them.
    [(begin, count)] = await _top_params(recordings=200, wanted=10)
    assert begin > 0 and count >= 1000
    # Too few in the top range: everything there is.
    assert [begin for begin, _ in await _top_params(recordings=5, wanted=10)][-1] == 0


async def test_musicbrainz_being_busy_is_not_an_unknown_artist():
    busy = AsyncMock(side_effect=MusicBrainzUnavailable("A"))
    with patch.object(listenbrainz, "find_mbid", busy):
        with pytest.raises(listenbrainz.ListenbrainzError) as e:
            await listenbrainz.get_artist_radio("A", 10)
    assert not e.value.not_found


# ── playlists ────────────────────────────────────────────────────────────────

_MBID = "2202f93b-c2fa-486f-8c68-7b993d6946ca"


def _jspf(title: str, mbid: str = _MBID, **more) -> dict:
    return {
        "playlist": {
            "identifier": f"https://listenbrainz.org/playlist/{mbid}",
            "title": title,
            "creator": "rob",
            "date": "2026-08-30",
            **more,
        }
    }


def test_playlists_are_searched_by_name(client):
    with _patch_request(200, {"playlists": [_jspf("Trip Hop"), {"playlist": None}]}) as request:
        resp = client.get("/listenbrainz/playlists", params={"q": " trip hop "})
    assert resp.json()["playlists"] == [
        {"id": _MBID, "title": "Trip Hop", "owner": "rob", "changed": "2026-08-30"}
    ]
    assert request.await_args.kwargs["params"]["query"] == "trip hop"
    # A search takes longer than any other request may.
    assert request.await_args.kwargs["timeout"] > 30


def test_a_search_listenbrainz_would_refuse_is_not_sent(client):
    with _patch_request(400) as request:
        assert client.get("/listenbrainz/playlists", params={"q": "ab"}).json() == {"playlists": []}
    request.assert_not_awaited()


@pytest.mark.parametrize("tail", ["", "/", "?x=1"])
def test_a_pasted_link_is_that_playlist(client, tail):
    with _patch_request(200, _jspf("Mine")) as request:
        link = f"https://listenbrainz.org/playlist/{_MBID}{tail}"
        resp = client.get("/listenbrainz/playlists", params={"q": link})
    assert [p["title"] for p in resp.json()["playlists"]] == ["Mine"]
    assert request.await_args.args[1].endswith(f"/1/playlist/{_MBID}")


def test_a_users_playlists_start_with_those_made_for_them(client):
    async def answer(method, path, **kwargs):
        made_for = path.endswith("/createdfor")
        return _response(200, {"playlists": [_jspf("Weekly Jams" if made_for else "My own")]})

    with patch.object(listenbrainz._client, "request", AsyncMock(side_effect=answer)) as request:
        resp = client.get("/listenbrainz/playlists", params={"username": "a/b"})
    assert [p["title"] for p in resp.json()["playlists"]] == ["Weekly Jams", "My own"]
    assert all("/1/user/a%2Fb/playlists" in call.args[1] for call in request.await_args_list)


def test_a_playlists_tracks_come_in_its_order(client):
    tracks = [
        {
            "title": "Blurred",
            "creator": "Kiasmos",
            "album": "Blurred",
            "duration": 305000,
            "identifier": ["https://musicbrainz.org/recording/rec-1"],
            "extension": {
                "https://musicbrainz.org/doc/jspf#track": {
                    "additional_metadata": {"caa_id": 7, "caa_release_mbid": "rel"}
                }
            },
        },
        {"title": "Nobody's"},
        {"title": "Particles", "creator": "Ólafur Arnalds"},
    ]
    with _patch_request(200, _jspf("Jams", track=tracks)):
        resp = client.get("/listenbrainz/songs", params={"op": "playlist", "playlist": _MBID})
    first, second = resp.json()["tracks"]
    assert first == {
        "title": "Blurred",
        "artist": "Kiasmos",
        "mbid": "rec-1",
        "album": "Blurred",
        "coverArtUrl": "https://coverartarchive.org/release/rel/7-250.jpg",
        "duration": 305,
    }
    assert second["title"] == "Particles"


def test_a_playlist_that_is_gone_is_a_404_that_says_so(client):
    with _patch_request(404):
        resp = client.get("/listenbrainz/songs", params={"op": "playlist", "playlist": _MBID})
    assert resp.status_code == 404
    assert "playlist" in resp.json()["detail"]


@pytest.mark.parametrize("playlist", [None, "../user/rob"])
def test_the_playlist_op_needs_a_playlist_id(client, playlist):
    params = {"op": "playlist"} | ({"playlist": playlist} if playlist else {})
    assert client.get("/listenbrainz/songs", params=params).status_code == 422


def _covered(artist: str, release: str) -> dict:
    metadata = {"caa_id": 7, "caa_release_mbid": release}
    return {
        "title": "Song",
        "creator": artist,
        "extension": {"https://musicbrainz.org/doc/jspf#track": {"additional_metadata": metadata}},
    }


def test_a_summary_shows_each_cover_and_artist_once(client):
    tracks = [_covered("A", "r1"), _covered("A", "r1"), _covered("B", "r2")]
    with _patch_request(200, _jspf("Jams", track=tracks)):
        summary = client.get(f"/listenbrainz/playlists/{_MBID}").json()
    assert summary["trackCount"] == 3
    assert summary["artists"] == ["A", "B"]
    assert [url.split("/")[4] for url in summary["coverArtUrls"]] == ["r1", "r2"]


def test_picking_a_playlist_that_was_summed_up_asks_nothing_more(client):
    with _patch_request(200, _jspf("Jams", track=[_covered("A", "r1")])) as request:
        client.get(f"/listenbrainz/playlists/{_MBID}")
        resp = client.get("/listenbrainz/songs", params={"op": "playlist", "playlist": _MBID})
    assert len(resp.json()["tracks"]) == 1
    assert request.await_count == 1


def test_a_failed_summary_is_asked_for_again(client):
    with _patch_request(500):
        assert client.get(f"/listenbrainz/playlists/{_MBID}").status_code == 502
    with _patch_request(200, _jspf("Jams", track=[_covered("A", "r1")])):
        assert client.get(f"/listenbrainz/playlists/{_MBID}").json()["trackCount"] == 1


async def test_a_dropped_connection_is_tried_once_more():
    answers = AsyncMock(side_effect=[httpx.ConnectError(""), _response(200, {"playlists": []})])
    with patch.object(listenbrainz._client, "request", answers):
        assert await listenbrainz.search_playlists("trip hop") == []


async def test_a_service_that_stays_away_is_not_asked_forever():
    down = AsyncMock(side_effect=httpx.ConnectError(""))
    with (
        patch.object(listenbrainz._client, "request", down),
        pytest.raises(listenbrainz.ListenbrainzError, match="did not answer"),
    ):
        await listenbrainz.search_playlists("trip hop")
    assert down.await_count == 2
