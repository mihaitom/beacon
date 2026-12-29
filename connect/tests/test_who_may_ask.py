"""What connect answers to whom: nobody's session, somebody's, an
administrator's. By route, so a new one has to be decided on here."""

import pytest
from fastapi.routing import APIRoute
from fastapi.testclient import TestClient

from core import auth, cast_permissions, radio_history
from core.session import SessionState, registry
from main import app

# Sent with connect's token but no session: what is needed to sign in, or
# before anybody can.
BEFORE_SIGNING_IN = {
    "/config",
    "/fanart/image",
    "/fanart/login-backdrops",
    "/health",
    "/jellyfin/login",
    "/jellyfin/quickconnect/connect",
    "/jellyfin/quickconnect/initiate",
    "/own-library/setup",
    "/own-library/setup/{step}",
    "/own-library/sign-in",
    "/plex/pin/check",
    "/plex/pin/initiate",
    "/plex/resources",
}

# No token either: each has a key, a password or an unguessable address of
# its own, or answers what anybody may know.
WITH_THEIR_OWN_KEY = (
    "/device-link/",
    "/external-ui/",
    "/library-",
    "/media-cover/",
    "/media-gate/",
    "/party",
    "/remote/",
    "/stream",
    "/upnp/events/",
)


def _routes(routes):
    for route in routes:
        if isinstance(route, APIRoute):
            yield route
        elif hasattr(route, "original_router"):
            yield from _routes(route.original_router.routes)
        elif hasattr(route, "routes"):
            yield from _routes(route.routes)


def _asks_for(dependant) -> set[str]:
    names = {getattr(d.call, "__name__", "") for d in dependant.dependencies}
    return names.union(*(_asks_for(d) for d in dependant.dependencies))


ROUTES = [(route, _asks_for(route.dependant)) for route in _routes(app.routes)]


def test_every_other_route_wants_somebody_signed_in():
    assert len(ROUTES) > 300
    open_routes = {
        route.path
        for route, asks_for in ROUTES
        if "require_authenticated_session" not in asks_for
        and not route.path.startswith(WITH_THEIR_OWN_KEY)
    }
    assert open_routes == BEFORE_SIGNING_IN


def test_and_connects_token():
    without = {route.path for route, asks_for in ROUTES if "require_token" not in asks_for}
    assert all(path.startswith(WITH_THEIR_OWN_KEY) for path in without), without


@pytest.fixture
def guest(default_session, monkeypatch):
    """Signed in on a server, and no administrator there."""
    monkeypatch.setattr(auth, "HOSTED", True)
    default_session.account_server_type = "subsonic"
    default_session.account_server_url = "http://nav"
    default_session.account_username = "guest"
    default_session.account_is_admin = False
    return default_session


FOR_ADMINISTRATORS = [
    ("GET", "/api-keys", None),
    ("POST", "/api-keys/fanart", {"key": "x"}),
    ("GET", "/audiomuse/settings", None),
    ("PUT", "/audiomuse/settings", {"key": "x"}),
    ("GET", "/login-servers", None),
    ("POST", "/log-level", {"level": "DEBUG"}),
]


@pytest.mark.parametrize("method, path, body", FOR_ADMINISTRATORS)
def test_what_goes_for_everyone_is_the_administrators(client, guest, method, path, body):
    assert client.request(method, path, json=body).status_code == 403
    guest.account_is_admin = True
    assert client.request(method, path, json=body).status_code != 403


@pytest.mark.parametrize("method, path, body", FOR_ADMINISTRATORS)
def test_in_the_desktop_app_everyone_is_the_administrator(
    client, guest, monkeypatch, method, path, body
):
    monkeypatch.setattr(auth, "HOSTED", False)
    assert client.request(method, path, json=body).status_code != 403


@pytest.fixture
def unauthed(reset_state):
    with TestClient(app) as c:
        yield c


# ── the addresses speakers fetch from ────────────────────────────────────────


@pytest.mark.parametrize("path", ["/stream/nobody", "/stream/radio/nobody.mp3", "/stream"])
def test_asking_for_a_stream_makes_no_session(unauthed, path):
    assert unauthed.get(path).status_code == 204
    unauthed.head(path)
    assert registry.all() == []


def test_a_stream_answers_to_its_own_key_only(unauthed):
    session = SessionState("s-alice")
    registry._sessions["s-alice"] = session
    registry.let_in("the-key", session)
    assert registry.by_stream_key(session.stream_key) is session
    assert registry.by_stream_key("s-alice") is None
    assert registry.by_stream_key("the-key") is None


# ── the lights ───────────────────────────────────────────────────────────────


@pytest.fixture
def bridge(monkeypatch):
    from lights import config
    from lights.controller import controller

    config.update(bridge_host="10.0.0.9", bridge_id="b1", username="u", clientkey="k", app_id="a")
    seen = []
    monkeypatch.setattr(controller, "set_picture", lambda *a: seen.append("picture"))
    monkeypatch.setattr(controller, "report_local", lambda *a: seen.append("local"))
    monkeypatch.setattr("routes.lights._refresh_found", _none_found)
    return seen


async def _none_found():
    return []


CHANGES = [
    ("POST", "/lights/discover", None),
    ("POST", "/lights/pair", {"host": "10.0.0.9"}),
    ("PUT", "/lights", {"enabled": True}),
    ("DELETE", "/lights", None),
]


def test_who_may_not_cast_has_no_lights(client, guest, bridge):
    from lights import config

    cast_permissions.set_policy("subsonic", "http://nav", ["alice"], "allowlist", False)
    answer = client.get("/lights").json()
    assert answer["paired"] is False
    assert "10.0.0.9" not in str(answer)
    for method, path, body in CHANGES:
        refused = client.request(method, path, json=body)
        assert (refused.status_code, refused.json()["detail"]) == (403, "cast_forbidden")
    assert config.get().bridge_host == "10.0.0.9"
    report = {"song_id": "s", "position": 1, "playing": True}
    assert client.post("/lights/local", json=report).status_code == 204
    assert client.put("/lights/picture", json={"song_id": "s", "url": None}).status_code == 204
    assert bridge == []


def test_who_may_cast_steers_them(client, guest, bridge):
    cast_permissions.set_policy("subsonic", "http://nav", ["guest"], "allowlist", False)
    assert client.get("/lights").json()["paired"] is True
    assert client.post("/lights/discover").status_code == 200
    report = {"song_id": "s", "position": 1, "playing": True}
    client.post("/lights/local", json=report)
    assert bridge == ["local"]
    assert client.delete("/lights").status_code == 200


# ── kept from before sessions had keys ───────────────────────────────────────


def test_the_titles_heard_on_the_radio_come_along():
    def titles(session_id):
        return [e["title"] for e in radio_history.load_station(session_id, "http://fip", 10)]

    # What the frontend named this account's session until then.
    former = "34d2388a"
    radio_history.append(former, "http://fip", {"title": "A song", "at": 1.0}, 10)
    radio_history.carry_over("s-new", "subsonic", "https://Music.example/", ["nobody", "alice"])
    assert titles("s-new") == ["A song"]
    assert titles(former) == []
    # Once: what is there by now is not replaced.
    radio_history.append(former, "http://fip", {"title": "Another", "at": 2.0}, 10)
    radio_history.carry_over("s-new", "subsonic", "https://music.example", ["alice"])
    assert titles("s-new") == ["A song"]
