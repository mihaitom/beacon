"""Tests for an internal address chosen on the login page: core/login_addresses.py
and what /config, /health, app keys and the shared caches make of it."""

import pytest

from core import audiomuse, login_addresses, media_login
from media import JellyfinClient, ResolvedAccount, SubsonicClient
from media.login_errors import LoginFailed

LOGIN = "https://music.example"
INSIDE = "http://nd.lan:4533"
CREDENTIAL = "u=alice&t=abc&s=xyz"


class Servers:
    """Which address answers, and who it says is asking."""

    def __init__(self):
        self.down: dict[str, str] = {}
        self.accounts = {
            LOGIN: ResolvedAccount("alice", False, True),
            # Somebody's own server can claim anything.
            INSIDE: ResolvedAccount("owner", True, True),
        }
        self.pinged: list[str] = []

    def ping(self, media):
        self.pinged.append(media.internal_url)
        if media.internal_url in self.down:
            raise LoginFailed(self.down[media.internal_url])
        return True

    async def resolve(self, media, hint=""):
        account = self.accounts[media.internal_url]
        if account is None:
            raise RuntimeError("no getUser")
        return account


@pytest.fixture
def servers(monkeypatch):
    for name in ("SERVER_LOCK", "NAVIDROME_INTERNAL_URL", "JELLYFIN_INTERNAL_URL"):
        monkeypatch.delenv(name, raising=False)
    fake = Servers()
    monkeypatch.setattr(SubsonicClient, "ping", lambda self: fake.ping(self))
    monkeypatch.setattr(JellyfinClient, "ping", lambda self: fake.ping(self))
    monkeypatch.setattr("routes.devices.resolve_account", fake.resolve)
    return fake


@pytest.fixture
def sign_in(client, servers):
    def post(**fields):
        body = {"url": LOGIN, "credential": CREDENTIAL, "username": "alice", **fields}
        return client.post("/config", json=body)

    return post


def test_the_music_comes_from_the_internal_address(sign_in, default_session):
    r = sign_in(internal_url=f" {INSIDE}/ ")
    assert r.status_code == 200
    assert r.json()["internal_url"] == INSIDE
    assert default_session.media.internal_url == INSIDE
    assert default_session.media.base_url == LOGIN


def test_the_internal_server_does_not_say_who_somebody_is(sign_in, client, default_session):
    sign_in(internal_url=INSIDE)
    assert default_session.account_username == "alice"
    assert default_session.account_is_admin is False
    assert default_session.account_server_url == LOGIN
    assert client.get("/health").json()["session_is_admin"] is False


def test_a_login_the_login_address_refuses_stays_refused(sign_in, servers, default_session):
    sign_in(internal_url=INSIDE)
    default_session.authenticated = False
    servers.down[LOGIN] = "rejected"
    assert sign_in(internal_url=INSIDE).status_code == 401
    assert default_session.authenticated is False


def test_another_device_gets_the_accounts_address(sign_in, default_session):
    sign_in(internal_url=INSIDE)
    r = sign_in(credential="u=alice&t=other&s=device")
    assert default_session.media.internal_url == INSIDE
    assert r.json()["internal_url"] == INSIDE


def test_another_account_does_not(sign_in, servers, default_session):
    sign_in(internal_url=INSIDE)
    servers.accounts[LOGIN] = ResolvedAccount("bob", False, True)
    sign_in(credential="u=bob&t=1&s=2", username="bob")
    assert default_session.media.internal_url == LOGIN


def test_the_claimed_name_does_not_open_another_accounts_address(sign_in, servers, default_session):
    sign_in(internal_url=INSIDE)
    servers.accounts[LOGIN] = ResolvedAccount("bob", False, True)
    sign_in(credential="u=bob&t=1&s=2", username="alice")
    assert default_session.media.internal_url == LOGIN


