"""core/data_migration.py: a data directory as Beacon 1 left it, read back
through the modules that use it now."""

import json
import os
import sqlite3
from pathlib import Path

import pytest

from core import (
    account_settings,
    accounts,
    api_keys,
    audiomuse,
    cast_permissions,
    client_id,
    data_migration,
    external_source,
    linked_servers,
    log_level,
    login_access,
    login_addresses,
    radio_stations,
)
from core.data_migration import MigrationFailed
from core.linked_servers import LinkedServer
from core.store import installation

NAVIDROME = "https://music.example"
PLEX = "plex://abc123"
ACCESS = {"kind": "basic", "username": "alice", "password": "app-password"}
LINKED = {
    "key": "k3f9",
    "name": "Other",
    "server_type": "subsonic",
    "url": "https://b.example",
    "credential": "u=bob&t=x&s=y",
    "username": "bob",
}
POLICY = {
    "mode": "allowlist",
    "default_allow": False,
    "accounts": ["alice"],
    "outside": {"mode": "admins", "accounts": []},
    "home_networks": [],
}
STATION = {"id": "1", "name": "KEXP", "streamUrl": "https://kexp", "homePageUrl": ""}


@pytest.fixture
def data(tmp_path):
    folder = tmp_path / "data"
    folder.mkdir()
    return folder


def _settings(url, name, **settings):
    identity = {"server_type": "subsonic", "server_url": url, "username": name}
    return {"identity": identity, **settings}


@pytest.fixture
def old(data):
    """Every file there was, and what sealed access somebody's device opens."""
    device_key = login_access.store("subsonic", NAVIDROME, "alice", "secret", ACCESS)
    sealed = accounts.secrets("subsonic", NAVIDROME, "alice")
    entries = sealed.read()["login_access"]
    os.remove(sealed.path)

    token = cast_permissions._token_key("server-token")
    login = login_addresses._login_key("subsonic", NAVIDROME, "cred")
    files = {
        "account_settings.json": {
            "h1": _settings(NAVIDROME, "alice", locale="de", fanartEnabled=False),
            "h2": _settings("https://music.example", "bob", locale="fr"),
        },
        "linked_servers.json": {"subsonic|music.example|alice": [LINKED]},
        "login_addresses.json": {
            "subsonic|music.example|alice": {
                "internal_url": "http://nd.lan",
                "logins": {login: {"username": "alice", "is_admin": True, "confirmed_at": 100}},
            }
        },
        "login_access.json": {"subsonic|music.example|alice": entries},
        "cast_permissions.json": {
            "servers": {"subsonic|music.example": POLICY},
            "known": {"subsonic|music.example": ["alice", "bob"]},
            "plex_tokens": {token: {"username": "carol", "server": PLEX}},
        },
        "radio_stations.json": [STATION],
        "external_sources.json": {
            "sources": [{"id": "s1", "name": "N", "base_url": "http://app.lan", "token": "t0k"}],
            "removed": {},
        },
        "airplay_credentials.json": {"HomePod": "creds"},
        "hue_lights.json": {"bridge_host": "h"},
        "server_link.json": {"url": "https://beacon.example"},
        "fanart_cache.json": {"mbid": {}},
    }
    for name, content in files.items():
        (data / name).write_text(json.dumps(content))
    for name, text in {
        "log_level.txt": "DEBUG",
        "fanart_api_key.txt": "own-key\n",
        "lastfm_api_key.txt": "dropped-key",
        "fanart_api_key.shared.txt": "lent-key",
        "audiomuse_url.txt": "http://muse.lan",
        ".beacon-instance-id": "instance",
        ".plex-client-id": "plex",
    }.items():
        (data / name).write_text(text)
    (data / "fanart_images").mkdir()
    (data / "fanart_images" / "a.webp").write_text("picture")
    with sqlite3.connect(data / "external_items.sqlite") as conn:
        conn.execute("CREATE TABLE items (id TEXT)")
    (data / "play-history").mkdir()
    (data / "play-history" / "play-history.db").write_text("history")
    return device_key


def _backup(data) -> Path:
    [folder] = data.glob("migration-backup-*")
    return folder


