"""Tests for party mode (core/party.py + routes/party.py).

/party/ is meant to be reachable without any login in front of it, so most
of what is here is the security boundary: which credential opens what, what
a guest can and cannot make the renderer do, and what never leaves connect.
The relay to the renderer is replaced by recorders - its own mechanics are
covered in test_remote.py.
"""

import asyncio
import re
import time
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, MagicMock

import pytest
from fastapi import Response
from fastapi.testclient import TestClient

import lyrics.lookup as lyrics_lookup
import routes.coverart as coverart_module
import routes.party as party_routes
import routes.playback as playback_routes
from core import account_settings, lyrics_offsets, lyrics_sheets, party_queue, queue_jump
from core import fanart as fanart_module
from core.mix_engine import MixItem
from core.mix_timeline import Timeline
from core.party import Guest, Settings, clean_name, party
from core.remote import KEEPALIVE_TIMEOUT, remote
from core.session import build_status_dict, session_account
from delivery.base import BaseDelivery
from lyrics import LyricSource
from main import app
from media import SubsonicClient
from media.base import Track
from media.login_errors import SubsonicError

ORIGIN = "http://testserver"


@pytest.fixture(autouse=True)
def built_page(tmp_path, monkeypatch):
    """What `pnpm build:party` leaves in static/party/ - the suite does not
    depend on a frontend build having run."""
    page = tmp_path / "party"
    (page / "assets").mkdir(parents=True)
    (page / "index.html").write_text(
        '<!doctype html><meta name="csp-nonce" content="__CSP_NONCE__"><title>Beacon Party</title>'
    )
    (page / "assets" / "index-abc.js").write_text("console.log(1)")
    monkeypatch.setattr(party_routes, "party_static", lambda: page)
    return page


@pytest.fixture
def guest_client():
    """A browser with no CONNECT_TOKEN - what a guest actually is."""
    with TestClient(app, raise_server_exceptions=False) as c:
        c.headers.update({"Origin": ORIGIN})
        yield c


@pytest.fixture
def relay(monkeypatch):
    """Records what would have been sent to the renderer."""
    sent = {"commands": [], "queries": []}
    answers = {}

    async def fake_command(command_type, payload):
        sent["commands"].append((command_type, payload))
        error = answers.get(command_type)
        if error:
            from fastapi import HTTPException

            raise HTTPException(status_code=502, detail=error)

    async def fake_query(query_type, payload):
        sent["queries"].append((query_type, payload))
        return answers.get(query_type, {"items": [], "total": 0})

    monkeypatch.setattr(party_routes, "relay_command", fake_command)
    monkeypatch.setattr(party_routes, "relay_query", fake_query)
    sent["answers"] = answers
    return sent


def _start(client, **body) -> str:
    resp = client.post("/party-host/enable", json=body)
    assert resp.status_code == 200
    return resp.json()["token"]


def _join(guest_client, token, name="Anna"):
    return guest_client.post("/party/api/join", json={"token": token, "name": name})


def _snapshot(queue_ids, index=0, requests=None, session_id=None, cover=True):
    songs = [
        {
            "id": song_id,
            "title": f"Title {song_id}",
            "artist": "Artist",
            "album": "Album",
            "duration": 200,
            "cover_art_id": f"cov-{song_id}" if cover else None,
            "cover_art_url": f"/remote/cover-art?id=cov-{song_id}&session=secret-session",
        }
        for song_id in queue_ids
    ]
    return {
        "playing": True,
        "volume": 0.7,
        "casting": [{"name": "Living room"}],
        "session_id": session_id or "host-session",
        "stream_info": {"target": "x"},
        "current_song": songs[index] if songs else None,
        "radio": None,
        "queue": songs,
        "queue_index": index,
        "party_requests": requests or {},
    }


def _update(snapshot: dict) -> None:
    party.update_snapshot(snapshot, snapshot["session_id"])


async def _receive(snapshot: dict) -> None:
    await party.receive_snapshot(snapshot, snapshot["session_id"])


# ── Credentials ─────────────────────────────────────────────────────────────


def test_everything_is_404_while_no_party_runs(guest_client):
    assert guest_client.get("/party/").status_code == 404
    assert guest_client.get("/party/api/state").status_code == 404
    assert _join(guest_client, "anything").status_code == 404


def test_host_endpoints_require_connect_token(guest_client):
    assert guest_client.post("/party-host/enable").status_code == 401
    assert guest_client.get("/party-host/status").status_code == 401


def test_join_sets_an_httponly_strict_cookie_scoped_to_party(client, guest_client):
    token = _start(client)
    resp = _join(guest_client, token)
    assert resp.status_code == 200
    cookie = resp.headers["set-cookie"].lower()
    assert "beacon_party=" in cookie
    assert "httponly" in cookie
    assert "samesite=strict" in cookie
    assert "path=/party" in cookie
    # Plain http in the test client: no Secure flag, or the browser would drop it.
    assert "secure" not in cookie
    assert guest_client.get("/party/api/state").status_code == 200


def test_cookie_is_secure_behind_a_trusted_https_proxy(client, guest_client):
    token = _start(client)
    # TestClient's peer is "testclient", not a trusted proxy - so pretend.
    party_routes_trusted = party_routes.is_trusted_proxy
    try:
        party_routes.is_trusted_proxy = lambda ip: True
        resp = guest_client.post(
            "/party/api/join",
            json={"token": token, "name": "Anna"},
            headers={"X-Forwarded-Proto": "https"},
        )
    finally:
        party_routes.is_trusted_proxy = party_routes_trusted
    assert "secure" in resp.headers["set-cookie"].lower()


def test_forwarded_proto_from_an_untrusted_peer_is_ignored(client, guest_client):
    token = _start(client)
    resp = guest_client.post(
        "/party/api/join",
        json={"token": token, "name": "Anna"},
        headers={"X-Forwarded-Proto": "https"},
    )
    assert "secure" not in resp.headers["set-cookie"].lower()


def test_wrong_token_is_refused(client, guest_client):
    _start(client)
    assert _join(guest_client, "wrong").status_code == 401


def test_the_invite_token_is_not_a_bearer_credential(client, guest_client):
    token = _start(client)
    resp = guest_client.get(f"/party/api/state?token={token}", headers={"X-Party-Token": token})
    assert resp.status_code == 401


def test_other_credentials_open_nothing_under_party(client, guest_client):
    _start(client)
    remote_password, _ = remote.enable()
    for headers in (
        {"X-Remote-Password": remote_password},
        {"X-Connect-Token": client.headers.get("X-Connect-Token", "")},
    ):
        assert guest_client.get("/party/api/state", headers=headers).status_code == 401


def test_the_party_cookie_opens_nothing_outside_party(client, guest_client):
    token = _start(client)
    sid = _join(guest_client, token).cookies.get("beacon_party")
    assert sid
    remote.enable()
    # The cookie is scoped to /party, so a browser would not even send it
    # elsewhere - sent anyway here, it still must not count.
    guest_client.cookies.set("beacon_party", sid)
    for path in ("/remote/state", "/remote/songs", "/party-host/status"):
        assert guest_client.get(path).status_code == 401


@pytest.mark.parametrize("action", ["rotate", "disable"])
def test_rotating_or_ending_drops_every_guest(client, guest_client, action):
    token = _start(client)
    _join(guest_client, token)
    assert guest_client.get("/party/api/state").status_code == 200
    client.post(f"/party-host/{action}")
    assert guest_client.get("/party/api/state").status_code in (401, 404)
    if action == "rotate":
        assert _join(guest_client, token).status_code == 401


def test_party_ends_on_its_own_when_time_is_up(client, guest_client):
    token = _start(client)
    _join(guest_client, token)
    party.expires_at = time.time() - 1
    assert guest_client.get("/party/api/state").status_code == 404
    assert party.enabled is False


def test_party_is_stale_without_renderer_keepalive(client):
    _start(client)
    assert not party.is_stale()
    remote.last_keepalive = time.time() - 3600
    assert party.is_stale()


def test_status_never_returns_the_invite_token(client):
    token = _start(client)
    body = client.get("/party-host/status").json()
    assert token not in str(body)
    assert body["enabled"] is True


def test_the_window_that_starts_the_party_hosts_it(client):
    _start(client, tab_id="tab-desktop")
    assert client.get("/party-host/status").json()["host_tab"] == "tab-desktop"


async def test_only_the_host_windows_snapshots_reach_the_guests(client):
    _start(client, tab_id="tab-phone")
    host = _snapshot(["a"])
    host["party_tab"] = "tab-phone"
    await _receive(host)
    # The same account open on the desktop, pushing its own view.
    other = _snapshot(["z"])
    other["party_tab"] = None
    await _receive(other)
    assert party.snapshot["current_song"]["title"] == "Title a"


def test_another_window_can_take_the_party_over(client):
    token = _start(client, tab_id="tab-desktop")
    resp = client.post("/party-host/claim", json={"tab_id": "tab-phone"})
    assert resp.status_code == 200
    # The same link, so nobody already there has to scan again.
    assert resp.json()["token"] == token
    # What the desktop's next status poll sees, and lets go on.
    assert client.get("/party-host/status").json()["host_tab"] == "tab-phone"


def test_nothing_to_take_over_without_a_party(client):
    assert client.post("/party-host/claim", json={"tab_id": "tab-phone"}).status_code == 404


def test_a_tab_id_is_an_id_and_nothing_else(client):
    _start(client)
    resp = client.post("/party-host/claim", json={"tab_id": "<script>"})
    assert resp.status_code == 422


def test_a_new_party_forgets_the_last_host(client):
    _start(client, tab_id="tab-desktop")
    client.post("/party-host/disable")
    _start(client)
    assert client.get("/party-host/status").json()["host_tab"] is None


def test_kicked_guest_loses_access(client, guest_client):
    token = _start(client)
    _join(guest_client, token)
    guest_id = client.get("/party-host/status").json()["guests"][0]["guest_id"]
    assert client.delete(f"/party-host/guests/{guest_id}").status_code == 200
    assert guest_client.get("/party/api/state").status_code == 401


# ── Rate limits ─────────────────────────────────────────────────────────────


def test_token_guessing_locks_out(client, guest_client):
    token = _start(client)
    attempts, _ = party_routes.JOIN_FAILURES_PER_IP
    for _ in range(attempts):
        assert _join(guest_client, "wrong").status_code == 401
    # Locked out now, even with the right token.
    assert _join(guest_client, token).status_code == 429


def test_wishes_are_rate_limited(client, guest_client, relay):
    token = _start(client)
    _join(guest_client, token)
    limit, _ = party_routes.WISHES
    for _ in range(limit):
        assert guest_client.post("/party/api/wishes", json={"song_id": "s1"}).status_code == 200
    assert guest_client.post("/party/api/wishes", json={"song_id": "s1"}).status_code == 429


# ── Input ───────────────────────────────────────────────────────────────────


def test_names_are_cleaned():
    assert clean_name("  Anna  ") == "Anna"
    assert clean_name("A\u202eB\x00C") == "ABC"  # no bidi override, no control chars
    assert clean_name("x" * 100) == "x" * 24
    assert clean_name("   ") is None


def test_join_requires_a_name(client, guest_client):
    token = _start(client)
    assert _join(guest_client, token, name="\u200b ").status_code == 400


def test_a_name_already_in_use_is_refused(client, guest_client):
    token = _start(client)
    assert _join(guest_client, token, "Anna").status_code == 200
    # A different guest, normalised the same way ("anna" is "Anna").
    other = TestClient(app, raise_server_exceptions=False)
    other.headers.update({"Origin": ORIGIN})
    assert _join(other, token, "anna").status_code == 409
    # A different name still gets in.
    assert _join(other, token, "Ben").status_code == 200


def test_ids_are_validated(client, guest_client, relay):
    token = _start(client)
    _join(guest_client, token)
    bad = guest_client.post("/party/api/wishes", json={"song_id": "../../rest/ping?x=1"})
    assert bad.status_code == 400
    assert relay["commands"] == []


def test_search_is_capped(client, guest_client, relay):
    token = _start(client)
    _join(guest_client, token)
    guest_client.get(f"/party/api/songs?search={'a' * 500}&limit=5000&offset=-4")
    _, payload = relay["queries"][0]
    assert len(payload["search"]) == 100
    assert payload["limit"] == 50
    assert payload["offset"] == 0


def test_writes_from_another_origin_are_refused(client, guest_client, relay):
    token = _start(client)
    _join(guest_client, token)
    resp = guest_client.post(
        "/party/api/wishes", json={"song_id": "s1"}, headers={"Origin": "https://evil.example"}
    )
    assert resp.status_code == 403
    assert relay["commands"] == []


def test_the_docker_nginx_keeps_the_port_in_host():
    # #114: nginx's $host drops the port, so a guest on http://<ip>:7070
    # sent an Origin that never matched Host and every join got a 403.
    template = (Path(__file__).parents[2] / "ng.conf.template").read_text()
    assert "proxy_set_header Host $http_host;" in template
    assert "proxy_set_header Host $host;" not in template


# ── What a guest can make the renderer do ───────────────────────────────────


def test_a_wish_is_the_only_command_it_sends(client, guest_client, relay):
    token = _start(client, max_pending_per_guest=2)
    _join(guest_client, token)
    assert guest_client.post("/party/api/wishes", json={"song_id": "s1"}).status_code == 200
    [(command_type, payload)] = relay["commands"]
    assert command_type == "party-wish"
    assert payload["songId"] == "s1"
    assert payload["guestName"] == "Anna"
    assert payload["maxPending"] == 2
    assert payload["guestId"]


def test_guests_cannot_reach_the_remote_command_relay(client, guest_client, relay):
    token = _start(client)
    _join(guest_client, token)
    for body in ({"type": "next"}, {"type": "seek", "payload": {"position": 0}}):
        assert guest_client.post("/remote/command", json=body).status_code in (401, 404)
        assert guest_client.post("/party/api/command", json=body).status_code == 404
    assert relay["commands"] == []


def test_renderer_refusals_reach_the_guest_as_such(client, guest_client, relay):
    token = _start(client)
    _join(guest_client, token)
    relay["answers"]["party-wish"] = "limit"
    assert guest_client.post("/party/api/wishes", json={"song_id": "s1"}).status_code == 409
    relay["answers"]["party-wish"] = "radio"
    resp = guest_client.post("/party/api/wishes", json={"song_id": "s1"})
    assert (resp.status_code, resp.json()["detail"]) == (409, "radio")
    relay["answers"]["party-withdraw"] = "forbidden"
    assert guest_client.delete("/party/api/wishes/r1").status_code == 403


