"""Tests for SubsonicClient — especially the internal_url logic."""

import httpx
import pytest

from media import SubsonicClient, http_client
from media.login_errors import LoginFailed

# Captured at import time, before conftest's autouse _stub_media_ping
# monkeypatches SubsonicClient.ping for the duration of each test — lets
# ping-specific tests below restore the real implementation.
_REAL_PING = SubsonicClient.ping


def _client(
    url="http://proxy:9180", internal_url="", credential="u=usr&s=salt&t=tok"
) -> SubsonicClient:
    return SubsonicClient(url, credential=credential, internal_url=internal_url)


# ── internal_url Fallback ─────────────────────────────────────────────────────


def test_internal_url_defaults_to_base_url():
    c = _client(url="http://nav:4533", internal_url="")
    assert c.internal_url == "http://nav:4533"
    assert c.base_url == "http://nav:4533"


def test_internal_url_set_explicitly():
    c = _client(url="http://proxy:9180", internal_url="http://nav:4533")
    assert c.internal_url == "http://nav:4533"
    assert c.base_url == "http://proxy:9180"


def test_trailing_slash_stripped():
    c = _client(url="http://proxy:9180/", internal_url="http://nav:4533/")
    assert c.base_url == "http://proxy:9180"
    assert c.internal_url == "http://nav:4533"


# ── get_stream_url verwendet internal_url ────────────────────────────────────


def test_stream_url_uses_internal_url():
    c = _client(url="http://proxy:9180", internal_url="http://nav:4533")
    url = c.get_stream_url("track-123")
    assert url.startswith("http://nav:4533/rest/stream.view")
    assert "id=track-123" in url


def test_stream_url_uses_base_when_no_internal():
    c = _client(url="http://nav:4533", internal_url="")
    url = c.get_stream_url("track-abc")
    assert url.startswith("http://nav:4533/rest/stream.view")


def test_download_url_asks_for_the_original_file():
    # download, not stream: a stream may be transcoded for this player.
    c = _client(url="http://proxy:9180", internal_url="http://nav:4533")
    url = c.get_download_url("track-123")
    assert url.startswith("http://nav:4533/rest/download.view?")
    assert "id=track-123" in url and "u=" in url


# ── get_cover_art_url verwendet base_url (Browser-URL) ───────────────────────


def test_cover_art_uses_base_url():
    c = _client(url="http://proxy:9180", internal_url="http://nav:4533")
    url = c.get_cover_art_url("cover-1")
    # Cover art goes through the proxy (base_url) so the browser can fetch it
    assert url.startswith("http://proxy:9180/rest/getCoverArt.view")
    assert "id=cover-1" in url


def test_cover_art_none_when_no_id():
    c = _client()
    assert c.get_cover_art_url("") is None
    assert c.get_cover_art_url(None) is None


def test_cover_art_uses_internal_url_when_requested():
    """internal=True is for cast devices (Sonos/Chromecast/AirPlay/DLNA)
    fetching the image directly themselves on the LAN, not the browser —
    they can't go through the same proxy path a browser uses."""
    c = _client(url="http://proxy:9180", internal_url="http://nav:4533")
    url = c.get_cover_art_url("cover-1", internal=True)
    assert url.startswith("http://nav:4533/rest/getCoverArt.view")
    assert "id=cover-1" in url


def test_cover_art_internal_falls_back_to_base_when_no_internal_url_configured():
    c = _client(url="http://nav:4533", internal_url="")
    url = c.get_cover_art_url("cover-1", internal=True)
    assert url.startswith("http://nav:4533/rest/getCoverArt.view")


# ── Auth-Parameter ────────────────────────────────────────────────────────────


def test_auth_params_from_credential_string():
    c = SubsonicClient("http://nav:4533", credential="u=alice&s=salt1&t=abc123")
    params = c._auth_params()
    assert params["u"] == "alice"
    assert params["s"] == "salt1"
    assert params["t"] == "abc123"
    assert params["f"] == "json"


