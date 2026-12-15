"""Tests for core/api_keys.py and routes/api_keys.py — the installation-wide
key store every external service uses, and the route Settings drives it
through."""

import os
import stat

import pytest

from core import api_keys
from core.store import installation_secrets


@pytest.fixture(autouse=True)
def _isolated_store(tmp_path, monkeypatch):
    """An isolated store directory and a clean cache for every test."""
    api_keys._cache.clear()
    yield
    api_keys._cache.clear()


@pytest.fixture
def env_key(monkeypatch):
    monkeypatch.setenv("FANART_API_KEY", "test-key")
    api_keys._cache.clear()
    yield
    api_keys._cache.clear()


@pytest.fixture
def no_key(monkeypatch):
    monkeypatch.delenv("FANART_API_KEY", raising=False)
    api_keys._cache.clear()
    yield
    api_keys._cache.clear()


# ── storage ──────────────────────────────────────────────────────────────────


def test_a_stored_key_wins_over_the_environment(env_key):
    """Settings has to be able to override a Docker deployment's variable,
    otherwise the field appears to do nothing there."""
    assert api_keys.get("fanart") == "test-key"
    api_keys.set("fanart", "from-settings")
    assert api_keys.get("fanart") == "from-settings"


def test_clearing_a_stored_key_falls_back_to_the_environment(env_key):
    """Not to "no key at all" — clearing the field in a Docker deployment
    should return to the variable it was started with, not switch the
    feature off in a way nothing in the UI could explain."""
    api_keys.set("fanart", "from-settings")
    api_keys.set("fanart", "")
    assert api_keys.get("fanart") == "test-key"
    assert api_keys.is_configured("fanart") is True


def test_clearing_a_stored_key_with_no_environment_leaves_nothing(no_key):
    api_keys.set("fanart", "from-settings")
    api_keys.set("fanart", "")
    assert api_keys.is_configured("fanart") is False


def test_a_new_key_takes_effect_without_a_restart():
    """The whole reason the key isn't read at import time: Settings can
    change it while the process runs."""
    api_keys.set("fanart", "first")
    assert api_keys.get("fanart") == "first"
    api_keys.set("fanart", "second")
    assert api_keys.get("fanart") == "second"


def test_a_stored_key_survives_a_fresh_process():
    api_keys.set("fanart", "from-settings")
    # What a restart looks like from this module's point of view: the cache
    # is gone, the file is not.
    api_keys._cache.clear()
    assert api_keys.get("fanart") == "from-settings"


def test_surrounding_whitespace_is_not_part_of_the_key():
    # Pasting a key out of a browser routinely brings a newline with it,
    # and an upstream API rejects the whole request for it.
    api_keys.set("fanart", "  padded-key\n")
    assert api_keys.get("fanart") == "padded-key"


def test_stored_ignores_the_environment(env_key):
    assert api_keys.stored("fanart") == ""
    api_keys.set("fanart", "from-settings")
    assert api_keys.stored("fanart") == "from-settings"


def test_an_unreadable_store_does_not_take_the_environment_down(env_key):
    """A directory where the file should be — get() still has to answer, so
    the feature keeps working off the environment's key."""
    os.makedirs(installation_secrets().path)
    assert api_keys.get("fanart") == "test-key"


def test_the_key_file_is_not_readable_by_other_accounts():
    """A shared NAS or a multi-user box would otherwise hand the key to
    every other account on it - the default umask leaves a new file
    world-readable."""
    api_keys.set("fanart", "from-settings")
    mode = stat.S_IMODE(os.stat(installation_secrets().path).st_mode)

    assert mode & (stat.S_IRGRP | stat.S_IROTH | stat.S_IWGRP | stat.S_IWOTH) == 0
    assert mode & stat.S_IRUSR


def test_replacing_a_key_keeps_the_restricted_mode():
    api_keys.set("fanart", "first")
    api_keys.set("fanart", "second")
    mode = stat.S_IMODE(os.stat(installation_secrets().path).st_mode)

    assert mode & (stat.S_IRGRP | stat.S_IROTH) == 0
    assert api_keys.get("fanart") == "second"


def test_each_service_has_its_own_file(no_key):
    api_keys.set("fanart", "one")
    api_keys.set("audiomuse", "two")
    assert api_keys.get("fanart") == "one"
    assert api_keys.get("audiomuse") == "two"


def test_keys_of_a_retired_service_are_forgotten(no_key):
    """Entered before Beacon dropped Last.fm, or lent by a server then."""
    installation_secrets().update(
        lambda data: data.update(
            api_keys={"lastfm": "own", "fanart": "kept"},
            shared_api_keys={"lastfm": "lent"},
        )
    )
    api_keys.forget_retired()
    data = installation_secrets().read()
    assert data["api_keys"] == {"fanart": "kept"}
    assert data["shared_api_keys"] == {}


# ── routes/api_keys.py ───────────────────────────────────────────────────────


def test_get_reports_every_service(client, no_key):
    body = client.get("/api-keys").json()
    assert set(body["keys"]) == set(api_keys.SERVICES)
    assert body["keys"]["fanart"] == {
        "configured": False,
        "fromEnvironment": False,
        "fromServer": False,
    }


def test_posting_a_key_configures_the_service(client, no_key):
    resp = client.post("/api-keys/fanart", json={"key": "from-settings"})

    assert resp.status_code == 200
    assert resp.json()["keys"]["fanart"] == {
        "configured": True,
        "fromEnvironment": False,
        "fromServer": False,
    }
    assert api_keys.get("fanart") == "from-settings"


def test_posting_an_empty_key_clears_it(client, no_key):
    client.post("/api-keys/fanart", json={"key": "from-settings"})
    resp = client.post("/api-keys/fanart", json={"key": ""})
    assert resp.json()["keys"]["fanart"]["configured"] is False


def test_status_says_when_the_key_came_from_the_environment(client, env_key):
    """Settings shows an empty field either way; this is what keeps a
    Docker deployment from reading as unconfigured."""
    assert client.get("/api-keys").json()["keys"]["fanart"] == {
        "configured": True,
        "fromEnvironment": True,
        "fromServer": False,
    }
    client.post("/api-keys/fanart", json={"key": "from-settings"})
    assert client.get("/api-keys").json()["keys"]["fanart"]["fromEnvironment"] is False


def test_the_key_itself_is_never_sent_back(client, no_key):
    api_keys.set("fanart", "secret-key")
    assert "secret-key" not in client.get("/api-keys").text


@pytest.mark.parametrize("service", ["not-a-service", "lastfm"])
def test_an_unknown_service_is_a_404(client, no_key, service):
    """The service name is a filename underneath - only the registry's own
    names may reach it. Last.fm was one until Beacon dropped it."""
    resp = client.post(f"/api-keys/{service}", json={"key": "x"})
    assert resp.status_code == 404