def _everything_arrived(data, device_key):
    alice = ("subsonic", NAVIDROME, "alice")
    assert account_settings.load(*alice) == {"locale": "de", "fanartEnabled": False}
    assert account_settings.load("subsonic", NAVIDROME, "bob") == {"locale": "fr"}
    assert linked_servers.stored_for(alice) == [LinkedServer(**LINKED)]
    assert login_addresses.chosen(*alice) == "http://nd.lan"
    assert login_addresses.confirmed_login("subsonic", NAVIDROME, "cred", now=200) == (
        "alice",
        True,
    )
    assert login_access.open_with_key("subsonic", NAVIDROME, device_key) == ACCESS
    assert cast_permissions.allowed_accounts("subsonic", NAVIDROME) == ["alice"]
    assert cast_permissions.outside_policy("subsonic", NAVIDROME) == ("admins", [])
    assert cast_permissions.known_accounts("subsonic", NAVIDROME) == ["alice", "bob"]
    assert cast_permissions.known_plex_account("server-token", PLEX) == "carol"
    assert radio_stations.list_stations() == [STATION]
    assert external_source.get_source("s1")["token"] == "t0k"
    assert log_level.initial_level() == "DEBUG"
    assert api_keys.stored("fanart") == "own-key"
    assert api_keys._read("api_keys", "lastfm") == ""
    assert api_keys._load_shared("fanart") == "lent-key"
    assert audiomuse.stored_url() == "http://muse.lan"
    assert client_id.stable_id(client_id.INSTANCE) == "instance"
    assert client_id.stable_id(client_id.PLEX) == "plex"
    assert json.loads((data / "pairings" / "airplay.json").read_text()) == {"HomePod": "creds"}
    assert json.loads((data / "pairings" / "hue.json").read_text()) == {"bridge_host": "h"}
    assert (data / "pairings" / "server-link.json").exists()
    assert (data / "external-items.sqlite").exists()
    assert (data / "beacon-cache" / "fanart" / "a.webp").read_text() == "picture"
    assert (data / "beacon-cache" / "fanart.json").exists()
    assert (data / "play-history" / "play-history.db").read_text() == "history"


def test_everything_is_found_at_its_new_place(data, old):
    before = {p.name: p.read_bytes() for p in data.iterdir() if p.is_file()}
    data_migration.run()
    _everything_arrived(data, old)

    assert sorted(p.name for p in data.iterdir()) == sorted(
        [
            "beacon.json",
            "secrets.json",
            "servers",
            "pairings",
            "external-items.sqlite",
            "play-history",
            "beacon-cache",
            _backup(data).name,
        ]
    )
    # Going back: the files of before, byte for byte. Caches are not among them.
    del before["fanart_cache.json"]
    assert {p.name: p.read_bytes() for p in _backup(data).iterdir()} == before
    assert os.name == "nt" or _backup(data).stat().st_mode & 0o077 == 0


def test_the_next_start_changes_nothing(data, old):
    data_migration.run()
    radio_stations.delete("1")
    data_migration.run()
    assert radio_stations.list_stations() == []
    assert installation().read()["layout"] == data_migration.LAYOUT
    assert len(list(data.glob("migration-backup-*"))) == 1


def test_a_fresh_installation_starts_with_the_layout(data):
    data_migration.run()
    assert installation().read() == {"layout": data_migration.LAYOUT}
    assert os.listdir(data) == ["beacon.json"]


@pytest.mark.parametrize("step", ["_write", "_copy_files", "_check", "_new_backup"])
def test_a_failure_leaves_the_old_files_and_the_next_start_gets_through(
    data, old, monkeypatch, step
):
    before = {p.name for p in data.iterdir()}

    def fails(*args):
        raise OSError("No space left on device")

    with monkeypatch.context() as m:
        m.setattr(data_migration, step, fails)
        with pytest.raises(MigrationFailed):
            data_migration.run()
    assert before <= {p.name for p in data.iterdir()}

    data_migration.run()
    _everything_arrived(data, old)


def test_what_did_not_arrive_stops_it(data, old, monkeypatch):
    monkeypatch.setattr(radio_stations, "list_stations", list)
    with pytest.raises(MigrationFailed, match="radio stations"):
        data_migration.run()
    assert (data / "radio_stations.json").exists()
    assert not list(data.glob("migration-backup-*"))