@pytest.mark.parametrize("cleared", ["", "  ", LOGIN, f"{LOGIN}/"])
def test_an_empty_address_removes_it(sign_in, default_session, cleared):
    sign_in(internal_url=INSIDE)
    assert "internal_url" not in sign_in(internal_url=cleared).json()
    sign_in()
    assert default_session.media.internal_url == LOGIN


@pytest.mark.parametrize("address", ["nd.lan:4533", "ftp://nd.lan", "http://", "http://nd/?a=b"])
def test_an_address_that_is_none_is_refused(sign_in, address):
    r = sign_in(internal_url=address)
    assert r.status_code == 400
    assert (r.json()["reason"], r.json()["address"]) == ("invalid_url", "internal")


def test_a_new_address_that_does_not_answer_is_an_error(sign_in, servers, default_session):
    default_session.authenticated = False
    servers.down[INSIDE] = "unreachable"
    r = sign_in(internal_url=INSIDE)
    assert (r.json()["reason"], r.json()["address"]) == ("unreachable", "internal")
    assert default_session.authenticated is False
    assert login_addresses.chosen("subsonic", LOGIN, "alice") == ""


@pytest.mark.parametrize("fields", [{}, {"internal_url": INSIDE}])
def test_a_known_address_that_is_down_gives_way(sign_in, servers, default_session, fields):
    sign_in(internal_url=INSIDE)
    servers.down[INSIDE] = "unreachable"
    r = sign_in(**fields)
    assert r.status_code == 200
    assert default_session.media.internal_url == LOGIN
    # Kept for the next time, and for the login page to show.
    assert r.json()["internal_url"] == INSIDE
    servers.down.clear()
    sign_in()
    assert default_session.media.internal_url == INSIDE


def test_an_error_at_the_login_address_is_not_about_the_internal_one(sign_in, servers):
    servers.down[LOGIN] = "unreachable"
    assert "address" not in sign_in(internal_url=INSIDE).json()


# ── the login address is down ────────────────────────────────────────────────


def test_a_confirmed_login_works_while_the_login_address_is_down(sign_in, servers, default_session):
    servers.accounts[LOGIN] = ResolvedAccount("alice", True, True)
    sign_in(internal_url=INSIDE)
    servers.down[LOGIN] = "unreachable"
    assert sign_in().status_code == 200
    assert default_session.media.internal_url == INSIDE
    assert default_session.account_username == "alice"
    assert default_session.account_is_admin is True


def test_a_sign_in_without_the_login_address_confirms_nothing(sign_in, servers, monkeypatch):
    day = 86400
    now = [0.0]
    monkeypatch.setattr(login_addresses.time, "time", lambda: now[0])
    sign_in(internal_url=INSIDE)
    servers.down[LOGIN] = "unreachable"
    now[0] = login_addresses.CONFIRMED_FOR_SECONDS - day
    assert sign_in().status_code == 200
    now[0] += day
    assert sign_in().status_code == 502


def test_an_unknown_login_does_not(sign_in, servers):
    sign_in(internal_url=INSIDE)
    servers.down[LOGIN] = "unreachable"
    r = sign_in(credential="u=alice&t=guess&s=1")
    assert (r.status_code, r.json()["reason"]) == (502, "unreachable")


def test_the_internal_address_has_to_accept_it_too(sign_in, servers):
    sign_in(internal_url=INSIDE)
    servers.down = {LOGIN: "unreachable", INSIDE: "rejected"}
    assert sign_in().status_code == 401


def test_a_login_refused_once_no_longer_counts(sign_in, servers):
    sign_in(internal_url=INSIDE)
    servers.down[LOGIN] = "rejected"
    sign_in()
    servers.down[LOGIN] = "unreachable"
    assert sign_in().status_code == 502


def test_without_an_internal_address_no_login_is_remembered(sign_in, servers):
    sign_in()
    servers.down[LOGIN] = "unreachable"
    assert sign_in().status_code == 502
    assert sign_in(internal_url=INSIDE).status_code == 502


