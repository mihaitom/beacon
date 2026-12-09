"""Tests for core/diagnostics.py and GET /diagnostics - what connect adds to
the setup summary a user copies into a bug report. The one rule that matters
beyond the values themselves: nothing that names a place, a person or an
address leaves here."""

import asyncio
import json
import time
from unittest.mock import patch

import pytest
from fastapi.testclient import TestClient

from core import auth, diagnostics, paths
from core.state import ctx
from main import app
from media import JellyfinClient, PlexClient, SubsonicClient


def _version(media, answer):
    with patch.object(type(media), "_get", lambda self, path, **_: answer(path)):
        return asyncio.run(diagnostics._version(media))


def test_a_navidrome_names_its_version():
    media = SubsonicClient("http://nav:4533")
    answer = {"status": "ok", "type": "navidrome", "serverVersion": "0.58.0 (abc)"}
    assert _version(media, lambda path: answer) == "0.58.0 (abc)"


def test_an_old_subsonic_server_has_no_version_to_give():
    media = SubsonicClient("http://sub:4040")
    assert _version(media, lambda path: {"status": "ok", "version": "1.16.1"}) == ""


def test_jellyfin_names_its_version_on_the_public_info():
    media = JellyfinClient("http://jf:8096", token="t", user_id="u")
    answers = {"/System/Info/Public": {"Version": "10.11.2", "ServerName": "home"}}
    assert _version(media, answers.__getitem__) == "10.11.2"


def test_plex_names_its_version_on_its_identity():
    media = PlexClient("http://plex:32400")
    answers = {
        "/identity": {"MediaContainer": {"version": "1.41.3.9314", "machineIdentifier": "x"}}
    }
    assert _version(media, answers.__getitem__) == "1.41.3.9314"


def test_an_unreachable_server_leaves_the_version_empty():
    def fail(path):
        raise ConnectionError("down")

    assert _version(SubsonicClient("http://nav:4533"), fail) == ""


def test_a_hanging_linked_server_does_not_hold_up_the_rest(monkeypatch):
    monkeypatch.setattr(diagnostics, "_VERSION_TIMEOUT", 0.2)
    main = SubsonicClient("http://nav:4533")
    slow = SubsonicClient("http://slow:4533")
    main.linked = {"k1": slow}

    def get(self, path, **_):
        if self is slow:
            time.sleep(1)
        return {"serverVersion": "0.58.0"}

    async def timed():
        started = time.monotonic()
        result = await diagnostics.servers(main)
        return result, time.monotonic() - started

    # Timed inside the loop: asyncio.run() itself still waits for the
    # stuck thread on the way out, which a running server never does.
    with patch.object(SubsonicClient, "_get", get):
        result, took = asyncio.run(timed())

    assert result == {"main_version": "0.58.0", "linked_versions": {"k1": ""}}
    assert took < 0.9


def test_speakers_are_models_without_names_or_addresses(monkeypatch):
    ctx.discovered = {
        "sonos": [{"name": "Kitchen", "ip": "192.168.1.30"}],
        "airplay": [
            {
                "name": "Living room",
                "address": "192.168.1.31",
                "model": "DeviceModel.AirPortExpressGen2",
            },
            {"name": "Den", "address": "192.168.1.32", "model": "DeviceModel.Unknown"},
        ],
        "chromecast": [{"name": "TV", "host": "192.168.1.33", "model": "Chromecast Audio"}],
        "dlna": [
            {"name": "Hall", "location": "http://192.168.1.34/desc.xml", "model": "Denon AVR"}
        ],
    }
    monkeypatch.setattr(diagnostics, "_sonos_model", lambda device: "Sonos One")

    found = asyncio.run(diagnostics.speakers())

    assert found == {
        "sonos": ["Sonos One"],
        "airplay": ["AirPortExpressGen2", ""],
        "chromecast": ["Chromecast Audio"],
        "dlna": ["Denon AVR"],
    }
    text = json.dumps(found)
    for private in ("Kitchen", "Living room", "TV", "Hall", "192.168."):
        assert private not in text


def test_a_sonos_that_does_not_answer_still_counts(monkeypatch):
    ctx.discovered = {"sonos": [{"name": "Kitchen", "ip": "192.168.1.30"}]}

    def fail(device):
        raise OSError("gone")

    monkeypatch.setattr(diagnostics, "_sonos_model", fail)
    assert asyncio.run(diagnostics.speakers())["sonos"] == [""]