def test_auth_params_adds_defaults_to_credential():
    c = SubsonicClient("http://nav:4533", credential="u=alice&s=s&t=t")
    params = c._auth_params()
    assert "v" in params
    assert "c" in params
    assert "f" in params


def test_auth_params_from_user_password():
    c = SubsonicClient("http://nav:4533", user="bob", password="secret")
    params = c._auth_params()
    assert params["u"] == "bob"
    assert "t" in params  # token = md5(password+salt)
    assert "s" in params
    assert params["f"] == "json"


# ── get_track parses Subsonic song JSON ────────────────────────────────────────


def test_get_track_parses_song(monkeypatch):
    import httpx

    song = {
        "id": "abc",
        "title": "Song Title",
        "artist": "Artist A",
        "album": "The Album",
        "duration": 213,
        "coverArt": "cover-1",
    }

    def fake_get(url, **kwargs):
        return httpx.Response(
            200,
            json={"subsonic-response": {"status": "ok", "song": song}},
            request=httpx.Request("GET", url),
        )

    monkeypatch.setattr(http_client, "get", fake_get)
    track = _client().get_track("abc")
    assert track.id == "abc"
    assert track.title == "Song Title"
    assert track.artist == "Artist A"
    assert track.album == "The Album"
    assert track.duration == 213
    assert track.cover_art_id == "cover-1"
    assert track.replay_gain is None


def test_get_track_reads_the_songs_replay_gain(monkeypatch):
    """Navidrome parses the tags ("2.35 dB") itself and sends numbers."""
    import httpx

    song = {
        "id": "abc",
        "title": "T",
        "replayGain": {"trackGain": 2.35, "albumGain": 4.07, "trackPeak": 0.488479},
    }

    def fake_get(url, **kwargs):
        return httpx.Response(
            200,
            json={"subsonic-response": {"status": "ok", "song": song}},
            request=httpx.Request("GET", url),
        )

    monkeypatch.setattr(http_client, "get", fake_get)
    replay_gain = _client().get_track("abc").replay_gain
    assert replay_gain.track_gain == 2.35
    assert replay_gain.album_gain == 4.07
    assert replay_gain.track_peak == 0.488479
    assert replay_gain.album_peak is None


def test_get_raises_with_the_servers_own_error_message(monkeypatch):
    import httpx
    import pytest

    def fake_get(url, **kwargs):
        return httpx.Response(
            200,
            json={
                "subsonic-response": {
                    "status": "failed",
                    "error": {"code": 40, "message": "Wrong username or password"},
                }
            },
            request=httpx.Request("GET", url),
        )

    monkeypatch.setattr(http_client, "get", fake_get)

    with pytest.raises(RuntimeError, match="Wrong username or password"):
        _client().get_track("abc")


def test_get_similar_songs2_parses_songs(monkeypatch):
    import httpx

    songs = [
        {
            "id": "s1",
            "title": "Similar Song",
            "artist": "Artist A",
            "album": "The Album",
            "duration": 210,
            "coverArt": "cover-1",
        }
    ]

    def fake_get(url, params=None, **kwargs):
        assert url.endswith("/rest/getSimilarSongs2.view")
        assert params["id"] == "seed-1"
        assert params["count"] == 5
        return httpx.Response(
            200,
            json={"subsonic-response": {"status": "ok", "similarSongs2": {"song": songs}}},
            request=httpx.Request("GET", url),
        )

    monkeypatch.setattr(http_client, "get", fake_get)
    tracks = _client().get_similar_songs2("seed-1", count=5)

    assert len(tracks) == 1
    assert tracks[0].id == "s1"
    assert tracks[0].artist == "Artist A"
    assert tracks[0].duration == 210