def test_withdraw_names_the_guest(client, guest_client, relay):
    token = _start(client)
    _join(guest_client, token)
    guest_client.delete("/party/api/wishes/r1")
    [(command_type, payload)] = relay["commands"]
    assert command_type == "party-withdraw"
    assert payload["requestId"] == "r1"
    assert payload["guestId"]


# ── Skip votes ──────────────────────────────────────────────────────────────


def _guests(token, names):
    clients = []
    for name in names:
        c = TestClient(app, raise_server_exceptions=False)
        c.headers.update({"Origin": ORIGIN})
        assert _join(c, token, name).status_code == 200
        clients.append(c)
    return clients


def _connect(*guest_clients):
    """What an open event stream counts as - streaming one for real would
    never end (see test_remote.py's module docstring)."""
    for c in guest_clients:
        sid = c.cookies.get("beacon_party")
        party.streams[party.sessions[sid].guest_id] = 1


def test_one_guest_alone_can_skip_at_a_third(client, relay):
    """1/3 of one guest rounds up to one vote - the share is what the host
    chose, with nothing added on top."""
    token = _start(client, skip_ratio=1 / 3)
    _update(_snapshot(["a", "b"]))
    [anna] = _guests(token, ["Anna"])
    _connect(anna)
    assert party.skip_needed() == 1
    assert anna.post("/party/api/skip").status_code == 200
    assert relay["commands"] == [("next", {})]


def test_a_voter_counts_once(client, relay):
    token = _start(client, skip_ratio=1.0)
    _update(_snapshot(["a", "b"]))
    anna, ben = _guests(token, ["Anna", "Ben"])
    _connect(anna, ben)
    assert anna.post("/party/api/skip").status_code == 200
    assert anna.post("/party/api/skip").status_code == 200
    assert relay["commands"] == []
    assert ben.post("/party/api/skip").status_code == 200
    assert relay["commands"] == [("next", {})]


def test_skip_threshold_follows_connected_guests(client, relay):
    token = _start(client, skip_ratio=0.5)
    _update(_snapshot(["a", "b"]))
    guests = _guests(token, ["A", "B", "C", "D", "E", "F"])
    _connect(*guests)
    assert party.skip_needed() == 3
    for g in guests[:2]:
        g.post("/party/api/skip")
    assert relay["commands"] == []
    guests[2].post("/party/api/skip")
    assert relay["commands"] == [("next", {})]


@pytest.mark.parametrize(
    ("changes", "possible"),
    [
        ({}, True),
        ({"playing": False}, False),  # a skip would start the music again
        ({"queue_index": 1}, False),  # the last song
        ({"queue_index": 1, "repeat": "all"}, True),
        ({"queue_index": 1, "autoplay": True}, True),
    ],
)
def test_a_skip_needs_music_playing_and_a_next_song(client, relay, changes, possible):
    token = _start(client)
    _update({**_snapshot(["a", "b"]), **changes})
    [anna] = _guests(token, ["Anna"])
    _connect(anna)
    assert anna.get("/party/api/state").json()["skip"]["enabled"] is possible
    assert anna.post("/party/api/skip").status_code == (200 if possible else 409)
    assert relay["commands"] == ([("next", {})] if possible else [])


@pytest.mark.parametrize("how", ["leave", "kick"])
def test_the_votes_left_may_be_enough_once_a_guest_goes(client, relay, how):
    token = _start(client, skip_ratio=1.0)
    _update(_snapshot(["a", "b"]))
    anna, ben = _guests(token, ["Anna", "Ben"])
    _connect(anna, ben)
    anna.post("/party/api/skip")
    assert relay["commands"] == []
    if how == "leave":
        ben.post("/party/api/leave")
    else:
        sid = ben.cookies.get("beacon_party")
        client.delete(f"/party-host/guests/{party.sessions[sid].guest_id}")
    assert relay["commands"] == [("next", {})]


async def test_closing_the_page_recounts_the_votes_after_a_while(client, relay, monkeypatch):
    monkeypatch.setattr(party_routes, "RECOUNT_SECONDS", 0)
    token = _start(client, skip_ratio=1.0)
    _update(_snapshot(["a", "b"]))
    anna, ben = _guests(token, ["Anna", "Ben"])
    _connect(anna, ben)
    anna.post("/party/api/skip")
    party.streams.pop(party.sessions[ben.cookies.get("beacon_party")].guest_id)
    await party_routes._page_closed()
    assert relay["commands"] == [("next", {})]


async def test_votes_of_guests_who_are_gone_skip_nothing(client, relay, monkeypatch):
    """Everybody's phone locked: nobody is left who wants the skip."""
    monkeypatch.setattr(party_routes, "RECOUNT_SECONDS", 0)
    token = _start(client, skip_ratio=1.0)
    _update(_snapshot(["a", "b"]))
    anna, ben = _guests(token, ["Anna", "Ben"])
    _connect(anna, ben)
    anna.post("/party/api/skip")
    party.streams.clear()
    await party_routes._page_closed()
    assert relay["commands"] == []


def test_votes_reset_when_the_song_changes(client, relay):
    token = _start(client)
    _update(_snapshot(["a", "b"]))
    anna, ben, cleo = _guests(token, ["Anna", "Ben", "Cleo"])
    _connect(anna, ben, cleo)
    anna.post("/party/api/skip")
    _update(_snapshot(["a", "b"], index=1))
    assert party.skip_votes == set()


def test_skip_off_when_ratio_is_zero(client, guest_client, relay):
    token = _start(client, skip_ratio=0)
    _update(_snapshot(["a"]))
    _join(guest_client, token)
    assert guest_client.post("/party/api/skip").status_code == 409


def test_withdrawn_vote_no_longer_counts(client, relay):
    token = _start(client, skip_ratio=1.0)
    _update(_snapshot(["a", "b"]))
    anna, ben = _guests(token, ["Anna", "Ben"])
    _connect(anna, ben)
    anna.post("/party/api/skip")
    anna.delete("/party/api/skip")
    ben.post("/party/api/skip")
    assert relay["commands"] == []


# ── What a guest gets to see ────────────────────────────────────────────────


def test_snapshot_is_filtered(client, guest_client):
    token = _start(client)
    requests = {"1": {"id": "r1", "guest_id": "someone-else", "guest_name": "Ben"}}
    _update(_snapshot(["a", "b", "c"], index=0, requests=requests))
    _join(guest_client, token)
    body = guest_client.get("/party/api/state").json()
    text = str(body)
    for leaked in ("host-session", "Living room", "volume", "stream_info", "someone-else"):
        assert leaked not in text
    assert "/remote/" not in text
    assert [s["id"] for s in body["upcoming"]] == ["b", "c"]
    assert body["upcoming"][0]["request"] == {"name": "Ben", "mine": False}


def test_own_requests_are_marked_and_counted(client, guest_client):
    token = _start(client, max_pending_per_guest=3)
    _join(guest_client, token)
    sid = guest_client.cookies.get("beacon_party")
    me = party.sessions[sid].guest_id
    requests = {
        "1": {"id": "r1", "guest_id": me, "guest_name": "Anna"},
        "2": {"id": "r2", "guest_id": "other", "guest_name": "Ben"},
    }
    _update(_snapshot(["a", "b", "c"], requests=requests))
    body = guest_client.get("/party/api/state").json()
    assert body["upcoming"][0]["request"] == {"name": "Anna", "mine": True, "id": "r1"}
    assert "id" not in body["upcoming"][1]["request"]
    assert body["limits"] == {"max_pending": 3, "pending": 1}


def test_radio_hides_the_current_song_and_skip(client, guest_client):
    token = _start(client)
    snapshot = _snapshot(["a"])
    snapshot["radio"] = {
        "name": "Station",
        "stream_url": "http://secret.example/stream",
        "home_page_url": "https://station.example",
        "favicon_hint": "https://station.example/logo.png",
        "now_playing": "Artist - Title",
    }
    _update(snapshot)
    _join(guest_client, token)
    body = guest_client.get("/party/api/state").json()
    assert body["radio"]["name"] == "Station"
    assert body["radio"]["now_playing"] == "Artist - Title"
    assert body["radio"]["logo"].startswith("/party/api/radio-logo?k=")
    assert "example" not in str(body)
    assert body["skip"]["enabled"] is False
    assert guest_client.post("/party/api/skip").status_code == 409


def _radio_snapshot(homepage="https://station.example", hint=""):
    snapshot = _snapshot([])
    snapshot["radio"] = {"name": "Station", "home_page_url": homepage, "favicon_hint": hint}
    return snapshot


def test_radio_logo_changes_url_per_station(client):
    _start(client)
    _update(_radio_snapshot("https://one.example"))
    first = party.snapshot["radio"]["logo"]
    _update(_radio_snapshot("https://two.example"))
    assert party.snapshot["radio"]["logo"] != first


@pytest.fixture
def favicon_lookups(monkeypatch):
    asked = []

    async def fake_favicon(url, min_size, hint):
        asked.append((url, min_size, hint))
        return Response(content=b"png-bytes", media_type="image/png")

    monkeypatch.setattr(party_routes, "radio_favicon", fake_favicon)
    return asked


def test_radio_logo_is_the_hosts_station_as_bytes(client, guest_client, favicon_lookups):
    token = _start(client)
    _update(_radio_snapshot(hint="https://station.example/logo.png"))
    _join(guest_client, token)
    resp = guest_client.get(party.snapshot["radio"]["logo"])
    assert resp.status_code == 200
    assert resp.content == b"png-bytes"
    assert favicon_lookups == [
        (
            "https://station.example",
            party_routes.RADIO_LOGO_SIZE,
            "https://station.example/logo.png",
        )
    ]


def test_radio_logo_is_gone_once_the_station_stops(client, guest_client, favicon_lookups):
    token = _start(client)
    _update(_radio_snapshot())
    _update(_snapshot(["a"]))
    _join(guest_client, token)
    assert guest_client.get("/party/api/radio-logo?k=x").status_code == 404


def test_radio_logo_requires_a_guest(client, guest_client):
    _start(client)
    _update(_radio_snapshot())
    assert guest_client.get("/party/api/radio-logo?k=x").status_code == 401


# ── Cover art ───────────────────────────────────────────────────────────────


@pytest.fixture
def subsonic_cover(default_session, monkeypatch):
    default_session.media = SubsonicClient(
        "http://navidrome.example:4533", user="alice", password="secret"
    )

    async def fake_get(url, **kwargs):
        response = type("R", (), {})()
        response.status_code = 200
        response.headers = {"content-type": "image/jpeg"}
        response.content = b"jpeg-bytes"
        return response

    fake_client = type("C", (), {"get": staticmethod(fake_get)})()
    monkeypatch.setattr(coverart_module, "_get_subsonic_client", lambda: fake_client)
    coverart_module._reset_cache()
    yield default_session
    coverart_module._reset_cache()


def test_cover_is_served_as_bytes_for_shown_artwork(client, guest_client, subsonic_cover):
    token = _start(client)
    _update(_snapshot(["a"], session_id=subsonic_cover.session_id))
    _join(guest_client, token)
    resp = guest_client.get("/party/api/cover?id=cov-a", follow_redirects=False)
    assert resp.status_code == 200
    assert resp.content == b"jpeg-bytes"
    assert "location" not in resp.headers


def test_cover_refuses_artwork_never_shown(client, guest_client, subsonic_cover):
    token = _start(client)
    _update(_snapshot(["a"], session_id=subsonic_cover.session_id))
    _join(guest_client, token)
    assert guest_client.get("/party/api/cover?id=cov-zzz").status_code == 404


def test_cover_requires_a_guest(client, guest_client, subsonic_cover):
    _start(client)
    _update(_snapshot(["a"], session_id=subsonic_cover.session_id))
    assert guest_client.get("/party/api/cover?id=cov-a").status_code == 401


# ── Page and headers ────────────────────────────────────────────────────────


def test_page_is_served_with_security_headers(client, guest_client):
    _start(client)
    resp = guest_client.get("/party/")
    assert resp.status_code == 200
    assert "text/html" in resp.headers["content-type"]
    csp = resp.headers["content-security-policy"]
    assert "script-src 'self'" in csp and "unsafe-inline" not in csp
    assert resp.headers["x-frame-options"] == "DENY"
    assert resp.headers["referrer-policy"] == "no-referrer"
    assert resp.headers["x-content-type-options"] == "nosniff"


def test_error_answers_carry_the_headers_too(guest_client):
    resp = guest_client.get("/party/api/state")
    assert resp.status_code == 404
    assert resp.headers["x-frame-options"] == "DENY"


def test_no_cors_under_party(client, guest_client):
    _start(client)
    resp = guest_client.get("/party/", headers={"Origin": "http://localhost:5173"})
    assert "access-control-allow-origin" not in resp.headers


def test_page_assets_and_shared_icons_are_served(client, guest_client):
    _start(client)
    assert guest_client.get("/party/assets/index-abc.js").status_code == 200
    assert guest_client.get("/party/icon-192.png").status_code == 200


def test_page_carries_a_fresh_nonce_its_csp_allows(client, guest_client):
    """Vuetify's theme <style> is the one inline style allowed, by nonce."""
    _start(client)
    first = guest_client.get("/party/")
    second = guest_client.get("/party/")
    nonce = re.search(r'content="([^"]+)"', first.text).group(1)
    assert nonce != "__CSP_NONCE__"
    assert f"style-src 'self' 'nonce-{nonce}'" in first.headers["content-security-policy"]
    assert nonce not in second.text  # never reused
    assert first.headers["cache-control"] == "no-store"
    assert "unsafe-inline" not in first.headers["content-security-policy"]


def test_deep_links_get_the_page(client, guest_client):
    _start(client)
    assert "Beacon Party" in guest_client.get("/party/queue").text


@pytest.mark.parametrize(
    "path",
    [
        "app.js",
        "sw.js",
        "js/router.js",
        "fonts/materialdesignicons-webfont.woff2",
        "fonts/mdi.css",
        "..%2Fremote%2Fapp.js",
        "%2e%2e/main.py",
        "api/nope",
    ],
)
def test_nothing_else_is_reachable(client, guest_client, path):
    _start(client)
    resp = guest_client.get(f"/party/{path}")
    assert resp.status_code == 404 or "Beacon Party" in resp.text


def test_party_settings_default():
    assert Settings().max_pending_per_guest == 3


def test_open_streams_are_capped_per_guest(client, guest_client):
    token = _start(client)
    _join(guest_client, token)
    (guest,) = party.sessions.values()
    party.streams[guest.guest_id] = party_routes.MAX_STREAMS_PER_GUEST
    assert guest_client.get("/party/api/events").status_code == 429