def test_removing_the_address_while_the_other_is_down_fails(sign_in, servers):
    sign_in(internal_url=INSIDE)
    servers.down[LOGIN] = "unreachable"
    assert sign_in(internal_url="").status_code == 502
    assert login_addresses.chosen("subsonic", LOGIN, "alice") == INSIDE


def _remember(credential, now, is_admin=False):
    login_addresses.remember_login("subsonic", LOGIN, "alice", credential, is_admin, now)


def test_a_confirmation_runs_out_and_is_renewed():
    login_addresses.choose("subsonic", LOGIN, "alice", INSIDE)
    _remember("c", 0)
    end = login_addresses.CONFIRMED_FOR_SECONDS
    assert login_addresses.confirmed_login("subsonic", LOGIN, "c", end - 1) == ("alice", False)
    assert login_addresses.confirmed_login("subsonic", LOGIN, "c", end) is None
    _remember("c", end - 1)
    assert login_addresses.confirmed_login("subsonic", LOGIN, "c", end) == ("alice", False)


def test_a_lost_admin_role_is_noticed_at_once():
    login_addresses.choose("subsonic", LOGIN, "alice", INSIDE)
    _remember("c", 0, is_admin=True)
    _remember("c", 1, is_admin=False)
    assert login_addresses.confirmed_login("subsonic", LOGIN, "c", 2) == ("alice", False)


def test_the_oldest_logins_of_an_account_go_first():
    login_addresses.choose("subsonic", LOGIN, "alice", INSIDE)
    for i in range(login_addresses._MAX_LOGINS_PER_ACCOUNT + 1):
        _remember(f"c{i}", i)
    assert login_addresses.confirmed_login("subsonic", LOGIN, "c0", 100) is None
    assert login_addresses.confirmed_login("subsonic", LOGIN, "c1", 100) is not None


def test_no_login_is_written_to_disk(sign_in):
    sign_in(internal_url=INSIDE)
    with open(login_addresses._PATH, encoding="utf-8") as f:
        stored = f.read()
    assert INSIDE in stored
    assert "t=abc" not in stored


def test_an_unreadable_file_does_not_stop_a_login(sign_in, default_session):
    with open(login_addresses._PATH, "w", encoding="utf-8") as f:
        f.write("{")
    assert sign_in().status_code == 200
    assert sign_in(internal_url=INSIDE).status_code == 200
    sign_in()
    assert default_session.media.internal_url == INSIDE


# ── servers ──────────────────────────────────────────────────────────────────


def test_a_subsonic_server_that_cannot_name_the_account_keeps_the_address(
    sign_in, servers, client, default_session
):
    servers.accounts[LOGIN] = None
    sign_in(internal_url=INSIDE, username="")
    sign_in(username="")
    assert default_session.media.internal_url == INSIDE
    assert client.get("/health").json()["session_is_admin"] is None


def test_jellyfin_takes_one_too(sign_in, default_session):
    jellyfin = {"server_type": "jellyfin", "credential": "tok", "user_id": "u1"}
    sign_in(internal_url=INSIDE, **jellyfin)
    sign_in(**jellyfin)
    assert isinstance(default_session.media, JellyfinClient)
    assert default_session.media.internal_url == INSIDE
    assert (default_session.media.token, default_session.media.user_id) == ("tok", "u1")


def test_plex_does_not(client, default_session, monkeypatch):
    async def resolve(media, hint=""):
        return ResolvedAccount("", False, False)

    monkeypatch.setattr("routes.devices.resolve_account", resolve)
    body = {"url": LOGIN, "credential": "t", "server_type": "plex", "internal_url": INSIDE}
    assert client.post("/config", json=body).status_code == 200
    assert default_session.media.internal_url == LOGIN


# ── the operator decides first ───────────────────────────────────────────────