def test_ping_uses_internal_url(monkeypatch):
    import httpx

    captured = {}

    def fake_get(url, **kwargs):
        captured["url"] = url
        return httpx.Response(
            200,
            json={"subsonic-response": {"status": "ok", "version": "1.16.1"}},
            # Bound request instance required — raise_for_status() below
            # raises RuntimeError without one, which ping()'s own broad
            # except then swallows into a silent False. Missing here
            # before, this test passed by accident: it never actually
            # verified the ping succeeded, only that the URL looked right
            # before that swallowed failure.
            request=httpx.Request("GET", url),
        )

    monkeypatch.setattr(SubsonicClient, "ping", _REAL_PING)
    monkeypatch.setattr(http_client, "get", fake_get)

    c = _client(url="http://proxy:9180", internal_url="http://nav:4533")

    assert c.ping() is True
    assert captured["url"].startswith("http://nav:4533"), (
        f"_get() sollte internal_url nutzen, nutzte aber: {captured['url']}"
    )


@pytest.mark.parametrize(("reported", "expected"), [("navidrome", "navidrome"), (None, "")])
def test_ping_records_what_the_server_says_it_is(monkeypatch, reported, expected):
    import httpx

    body = {"status": "ok", "version": "1.16.1"}
    if reported:
        body["type"] = reported

    def fake_get(url, **kwargs):
        return httpx.Response(
            200, json={"subsonic-response": body}, request=httpx.Request("GET", url)
        )

    monkeypatch.setattr("media.http_client.get", fake_get)
    monkeypatch.setattr(SubsonicClient, "ping", _REAL_PING)
    c = SubsonicClient("http://nav:4533", credential="u=a&t=b&s=c")

    assert c.ping() is True
    assert c.server_software == expected


def test_ping_reports_a_wrong_password_as_rejected_and_logs_it(monkeypatch, caplog):
    import logging

    import httpx

    def fake_get(url, **kwargs):
        return httpx.Response(
            200,
            json={
                "subsonic-response": {
                    "status": "failed",
                    "error": {"code": 40, "message": "Wrong username or password"},
                }
            },
            request=httpx.Request("GET", url),
        )

    monkeypatch.setattr(SubsonicClient, "ping", _REAL_PING)
    monkeypatch.setattr(http_client, "get", fake_get)

    with (
        caplog.at_level(logging.WARNING, logger="connect.subsonic"),
        pytest.raises(LoginFailed) as failed,
    ):
        _client().ping()

    assert failed.value.reason == "rejected"
    assert "Wrong username or password" in caplog.text


# ── get_users (getUsers.view) ────────────────────────────────────────────────


def test_get_users_parses_the_subsonic_envelope(monkeypatch):
    c = _client()
    monkeypatch.setattr(
        c,
        "_get",
        lambda endpoint, **params: {"users": {"user": [{"username": "a"}, {"username": "b"}]}},
    )

    assert c.get_users() == [{"username": "a"}, {"username": "b"}]


def test_get_users_tolerates_a_single_user_object(monkeypatch):
    """Some servers collapse a one-element list into a bare object."""
    c = _client()
    monkeypatch.setattr(
        c, "_get", lambda endpoint, **params: {"users": {"user": {"username": "only"}}}
    )

    assert c.get_users() == [{"username": "only"}]


def test_get_users_returns_empty_when_the_server_sends_nothing(monkeypatch):
    c = _client()
    monkeypatch.setattr(c, "_get", lambda endpoint, **params: {})

    assert c.get_users() == []


# ── Where the login address really leads ─────────────────────────────────────


def _answers_from(address: str):
    """http_client.get after following a redirect to `address`."""

    def get(url, **kwargs):
        return httpx.Response(
            200,
            json={"subsonic-response": {"status": "ok", "song": {"id": "1"}}},
            request=httpx.Request("GET", f"{address}/rest/getSong.view?id=1"),
        )

    return get


def test_the_address_a_redirect_led_to_is_remembered(monkeypatch):
    monkeypatch.setattr(http_client, "get", _answers_from("https://music.example"))
    c = _client(url="http://music.example")
    c.get_track("1")
    assert c.resolved_url == "https://music.example"


def test_an_internal_address_is_never_given_out_as_the_servers(monkeypatch):
    """The browser may not be able to reach it."""
    monkeypatch.setattr(http_client, "get", _answers_from("http://nav:4533"))
    c = _client(url="https://music.example", internal_url="http://nav:4533")
    c.get_track("1")
    assert c.resolved_url == ""
