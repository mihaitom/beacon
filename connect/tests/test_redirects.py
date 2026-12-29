"""Where a media server may send connect on to (core/redirects.py)."""

from contextlib import suppress

import httpx
import pytest

from core import redirects
from media import http_client
from media.jellyfin import JellyfinClient
from media.login_errors import LoginFailed
from media.plex import PlexClient
from media.subsonic import SubsonicClient

# conftest.py stubs them for every test; these are the real ones.
_PINGS = {kind: kind.ping for kind in (SubsonicClient, JellyfinClient, PlexClient)}


@pytest.fixture(autouse=True)
def _nothing_known(monkeypatch):
    monkeypatch.setattr(redirects, "_known", set())


def _client(answers: dict[str, httpx.Response], **kwargs) -> httpx.Client:
    def answer(request: httpx.Request) -> httpx.Response:
        return answers[str(request.url).split("?")[0]]

    return httpx.Client(transport=httpx.MockTransport(answer), follow_redirects=True, **kwargs)


def _to(address: str) -> httpx.Response:
    return httpx.Response(302, headers={"location": address})


STRICT = {"event_hooks": {"response": [redirects.check]}}


@pytest.mark.parametrize("target", ["https://music.example/b", "http://music.example:81/b", "/b"])
def test_within_a_host_it_is_followed(target):
    end = str(httpx.URL("http://music.example/a").join(target))
    client = _client({"http://music.example/a": _to(target), end: httpx.Response(200)}, **STRICT)
    assert client.get("http://music.example/a").status_code == 200


def test_another_host_is_not_asked():
    client = _client({"http://music.example/a": _to("http://192.168.1.1/admin")}, **STRICT)
    with pytest.raises(redirects.RedirectRefused):
        client.get("http://music.example/a")


@pytest.mark.parametrize(
    ("media", "path", "good"),
    [
        (
            SubsonicClient("http://old.example", credential="u=a&t=b&s=c"),
            "/rest/ping.view",
            {"subsonic-response": {"status": "ok"}},
        ),
        (JellyfinClient("http://old.example", "t", "u"), "/Users/Me", {"ServerId": "s"}),
        (PlexClient("http://old.example", "t"), "/library/sections", {"MediaContainer": {}}),
    ],
)
def test_the_host_a_login_led_to_is_the_servers_own(monkeypatch, media, path, good):
    """Only where a media server answers there."""

    def known_after(body: dict) -> bool:
        led = _client(
            {
                f"http://old.example{path}": _to(f"https://new.example{path}"),
                f"https://new.example{path}": httpx.Response(200, json=body),
            }
        )
        monkeypatch.setattr(http_client, "get", led.get)
        with suppress(LoginFailed):  # not a login; what counts is what is known after it
            _PINGS[type(media)](media)
        return ("old.example", "new.example") in redirects._known

    assert not known_after({"router": "admin"})
    assert known_after(good)
    client = _client(
        {
            "http://old.example/a": _to("https://new.example/a"),
            "https://new.example/a": httpx.Response(200),
        },
        **STRICT,
    )
    assert client.get("http://old.example/a").status_code == 200


def test_what_is_handed_on_does_not_go_elsewhere():
    """Every client whose answers go back to whoever asked."""
    from media import jellyfin_bridge, plex_bridge
    from routes import proxy

    for client in (proxy.get_client(), jellyfin_bridge._get_client(), plex_bridge._get_client()):
        assert client.event_hooks["response"] == [redirects.check_async]
    assert http_client.strict_client().event_hooks["response"] == [redirects.check]
