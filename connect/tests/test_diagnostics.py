"""Tests for core/diagnostics.py and GET /diagnostics - what connect adds to
the setup summary a user copies into a bug report. The one rule that matters
beyond the values themselves: nothing that names a place, a person or an
address leaves here."""

import asyncio
import json
import os
import time
from pathlib import Path
from unittest.mock import patch

import pytest
from fastapi.testclient import TestClient

from core import auth, diagnostics, log_reader, paths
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


def _line(t, level, source, message):
    return f"2026-12-{t} {level:<7} {source:<9}{message}\n"


def _messages(result):
    return [e["message"] for e in result["entries"]]


LOG = (
    _line("09 23:58:02", "INFO", "main", log_reader.START_MARKER)
    + _line("09 23:59:40", "DEBUG", "sonos", "[poll] room A")
    + _line("10 00:00:01", "WARNING", "delivery", "room B paused")
    + _line("10 00:00:03", "ERROR", "delivery", "room B stopped")
    + "Traceback (most recent call last):\n"
    + "OSError: timed out\n"
    + _line("10 08:15:00", "INFO", "mix", "Crossfade ready")
)


def test_entries_keep_their_traceback_and_span_the_rotated_part(log_path):
    (log_path.parent / "connect.log.1").write_text(_line("08 10:00:00", "INFO", "main", "old"))
    log_path.write_text(LOG)

    result = log_reader.read(log_reader.Filters())

    assert _messages(result)[0] == "old"
    stopped = result["entries"][4]
    assert stopped["more"] == ["Traceback (most recent call last):", "OSError: timed out"]
    assert stopped["t"] == "2026-12-10T00:00:03"
    assert (stopped["level"], stopped["source"]) == ("ERROR", "delivery")
    assert result["entries"][1]["restart"] is True
    assert (result["first"], result["last"]) == ("2026-12-08T10:00:00", "2026-12-10T08:15:00")


def test_each_filter_narrows_and_counts_the_others(log_path):
    log_path.write_text(LOG)

    problems = log_reader.read(log_reader.Filters(problems=True))
    assert _messages(problems) == ["room B paused", "room B stopped"]
    # The categories count what picking one would show: warnings and errors.
    assert problems["categories"] == {"delivery": 2}

    delivery = log_reader.read(log_reader.Filters(categories=("delivery", "mix")))
    assert _messages(delivery) == ["room B paused", "room B stopped", "Crossfade ready"]
    assert delivery["problems"] == 2
    # ...and every category stays offered while some are picked.
    assert set(delivery["categories"]) == {"main", "sonos", "delivery", "mix"}

    night = log_reader.read(
        log_reader.Filters(start="2026-12-10T00:00:01", end="2026-12-10T00:00:02")
    )
    assert _messages(night) == ["room B paused"]

    traceback = log_reader.read(log_reader.Filters(query="TIMED OUT"))
    assert _messages(traceback) == ["room B stopped"]


def test_the_timeline_shows_when_problems_happened_whatever_the_level(log_path, monkeypatch):
    monkeypatch.setattr(log_reader, "HISTOGRAM_BUCKETS", 4)
    log_path.write_text(LOG)

    # From 23:58:02 to 08:15:00 in four slices: the night's warning and
    # error both fall in the first; the morning's line in the last.
    result = log_reader.read(log_reader.Filters(problems=True, start="2026-12-10T08:00:00"))
    assert result["histogram"] == [[2, 1, 1], [0, 0, 0], [0, 0, 0], [1, 0, 0]]
    assert result["restarts"] == ["2026-12-09T23:58:02"]

    # ...but the areas and the search narrow it, as they do the list.
    mix = log_reader.read(log_reader.Filters(categories=("mix",)))
    assert mix["histogram"] == [[0, 0, 0], [0, 0, 0], [0, 0, 0], [1, 0, 0]]
    found = log_reader.read(log_reader.Filters(query="stopped"))
    assert found["histogram"] == [[0, 0, 1], [0, 0, 0], [0, 0, 0], [0, 0, 0]]


def test_only_the_newest_entries_go_out(log_path):
    log_path.write_text(LOG)
    result = log_reader.read(log_reader.Filters(), limit=2)
    assert _messages(result) == ["room B stopped", "Crossfade ready"]
    assert (result["matched"], result["truncated"]) == (5, True)


