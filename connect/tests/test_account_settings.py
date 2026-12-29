"""Tests for core/account_settings.py + routes/account_settings.py — the
settings that follow an account across devices (language, recommendations
opt-in, lyrics providers, autoplay batch size). See that module's own
docstring for why this exists and how it's scoped (a partition key, not a
credential — CONNECT_TOKEN stays the real security boundary)."""

import threading
from unittest.mock import patch

import pytest
from fastapi.testclient import TestClient

from core import account_settings
from core.store import Document
from main import app


@pytest.fixture
def unauthed():
    with TestClient(app, raise_server_exceptions=False) as c:
        yield c


# ── core/account_settings.py — plain unit tests ──────────────────────────


def test_load_is_empty_for_an_account_that_has_never_synced():
    assert account_settings.load("subsonic", "https://music.example.com", "alice") == {}


def test_save_then_load_round_trips():
    account_settings.save("subsonic", "https://music.example.com", "alice", {"locale": "de"})

    assert account_settings.load("subsonic", "https://music.example.com", "alice") == {
        "locale": "de"
    }


def test_save_merges_rather_than_replacing():
    account_settings.save("subsonic", "https://music.example.com", "alice", {"locale": "de"})
    account_settings.save(
        "subsonic",
        "https://music.example.com",
        "alice",
        {"recommendationsEnabled": False},
    )

    assert account_settings.load("subsonic", "https://music.example.com", "alice") == {
        "locale": "de",
        "recommendationsEnabled": False,
    }


def test_save_overwrites_only_the_given_field():
    account_settings.save("subsonic", "https://music.example.com", "alice", {"locale": "de"})
    account_settings.save("subsonic", "https://music.example.com", "alice", {"locale": "en"})

    assert account_settings.load("subsonic", "https://music.example.com", "alice") == {
        "locale": "en"
    }


def test_retired_settings_are_forgotten_and_the_rest_kept():
    alice = ("subsonic", "https://music.example.com", "alice")
    account_settings.save(*alice, {"locale": "de", "lastfmUsername": "tom"})
    account_settings.forget_retired()

    assert account_settings.load(*alice) == {"locale": "de"}


def test_saving_what_is_already_stored_writes_and_logs_nothing(caplog):
    account_settings.save("subsonic", "https://music.example.com", "alice", {"locale": "de"})
    caplog.clear()

    with patch.object(Document, "replace") as written:
        account_settings.save("subsonic", "https://music.example.com", "alice", {"locale": "de"})
    account_settings.save(
        "subsonic", "https://music.example.com", "alice", {"locale": "de", "fanartEnabled": True}
    )

    written.assert_not_called()
    # Only what changed is named.
    assert [r.getMessage() for r in caplog.records] == [
        "[account-settings] Saved for subsonic:alice: ['fanartEnabled']"
    ]


def test_different_accounts_do_not_share_settings():
    account_settings.save("subsonic", "https://music.example.com", "alice", {"locale": "de"})

    assert account_settings.load("subsonic", "https://music.example.com", "bob") == {}


def test_same_account_on_a_different_server_url_is_a_different_account():
    account_settings.save("subsonic", "https://music.example.com", "alice", {"locale": "de"})

    assert account_settings.load("subsonic", "https://other.example.com", "alice") == {}


def test_load_never_leaks_the_identity_fields_stashed_alongside_settings():
    account_settings.save("subsonic", "https://music.example.com", "alice", {"locale": "de"})

    loaded = account_settings.load("subsonic", "https://music.example.com", "alice")
    assert "identity" not in loaded


# ── routes/account_settings.py — HTTP level ──────────────────────────────


def test_get_requires_token(unauthed):
    resp = unauthed.get(
        "/account-settings",
        params={
            "server_type": "subsonic",
            "server_url": "https://music.example.com",
            "username": "alice",
        },
    )
    assert resp.status_code == 401


def test_get_returns_empty_dict_for_an_unknown_account(client):
    resp = client.get(
        "/account-settings",
        params={
            "server_type": "subsonic",
            "server_url": "https://music.example.com",
            "username": "alice",
        },
    )
    assert resp.status_code == 200
    assert resp.json() == {}


