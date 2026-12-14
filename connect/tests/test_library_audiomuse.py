"""Tests for routes/library_audiomuse.py - AudioMuse's address and key, lent to
the library so it can answer other apps' sonic similarity calls."""

import pytest

from core import api_keys, audiomuse

LIBRARY = "http://127.0.0.1:7072"
TOKEN = "library-secret"


@pytest.fixture(autouse=True)
def _own_library(tmp_path, monkeypatch):
    monkeypatch.setenv("BEACON_OWN_LIBRARY", "1")
    monkeypatch.setenv("BEACON_LIBRARY_URL", LIBRARY)
    monkeypatch.setenv("BEACON_LIBRARY_TOKEN", TOKEN)
    monkeypatch.setattr(api_keys, "_DATA_DIR", str(tmp_path))
    monkeypatch.setattr(audiomuse, "_DATA_DIR", str(tmp_path))
    monkeypatch.delenv("AUDIOMUSE_URL", raising=False)
    monkeypatch.delenv("AUDIOMUSE_API_KEY", raising=False)
    api_keys._cache.clear()
    yield
    api_keys._cache.clear()


def ask(client, token=TOKEN):
    headers = {"X-Library-Token": token} if token is not None else {}
    return client.get("/library-audiomuse", headers=headers)


def test_the_library_gets_what_beacons_settings_hold(client):
    audiomuse.set_url("audiomuse.local:8000")
    api_keys.set(audiomuse.SERVICE, "am-key")

    r = ask(client)

    assert r.status_code == 200
    assert r.json() == {"url": "http://audiomuse.local:8000", "key": "am-key"}


def test_the_environment_counts_as_set_up(client, monkeypatch):
    monkeypatch.setenv("AUDIOMUSE_URL", "http://env.local:8000/")
    api_keys.set(audiomuse.SERVICE, "am-key")

    assert ask(client).json() == {"url": "http://env.local:8000", "key": "am-key"}


def test_an_address_without_a_key_is_not_set_up(client):
    audiomuse.set_url("audiomuse.local:8000")

    assert ask(client).json() == {"url": "", "key": ""}


@pytest.mark.parametrize("token", [None, "", "wrong"])
def test_the_key_goes_to_the_library_only(client, token):
    audiomuse.set_url("audiomuse.local:8000")
    api_keys.set(audiomuse.SERVICE, "am-key")

    r = ask(client, token)

    assert r.status_code == 401
    assert "am-key" not in r.text


def test_without_a_library_the_route_is_not_there(client, monkeypatch):
    monkeypatch.delenv("BEACON_OWN_LIBRARY")
    api_keys.set(audiomuse.SERVICE, "am-key")

    assert ask(client).status_code == 404


def test_without_the_librarys_token_the_route_is_not_there(client, monkeypatch):
    """start.sh did not hand one out: nothing to check a caller against."""
    monkeypatch.delenv("BEACON_LIBRARY_TOKEN")
    api_keys.set(audiomuse.SERVICE, "am-key")

    r = ask(client, token="")

    assert r.status_code == 404
    assert "am-key" not in r.text