def test_the_operators_address_wins(sign_in, servers, client, default_session, monkeypatch):
    sign_in(internal_url=INSIDE)
    monkeypatch.setenv("NAVIDROME_INTERNAL_URL", "http://operator:4533")
    servers.accounts["http://operator:4533"] = ResolvedAccount("alice", True, True)
    sign_in(internal_url=INSIDE)
    assert default_session.media.internal_url == "http://operator:4533"
    # Asked there as well, as before: the login address may have a login page.
    assert default_session.account_is_admin is True
    assert client.get("/health").json()["own_internal_url"] == ["jellyfin"]


def test_server_lock_refuses_one(sign_in, client, default_session, monkeypatch):
    sign_in(internal_url=INSIDE)
    monkeypatch.setenv("SERVER_LOCK", "true")
    monkeypatch.setattr("routes.devices._SERVER_LOCK", True)
    assert sign_in(internal_url=INSIDE).status_code == 403
    # Nor does one chosen before the lock count.
    assert sign_in().status_code == 200
    assert default_session.media.internal_url == LOGIN
    assert client.get("/health").json()["own_internal_url"] == []
    assert media_login.internal_url_for("subsonic", LOGIN, "alice") == ""


# ── app keys and shared caches ───────────────────────────────────────────────


def test_an_admin_role_is_asked_for_at_the_login_address(monkeypatch):
    monkeypatch.delenv("NAVIDROME_INTERNAL_URL", raising=False)
    own = SubsonicClient(LOGIN, credential=CREDENTIAL, internal_url=INSIDE)
    asked = media_login.at_login_address(own)
    assert asked.internal_url == LOGIN
    assert media_login.capture(asked) == media_login.capture(own)
    monkeypatch.setenv("NAVIDROME_INTERNAL_URL", f"{INSIDE}/")
    assert media_login.at_login_address(own) is own


async def test_an_app_key_does_not_become_admin_through_it(monkeypatch):
    from types import SimpleNamespace

    from routes import player_server

    async def resolve(media, hint=""):
        return ResolvedAccount("alice", media.internal_url == INSIDE, True)

    monkeypatch.delenv("NAVIDROME_INTERNAL_URL", raising=False)
    monkeypatch.setattr(player_server, "resolve_account", resolve)
    monkeypatch.setattr(player_server, "_admin_checked", {})
    owner = SimpleNamespace(key_id="k", account=("subsonic", LOGIN, "alice"))
    library = SubsonicClient(LOGIN, credential=CREDENTIAL, internal_url=INSIDE)
    assert await player_server._is_admin(owner, library) is False


async def test_an_app_key_follows_the_accounts_address(monkeypatch):
    from types import SimpleNamespace

    from routes import device_link

    for name in ("SERVER_LOCK", "NAVIDROME_INTERNAL_URL"):
        monkeypatch.delenv(name, raising=False)
    login = {"server_type": "subsonic", "url": LOGIN, "credential": CREDENTIAL}
    monkeypatch.setattr(device_link.device_keys, "media_login_of", lambda presented: login)
    monkeypatch.setattr(device_link, "_library_clients", {})
    owner = SimpleNamespace(key_id="k", account=("subsonic", LOGIN, "alice"))

    first = await device_link._library_client(owner, "k.s")
    assert first.internal_url == LOGIN
    assert await device_link._library_client(owner, "k.s") is first
    login_addresses.choose("subsonic", LOGIN, "alice", INSIDE)
    assert (await device_link._library_client(owner, "k.s")).internal_url == INSIDE


def test_ones_own_server_fills_in_nobody_elses_covers_or_mappings():
    from routes import coverart

    everyone = SubsonicClient(LOGIN, credential=CREDENTIAL)
    own = SubsonicClient(LOGIN, credential=CREDENTIAL, internal_url=INSIDE)
    assert coverart._scope(own) != coverart._scope(everyone)
    assert audiomuse._mapping_key(own) != audiomuse._mapping_key(everyone)
