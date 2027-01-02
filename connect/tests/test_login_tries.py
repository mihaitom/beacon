"""Tests for core/login_tries.py, through the two routes that sign in."""

import httpx
import pytest

from core import auth, login_tries, trusted_proxies
from core.store import installation_secrets
from media import JellyfinClient, ResolvedAccount, SubsonicClient
from media.login_errors import REASON_REJECTED, REASON_UNREACHABLE, LoginFailed
from routes import jellyfin_auth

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

    def by_name(url, username, password, device):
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


# ── the logins devices keep ──────────────────────────────────────────────────


def _config(client, credential, **more):
    body = {"url": HOME, "credential": credential, **more}
    return client.post("/config", json=body, headers={"X-Forwarded-For": "192.0.2.1"}).json()


def _salted(password, user="max"):
    """`server` takes what comes last for the password."""
    return f"u={user}&t=token&s={password}"


def _restart_and_block(client):
    login_tries.forget_all()
    for n in range(LIMIT):
        assert _config(client, _salted(f"wrong{n}"))["reason"] == "rejected"


def _kept():
    return installation_secrets().read().get("confirmed_logins", {})


def test_a_saved_login_goes_past_after_a_restart(client, server):
    assert _config(client, _salted("right"))["status"] == "ok"
    _restart_and_block(client)
    assert _config(client, _salted("right"))["status"] == "ok"
    assert _config(client, _salted("right", "anna"))["reason"] == "too_many_tries"


def test_a_saved_login_the_server_refuses_is_forgotten(client, server):
    _config(client, _salted("right"))
    login_tries.forget_all()
    server.right = set()
    assert _config(client, _salted("right"))["reason"] == "rejected"
    assert _kept()["logins"] == {}
    # It was an old login, so it was not counted either.
    for n in range(LIMIT):
        assert _config(client, _salted(f"wrong{n}"))["reason"] == "rejected"


@pytest.mark.parametrize("credential", ["u=max&p=right", "u=max&t=token&s=salt&p=right"])
def test_a_password_is_not_kept_on_disk(client, server, credential):
    assert _config(client, credential)["status"] == "ok"
    assert _kept() == {}


def test_the_desktop_app_keeps_no_logins(client, server, monkeypatch):
    monkeypatch.setattr(auth, "HOSTED", False)
    assert _config(client, _salted("right"))["status"] == "ok"
    assert _kept() == {}


def test_kept_logins_stay_few(monkeypatch):
    monkeypatch.setattr(login_tries, "_MAX_KEPT_PER_SESSION", 2)
    monkeypatch.setattr(login_tries, "_MAX_KEPT", 3)
    now = iter(range(1000, 2000))
    monkeypatch.setattr(login_tries.time, "time", lambda: next(now))

    def keep(token, session):
        login_tries.keep("jellyfin", HOME, token, session)

    def is_kept(token):
        return login_tries._is_kept(login_tries._server("jellyfin", HOME), "", token)

    keep("first", "anna")
    for n in range(4):
        keep(f"max{n}", "max")
    # One account's many logins push out no other's.
    assert [is_kept(t) for t in ("first", "max1", "max2", "max3")] == [True, False, True, True]
    keep("last", "tom")
    assert len(_kept()["logins"]) == 3
    assert is_kept("last") and not is_kept("first")


@pytest.mark.parametrize("how", ["password", "quick connect"])
def test_a_token_beacon_was_just_given_is_taken(client, server, monkeypatch, how):
    monkeypatch.setattr(JellyfinClient, "ping", lambda self: server.take(self.token))
    monkeypatch.setattr(jellyfin_auth, "check_quick_connect_authenticated", lambda *a: True)
    monkeypatch.setattr(
        jellyfin_auth,
        "authenticate_with_quick_connect",
        lambda *a: {"token": "t", "user_id": "u", "username": "max"},
    )
    server.right = {"right", "t", "unknown"}

    def post(path, **body):
        headers = {"X-Forwarded-For": "192.0.2.1"}
        return client.post(path, json={"url": HOME, **body}, headers=headers).json()

    def password(word, user="max"):
        return post("/jellyfin/login", username=user, password=word)

    assert password("right")["token"] == "t"
    login_tries._seen.pop(login_tries._digest(login_tries._server("jellyfin", HOME), "", "t"))
    for n in range(LIMIT):
        password(f"wrong{n}", "anna")
    answer = (
        password("right")
        if how == "password"
        else post("/jellyfin/quickconnect/connect", secret="s")
    )
    assert answer["token"] == "t"
    jellyfin = {"server_type": "jellyfin", "user_id": "u"}
    assert _config(client, "unknown", **jellyfin)["reason"] == "too_many_tries"
    assert _config(client, "t", **jellyfin)["status"] == "ok"


def test_unknown_tokens_count(client, server, monkeypatch):
    monkeypatch.setattr(JellyfinClient, "ping", lambda self: server.take(self.token))
    for n in range(LIMIT):
        answer = _config(client, f"unknown{n}", server_type="jellyfin")
        assert answer["reason"] == "rejected"
    assert _config(client, "right", server_type="jellyfin")["reason"] == "too_many_tries"


def test_a_plex_token_beacon_was_just_given_is_taken(client, monkeypatch):
    url = "http://plex.home:32400"
    found = [{"name": "Plex", "machine_identifier": "m", "url": url, "token": "fresh"}]
    monkeypatch.setattr("routes.plex_auth.list_resources", lambda account_token: found)

    def refuse():
        raise LoginFailed(REASON_REJECTED)

    for n in range(LIMIT):
        with pytest.raises(LoginFailed):
            login_tries.guarded(refuse, "192.0.2.1", "plex", url, "", f"wrong{n}")
    assert client.post("/plex/resources", json={"account_token": "a"}).status_code == 200

    def take(token):
        return login_tries.guarded(lambda: True, "192.0.2.1", "plex", url, "", token)

    assert take("fresh")
    with pytest.raises(LoginFailed):
        take("unknown")
