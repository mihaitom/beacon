"""Tests for core/login_tries.py, through the two routes that sign in."""

import httpx
import pytest

from core import auth, login_tries, trusted_proxies
from media import ResolvedAccount, SubsonicClient
from media.login_errors import REASON_REJECTED, REASON_UNREACHABLE, LoginFailed

HOME = "http://nav.home:4533"
LIMIT = 10


@pytest.fixture(autouse=True)
def hosted(monkeypatch):
    monkeypatch.setattr(auth, "HOSTED", True)
    # The test client's requests come through a proxy that is trusted.
    monkeypatch.setattr(trusted_proxies, "is_trusted_proxy", lambda ip: ip == "testclient")
    for name in ("SERVER_URL", "SERVER_LOCK", "BEACON_OWN_LIBRARY", "BEACON_LIBRARY_URL"):
        monkeypatch.delenv(name, raising=False)


@pytest.fixture
def server(monkeypatch):
    """Takes the passwords in `right`, answers nothing with `away`."""

    class Server:
        def __init__(self):
            self.right = {"right"}
            self.away = False
            self.asked = []

        def take(self, password):
            self.asked.append(password)
            if self.away:
                raise LoginFailed(REASON_UNREACHABLE)
            if password not in self.right:
                raise LoginFailed(REASON_REJECTED)

    fake = Server()

    def ping(self):
        fake.take(self._credential.rpartition("=")[2])
        return True

    async def resolve(media, hint=""):
        return ResolvedAccount(hint, True, True)

    def by_name(url, username, password):
        try:
            fake.take(password)
        except LoginFailed as e:
            if e.reason != REASON_REJECTED:
                raise
            request = httpx.Request("POST", url)
            raise httpx.HTTPStatusError(
                "401", request=request, response=httpx.Response(401, request=request)
            ) from e
        return {"token": "t", "user_id": "u"}

    monkeypatch.setattr(SubsonicClient, "ping", ping)
    monkeypatch.setattr("routes.devices.resolve_account", resolve)
    monkeypatch.setattr("routes.jellyfin_auth.authenticate_by_name", by_name)
    return fake


@pytest.fixture(params=["config", "jellyfin"])
def sign_in(request, client, server):
    """The reason a login failed, or None."""

    def config(password, address="192.0.2.1", user="max"):
        return client.post(
            "/config",
            json={"url": HOME, "credential": f"u={user}&t={password}", "username": user},
            headers={"X-Forwarded-For": address},
        )

    def jellyfin(password, address="192.0.2.1", user="max"):
        return client.post(
            "/jellyfin/login",
            json={"url": HOME, "username": user, "password": password},
            headers={"X-Forwarded-For": address},
        )

    ask = config if request.param == "config" else jellyfin
    return lambda *args, **kwargs: ask(*args, **kwargs).json().get("reason")


def test_after_too_many_wrong_passwords_none_is_checked(sign_in, server):
    for n in range(LIMIT):
        assert sign_in(f"wrong{n}") == "rejected"
    asked = len(server.asked)
    assert sign_in("right") == "too_many_tries"
    assert sign_in("right", user="anna") == "too_many_tries"
    assert len(server.asked) == asked
    assert sign_in("right", address="198.51.100.7", user="anna") is None


def test_changing_the_address_does_not_help_a_guesser(sign_in):
    for n in range(LIMIT):
        assert sign_in(f"wrong{n}", address=f"192.0.2.{n}") == "rejected"
    assert sign_in("right", address="198.51.100.7", user="MAX") == "too_many_tries"


def test_a_login_that_has_worked_goes_past(sign_in):
    assert sign_in("right") is None
    for n in range(LIMIT):
        sign_in(f"wrong{n}")
    assert sign_in("another") == "too_many_tries"
    assert sign_in("right") is None


def test_a_device_with_an_outdated_login_locks_nobody_out(sign_in, server):
    assert sign_in("right") is None
    server.right = {"new"}
    for _ in range(3 * LIMIT):
        assert sign_in("right") == "rejected"
        assert sign_in("typo") == "rejected"
    assert sign_in("new") is None


def test_a_server_that_does_not_answer_counts_for_nothing(sign_in, server):
    server.away = True
    for n in range(2 * LIMIT):
        sign_in(f"right{n}")
    server.away = False
    assert sign_in("right") is None


def test_the_desktop_app_has_no_limit(sign_in, monkeypatch):
    monkeypatch.setattr(auth, "HOSTED", False)
    for n in range(2 * LIMIT):
        assert sign_in(f"wrong{n}") == "rejected"


def test_what_is_remembered_stays_small(monkeypatch):
    monkeypatch.setattr(login_tries, "_MAX_REMEMBERED", 3)
    for n in range(10):
        login_tries.guarded(lambda: True, "192.0.2.1", "subsonic", HOME, "max", str(n))
    assert len(login_tries._seen) == 3