def test_a_changed_trusted_proxies_is_reported_without_its_value(monkeypatch):
    monkeypatch.setenv("TRUSTED_PROXIES", "127.0.0.1/32,::1/128,172.16.0.0/12")
    install = diagnostics.install()
    assert install["trusted_proxies_custom"] is True
    assert "172.16" not in json.dumps(install)

    monkeypatch.setenv("TRUSTED_PROXIES", "127.0.0.1/32, ::1/128")
    assert diagnostics.install()["trusted_proxies_custom"] is False


def test_the_route_needs_the_token():
    with TestClient(app) as c:
        assert c.get("/diagnostics").status_code == 401


def test_the_route_answers_an_authenticated_session(client, default_session, monkeypatch):
    async def report(media):
        return {"servers": {}, "speakers": {}, "install": {}}

    monkeypatch.setattr(diagnostics, "report", report)
    assert client.get("/diagnostics").json() == {"servers": {}, "speakers": {}, "install": {}}


# ── The log ──────────────────────────────────────────────────────────────────


@pytest.fixture
def log_path(tmp_path, monkeypatch):
    path = tmp_path / "connect.log"
    monkeypatch.setattr(paths, "log_file", lambda: str(path))
    return path


def test_the_tail_starts_at_a_whole_line_and_spans_the_rotated_part(log_path):
    (log_path.parent / "connect.log.1").write_text("old 1\nold 2\n")
    log_path.write_text("new 1\nnew 2\n")

    whole = diagnostics.log_tail()
    assert whole["lines"] == ["old 1", "old 2", "new 1", "new 2"]
    assert whole["truncated"] is False

    # 14 bytes reach two bytes into the rotated part, "2\n" of "old 2",
    # which is not a whole line and is dropped.
    tail = diagnostics.log_tail(limit=14)
    assert tail["lines"] == ["new 1", "new 2"]
    assert tail["truncated"] is True
    assert tail["size"] == 24


def test_no_log_yet_is_an_empty_view(log_path):
    assert diagnostics.log_tail() == {"lines": [], "truncated": False, "size": 0}


def _client(address):
    c = TestClient(app, client=(address, 50000))
    c.headers.update({"X-Connect-Token": auth.TOKEN})
    return c


def test_the_download_is_the_whole_log_oldest_first(log_path, default_session):
    (log_path.parent / "connect.log.1").write_text("old\n")
    log_path.write_text("new\n")
    default_session.account_is_admin = True

    with _client("192.168.1.20") as c:
        r = c.get("/diagnostics/log/download")

    assert r.status_code == 200
    assert r.text == "old\nnew\n"
    assert "attachment" in r.headers["content-disposition"]


def test_a_user_who_is_no_admin_cannot_read_the_log_from_elsewhere(log_path, default_session):
    log_path.write_text("alice played something\n")
    default_session.account_is_admin = False

    with _client("192.168.1.20") as c:
        assert c.get("/diagnostics/log").status_code == 403
        assert c.get("/diagnostics/log/download").status_code == 403
        # nginx in front forwards the real address: it is not "this machine".
        with _client("127.0.0.1") as local:
            r = local.get("/diagnostics/log", headers={"X-Forwarded-For": "192.168.1.20"})
            assert r.status_code == 403


def test_the_machine_beacon_runs_on_may_read_the_log(log_path, default_session):
    """The desktop app's window talks to its own connect over loopback, and
    its user may not be an admin of the media server."""
    log_path.write_text("line\n")
    default_session.account_is_admin = False

    with _client("127.0.0.1") as c:
        assert c.get("/diagnostics/log").json()["lines"] == ["line"]


def test_an_admin_reads_the_log_from_anywhere(log_path, default_session):
    log_path.write_text("line\n")
    default_session.account_is_admin = True

    with _client("93.184.216.34") as c:
        assert c.get("/diagnostics/log").json()["lines"] == ["line"]


def test_the_download_without_a_log_says_so(log_path, default_session):
    default_session.account_is_admin = True
    with _client("127.0.0.1") as c:
        assert c.get("/diagnostics/log/download").status_code == 404