def test_no_log_yet_is_an_empty_view(log_path):
    result = log_reader.read(log_reader.Filters())
    assert (result["entries"], result["size"], result["cursor"]) == ([], 0, None)


def test_following_returns_only_what_was_written_since(log_path):
    log_path.write_text(LOG)
    first = log_reader.read(log_reader.Filters())

    with open(log_path, "a") as f:
        f.write(_line("10 08:16:00", "ERROR", "mix", "Decoder gone"))
        f.write("half a line without its newl")

    later = log_reader.read_since(first["cursor"], log_reader.Filters())
    # The last entry sent comes again, for lines written onto it since.
    assert _messages(later) == ["Crossfade ready", "Decoder gone"]
    assert later["from_pos"] == first["entries"][-1]["pos"]
    # Counted once: the resent entry is not new.
    assert (later["problems"], later["categories"]) == (1, {"mix": 1})

    with open(log_path, "a") as f:
        f.write("ine\n")
    rest = log_reader.read_since(later["cursor"], log_reader.Filters())
    assert rest["entries"][0]["more"] == ["half a line without its newline"]


def test_a_line_still_being_written_waits_for_its_end(log_path):
    log_path.write_text(LOG + "2026-12-10 08:16:00 ERROR   mix      Deco")

    result = log_reader.read(log_reader.Filters())

    assert _messages(result)[-1] == "Crossfade ready"
    assert result["cursor"].endswith(f":{len(LOG)}")


def test_a_traceback_written_after_its_line_joins_it(log_path):
    log_path.write_text(_line("10 08:16:00", "ERROR", "mix", "Decoder gone"))
    first = log_reader.read(log_reader.Filters())

    with open(log_path, "a") as f:
        f.write("Traceback (most recent call last):\n")

    later = log_reader.read_since(first["cursor"], log_reader.Filters())
    assert later["entries"][0]["more"] == ["Traceback (most recent call last):"]


def test_a_rotation_makes_the_view_start_over(log_path):
    log_path.write_text(LOG)
    cursor = log_reader.read(log_reader.Filters())["cursor"]

    os.replace(log_path, log_path.parent / "connect.log.1")
    # Longer than the old one was: only the file itself tells them apart.
    log_path.write_text(_line("10 09:00:00", "INFO", "main", "fresh " * 100))

    assert log_reader.read_since(cursor, log_reader.Filters()) == {"reset": True}
    assert log_reader.read_since("nonsense", log_reader.Filters()) == {"reset": True}


def _client(address):
    c = TestClient(app, client=(address, 50000))
    c.headers.update({"X-Connect-Token": auth.TOKEN})
    return c


def test_the_route_passes_the_filters_on(log_path, default_session):
    log_path.write_text(LOG)
    default_session.account_is_admin = True

    with _client("192.168.1.20") as c:
        r = c.get(
            "/diagnostics/log",
            params={"problems": "true", "category": ["delivery", "mix"], "q": "stopped"},
        )
        assert _messages(r.json()) == ["room B stopped"]
        cursor = r.json()["cursor"]
        assert c.get("/diagnostics/log", params={"since": cursor}).json()["entries"] == [
            {**c.get("/diagnostics/log").json()["entries"][-1]}
        ]


def test_the_download_is_the_whole_log_oldest_first(log_path, default_session):
    (log_path.parent / "connect.log.1").write_text("old\n")
    log_path.write_text("new\n")
    default_session.account_is_admin = True

    with _client("192.168.1.20") as c:
        r = c.get("/diagnostics/log/download")

    assert r.status_code == 200
    assert r.text == "old\nnew\n"
    assert "attachment" in r.headers["content-disposition"]