def test_open_streams_are_capped_in_total(client, guest_client):
    token = _start(client)
    _join(guest_client, token)
    party.streams["someone-else"] = party_routes.MAX_STREAMS_TOTAL
    assert guest_client.get("/party/api/events").status_code == 429


def test_the_current_song_names_who_wished_for_it(client, guest_client):
    token = _start(client)
    requests = {"0": {"id": "r1", "guest_id": "someone", "guest_name": "Ben"}}
    _update(_snapshot(["a", "b"], index=0, requests=requests))
    _join(guest_client, token)
    current = guest_client.get("/party/api/state").json()["current_song"]
    assert current["wished_by"] == "Ben"
    assert "someone" not in str(current)


# ── Live updates ────────────────────────────────────────────────────────────
# Driven through the generator directly, as test_remote.py does: a real
# stream never ends on its own.


async def _time_out(coro, timeout):
    coro.close()
    raise TimeoutError()


def _events_request(sid: str):
    from starlette.requests import Request

    return Request(
        {
            "type": "http",
            "method": "GET",
            "path": "/party/api/events",
            "headers": [(b"cookie", f"beacon_party={sid}".encode())],
            "client": ("203.0.113.5", 1234),
            "query_string": b"",
        }
    )


async def _open_stream():
    party.enable()
    sid, guest = party.join("Anna", "203.0.113.5")
    resp = await party_routes.guest_events(_events_request(sid), guest)
    gen = resp.body_iterator
    await gen.__anext__()  # retry
    first = await gen.__anext__()
    return guest, gen, first


async def test_events_open_with_the_guests_own_view():
    guest, gen, first = await _open_stream()
    try:
        assert '"me": {"name": "Anna"}' in first
        assert party.streams[guest.guest_id] == 1
    finally:
        await gen.aclose()
    assert guest.guest_id not in party.streams


async def test_guests_sharing_an_address_each_get_their_streams():
    # An office or a venue: every guest arrives from the same address.
    party.enable()
    for name in ("Ben", "Cleo"):
        _, other = party.join(name, "203.0.113.5")
        party.streams[other.guest_id] = party_routes.MAX_STREAMS_PER_GUEST
    sid, guest = party.join("Anna", "203.0.113.5")
    resp = await party_routes.guest_events(_events_request(sid), guest)
    gen = resp.body_iterator
    try:
        await gen.__anext__()  # retry
        assert '"me": {"name": "Anna"}' in await gen.__anext__()
    finally:
        await gen.aclose()


async def test_events_end_when_the_guest_is_removed():
    guest, gen, _ = await _open_stream()
    try:
        party.kick(guest.guest_id)
        await party.broadcast()
        assert await gen.__anext__() == 'data: {"ended": true}\n\n'
        with pytest.raises(StopAsyncIteration):
            await gen.__anext__()
    finally:
        await gen.aclose()


async def test_events_end_when_the_party_runs_out_of_time():
    from unittest.mock import patch

    _, gen, _ = await _open_stream()
    try:
        party.expires_at = time.time() - 1
        with patch("routes.party.asyncio.wait_for", _time_out):
            assert await gen.__anext__() == 'data: {"ended": true}\n\n'
    finally:
        await gen.aclose()


async def test_events_heartbeat_while_the_party_runs():
    from unittest.mock import patch

    _, gen, _ = await _open_stream()
    try:
        with patch("routes.party.asyncio.wait_for", _time_out):
            assert await gen.__anext__() == ": heartbeat\n\n"
    finally:
        await gen.aclose()


# ── Playback timing ─────────────────────────────────────────────────────────


def test_guests_hear_about_a_seek_but_not_about_every_tick(client):
    _start(client)
    _update(_snapshot(["a"]))
    before = party.snapshot
    ticking = dict(_snapshot(["a"]), position=before["position"] + 0.3)
    _update(ticking)
    assert not party._worth_telling(before, party.snapshot)
    seeked = dict(_snapshot(["a"]), position=before["position"] + 60)
    _update(seeked)
    assert party._worth_telling(before, party.snapshot)


def test_anything_but_the_position_is_worth_telling(client):
    _start(client)
    _update(_snapshot(["a", "b"]))
    before = party.snapshot
    _update(_snapshot(["a", "b"], index=1))
    assert party._worth_telling(before, party.snapshot)


def test_snapshot_says_whether_it_casts_but_not_where(client, guest_client):
    token = _start(client)
    _update(_snapshot(["a"]))
    _join(guest_client, token)
    body = guest_client.get("/party/api/state").json()
    assert body["casting"] is True
    assert "Living room" not in str(body)
    assert body["duration"] == 0 or isinstance(body["duration"], float)


# ── Lyrics and backdrop ─────────────────────────────────────────────────────


def test_lyrics_are_the_hosts_and_only_for_the_playing_song(client, guest_client):
    token = _start(client)
    _update(_snapshot(["a", "b"]))
    lines = [{"time": 1.0, "text": "First"}, {"time": 3.0, "text": "Second"}]
    assert (
        client.post(
            "/party-host/lyrics",
            json={"song_id": "a", "synced": True, "offset": 0.4, "lines": lines},
        ).status_code
        == 200
    )
    _join(guest_client, token)
    body = guest_client.get("/party/api/lyrics").json()
    assert body["lines"] == lines and body["offset"] == 0.4 and body["synced"] is True
    _update(_snapshot(["a", "b"], index=1))
    assert guest_client.get("/party/api/lyrics").json()["lines"] == []


def test_guests_cannot_push_lyrics(client, guest_client):
    token = _start(client)
    _join(guest_client, token)
    resp = guest_client.post("/party-host/lyrics", json={"song_id": "a", "lines": []})
    assert resp.status_code == 401


def _words_kept(words, text="Hello, it's me"):
    party.set_lyrics("a", True, 0, [{"time": 6, "text": text, "words": words}])
    [line] = party.lyrics["lines"]
    assert line["text"] == text[:500]
    return line.get("words")


def test_word_times_reach_the_guests(client, guest_client):
    token = _start(client)
    _update(_snapshot(["a"]))
    _join(guest_client, token)
    words = [{"from": 0, "time": 6.05}, {"from": 7, "time": 9}]
    lines = [
        {"time": 6, "text": "Hello, you", "words": words, "ends": 11.5},
        {"time": 10, "text": "No"},
    ]
    client.post("/party-host/lyrics", json={"song_id": "a", "synced": True, "lines": lines})
    assert guest_client.get("/party/api/lyrics").json()["lines"] == lines


@pytest.mark.parametrize("bad", [5, "9", None, True, float("nan"), float("inf"), 10**400])
def test_an_end_that_cannot_be_right_leaves_the_word_times(client, bad):
    line = {"time": 6, "text": "Oh", "words": [{"from": 0, "time": 6}], "ends": bad}
    party.set_lyrics("a", True, 0, [line])
    assert party.lyrics["lines"] == [{k: line[k] for k in ("time", "text", "words")}]


@pytest.mark.parametrize(
    "bad",
    [
        {"from": 14, "time": 9},
        {"from": 3, "time": 9},
        {"from": -1, "time": 9},
        {"from": "7", "time": 9},
        {"from": True, "time": 9},
        {"from": 7, "time": "9"},
        {"from": 7, "time": None},
        {"from": 7, "time": float("nan")},
        {"from": 7, "time": float("inf")},
        {"from": 7, "time": 10**400},
        {"from": 7, "time": -1},
        "word",
    ],
)
def test_one_bad_word_time_drops_them_but_not_the_line(client, bad):
    assert _words_kept([{"from": 3, "time": 6}, bad]) is None


def test_word_times_are_bounded(client):
    many = [{"from": i, "time": 6} for i in range(201)]
    assert len(_words_kept(many[:200], "x" * 300)) == 200
    assert _words_kept(many, "x" * 300) is None
    # Beyond where the text is cut off.
    assert _words_kept([{"from": 499, "time": 6}], "x" * 600)
    assert _words_kept([{"from": 500, "time": 6}], "x" * 600) is None
    assert _words_kept("no list") is None
    # Counted as the host's JavaScript does.
    assert _words_kept([{"from": 3, "time": 6}], "\U0001f3b5 a")


def test_lyrics_are_bounded(client):
    _start(client)
    party.set_lyrics("a", True, 0, [{"time": i, "text": "x" * 5000} for i in range(5000)])
    assert len(party.lyrics["lines"]) == 2000
    assert len(party.lyrics["lines"][0]["text"]) == 500


def test_backdrop_is_only_the_hosts_image(client, guest_client, monkeypatch):
    token = _start(client)
    snapshot = _snapshot(["a"])
    snapshot["party_backdrop"] = "https://assets.fanart.tv/fanart/music/x/bg.jpg"
    _update(snapshot)
    _join(guest_client, token)
    asked = []
    monkeypatch.setattr("core.fanart.get_cached_image", lambda url: asked.append(url) or b"jpeg")
    resp = guest_client.get("/party/api/backdrop?url=https://evil.example/x.jpg")
    assert resp.status_code == 200 and resp.content == b"jpeg"
    assert asked == ["https://assets.fanart.tv/fanart/music/x/bg.jpg"]
    assert guest_client.get("/party/api/state").json()["backdrop"] is True


def test_no_backdrop_without_one_from_the_host(client, guest_client):
    token = _start(client)
    _update(_snapshot(["a"]))
    _join(guest_client, token)
    assert guest_client.get("/party/api/backdrop").status_code == 404


# ── While the host casts ────────────────────────────────────────────────────


class _Speaker(BaseDelivery):
    """A cast target that is never reached for: the app shutting down at the
    end of a test stops whatever is still casting, and a real Chromecast
    would go looking for a device on the network."""

    async def play(self, *args, **kwargs) -> None:
        pass

    async def stop(self) -> None:
        pass


async def _until(done) -> None:
    async with asyncio.timeout(5):
        while not done():
            await asyncio.sleep(0.005)


def _cast(session, queue_ids, index=0):
    """The host's session casting `queue_ids` at `index`, as connect holds it
    after a /play: ids only, the current track with its metadata."""
    st = session.state
    st.active_delivery = _Speaker("TV")
    st.queue = list(queue_ids)
    st.queue_index = index
    song_id = queue_ids[index]
    st.current_track = Track(
        id=song_id, title=f"Title {song_id}", artist="Artist", duration=200, album="Album"
    )
    st.is_streaming = True


def _titles(state: dict) -> tuple[str | None, list[str]]:
    current = state["current_song"]
    return (current["title"] if current else None, [s["title"] for s in state["upcoming"]])