def test_interrupted_while_tidying_up_goes_on(data, old, monkeypatch):
    real_replace = os.replace

    def stuck(src, dst):
        if str(src).endswith(("linked_servers.json", "fanart_images")):
            raise PermissionError("in use")
        real_replace(src, dst)

    with monkeypatch.context() as m:
        m.setattr(data_migration.os, "replace", stuck)
        data_migration.run()
    assert (data / "linked_servers.json").exists()

    data_migration.run()
    assert (_backup(data) / "linked_servers.json").exists()
    _everything_arrived(data, old)


def test_two_entries_of_one_account_are_joined(data):
    (data / "account_settings.json").write_text(
        json.dumps(
            {
                "h1": _settings("http://music.example", "Alice", locale="de", a=1),
                "h2": _settings("https://music.example/", "alice", locale="en", b=2),
            }
        )
    )
    data_migration.run()
    assert account_settings.load("subsonic", NAVIDROME, "alice") == {
        "locale": "en",
        "a": 1,
        "b": 2,
    }


def test_damaged_files_stop_nothing_and_are_kept(data, old):
    (data / "linked_servers.json").write_text("{broken")
    (data / "radio_stations.json").write_text('{"not": "a list"}')
    (data / "log_level.txt").write_bytes(b"\xff\xfe")
    data_migration.run()
    assert (_backup(data) / "linked_servers.json").read_text() == "{broken"
    assert radio_stations.list_stations() == []
    assert account_settings.load("subsonic", NAVIDROME, "alice")["locale"] == "de"


def test_a_single_external_source_becomes_the_first_of_the_list(data):
    source = {"name": "Imports", "base_url": "http://app.lan", "token": "t"}
    (data / "external_source.json").write_text(json.dumps(source))
    data_migration.run()
    [stored] = external_source.load_sources()
    assert (stored["name"], stored["base_url"], stored["token"]) == tuple(source.values())


def test_the_own_librarys_files_are_left_to_it(data, old):
    (data / "library.db").write_text("db")
    data_migration.run()
    assert (data / "library.db").read_text() == "db"


def test_a_beacon_json_without_a_layout_is_not_a_finished_migration(data, old):
    (data / "beacon.json").write_text(json.dumps({"ids": {"jellyfin_device": "new"}}))
    data_migration.run()
    _everything_arrived(data, old)
    assert client_id.stored_id(client_id.JELLYFIN) == "new"


def test_a_damaged_beacon_json_does_not_bring_old_files_back(data, old):
    data_migration.run()
    radio_stations.create("New", "https://new")
    (data / "beacon.json").write_text("{broken")
    (data / "account_settings.json").write_text(
        json.dumps({"h": _settings(NAVIDROME, "alice", locale="old")})
    )
    data_migration.run()
    assert account_settings.load("subsonic", NAVIDROME, "alice")["locale"] == "de"
    assert (data / "beacon.json.corrupt").read_text() == "{broken"
    assert installation().read()["layout"] == data_migration.LAYOUT


def test_names_taken_while_tidying_up_lose_nothing(data, old, monkeypatch):
    """Stopped in between, an older version ran, and then this one again."""
    with monkeypatch.context() as m:
        m.setattr(data_migration, "_tidy_up", lambda backup: None)
        data_migration.run()
    backup = _backup(data)
    (backup / "log_level.txt").write_text("the first")
    (data / "beacon-cache" / "fanart").mkdir(parents=True)

    data_migration.run()
    assert (backup / "log_level.txt").read_text() == "the first"
    assert (backup / "log_level.txt.2").read_text() == "DEBUG"
    assert not (data / "fanart_images").exists()
    assert "migration_backup" not in installation().read()


def test_a_folded_name_finds_its_account_again(data):
    """The old files had "strauss" for the logins of somebody called Strauß,
    and the settings under the name itself."""
    (data / "account_settings.json").write_text(
        json.dumps({"h": _settings(NAVIDROME, "Strauß", locale="de")})
    )
    (data / "linked_servers.json").write_text(
        json.dumps({"subsonic|music.example|strauss": [LINKED]})
    )
    data_migration.run()
    assert linked_servers.stored_for(("subsonic", NAVIDROME, "Strauß")) == [LinkedServer(**LINKED)]
    assert linked_servers.stored_for(("subsonic", NAVIDROME, "strauss")) == []