def test_the_download_holds_what_the_filters_show_as_written(log_path, default_session):
    (log_path.parent / "connect.log.1").write_text(
        _line("08 10:00:00", "ERROR", "delivery", "older trouble")
        + _line("08 10:00:05", "INFO", "delivery", "fine again")
    )
    log_path.write_text(LOG)
    default_session.account_is_admin = True

    with _client("192.168.1.20") as c:
        r = c.get("/diagnostics/log/download?problems=true&category=delivery&start=2026-12-08")

    assert r.status_code == 200
    # Every match across both parts, the traceback with its entry, and the
    # last entry up to the end of the file.
    assert r.text == (
        _line("08 10:00:00", "ERROR", "delivery", "older trouble")
        + _line("10 00:00:01", "WARNING", "delivery", "room B paused")
        + _line("10 00:00:03", "ERROR", "delivery", "room B stopped")
        + "Traceback (most recent call last):\n"
        + "OSError: timed out\n"
    )
    with _client("192.168.1.20") as c:
        last = c.get("/diagnostics/log/download?category=mix").text
    assert last == _line("10 08:15:00", "INFO", "mix", "Crossfade ready")


def test_a_user_who_is_no_admin_cannot_read_the_log_from_elsewhere(log_path, default_session):
    log_path.write_text("alice played something\n")
    default_session.account_is_admin = False

    with _client("192.168.1.20") as c:
        assert c.get("/diagnostics/log").status_code == 403
        assert c.get("/diagnostics/log/download").status_code == 403
        assert c.get("/diagnostics/log/names").status_code == 403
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
        assert _messages(c.get("/diagnostics/log").json()) == ["line"]


def test_in_docker_a_local_address_is_no_reason_to_show_the_log(
    log_path, default_session, monkeypatch
):
    monkeypatch.setattr("core.auth.HOSTED", True)
    default_session.account_is_admin = False
    with _client("127.0.0.1") as c:
        assert c.get("/diagnostics/log").status_code == 403


def test_an_admin_reads_the_log_from_anywhere(log_path, default_session):
    log_path.write_text("line\n")
    default_session.account_is_admin = True

    with _client("93.184.216.34") as c:
        assert _messages(c.get("/diagnostics/log").json()) == ["line"]


def test_the_download_without_a_log_says_so(log_path, default_session):
    default_session.account_is_admin = True
    with _client("127.0.0.1") as c:
        assert c.get("/diagnostics/log/download").status_code == 404


def test_the_names_to_hide_come_from_everything_connect_knows(
    default_session, tmp_path, monkeypatch
):
    import json

    from core import account_settings, accounts, log_names
    from core.state import ctx
    from delivery import credentials

    monkeypatch.setattr(credentials, "_PATH", str(tmp_path / "airplay.json"))
    monkeypatch.setattr(
        ctx, "discovered", {"sonos": [{"name": "Kitchen"}], "airplay": [{"name": "Den"}]}
    )
    default_session.display_name = "Alice"
    default_session.account_username = "alice"
    default_session.account_server_url = "https://music.home.example:4533"
    # Off or not found yet: known from what was set up for it.
    account_settings.save(
        "jellyfin",
        "http://jelly.lan:8096",
        "bob",
        {"speakerEqualizers": {"sonos:Study": {}}, "speakerFormats": {"dlna:Hall": "flac"}},
    )
    (tmp_path / "airplay.json").write_text(json.dumps({"HomePod": "secret"}))
    linked = {"url": "https://plex.example/", "username": "carol", "name": "P"}
    accounts.secrets("jellyfin", "http://jelly.lan:8096", "bob").replace(
        {"linked_servers": [linked]}
    )

    names = log_names.known_names()

    assert names == {
        "speakers": ["Den", "Hall", "HomePod", "Kitchen", "Study"],
        "accounts": ["Alice", "alice", "bob", "carol"],
        "hosts": ["jelly.lan", "music.home.example", "plex.example"],
    }
    with _client("127.0.0.1") as c:
        assert c.get("/diagnostics/log/names").json() == names


def test_the_names_skip_what_would_hide_the_log_itself(default_session, tmp_path, monkeypatch):
    from core import accounts, log_names
    from core.state import ctx
    from delivery import credentials

    monkeypatch.setattr(credentials, "_PATH", str(tmp_path / "airplay.json"))
    damaged = accounts.secrets("jellyfin", "http://jelly.lan:8096", "bob").path
    os.makedirs(os.path.dirname(damaged))
    Path(damaged).write_text("not json")
    monkeypatch.setattr(ctx, "discovered", {"sonos": [{"name": "A"}], "dlna": [{}]})
    default_session.account_server_url = "http://localhost:4533"

    assert log_names.known_names() == {"speakers": [], "accounts": [], "hosts": []}