@pytest.fixture
def alice(default_session):
    default_session.settings_identity = ("subsonic", "https://music.example.com", "alice")


def test_post_then_get_round_trips_through_http(client, alice):
    post = client.post(
        "/account-settings",
        json={
            "server_type": "subsonic",
            "server_url": "https://music.example.com",
            "username": "alice",
            "settings": {"locale": "de", "autoplayBatchSize": 20},
        },
    )
    assert post.status_code == 200
    assert post.json() == {"locale": "de", "autoplayBatchSize": 20}

    get = client.get(
        "/account-settings",
        params={
            "server_type": "subsonic",
            "server_url": "https://music.example.com",
            "username": "alice",
        },
    )
    assert get.json() == {"locale": "de", "autoplayBatchSize": 20}


def test_post_a_single_field_does_not_clobber_previously_synced_ones(client, alice):
    client.post(
        "/account-settings",
        json={
            "server_type": "subsonic",
            "server_url": "https://music.example.com",
            "username": "alice",
            "settings": {"locale": "de", "recommendationsEnabled": True},
        },
    )

    resp = client.post(
        "/account-settings",
        json={
            "server_type": "subsonic",
            "server_url": "https://music.example.com",
            "username": "alice",
            "settings": {"recommendationsEnabled": False},
        },
    )

    assert resp.json() == {"locale": "de", "recommendationsEnabled": False}


def test_only_the_account_signed_in_is_read_and_changed(client, alice):
    account_settings.save("subsonic", "https://music.example.com", "bob", {"locale": "fr"})
    bob = {
        "server_type": "subsonic",
        "server_url": "https://music.example.com",
        "username": "bob",
    }
    assert client.get("/account-settings", params=bob).status_code == 403
    change = {**bob, "settings": {"locale": "de"}}
    assert client.post("/account-settings", json=change).status_code == 403
    assert account_settings.load(*bob.values()) == {"locale": "fr"}


def test_a_login_nobody_could_name_has_no_settings(client, default_session):
    default_session.settings_identity = None
    whoever = {"server_type": "plex", "server_url": "http://plex", "username": "alice"}
    account_settings.save(*whoever.values(), {"locale": "fr"})
    assert client.get("/account-settings", params=whoever).json() == {}
    client.post("/account-settings", json={**whoever, "settings": {"locale": "de"}})
    assert account_settings.load(*whoever.values()) == {"locale": "fr"}


def test_concurrent_saves_do_not_lose_each_other():
    """Two devices belonging to the same person routinely push at the same
    moment (both come out of the same login), and save() is a
    read-modify-write over a shared file — without the lock the later write
    would be built on a copy read before the earlier one landed."""
    fields = [f"field{i}" for i in range(20)]
    barrier = threading.Barrier(len(fields))

    def push(field: str) -> None:
        barrier.wait()
        account_settings.save("subsonic", "https://music.example.com", "alice", {field: True})

    threads = [threading.Thread(target=push, args=(f,)) for f in fields]
    for t in threads:
        t.start()
    for t in threads:
        t.join()

    stored = account_settings.load("subsonic", "https://music.example.com", "alice")
    assert sorted(stored) == sorted(fields)


def test_two_ways_of_writing_a_login_are_one_account():
    account_settings.save("subsonic", "http://Music.example.com/", "Alice", {"locale": "de"})
    assert account_settings.load("subsonic", "https://music.example.com", "alice") == {
        "locale": "de"
    }


def test_settings_that_cannot_be_stored_are_not_called_saved(client, caplog, monkeypatch, tmp_path):
    """The app remembers what was synced and never sends it again."""
    (tmp_path / "file").write_text("")
    monkeypatch.setenv("CONNECT_DATA_DIR", str(tmp_path / "file" / "data"))
    with pytest.raises(OSError):
        account_settings.save("subsonic", "http://nav", "alice", {"locale": "de"})
    assert "Saved for" not in caplog.text