def test_the_party_outlives_a_sleeping_window_while_the_host_casts(client, default_session):
    _start(client)
    _update(_snapshot(["a", "b"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b"])
    remote.last_keepalive = time.time() - KEEPALIVE_TIMEOUT - 1
    assert party.is_stale() is False
    # The cast ends while the window still sleeps: nobody is left to answer.
    default_session.state.active_delivery = None
    assert party.is_stale() is True


def test_a_station_cast_still_needs_the_window(client, default_session):
    _start(client)
    _update(_snapshot(["a"], session_id=default_session.session_id))
    _cast(default_session, ["a"])
    default_session.state.radio_info = {"url": "http://station.example/live"}
    remote.last_keepalive = time.time() - KEEPALIVE_TIMEOUT - 1
    assert party.is_stale() is True


def test_guests_follow_the_cast_while_the_window_sleeps(client, guest_client, default_session):
    token = _start(client)
    _update(_snapshot(["a", "b", "c"], session_id=default_session.session_id))
    _join(guest_client, token)
    # The speaker moved on to b on its own; the window never said so.
    _cast(default_session, ["a", "b", "c"], index=1)
    party.rebuild()
    body = guest_client.get("/party/api/state").json()
    assert _titles(body) == ("Title b", ["Title c"])
    assert body["casting"] is True


def test_a_pause_at_the_speaker_reaches_the_guests(client, default_session):
    _start(client)
    _update(_snapshot(["a", "b"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b"])
    default_session.state.clock.pause(42.0)
    party.rebuild()
    assert party.snapshot["playing"] is False


def test_a_song_the_window_never_showed_is_left_out(client, default_session):
    _start(client)
    _update(_snapshot(["a", "b"], session_id=default_session.session_id))
    # An autoplay top-up made while the window slept: only its id is known.
    _cast(default_session, ["a", "b", "z"])
    party.rebuild()
    assert _titles(party.snapshot) == ("Title a", ["Title b"])


def test_a_wish_follows_its_song_when_the_cast_queue_changes(client, default_session):
    _start(client)
    requests = {"2": {"id": "r1", "guest_id": "g1", "guest_name": "Anna"}}
    snapshot = _snapshot(["a", "b", "c"], requests=requests, session_id=default_session.session_id)
    _update(snapshot)
    _cast(default_session, ["a", "b", "c"], index=1)
    party.rebuild()
    assert party.snapshot["upcoming"][0]["request"]["name"] == "Anna"
    # The host moved things around in the app: Anna's wish is still c, and
    # the song now at its old place is nobody's.
    default_session.state.queue = ["a", "b", "a", "c"]
    party.rebuild()
    upcoming = party.snapshot["upcoming"]
    assert [entry["title"] for entry in upcoming] == ["Title a", "Title c"]
    assert "request" not in upcoming[0]
    assert upcoming[1]["request"]["name"] == "Anna"


def test_background_and_lyrics_only_for_the_song_the_window_knew(client, default_session):
    _start(client)
    snapshot = _snapshot(["a", "b"], session_id=default_session.session_id)
    snapshot["party_backdrop"] = "https://assets.fanart.tv/a.jpg"
    snapshot["party_lyrics_key"] = "a:lrclib"
    _update(snapshot)
    _cast(default_session, ["a", "b"])
    party.rebuild()
    assert party.snapshot["backdrop"] is True
    assert party.snapshot["lyrics_key"] == "a:lrclib"
    # Next song, window asleep: its artist's picture and lyrics are unknown.
    _cast(default_session, ["a", "b"], index=1)
    party.rebuild()
    assert party.snapshot["backdrop"] is False
    assert party.snapshot["lyrics_key"] is None


async def test_connect_looks_up_the_lyrics_a_sleeping_window_never_named(
    client, guest_client, default_session, monkeypatch
):
    token = _start(client)
    _update(_snapshot(["a", "b"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b"], index=1)
    _join(guest_client, token)
    asked = []

    async def fake_auto(song, sources):
        asked.append(song["title"])
        return {"synced": True, "lines": [{"time": 1.0, "text": "Found by connect"}]}

    monkeypatch.setattr(lyrics_lookup, "auto_for_party", fake_auto)
    party.rebuild()
    await asyncio.sleep(0.05)
    # The window never named b; guests still get connect's own match.
    assert asked == ["Title b"]
    body = guest_client.get("/party/api/lyrics").json()
    assert body["lines"] == [{"time": 1.0, "text": "Found by connect"}]
    assert body["offset"] == 0.0
    state = guest_client.get("/party/api/state").json()
    assert state["lyrics_key"] == "b:connect"


async def test_connect_asks_no_service_the_host_switched_off(
    client, guest_client, default_session, monkeypatch
):
    host = ("subsonic", "https://music.example", "alice")
    default_session.settings_identity = host
    account_settings.save(*host, {"lyricsProviders": ["NetEase"], "fanartEnabled": False})
    token = _start(client)
    _update(_snapshot(["a", "b"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b"], index=1)
    _join(guest_client, token)
    lyrics = AsyncMock(return_value=None)
    art = AsyncMock(return_value=None)
    monkeypatch.setattr(lyrics_lookup, "auto_for_party", lyrics)
    monkeypatch.setattr(fanart_module, "get_artist_art", art)
    party.rebuild()
    await asyncio.sleep(0.05)
    assert lyrics.await_args.args[1] == [LyricSource.NETEASE]
    art.assert_not_awaited()


async def test_connect_finds_the_lyrics_the_host_picked_with_their_timing(
    client, guest_client, default_session, monkeypatch
):
    default_session.account_username = "alice"
    token = _start(client)
    _update(_snapshot(["a", "b"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b"], index=1)
    _join(guest_client, token)
    account = session_account(default_session)
    lyrics_sheets.save(account, {"b": {"source": "NetEase", "id": "9", "picked": True}})
    lyrics_offsets.save(account, {"b": 0.4})
    sheet = AsyncMock(return_value="[00:01.00]picked")
    monkeypatch.setattr(lyrics_lookup, "by_remote_id", sheet)
    party.rebuild()
    await asyncio.sleep(0.05)
    body = guest_client.get("/party/api/lyrics").json()
    assert (body["lines"], body["offset"]) == ([{"time": 1.0, "text": "picked"}], 0.4)


async def test_connect_finds_no_lyrics_for_a_song_the_host_turned_them_off_for(
    client, default_session, monkeypatch
):
    default_session.account_username = "alice"
    _start(client)
    _update(_snapshot(["a", "b"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b"], index=1)
    none = {**lyrics_sheets.NONE, "picked": True}
    lyrics_sheets.save(session_account(default_session), {"b": none})
    lyrics = AsyncMock(return_value=None)
    monkeypatch.setattr(lyrics_lookup, "auto_for_party", lyrics)
    party.rebuild()
    await asyncio.sleep(0.05)
    lyrics.assert_not_awaited()
    assert "b" in party._lyrics_looked_up


async def test_connect_looks_up_a_song_once(client, default_session, monkeypatch):
    _start(client)
    _update(_snapshot(["a"], session_id=default_session.session_id))
    _cast(default_session, ["a"])
    asked = []

    async def fake_auto(song, sources):
        asked.append(song["title"])
        return {"synced": True, "lines": [{"time": 1.0, "text": "x"}]}

    monkeypatch.setattr(lyrics_lookup, "auto_for_party", fake_auto)
    for _ in range(3):
        party.rebuild()
        await asyncio.sleep(0.05)
    assert asked == ["Title a"]


async def test_connect_looks_up_the_background_a_sleeping_window_never_named(
    client, guest_client, default_session, monkeypatch
):
    token = _start(client)
    _update(_snapshot(["a", "b"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b"], index=1)
    _join(guest_client, token)
    asked = []
    urls = [
        "https://assets.fanart.tv/fanart/music/x/bg1.jpg",
        "https://assets.fanart.tv/fanart/music/x/bg2.jpg",
    ]

    async def fake_art(artist):
        asked.append(artist)
        return {"background": urls[0], "backgrounds": urls}

    monkeypatch.setattr(fanart_module, "get_artist_art", fake_art)
    party.rebuild()
    await asyncio.sleep(0.05)
    assert asked == ["Artist"]
    state = guest_client.get("/party/api/state").json()
    assert state["backdrop"] is True
    assert state["backdrop_count"] == 2
    assert state["backdrop_index"] == 0


def test_local_playback_still_comes_from_the_window(client, default_session):
    _start(client)
    _update(_snapshot(["a", "b", "c"], index=1, session_id=default_session.session_id))
    assert _titles(party.snapshot) == ("Title b", ["Title c"])


async def test_guests_hear_of_the_next_track_without_the_window(default_session):
    party.enable()
    await _receive(_snapshot(["a", "b", "c"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b", "c"])
    guest_updates = party.event_bus.subscribe()
    await asyncio.sleep(0.05)
    _cast(default_session, ["a", "b", "c"], index=1)
    await default_session.event_bus.broadcast({"current_song_index": 1})
    update = await asyncio.wait_for(guest_updates.get(), timeout=1)
    assert update == {"kind": "update"}
    assert _titles(party.snapshot)[0] == "Title b"
    party.disable()
    await asyncio.sleep(0)
    assert default_session.event_bus.subscriber_count == 0


@pytest.fixture
def server_library(default_session, monkeypatch):
    """The host's media server answering search3/getAlbum/getSong."""
    found = {
        "id": "s9",
        "title": "Found",
        "artist": "Artist",
        "album": "Album",
        "duration": 180,
        "coverArt": "cov-s9",
    }

    def fake_get(endpoint, **params):
        if endpoint == "getAlbum.view":
            return {"album": {"id": "al9", "name": "Album", "artist": "Artist", "song": [found]}}
        return {"searchResult3": {"song": [found], "album": [{"id": "al9", "name": "Album"}]}}

    monkeypatch.setattr(default_session.media, "_get", fake_get)
    return default_session


def test_search_works_with_the_window_asleep_while_casting(client, guest_client, server_library):
    token = _start(client)
    _update(_snapshot(["a", "b"], session_id=server_library.session_id))
    _join(guest_client, token)
    _cast(server_library, ["a", "b"])
    remote.renderer_connected = False  # the host's phone is locked
    resp = guest_client.get("/party/api/songs?search=found")
    assert resp.status_code == 200
    assert [s["title"] for s in resp.json()["items"]] == ["Found"]
    assert guest_client.get("/party/api/albums?search=album").status_code == 200
    album = guest_client.get("/party/api/albums/al9").json()
    assert [s["title"] for s in album["songs"]] == ["Found"]


def test_without_a_cast_search_still_asks_the_window(client, guest_client, server_library):
    token = _start(client)
    _update(_snapshot(["a"], session_id=server_library.session_id))
    _join(guest_client, token)
    remote.renderer_connected = False
    assert guest_client.get("/party/api/songs?search=found").status_code == 503


def test_a_music_server_that_fails_is_reported_as_such(
    client, guest_client, default_session, monkeypatch
):
    token = _start(client)
    _update(_snapshot(["a"], session_id=default_session.session_id))
    _join(guest_client, token)
    _cast(default_session, ["a"])

    def failing(endpoint, **params):
        raise RuntimeError("connection refused")

    monkeypatch.setattr(default_session.media, "_get", failing)
    resp = guest_client.get("/party/api/songs?search=x")
    assert resp.status_code == 503
    assert "connection refused" not in resp.text


def test_a_song_found_by_a_guest_is_known_once_it_is_queued(client, guest_client, server_library):
    token = _start(client)
    _update(_snapshot(["a"], session_id=server_library.session_id))
    _join(guest_client, token)
    _cast(server_library, ["a"])
    guest_client.get("/party/api/songs?search=found")
    server_library.state.queue = ["a", "s9"]
    party.rebuild()
    assert _titles(party.snapshot)[1] == ["Found"]


async def test_a_queue_song_nobody_named_is_looked_up(default_session, monkeypatch):
    asked = []

    def get_track(song_id):
        asked.append(song_id)
        return Track(id=song_id, title=f"Looked up {song_id}", artist="Artist", duration=100)

    monkeypatch.setattr(default_session.media, "get_track", get_track)
    party.enable()
    _update(_snapshot(["a", "b"], session_id=default_session.session_id))
    # An autoplay top-up made while the window slept.
    _cast(default_session, ["a", "b", "z"])
    guest_updates = party.event_bus.subscribe()
    party.rebuild()
    await asyncio.wait_for(guest_updates.get(), timeout=1)
    assert _titles(party.snapshot)[1] == ["Title b", "Looked up z"]
    assert asked == ["z"]


async def test_a_song_the_server_cannot_find_is_not_asked_for_again(default_session, monkeypatch):
    asked = []

    def get_track(song_id):
        asked.append(song_id)
        raise RuntimeError("not found")

    monkeypatch.setattr(default_session.media, "get_track", get_track)
    party.enable()
    _update(_snapshot(["a"], session_id=default_session.session_id))
    _cast(default_session, ["a", "gone"])
    for _ in range(3):
        party.rebuild()
        await asyncio.sleep(0.05)
    assert asked == ["gone"]
    assert _titles(party.snapshot)[1] == []


# ── Wishes while the host casts ─────────────────────────────────────────────


@pytest.fixture
def casting_party(client, default_session, monkeypatch):
    """A party whose host casts ['now', 'h1', 'h2'] and whose window sleeps.
    The media server has every song but "gone"."""

    async def answer(media, endpoint, **params):
        if params["id"] == "gone":
            raise SubsonicError(70, "data not found")
        return {"song": {"id": params["id"]}}

    monkeypatch.setattr(party_routes.party_library, "subsonic_call", answer)
    token = _start(client)
    _update(_snapshot(["now", "h1", "h2"], session_id=default_session.session_id))
    _cast(default_session, ["now", "h1", "h2"])
    default_session.state.original_queue = ["now", "h1", "h2"]
    remote.renderer_connected = False
    return token, default_session


def _wish(guest, song_id):
    # Found in a search first, as on the guest page - which is how connect
    # knows its title (see routes/party.py's _library).
    party.remember_song({"id": song_id, "title": f"Title {song_id}", "artist": "Artist"})
    return guest.post("/party/api/wishes", json={"song_id": song_id})


def _queue(session) -> list[str]:
    return list(session.state.queue)


def test_wishes_take_turns_on_the_cast_queue(casting_party):
    token, session = casting_party
    anna, ben = _guests(token, ["Anna", "Ben"])
    for song_id in ("a1", "a2", "a3"):
        assert _wish(anna, song_id).status_code == 200
    assert _wish(ben, "b1").status_code == 200
    assert _queue(session) == ["now", "a1", "b1", "a2", "a3", "h1", "h2"]
    # The unshuffled order keeps up, so turning shuffle off loses nothing.
    assert session.state.original_queue == ["now", "a1", "b1", "a2", "a3", "h1", "h2"]
    names = [e.get("request", {}).get("name") for e in party.snapshot["upcoming"]]
    assert names[:4] == ["Anna", "Ben", "Anna", "Anna"]


def test_a_wish_reaches_the_hosts_window_in_the_status(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    status = build_status_dict(session)
    assert status["queue"][1] == "a1"
    assert [(r["position"], r["guest_name"]) for r in status["party_requests"]] == [(1, "Anna")]


def test_the_limit_and_duplicates_are_refused_on_the_cast(casting_party):
    token, _ = casting_party
    party.settings.max_pending_per_guest = 1
    anna, ben = _guests(token, ["Anna", "Ben"])
    assert _wish(anna, "a1").status_code == 200
    resp = _wish(anna, "a2")
    assert (resp.status_code, resp.json()["detail"]) == (409, "limit")
    resp = _wish(ben, "a1")
    assert (resp.status_code, resp.json()["detail"]) == (409, "duplicate")


def test_a_song_coming_up_moves_forward_on_the_cast(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    assert _wish(anna, "h2").status_code == 200
    assert _queue(session) == ["now", "h2", "h1"]


def test_a_song_already_played_is_queued_again_on_the_cast(casting_party):
    token, session = casting_party
    session.state.queue = ["old", "now", "h1"]
    session.state.queue_index = 1
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "old")
    assert _queue(session) == ["old", "now", "old", "h1"]


def test_a_guest_withdraws_their_own_wish_on_the_cast(casting_party):
    token, session = casting_party
    anna, ben = _guests(token, ["Anna", "Ben"])
    _wish(anna, "a1")
    _wish(ben, "b1")
    request_id = party.cast_requests[0].id
    assert ben.delete(f"/party/api/wishes/{request_id}").status_code == 403
    assert anna.delete(f"/party/api/wishes/{request_id}").status_code == 200
    assert _queue(session) == ["now", "b1", "h1", "h2"]
    assert "a1" not in session.state.original_queue
    assert [(r.song_id, r.position) for r in party.cast_requests] == [("b1", 1)]


def test_withdrawing_a_wish_leaves_the_hosts_own_song_in_the_queue(casting_party):
    token, session = casting_party
    session.state.queue = ["now", "h1", "h2", "h3", "h4"]
    (anna, ben) = _guests(token, ["Anna", "Ben"])
    _wish(anna, "h3")
    _wish(ben, "b1")
    assert _queue(session) == ["now", "h3", "b1", "h1", "h2", "h4"]
    assert anna.delete(f"/party/api/wishes/{party.cast_requests[0].id}").status_code == 200
    # Back behind the song it came after, and no longer anybody's wish.
    assert _queue(session) == ["now", "b1", "h1", "h2", "h3", "h4"]
    assert [(r.song_id, r.position) for r in party.cast_requests] == [("b1", 1)]


def test_it_stays_where_it_is_once_its_old_place_has_gone_by(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "h1")
    anna.delete(f"/party/api/wishes/{party.cast_requests[0].id}")
    assert _queue(session) == ["now", "h1", "h2"]
    assert party.cast_requests == []


def test_whose_song_it_was_survives_the_way_to_the_window_and_back(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "h2")
    assert build_status_dict(session)["party_requests"][0]["came_after"] == "h1"
    snapshot = _snapshot(["now", "h2", "h1"], requests=party_queue.requests_by_position(party))
    party_queue.adopt_from_window(party, snapshot)
    assert party.cast_requests[0].came_after == "h1"


def test_a_song_the_server_does_not_have_is_refused(casting_party):
    """A cast ends at a song that cannot be found."""
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    assert _wish(anna, "gone").status_code == 404
    assert _queue(session) == ["now", "h1", "h2"]


def test_a_wish_carried_off_does_not_drag_the_next_ones_along(casting_party):
    token, session = casting_party
    anna, ben = _guests(token, ["Anna", "Ben"])
    _wish(anna, "a1")
    session.state.queue = ["now", "h1", "h2", "h3", "h4", "h5", "a1"]  # shuffled
    _wish(ben, "b1")
    assert _queue(session) == ["now", "b1", "h1", "h2", "h3", "h4", "h5", "a1"]


def test_a_song_the_host_plays_next_does_not_break_the_turns(casting_party):
    token, session = casting_party
    anna, ben = _guests(token, ["Anna", "Ben"])
    _wish(anna, "a1")
    session.state.queue = ["now", "host", "a1", "h1", "h2"]
    _wish(ben, "b1")
    assert _queue(session) == ["now", "host", "a1", "b1", "h1", "h2"]


def test_a_wish_far_back_counts_towards_the_limit_shown(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    session.state.queue = ["now", *[f"x{i}" for i in range(120)], "a1"]
    party.rebuild()
    assert anna.get("/party/api/state").json()["limits"]["pending"] == 1


def test_a_settled_wish_offers_no_withdrawing(mixing_party):
    token, _, mixing = mixing_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    assert "id" in anna.get("/party/api/state").json()["upcoming"][0]["request"]
    mixing.settled = True
    party.rebuild()
    request = anna.get("/party/api/state").json()["upcoming"][0]["request"]
    assert request == {"name": "Anna", "mine": True}


def test_neither_does_one_the_hosts_window_has_settled_on(client):
    token = _start(client)
    (anna,) = _guests(token, ["Anna"])
    guest_id = next(iter(party.sessions.values())).guest_id
    wish = {"1": {"id": "r1", "guest_id": guest_id, "guest_name": "Anna"}}
    _update({**_snapshot(["a", "b"], requests=wish), "queue_locked_index": 1})
    assert "id" not in anna.get("/party/api/state").json()["upcoming"][0]["request"]


@pytest.mark.parametrize("cast", [True, False])
def test_under_repeat_one_the_next_song_is_the_same_again(client, default_session, cast):
    _start(client)
    _update({**_snapshot(["a", "b"], session_id=default_session.session_id), "repeat": "one"})
    if cast:
        _cast(default_session, ["a", "b"])
        default_session.state.repeat_mode = "one"
    assert party.host_hearing().next_song_id == "a"


async def test_an_artist_coming_round_again_has_their_background_again(
    default_session, monkeypatch
):
    from core import lookups_allowed

    async def art(artist):
        return {"background": f"http://f/{artist}", "backgrounds": []}

    monkeypatch.setattr(lookups_allowed, "fanart", lambda _: True)
    monkeypatch.setattr(fanart_module, "get_artist_art", art)
    party.enable()
    _update(_snapshot(["x"], session_id=default_session.session_id))
    _cast(default_session, ["s1", "s2", "s3"])
    shown = []
    for song_id, artist in (("s1", "A"), ("s2", "B"), ("s3", "A")):
        default_session.state.current_track = Track(
            id=song_id, title=song_id, artist=artist, duration=100
        )
        party.rebuild()
        await _until(lambda artist=artist: artist in party._backdrops)
        party.rebuild()
        shown.append(party.backdrop_url)
    assert shown == ["http://f/A", "http://f/B", "http://f/A"]


async def test_guests_see_a_cast_end_while_the_window_sleeps(default_session):
    party.enable()
    _update(_snapshot(["a", "b"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b"], index=1)
    party.rebuild()
    follow = asyncio.create_task(party._follow_cast())
    try:
        await asyncio.sleep(0)
        default_session.state.active_delivery = None
        await default_session.event_bus.broadcast(build_status_dict(default_session))
        await _until(lambda: not party.snapshot["casting"])
    finally:
        follow.cancel()
    assert party.snapshot["playing"] is False
    # The song the cast got to, not the one the window saw last.
    assert party.snapshot["current_song"]["title"] == "Title b"
    # And it stays like that until the window speaks up.
    party.rebuild()
    assert party.snapshot["playing"] is False


def _start_queue(session, song_ids, index=0) -> None:
    request = playback_routes.PlayRequest(song_ids=song_ids, original_queue=song_ids)
    playback_routes._take_queue(session, request, index)


def test_wishes_stay_when_the_host_starts_another_queue(casting_party):
    token, session = casting_party
    anna, ben = _guests(token, ["Anna", "Ben"])
    _wish(anna, "a1")
    _wish(ben, "h2")
    album = ["n1", "n2", "n3"]
    _start_queue(session, album, index=1)
    assert _queue(session) == ["n1", "n2", "a1", "h2", "n3"]
    assert session.state.original_queue == ["n1", "n2", "a1", "h2", "n3"]
    assert album == ["n1", "n2", "n3"]
    assert [(r.song_id, r.position) for r in party.cast_requests] == [("a1", 2), ("h2", 3)]
    # h2's old place went with the old queue: withdrawn, it is gone.
    ben.delete(f"/party/api/wishes/{party.cast_requests[1].id}")
    assert _queue(session) == ["n1", "n2", "a1", "n3"]


def test_a_wish_the_new_queue_starts_behind_is_still_to_come(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    _start_queue(session, ["a1", "n1", "n2"], index=1)
    assert _queue(session) == ["a1", "n1", "a1", "n2"]
    assert [(r.song_id, r.position) for r in party.cast_requests] == [("a1", 2)]


def test_a_queue_that_holds_the_wishes_is_taken_as_it_is(casting_party):
    """What the host's window sends, which has carried them over itself."""
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    _start_queue(session, ["a1", "n1", "a1", "n2"], index=1)
    assert _queue(session) == ["a1", "n1", "a1", "n2"]
    assert [(r.song_id, r.position) for r in party.cast_requests] == [("a1", 2)]


def test_a_wish_keeps_its_place_beside_one_the_new_queue_holds(casting_party):
    token, session = casting_party
    anna, ben = _guests(token, ["Anna", "Ben"])
    _wish(anna, "a1")
    _wish(ben, "b1")
    _start_queue(session, ["n1", "n2", "b1"])
    assert _queue(session) == ["n1", "a1", "n2", "b1"]
    assert {r.song_id: r.position for r in party.cast_requests} == {"a1": 1, "b1": 3}


def test_picking_a_later_song_of_the_same_queue_leaves_the_wishes_behind(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    _start_queue(session, ["now", "a1", "h1", "h2"], index=3)
    assert _queue(session) == ["now", "a1", "h1", "h2"]
    party.rebuild()
    assert party.cast_requests == []


def test_the_wish_that_is_playing_is_not_taken_along(casting_party):
    token, session = casting_party
    anna, ben = _guests(token, ["Anna", "Ben"])
    _wish(anna, "a1")
    _wish(ben, "b1")
    _cast(session, ["now", "a1", "b1", "h1"], index=1)
    _start_queue(session, ["n1", "n2"])
    assert _queue(session) == ["n1", "b1", "n2"]
    assert [r.song_id for r in party.cast_requests] == ["b1"]


def test_another_sessions_new_queue_gets_no_wishes(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    party.host_session_id = "someone-else"
    _start_queue(session, ["n1", "n2"])
    assert _queue(session) == ["n1", "n2"]


def test_a_wish_that_is_playing_cannot_be_withdrawn(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    session.state.queue_index = 1
    request_id = party.cast_requests[0].id
    assert anna.delete(f"/party/api/wishes/{request_id}").status_code == 404


@pytest.fixture
def mixing_party(casting_party, monkeypatch):
    """casting_party with transitions on. `settled`: whether the mix can no
    longer be talked out of its next song."""
    from core.mix_engine import MixEngine, MixItem

    token, session = casting_party
    mix = MixEngine(MixItem("now", 0), 0.0, AsyncMock(), AsyncMock())
    session.state.mix = mix
    mixing = SimpleNamespace(settled=False, changed=MagicMock())
    heard, coming = MixItem("now", 0), lambda: MixItem(session.state.queue[1], 1)
    monkeypatch.setattr(mix, "settled", lambda _: [heard, *([coming()] if mixing.settled else [])])
    monkeypatch.setattr(mix, "queue_changed", mixing.changed)
    return token, session, mixing


def test_the_mix_is_told_of_a_wish_and_its_withdrawal(mixing_party):
    """It asked for its next song up to 90 s before the end, and played that
    one past a wish made after it."""
    token, _, mixing = mixing_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    assert mixing.changed.call_count == 1
    _wish(anna, "h2")
    assert mixing.changed.call_count == 2
    anna.delete(f"/party/api/wishes/{party.cast_requests[0].id}")
    assert mixing.changed.call_count == 3


@pytest.mark.parametrize(
    ("song_id", "queue"),
    [
        ("a1", ["now", "h1", "a1", "h2"]),
        ("h2", ["now", "h1", "h2"]),
        ("h1", ["now", "h1", "h2"]),
    ],
)
def test_a_wish_goes_behind_the_song_the_mix_has_settled_on(mixing_party, song_id, queue):
    token, session, mixing = mixing_party
    mixing.settled = True
    (anna,) = _guests(token, ["Anna"])
    assert _wish(anna, song_id).status_code == 200
    assert _queue(session) == queue
    assert party.cast_requests[0].position == queue.index(song_id)


@pytest.fixture
def running_mix(casting_party):
    """casting_party with a real mix: 30 s of "now", then whatever a test
    marks as rendered with `render(second, song_id)`."""
    from core.mix_engine import MixEngine, MixItem

    token, session = casting_party
    st = session.state
    st.mix = MixEngine(MixItem("now", 0), 0.0, AsyncMock(), AsyncMock())
    st.is_streaming = True

    def render(second, song_id):
        index = st.queue.index(song_id)
        item = MixItem(song_id, index)
        st.mix.timeline.mark(second * 44100, song_id, index, 0.0, playing=True, payload=item)

    return token, session, render


def test_a_wish_goes_behind_a_settled_song_further_on(running_mix):
    """h1's server was away: the mix passed it over and settled on h2."""
    token, session, render = running_mix
    render(30, "h2")
    session.state.clock.start(20.0)
    (anna,) = _guests(token, ["Anna"])
    assert _wish(anna, "a1").status_code == 200
    assert _queue(session) == ["now", "h1", "h2", "a1"]
    assert build_status_dict(session)["locked_song_ids"] == ["h2"]


def test_a_wish_goes_behind_every_song_rendered_already(running_mix):
    """h1 is so short that h2 is settled as well."""
    token, session, render = running_mix
    session.state.queue.append("h3")
    render(30, "h1")
    render(34, "h2")
    session.state.clock.start(25.0)
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    assert _queue(session) == ["now", "h1", "h2", "a1", "h3"]
    assert build_status_dict(session)["locked_song_ids"] == ["h1", "h2"]


def test_a_wish_goes_by_the_song_heard_not_by_the_queue_index(running_mix):
    """A resync moved the clock past the change while follow() slept."""
    token, session, render = running_mix
    render(30, "h1")
    session.state.clock.start(32.0)
    assert session.state.queue_index == 0
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    assert _queue(session) == ["now", "h1", "a1", "h2"]


def test_a_wish_that_has_just_begun_cannot_be_withdrawn(running_mix):
    token, session, render = running_mix
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    render(30, "a1")
    session.state.clock.start(32.0)
    assert session.state.queue_index == 0
    assert anna.delete(f"/party/api/wishes/{party.cast_requests[0].id}").status_code == 404
    assert _queue(session) == ["now", "a1", "h1", "h2"]


def test_the_queue_starting_over_settles_nothing_further_on(running_mix):
    token, session, render = running_mix
    st = session.state
    st.repeat_mode = "all"
    st.queue, st.queue_index = ["h1", "now", "h2"], 1
    render(30, "h1")  # h2's server is away
    st.clock.start(20.0)
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    assert _queue(session) == ["h1", "now", "a1", "h2"]


def test_withdrawing_a_song_queued_again_takes_the_wish_out_of_the_order(casting_party):
    """Not the one that has played: switching shuffle off would bring the
    withdrawn song back."""
    token, session = casting_party
    st = session.state
    st.queue, st.queue_index = ["s", "now", "h1"], 1
    st.original_queue = ["s", "now", "h1"]
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "s")
    assert st.original_queue == ["s", "now", "s", "h1"]
    anna.delete(f"/party/api/wishes/{party.cast_requests[0].id}")
    assert _queue(session) == ["s", "now", "h1"]
    assert st.original_queue == ["s", "now", "h1"]


def test_withdrawing_leaves_the_played_copy_wherever_shuffle_has_it(casting_party):
    token, session = casting_party
    st = session.state
    st.queue, st.queue_index = ["s", "now", "h1"], 1
    st.original_queue = ["now", "h1", "s"]
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "s")
    anna.delete(f"/party/api/wishes/{party.cast_requests[0].id}")
    assert st.original_queue == ["now", "h1", "s"]


@pytest.mark.parametrize(
    ("queue", "wished"),
    [
        (["now", "x", "h1", "x", "h2"], "h2"),  # behind the second x
        (["now", "x", "h1", "h2", "x"], "h1"),  # behind the first
        (["x", "h1", "h2", "x"], "h1"),  # comes next anyway: not moved at all
    ],
)
def test_a_withdrawn_song_goes_back_behind_the_right_one_of_two(casting_party, queue, wished):
    token, session = casting_party
    session.state.queue = list(queue)
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, wished)
    anna.delete(f"/party/api/wishes/{party.cast_requests[0].id}")
    assert _queue(session) == queue


def test_a_wish_the_mix_has_settled_on_cannot_be_withdrawn(mixing_party):
    token, session, mixing = mixing_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    mixing.settled = True
    assert anna.delete(f"/party/api/wishes/{party.cast_requests[0].id}").status_code == 404
    assert _queue(session) == ["now", "a1", "h1", "h2"]


def test_a_window_waking_with_an_old_queue_cannot_undo_a_wish(client, casting_party):
    token, session = casting_party
    stale_seq = int(time.time() * 1000) - 5_000  # built before it slept
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    resp = client.post(
        "/queue",
        json={"song_ids": ["now", "h1", "h2"], "queue_index": 0, "seq": stale_seq},
    )
    assert resp.json()["status"] == "superseded"
    assert _queue(session) == ["now", "a1", "h1", "h2"]


def test_wishes_follow_a_queue_the_host_edits(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    # The host, awake again, drags a1 to the end and removes h1.
    session.state.queue = ["now", "h2", "a1"]
    party.rebuild()
    assert [(r.song_id, r.position) for r in party.cast_requests] == [("a1", 2)]
    # ...and then removes the wish itself.
    session.state.queue = ["now", "h2"]
    party.rebuild()
    assert party.cast_requests == []


def test_a_wish_stays_with_its_own_copy_when_the_host_adds_the_song_again(casting_party):
    token, session = casting_party
    anna, ben = _guests(token, ["Anna", "Ben"])
    _wish(anna, "a1")
    _wish(ben, "b1")
    _wish(anna, "x")
    assert _queue(session) == ["now", "a1", "b1", "x", "h1", "h2"]
    # The host queues x once more, right after the current song.
    session.state.queue = ["now", "x", "a1", "b1", "x", "h1", "h2"]
    party.rebuild()
    wish = next(r for r in party.cast_requests if r.song_id == "x")
    assert wish.position == 4


def test_a_wish_is_let_go_once_it_has_played(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    session.state.queue_index = 2
    party.rebuild()
    assert party.cast_requests == []


def test_wishes_taken_before_the_cast_carry_over(client, default_session):
    _start(client)
    requests = {"1": {"id": "r1", "guest_id": "g1", "guest_name": "Anna"}}
    _update(
        _snapshot(["now", "a1", "h1"], requests=requests, session_id=default_session.session_id)
    )
    _cast(default_session, ["now", "a1", "h1"])
    party.rebuild()
    assert [(r.id, r.position, r.guest_name) for r in party.cast_requests] == [("r1", 1, "Anna")]


async def _stopped_while(session, edit):
    """`edit` under way as the host stops the cast."""
    async with session.play_lock:
        task = asyncio.create_task(edit)
        await asyncio.sleep(0.01)
        st = session.state
        st.active_delivery, st.current_track, st.queue, st.queue_index = None, None, [], 0
    return await task


async def test_a_wish_as_the_cast_ends_goes_to_the_hosts_window(casting_party, monkeypatch):
    _, session = casting_party
    relayed = AsyncMock()
    monkeypatch.setattr(party_routes, "relay_command", relayed)
    guest = Guest("g1", "Anna", "")
    await _stopped_while(session, party_routes.wish(party_routes.WishRequest(song_id="a1"), guest))
    assert relayed.await_args.args[0] == "party-wish"
    assert relayed.await_args.args[1]["songId"] == "a1"
    assert session.state.queue == [] and party.cast_requests == []
    # And one taken back.
    _cast(session, ["now", "h1"])
    await _stopped_while(session, party_routes.withdraw("r1", guest))
    assert relayed.await_args.args[0] == "party-withdraw"


def test_the_window_gets_the_wishes_back_when_the_cast_ends(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _wish(anna, "a1")
    assert "party_requests" in build_status_dict(session)
    session.state.active_delivery = None
    party.rebuild()
    assert "party_requests" not in build_status_dict(session)
    assert party.cast_owned is False


def test_a_skip_vote_skips_the_cast_itself(casting_party, monkeypatch):
    token, session = casting_party
    party.settings.skip_ratio = 0.5
    skipped = []

    async def fake_advance(s, song_id):
        skipped.append((s, song_id))
        return True

    monkeypatch.setattr(party_routes, "advance_now", fake_advance)
    (anna,) = _guests(token, ["Anna"])
    _connect(anna)
    assert anna.post("/party/api/skip").status_code == 200
    assert skipped == [(session, "now")]


@pytest.mark.parametrize("also_asked", ["a vote", "the host's next"])
async def test_a_vote_does_not_skip_the_song_after_the_one_it_was_for(
    default_session, monkeypatch, also_asked
):
    """The guests' page shows the old song until the speaker has answered."""
    from core import queue_advance

    party.enable(1)
    _update(_snapshot(["a", "b", "c"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b", "c"])
    guests = [Guest("g1", "Anna", ""), Guest("g2", "Ben", "")]
    for guest in guests:
        party.sessions[guest.guest_id] = guest
        party.streams[guest.guest_id] = 1
    assert party.skip_needed() == 1

    async def resolve(session, track_id, context):
        return Track(id=track_id, title=track_id, artist="Artist", duration=200)

    async def dispatch(session, target, track):
        session.state.current_track = track
        await asyncio.sleep(0.05)
        return True

    monkeypatch.setattr(queue_advance, "resolve_track", resolve)
    monkeypatch.setattr(queue_advance, "dispatch_queued_track", dispatch)
    first = (
        party_routes.vote_skip(guests[0])
        if also_asked == "a vote"
        else queue_jump.jump_to(default_session, 1, "Next")
    )
    task = asyncio.create_task(first)
    await asyncio.sleep(0.02)
    await party_routes.vote_skip(guests[1])
    await task
    assert default_session.state.current_track.id == "b"


def test_there_is_no_skipping_a_preview(casting_party):
    token, session = casting_party
    (anna,) = _guests(token, ["Anna"])
    _connect(anna)
    assert party.can_skip()
    session.state.preview = SimpleNamespace(describe=dict, index=0)
    assert anna.get("/party/api/state").json()["skip"]["enabled"] is False
    assert anna.post("/party/api/skip").status_code == 409


@pytest.mark.parametrize("index", [0, 2])
def test_guests_see_what_follows_a_song_waiting_to_fade_in(casting_party, index):
    """Up from there, wherever the song still heard is in the queue."""
    _, session = casting_party
    st = session.state
    st.current_track = Track(id=st.queue[index], title="", artist="", duration=200)
    st.queue_index = 1
    picked = MixItem("h1", 1)
    st.mix = SimpleNamespace(
        picked=picked, settled=lambda _: [picked], timeline=Timeline(), stop=lambda: None
    )
    party.rebuild()
    assert [song["id"] for song in party.snapshot["upcoming"]] == ["h1", "h2"]
    assert party.snapshot["has_next"]


async def test_advance_now_moves_the_cast_on(default_session, monkeypatch):
    from core import queue_advance

    _cast(default_session, ["a", "b"])

    async def resolve(session, track_id, context):
        return Track(id=track_id, title=f"Title {track_id}", artist="Artist", duration=200)

    async def dispatch(session, target, track):
        session.state.current_track = track
        return True

    monkeypatch.setattr(queue_advance, "resolve_track", resolve)
    monkeypatch.setattr(queue_advance, "dispatch_queued_track", dispatch)
    assert await queue_jump.advance_now(default_session) is True
    assert default_session.state.queue_index == 1
    assert default_session.play_seq > 0
    # Nothing after b, and no autoplay to find more.
    assert await queue_jump.advance_now(default_session) is False


async def test_advance_now_starts_a_repeating_queue_over(default_session, monkeypatch):
    from core import queue_advance

    _cast(default_session, ["a", "b"])
    default_session.state.queue_index = 1
    default_session.state.repeat_mode = "all"

    async def resolve(session, track_id, context):
        return Track(id=track_id, title=f"Title {track_id}", artist="Artist", duration=200)

    async def dispatch(session, target, track):
        session.state.current_track = track
        return True

    monkeypatch.setattr(queue_advance, "resolve_track", resolve)
    monkeypatch.setattr(queue_advance, "dispatch_queued_track", dispatch)
    assert await queue_jump.advance_now(default_session) is True
    assert default_session.state.queue_index == 0
    assert default_session.state.current_track.id == "a"


# ── Visualizer ──────────────────────────────────────────────────────────────


def test_visualizer_frames_reach_every_watching_guest():
    first = asyncio.Queue(maxsize=4)
    second = asyncio.Queue(maxsize=4)
    party.visualizer_queues[:] = [first, second]
    try:
        for n in range(6):
            party._on_frame([n / 10])
        # Both get frames, neither takes them from the other, and a slow one
        # keeps the freshest.
        assert first.qsize() == 4 and second.qsize() == 4
        assert first.get_nowait() == ([0.2], None)
    finally:
        party.visualizer_queues.clear()


def test_only_the_guests_who_ask_get_the_waveform():
    class Analyzer:
        last_waveform = b"\x80\x81"

    plain = asyncio.Queue(maxsize=4)
    milkdrop = asyncio.Queue(maxsize=4)
    party.visualizer_queues[:] = [plain, milkdrop]
    party.waveform_queues.add(milkdrop)
    party._visualizer_analyzer = Analyzer()
    try:
        party._on_frame([0.5])
        assert plain.get_nowait() == ([0.5], None)
        assert milkdrop.get_nowait() == ([0.5], b"\x80\x81")
        party.unwatch_visualizer(milkdrop)
        assert party.waveform_queues == set()
    finally:
        party.visualizer_queues.clear()
        party.waveform_queues.clear()
        party._visualizer_analyzer = None


def test_visualizer_only_follows_a_cast(client):
    _start(client)
    snapshot = _snapshot(["a"])
    snapshot["casting"] = []
    _update(snapshot)
    assert party._host_feed() is None


async def test_visualizer_listens_without_taking_the_hosts_frames(default_session):
    """The cast analysis has one queue with one reader (GET /visualizer);
    guests listen beside it."""

    class FakeAnalyzer:
        def __init__(self):
            self.listeners = []

    class FakeFeed:
        def __init__(self):
            self.analyzer = FakeAnalyzer()
            self.subscribed = 0

        def subscribe(self):
            self.subscribed += 1

        def unsubscribe(self):
            self.subscribed -= 1

    feed = FakeFeed()
    default_session.visualizer = feed
    party.enable()
    _update(_snapshot(["a"], session_id=default_session.session_id))
    queue = party.watch_visualizer()
    await asyncio.sleep(0.05)
    assert feed.subscribed == 1
    assert party._on_frame in feed.analyzer.listeners
    party.unwatch_visualizer(queue)
    await asyncio.sleep(0.4)
    assert feed.subscribed == 0
    assert feed.analyzer.listeners == []


def test_guests_step_through_the_hosts_backgrounds_only(client, guest_client, monkeypatch):
    token = _start(client)
    snapshot = _snapshot(["a"])
    urls = [f"https://assets.fanart.tv/fanart/music/x/bg{n}.jpg" for n in range(3)]
    snapshot["party_backdrop"] = urls[1]
    snapshot["party_backdrops"] = urls
    _update(snapshot)
    _join(guest_client, token)
    asked = []
    monkeypatch.setattr("core.fanart.get_cached_image", lambda url: asked.append(url) or b"jpeg")
    state = guest_client.get("/party/api/state").json()
    assert state["backdrop_count"] == 3 and state["backdrop_index"] == 1
    assert guest_client.get("/party/api/backdrop?index=2").status_code == 200
    assert guest_client.get("/party/api/backdrop?index=3").status_code == 404
    assert guest_client.get("/party/api/backdrop?index=-1").status_code == 404
    assert asked == [urls[2]]
    assert "fanart.tv" not in str(state)


def test_backdrop_list_is_bounded_and_keeps_the_hosts_pick(client):
    _start(client)
    snapshot = _snapshot(["a"])
    snapshot["party_backdrop"] = "https://assets.fanart.tv/host.jpg"
    snapshot["party_backdrops"] = [f"https://assets.fanart.tv/{n}.jpg" for n in range(100)] + [7]
    _update(snapshot)
    assert len(party.backdrop_urls) == 31
    assert party.backdrop_urls[0] == "https://assets.fanart.tv/host.jpg"


# ── Listening along ─────────────────────────────────────────────────────────
# core/party_broadcast.py has its own tests; here is what party mode adds
# around it: who may listen, what the stream follows, what guests are told.


class _FakeBroadcaster:
    """Stands in for the real one, which would start an encoder."""

    def __init__(self, kbps, hearing_fn, url_fn, on_timeline=None, on_stopped=None):
        self.bitrate_kbps = kbps
        self.hearing_fn = hearing_fn
        self.url_fn = url_fn
        self.epoch = f"epoch-{kbps}"
        self.stopped = False
        self.timeline = []
        self.queues: list[asyncio.Queue] = []
        self._on_stopped = on_stopped

    async def start(self):
        pass

    def stop(self):
        from core.audio_fanout import send_sentinel

        self.stopped = True
        for q in self.queues:
            send_sentinel(q)
        if self._on_stopped is not None:
            self._on_stopped(self)

    def subscribe(self):
        q = asyncio.Queue()
        self.queues.append(q)
        return q

    def unsubscribe(self, q):
        if q in self.queues:
            self.queues.remove(q)

    def start_time(self, q):
        return 12.5

    @property
    def listeners(self):
        return len(self.queues)


@pytest.fixture
def fake_broadcaster(monkeypatch):
    import core.party as party_module

    monkeypatch.setattr(party_module, "Broadcaster", _FakeBroadcaster)


def _listen_request(range_header: str | None = None):
    from starlette.requests import Request

    headers = [(b"user-agent", b"Mozilla/5.0 (iPhone)")]
    if range_header:
        headers.append((b"range", range_header.encode()))
    return Request(
        {
            "type": "http",
            "method": "GET",
            "path": "/party/api/listen",
            "headers": headers,
            "client": ("203.0.113.5", 1234),
            "query_string": b"",
        }
    )


def _listening_party(kbps=192):
    party.enable()
    party.settings.listen_kbps = kbps
    sid, guest = party.join("Anna", "203.0.113.5")
    return sid, guest


def test_listening_along_is_off_unless_the_host_turns_it_on(client, guest_client):
    token = _start(client)
    _join(guest_client, token)
    assert guest_client.get("/party/api/listen?c=conn1").status_code == 404
    assert guest_client.get("/party/api/state").json()["listen"]["enabled"] is False


def test_listening_along_needs_a_guest(client, guest_client):
    _start(client, listen_kbps=192)
    assert guest_client.get("/party/api/listen?c=conn1").status_code == 401
    assert guest_client.get("/party/api/listen/start?c=conn1").status_code == 401


def test_only_the_offered_bitrates_are_accepted(client):
    assert client.post("/party-host/enable", json={"listen_kbps": 100}).status_code == 422
    assert party.enabled is False
    _start(client, listen_kbps=128)
    body = {"max_pending_per_guest": 3, "skip_ratio": 0.5}
    resp = client.post("/party-host/settings", json={**body, "listen_kbps": 64})
    assert resp.status_code == 422
    resp = client.post("/party-host/settings", json={**body, "listen_kbps": 256})
    assert resp.json()["listen_kbps"] == 256


async def test_the_stream_is_the_hosts_and_says_where_it_begins(fake_broadcaster):
    _sid, guest = _listening_party()
    resp = await party_routes.listen(_listen_request(), c="conn1", guest=guest)
    assert resp.media_type == "audio/aac"
    gen = resp.body_iterator
    try:
        broadcaster = party.broadcaster
        broadcaster.queues[0].put_nowait(b"aac-bytes")
        assert await gen.__anext__() == b"aac-bytes"
        start = await party_routes.listen_start(c="conn1", guest=guest)
        assert start == {"epoch": "epoch-192", "start": 12.5}
        assert party.listeners == 1
    finally:
        await gen.aclose()
    assert party.listeners == 0


async def test_another_guest_cannot_ask_about_a_connection(fake_broadcaster):
    _sid, guest = _listening_party()
    _, other = party.join("Ben", "203.0.113.6")
    resp = await party_routes.listen(_listen_request(), c="conn1", guest=guest)
    try:
        with pytest.raises(party_routes.HTTPException) as e:
            await party_routes.listen_start(c="conn1", guest=other)
        assert e.value.status_code == 404
    finally:
        await resp.body_iterator.aclose()


async def test_a_removed_guest_loses_the_sound(fake_broadcaster):
    _sid, guest = _listening_party()
    resp = await party_routes.listen(_listen_request(), c="conn1", guest=guest)
    gen = resp.body_iterator
    party.kick(guest.guest_id)
    party.broadcaster.queues[0].put_nowait(b"more")
    with pytest.raises(StopAsyncIteration):
        await gen.__anext__()
    assert party_routes._listeners == {}


async def test_a_new_connection_ends_the_oldest_beyond_two(fake_broadcaster):
    """A phone reconnecting opens the new stream before the old one is
    noticed gone; a third makes room rather than being refused."""
    _sid, guest = _listening_party()
    first = await party_routes.listen(_listen_request(), c="conn1", guest=guest)
    await party_routes.listen(_listen_request(), c="conn2", guest=guest)
    await party_routes.listen(_listen_request(), c="conn3", guest=guest)
    assert set(party_routes._listeners) == {"conn2", "conn3"}
    with pytest.raises(StopAsyncIteration):
        await first.body_iterator.__anext__()


async def test_the_same_player_asking_again_gets_the_stream_again(fake_broadcaster):
    """Safari probes a media URL with a two-byte range request and then
    fetches it again under the same connection id; refusing the second
    request left an iPhone connecting forever."""
    _sid, guest = _listening_party()
    probe = await party_routes.listen(_listen_request("bytes=0-1"), c="conn1", guest=guest)
    again = await party_routes.listen(_listen_request(), c="conn1", guest=guest)
    with pytest.raises(StopAsyncIteration):
        await probe.body_iterator.__anext__()
    assert list(party_routes._listeners) == ["conn1"]
    party.broadcaster.queues[-1].put_nowait(b"audio")
    assert await again.body_iterator.__anext__() == b"audio"
    await again.body_iterator.aclose()


async def test_another_guest_cannot_take_a_connection_id(fake_broadcaster):
    _sid, guest = _listening_party()
    _, other = party.join("Ben", "203.0.113.6")
    await party_routes.listen(_listen_request(), c="conn1", guest=guest)
    with pytest.raises(party_routes.HTTPException) as e:
        await party_routes.listen(_listen_request(), c="conn1", guest=other)
    assert e.value.status_code == 409


async def test_a_new_bitrate_ends_the_running_stream(client, fake_broadcaster):
    _start(client, listen_kbps=192)
    broadcaster = await party.listen()
    body = {"max_pending_per_guest": 3, "skip_ratio": 0.5, "listen_kbps": 128}
    client.post("/party-host/settings", json=body)
    assert broadcaster.stopped
    assert (await party.listen()).bitrate_kbps == 128


async def test_ending_the_party_ends_the_stream(fake_broadcaster):
    _listening_party()
    broadcaster = await party.listen()
    party.disable()
    assert broadcaster.stopped
    assert party.broadcaster is None


async def test_guests_get_the_timeline_with_songs_they_may_see(fake_broadcaster):
    from core.party_broadcast import TimelineEntry

    _listening_party()
    _update(_snapshot(["a", "b"]))
    broadcaster = await party.listen()
    broadcaster.timeline = [
        TimelineEntry(0.0, "a", 30.0, True),
        TimelineEntry(170.0, "b", 0.0, True),
    ]
    party.rebuild()
    listen = party.snapshot["listen"]
    assert listen["enabled"] is True
    assert listen["epoch"] == "epoch-192"
    first, second = listen["timeline"]
    assert first["at"] == 0.0 and first["position"] == 30.0 and first["playing"] is True
    assert first["song"]["title"] == "Title a"
    assert first["song"]["cover"].startswith("/party/api/cover?id=")
    assert "secret-session" not in str(listen)
    assert second["song"]["id"] == "b"


def test_the_stream_follows_the_hosts_window_while_it_plays_locally(client):
    _start(client)
    snapshot = dict(_snapshot(["a", "b"]), position=40.0, duration=200, party_gain=0.5)
    _update(snapshot)
    party.tab_snapshot_at = time.time() - 2.0
    hearing = party.host_hearing()
    assert hearing.song_id == "a"
    assert hearing.position == pytest.approx(42.0, abs=0.2)
    assert hearing.playing is True
    assert hearing.next_song_id == "b"
    assert hearing.duration == 200
    assert hearing.gain == 0.5


def test_a_paused_window_is_not_moved_on(client):
    _start(client)
    _update(dict(_snapshot(["a"]), playing=False, position=40.0))
    party.tab_snapshot_at = time.time() - 30.0
    hearing = party.host_hearing()
    assert hearing.playing is False
    assert hearing.position == 40.0
    assert hearing.next_song_id is None


def test_a_gain_out_of_range_is_ignored(client):
    _start(client)
    _update(dict(_snapshot(["a"]), party_gain=1000))
    assert party.host_hearing().gain == 1.0


def test_a_station_is_followed_by_its_own_address(client):
    _start(client)
    snapshot = _radio_snapshot()
    snapshot["radio"]["stream_url"] = "https://station.example/live.mp3"
    _update(snapshot)
    hearing = party.host_hearing()
    assert hearing.radio_url == "https://station.example/live.mp3"
    assert hearing.song_id is None and hearing.playing is True
    # ...which guests never see.
    party.settings.listen_kbps = 192
    party.rebuild()
    assert "live.mp3" not in str(party.snapshot)


def test_a_station_address_that_is_not_http_is_not_decoded(client):
    _start(client)
    snapshot = _radio_snapshot()
    snapshot["radio"]["stream_url"] = "file:///etc/passwd"
    _update(snapshot)
    assert party.host_hearing() is None


def test_the_stream_follows_the_cast_while_the_host_casts(client, default_session):
    _start(client)
    _update(_snapshot(["x"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b", "c"], index=1)
    st = default_session.state
    st.clock.start(25.0)
    st.current_track_gain = 0.8
    hearing = party.host_hearing()
    assert hearing.song_id == "b"
    assert hearing.position == pytest.approx(25.0, abs=0.2)
    assert hearing.next_song_id == "c"
    assert hearing.gain == 0.8
    st.clock.pause(25.0)
    assert party.host_hearing().playing is False


class _FakeEngine:
    picked = None

    def __init__(self, epoch):
        from core.mix_timeline import Timeline

        self.epoch = epoch
        self.stopped = False
        self.timeline = Timeline()
        self.timeline.mark(0, "a", 0, 0.0, playing=True)

    def stop(self):
        self.stopped = True


def test_the_windows_mix_is_followed_by_its_stream_time(client, default_session, monkeypatch):
    """With transitions on, the host's window plays a mix; guests are read
    the same mix from where the window is in it."""
    from core import local_mixes
    from core.local_mixes import LocalMix

    _start(client)
    engine = _FakeEngine("e1")
    mix = LocalMix(default_session.session_id, "p1", engine, [])
    monkeypatch.setitem(local_mixes._mixes, (default_session.session_id, "p1"), mix)
    about = {"player": "p1", "epoch": "e1", "stream_time": 300.0}
    snapshot = dict(_snapshot(["a"], session_id=default_session.session_id), party_mix=about)
    _update(snapshot)
    party.tab_snapshot_at = time.time() - 2.0
    hearing = party.host_hearing()
    assert hearing.mix is engine
    assert hearing.mix_time == pytest.approx(302.0, abs=0.2)
    # An answer about an older run of the mix is no answer.
    _update(dict(snapshot, party_mix=dict(about, epoch="old")))
    assert party.host_hearing().mix is None
    _update(dict(snapshot, party_mix=dict(about, player="other")))
    assert party.host_hearing().mix is None


def test_a_cast_mix_is_followed_by_its_clock(client, default_session):
    _start(client)
    _update(_snapshot(["x"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b"], index=0)
    st = default_session.state
    st.mix = _FakeEngine("e1")
    st.clock.start(80.0)
    hearing = party.host_hearing()
    assert hearing.mix is st.mix
    assert hearing.mix_time == pytest.approx(80.0, abs=0.2)
    st.mix = None


async def test_the_stream_is_decoded_from_the_hosts_media_server(
    client, default_session, monkeypatch
):
    _start(client)
    _update(_snapshot(["a"], session_id=default_session.session_id))
    monkeypatch.setattr(
        default_session.media, "get_stream_url", lambda song_id: f"http://nav/stream/{song_id}"
    )
    assert await party._stream_url("a") == "http://nav/stream/a"
    party.host_session_id = "gone"
    assert await party._stream_url("a") is None


async def test_listening_guests_get_bars_from_the_stream_itself(fake_broadcaster):
    _sid, guest = _listening_party()
    with pytest.raises(party_routes.HTTPException) as e:
        await party_routes.listen_visualizer(with_waveform=False, guest=guest)
    assert e.value.status_code == 404  # nothing to analyse before anyone listens

    broadcaster = await party.listen()
    bands: asyncio.Queue = asyncio.Queue()
    broadcaster.watch_bands = lambda waveform: bands
    broadcaster.unwatch_bands = lambda q: None
    resp = await party_routes.listen_visualizer(with_waveform=False, guest=guest)
    gen = resp.body_iterator
    try:
        await gen.__anext__()  # retry
        bands.put_nowait([(10.0, [0.5, 0.25])])
        message = await gen.__anext__()
        assert message.startswith("data: ")
        assert '"frames":[[10.0,[0.5,0.25]]]' in message
        assert '"epoch":"epoch-192"' in message
        assert party_routes._listen_visualizers == 1
        bands.put_nowait([(10.5, [0.5], b"\x80")])
        assert '"frames":[[10.5,[0.5],"gA=="]]' in await gen.__anext__()
        bands.put_nowait(None)
        with pytest.raises(StopAsyncIteration):
            await gen.__anext__()
    finally:
        await gen.aclose()
    assert party_routes._listen_visualizers == 0


def test_guests_get_the_waveform_of_the_song_playing_only(client, guest_client, monkeypatch):
    calls = []

    async def fake_waveform(song_id, url):
        calls.append((song_id, url))
        return [0.1, 0.5]

    monkeypatch.setattr("core.waveform.get_waveform", fake_waveform)

    async def stream_url(song_id):
        return f"http://nav/{song_id}"

    monkeypatch.setattr(party, "_stream_url", stream_url)
    token = _start(client)
    _update(_snapshot(["a", "b"]))
    _join(guest_client, token)
    assert guest_client.get("/party/api/waveform?id=a").json() == {"peaks": [0.1, 0.5]}
    # Queued, not playing: nothing to show yet, and no decode for it.
    assert guest_client.get("/party/api/waveform?id=b").status_code == 404
    assert guest_client.get("/party/api/waveform?id=../x").status_code == 400
    assert calls == [("a", "http://nav/a")]


async def test_a_listening_guest_gets_the_waveform_of_what_it_still_hears(fake_broadcaster):
    from core.party_broadcast import TimelineEntry

    _listening_party()
    _update(_snapshot(["b"]))
    broadcaster = await party.listen()
    broadcaster.timeline = [TimelineEntry(0.0, "a", 0.0, True), TimelineEntry(9.0, "b", 0.0, True)]
    assert party.playing_song_ids() == {"a", "b"}


async def test_guests_asking_at_once_share_one_decode(fake_broadcaster, monkeypatch):
    decodes = 0
    release = asyncio.Event()

    async def slow_waveform(song_id, url):
        nonlocal decodes
        decodes += 1
        await release.wait()
        return [0.3]

    async def stream_url(song_id):
        return "http://nav/a"

    monkeypatch.setattr("core.waveform.get_waveform", slow_waveform)
    monkeypatch.setattr(party, "_stream_url", stream_url)
    _sid, guest = _listening_party()
    _, other = party.join("Ben", "203.0.113.6")
    _update(_snapshot(["a"]))
    first = asyncio.create_task(party_routes.guest_waveform(id="a", guest=guest))
    second = asyncio.create_task(party_routes.guest_waveform(id="a", guest=other))
    await asyncio.sleep(0)
    release.set()
    assert await first == await second == {"peaks": [0.3]}
    assert decodes == 1
    # Not kept: the next request decodes again.
    release.clear()
    release.set()
    await party_routes.guest_waveform(id="a", guest=guest)
    assert decodes == 2


# ── Leaving, joining, host controls ─────────────────────────────────────────


def test_leaving_removes_the_guest_and_their_cookie(client, guest_client):
    token = _start(client)
    _join(guest_client, token)
    resp = guest_client.post("/party/api/leave")
    assert resp.status_code == 200
    assert 'beacon_party=""' in resp.headers["set-cookie"]
    assert party.sessions == {}
    assert guest_client.get("/party/api/state").status_code == 401


def test_leaving_without_being_a_guest_is_harmless(client, guest_client):
    _start(client)
    assert guest_client.post("/party/api/leave").status_code == 200


def test_a_full_party_turns_new_guests_away(client, guest_client, monkeypatch):
    import core.party as party_module

    token = _start(client)
    monkeypatch.setattr(party_module, "MAX_GUESTS", 0)
    resp = _join(guest_client, token)
    assert resp.status_code == 503
    assert "set-cookie" not in resp.headers


def test_a_write_without_any_origin_is_let_through(client, guest_client):
    """Only a browser sends Origin, and it always does on a POST - curl and
    the like are no cross-site risk."""
    token = _start(client)
    del guest_client.headers["Origin"]
    assert _join(guest_client, token).status_code == 200


@pytest.mark.parametrize(
    ("method", "path", "body"),
    [
        ("post", "/party-host/rotate", None),
        ("post", "/party-host/probe", {"origin": "https://party.example"}),
    ],
)
def test_host_actions_on_no_party_are_not_found(client, method, path, body):
    assert getattr(client, method)(path, json=body).status_code == 404


@pytest.mark.parametrize("change", ["kick", "disable"])
def test_guests_hear_at_once_that_they_are_out(client, guest_client, change):
    """Their page reads its state again only when told to."""
    _join(guest_client, _start(client))
    guest_id = client.get("/party-host/status").json()["guests"][0]["guest_id"]
    updates = party.event_bus.subscribe()
    if change == "kick":
        client.delete(f"/party-host/guests/{guest_id}")
    else:
        client.post("/party-host/disable")
    assert updates.get_nowait() == {"kind": "update"}


def test_kicking_a_guest_who_is_not_there_is_not_found(client):
    _start(client)
    assert client.delete("/party-host/guests/nobody").status_code == 404


def test_the_setup_test_runs_against_the_origin_alone(client, monkeypatch):
    from core import party_probe

    probed = []

    class Result:
        steps = ()

        def as_dict(self):
            return {"steps": []}

    async def fake_probe(origin):
        probed.append(origin)
        return Result()

    monkeypatch.setattr(party_probe, "probe", fake_probe)
    _start(client)
    resp = client.post("/party-host/probe", json={"origin": "https://party.example:8443/"})
    assert resp.status_code == 200
    assert probed == ["https://party.example:8443"]


def test_the_probe_answer_is_rate_limited_per_address(client, guest_client, monkeypatch):
    _start(client)
    monkeypatch.setattr(party_routes, "PROBES_PER_IP", (2, 600))
    codes = [guest_client.get("/party/api/probe?n=made-up").status_code for _ in range(3)]
    assert codes == [404, 404, 429]


# ── Guest API leftovers ─────────────────────────────────────────────────────


def test_an_album_the_host_does_not_have_is_not_found(client, guest_client, relay):
    token = _start(client)
    _join(guest_client, token)
    relay["answers"]["album-request"] = {"album": None, "songs": []}
    assert guest_client.get("/party/api/albums/al-1").status_code == 404


def test_a_renderer_error_that_is_no_refusal_stays_an_error(client, guest_client, relay):
    token = _start(client)
    _join(guest_client, token)
    _update(_snapshot(["a"]))
    relay["answers"]["party-wish"] = "renderer exploded"
    resp = guest_client.post("/party/api/wishes", json={"song_id": "b"})
    assert resp.status_code == 502


def test_cover_without_the_hosts_session_is_not_found(client, guest_client):
    token = _start(client)
    _update(_snapshot(["a"], session_id="gone"))
    _join(guest_client, token)
    guest_client.get("/party/api/state")
    assert "cov-a" in party.covers
    assert guest_client.get("/party/api/cover?id=cov-a").status_code == 404


def _with_backdrop(client, guest_client):
    token = _start(client)
    snapshot = _snapshot(["a"])
    snapshot["party_backdrop"] = "https://assets.fanart.tv/fanart/music/x/bg.jpg"
    _update(snapshot)
    _join(guest_client, token)


def test_a_backdrop_not_cached_yet_is_fetched_and_kept(client, guest_client, monkeypatch):
    _with_backdrop(client, guest_client)
    stored = {}
    monkeypatch.setattr("core.fanart.get_cached_image", lambda url: None)

    async def fetch(url):
        return b"jpeg", "image/jpeg"

    monkeypatch.setattr("core.fanart.fetch_image", fetch)
    monkeypatch.setattr("core.fanart.store_image", lambda url, data: stored.update({url: data}))
    resp = guest_client.get("/party/api/backdrop")
    assert resp.status_code == 200 and resp.content == b"jpeg"
    assert stored == {"https://assets.fanart.tv/fanart/music/x/bg.jpg": b"jpeg"}


def test_a_backdrop_that_cannot_be_fetched_is_not_found(client, guest_client, monkeypatch):
    _with_backdrop(client, guest_client)
    monkeypatch.setattr("core.fanart.get_cached_image", lambda url: None)

    async def fetch(url):
        return None

    monkeypatch.setattr("core.fanart.fetch_image", fetch)
    assert guest_client.get("/party/api/backdrop").status_code == 404


async def test_events_tell_the_guest_of_every_change():
    _, gen, _ = await _open_stream()
    try:
        _update(_snapshot(["a", "b"], index=1))
        await party.broadcast()
        update = await gen.__anext__()
        assert update.startswith("data: ") and '"title": "Title b"' in update
    finally:
        await gen.aclose()


# ── Visualizer stream ───────────────────────────────────────────────────────


async def test_the_visualizer_stream_sends_bars_and_idles_between_them():
    from unittest.mock import patch

    party.enable()
    _, guest = party.join("Anna", "203.0.113.5")
    resp = await party_routes.visualizer(with_waveform=False, guest=guest)
    gen = resp.body_iterator
    try:
        assert await gen.__anext__() == "retry: 3000\n\n"
        party._on_frame([0.12345, 0.5])
        assert await gen.__anext__() == 'data: {"bands": [0.123, 0.5]}\n\n'
        with patch("routes.party.asyncio.wait_for", _time_out):
            assert await gen.__anext__() == ": idle\n\n"
        assert len(party.visualizer_queues) == 1
    finally:
        await gen.aclose()
    assert party.visualizer_queues == []


async def test_the_visualizer_stream_carries_the_waveform_when_asked():
    class Analyzer:
        last_waveform = b"\x00\xff"

    party.enable()
    _, guest = party.join("Anna", "203.0.113.5")
    resp = await party_routes.visualizer(with_waveform=True, guest=guest)
    gen = resp.body_iterator
    party._visualizer_analyzer = Analyzer()
    try:
        await gen.__anext__()
        party._on_frame([0.5])
        assert await gen.__anext__() == 'data: {"bands": [0.5], "waveform": "AP8="}\n\n'
    finally:
        party._visualizer_analyzer = None
        await gen.aclose()


async def test_the_visualizer_stream_ends_with_the_guest():
    party.enable()
    _, guest = party.join("Anna", "203.0.113.5")
    resp = await party_routes.visualizer(with_waveform=False, guest=guest)
    gen = resp.body_iterator
    await gen.__anext__()
    party.kick(guest.guest_id)
    with pytest.raises(StopAsyncIteration):
        await gen.__anext__()
    assert party.visualizer_queues == []


async def test_visualizer_streams_are_capped(monkeypatch):
    monkeypatch.setattr(party_routes, "MAX_VISUALIZER_STREAMS", 0)
    party.enable()
    _, guest = party.join("Anna", "203.0.113.5")
    for open_stream in (party_routes.visualizer, party_routes.listen_visualizer):
        with pytest.raises(party_routes.HTTPException) as e:
            await open_stream(guest=guest)
        assert e.value.status_code == 429


async def test_listening_streams_are_capped_in_total(fake_broadcaster, monkeypatch):
    monkeypatch.setattr(party_routes, "MAX_LISTEN_STREAMS", 0)
    _sid, guest = _listening_party()
    with pytest.raises(party_routes.HTTPException) as e:
        await party_routes.listen(_listen_request(), c="conn1", guest=guest)
    assert e.value.status_code == 429


# ── Page ────────────────────────────────────────────────────────────────────


def test_the_bare_prefix_redirects_to_the_page(client, guest_client):
    _start(client)
    resp = guest_client.get("/party", follow_redirects=False)
    assert resp.status_code == 308 and resp.headers["location"] == "/party/"


def test_without_a_built_page_there_is_nothing_to_serve(client, guest_client, built_page):
    _start(client)
    (built_page / "index.html").unlink()
    assert guest_client.get("/party/").status_code == 404


# ── Housekeeping ────────────────────────────────────────────────────────────


def test_the_rate_limit_window_slides(monkeypatch):
    import core.party as party_module

    now = [1000.0]
    monkeypatch.setattr(party_module.time, "monotonic", lambda: now[0])
    limiter = party_module.RateLimiter()
    assert limiter.hit("k", 2, 60) and limiter.hit("k", 2, 60)
    assert not limiter.hit("k", 2, 60)
    now[0] += 61
    assert limiter.hit("k", 2, 60)


def test_pruning_forgets_keys_with_nothing_left_in_their_window(monkeypatch):
    import core.party as party_module

    now = [1000.0]
    monkeypatch.setattr(party_module.time, "monotonic", lambda: now[0])
    limiter = party_module.RateLimiter()
    limiter.hit("old", 5, 60)
    now[0] += 3601
    limiter.hit("recent", 5, 60)
    limiter.prune(3600)
    assert list(limiter._hits) == ["recent"]


def test_the_rate_limiter_remembers_only_what_it_counted(monkeypatch):
    import core.party as party_module

    now = [1000.0]
    monkeypatch.setattr(party_module.time, "monotonic", lambda: now[0])
    limiter = party_module.RateLimiter()
    assert not limiter.exceeded("asked", 1, 60)
    assert not limiter._hits
    long = "k" * 100_000
    assert limiter.hit(long, 1, 60) and limiter.exceeded(long, 1, 60)
    assert not limiter.exceeded(long + "x", 1, 60)
    assert max(map(len, limiter._hits)) < 1000
    limiter.hit("longer window", 1, 600)
    now[0] += 61
    limiter.exceeded("asked", 1, 60)
    assert limiter.exceeded("longer window", 1, 600)
    # Nothing has to be counted for the rest to go.
    now[0] += 600
    limiter.exceeded("asked", 1, 60)
    assert not limiter._hits


def test_artwork_and_song_memory_stay_bounded(monkeypatch):
    import core.party as party_module

    monkeypatch.setattr(party_module, "COVER_MEMORY", 3)
    monkeypatch.setattr(party_module, "SONG_MEMORY", 3)
    party.enable()
    for n in range(5):
        party.remember_cover(f"cov-{n}")
        party.remember_song({"id": f"s{n}", "title": "t"})
    assert list(party.covers) == ["cov-2", "cov-3", "cov-4"]
    assert list(party.songs) == ["s2", "s3", "s4"]


async def test_the_reaper_ends_a_stale_party_and_tells_the_guests(monkeypatch):
    import core.party as party_module

    party.enable()
    _, guest = party.join("Anna", "203.0.113.5")
    stale = [False]
    monkeypatch.setattr(party_module, "REAP_INTERVAL", 0.01)
    monkeypatch.setattr(party, "is_stale", lambda: stale[0])
    pruned = []
    monkeypatch.setattr(party.limiter, "prune", pruned.append)
    task = asyncio.create_task(party_module.reap_stale_party())
    try:
        await asyncio.sleep(0.05)
        assert party.enabled and pruned
        stale[0] = True
        await asyncio.sleep(0.05)
        assert not party.enabled
        assert party.guest_alive(guest) is False
    finally:
        task.cancel()


async def test_a_failing_lyrics_lookup_is_not_retried_for_the_song(
    client, guest_client, default_session, monkeypatch
):
    token = _start(client)
    _update(_snapshot(["a", "b"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b"], index=1)
    _join(guest_client, token)
    asked = []

    async def broken(song, sources):
        asked.append(song["id"])
        raise RuntimeError("lrclib down")

    monkeypatch.setattr(lyrics_lookup, "auto_for_party", broken)
    party.rebuild()
    await asyncio.sleep(0.05)
    party.rebuild()
    await asyncio.sleep(0.05)
    assert asked == ["b"]
    assert guest_client.get("/party/api/lyrics").json()["lines"] == []


async def test_a_failing_background_lookup_leaves_no_backdrop(
    client, guest_client, default_session, monkeypatch
):
    token = _start(client)
    _update(_snapshot(["a", "b"], session_id=default_session.session_id))
    _cast(default_session, ["a", "b"], index=1)
    _join(guest_client, token)

    async def broken(artist):
        raise RuntimeError("fanart down")

    monkeypatch.setattr(fanart_module, "get_artist_art", broken)
    party.rebuild()
    await asyncio.sleep(0.05)
    assert guest_client.get("/party/api/state").json()["backdrop"] is False


async def test_an_encoder_that_will_not_start_means_no_listening_along(monkeypatch):
    import core.party as party_module

    class Unstartable(_FakeBroadcaster):
        async def start(self):
            raise FileNotFoundError("ffmpeg")

    monkeypatch.setattr(party_module, "Broadcaster", Unstartable)
    _listening_party()
    assert await party.listen() is None
    assert party.broadcaster is None


# ── Libraries guests may use (#108) ──────────────────────────────────────────


def test_the_host_picks_the_libraries_guests_may_use(client):
    _start(client, library_folders=["2", "2"])
    assert client.get("/party-host/status").json()["library_folders"] == ["2"]
    body = {"max_pending_per_guest": 3, "skip_ratio": 0.5, "library_folders": []}
    assert client.post("/party-host/settings", json=body).json()["library_folders"] == []


def test_party_settings_without_libraries_leave_the_guests_ones_as_they_are(client):
    """A window that does not know its libraries yet sends none: that must
    not open every library of the main server."""
    _start(client, library_folders=["2"])
    body = {"max_pending_per_guest": 4, "skip_ratio": 0.5}
    answer = client.post("/party-host/settings", json=body).json()
    assert answer["library_folders"] == ["2"]
    assert answer["max_pending_per_guest"] == 4


def test_a_library_selection_that_is_no_library_id_is_refused(client):
    _start(client)
    body = {"max_pending_per_guest": 3, "skip_ratio": 0.5, "library_folders": ["x" * 65]}
    assert client.post("/party-host/settings", json=body).status_code == 422


def test_the_window_is_told_which_libraries_guests_may_search(client, guest_client, relay):
    token = _start(client, library_folders=["2"])
    _join(guest_client, token)
    guest_client.get("/party/api/songs", params={"search": "harbor"})
    guest_client.get("/party/api/albums/al-1")
    guest_client.post("/party/api/wishes", json={"song_id": "s1"})
    assert [payload["folders"] for _, payload in relay["queries"]] == [["2"], ["2"]]
    assert relay["commands"][-1][1]["folders"] == ["2"]


def test_with_every_library_open_the_window_is_told_so(client, guest_client, relay):
    # An empty list rather than nothing: the window would otherwise apply the
    # host's own choice of libraries to the guests.
    token = _start(client)
    _join(guest_client, token)
    guest_client.get("/party/api/songs", params={"search": "harbor"})
    assert relay["queries"][0][1]["folders"] == []


def test_a_wish_from_another_library_is_refused_on_the_cast(casting_party, monkeypatch, client):
    token, session = casting_party
    body = {"max_pending_per_guest": 3, "skip_ratio": 0.5, "library_folders": ["2"]}
    client.post("/party-host/settings", json=body)
    (anna,) = _guests(token, ["Anna"])
    asked = []

    async def allowed(media, song_id, folders):
        asked.append((song_id, folders))
        return song_id == "mine"

    monkeypatch.setattr(party_routes.party_library, "song_allowed", allowed)
    assert _wish(anna, "elsewhere").status_code == 404
    assert _wish(anna, "mine").status_code == 200
    assert asked == [("elsewhere", ["2"]), ("mine", ["2"])]
    assert _queue(session) == ["now", "mine", "h1", "h2"]
