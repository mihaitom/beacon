"""Tests for core/allowed_servers.py and signing in under its rule."""

import asyncio
import json
import os
from urllib.parse import parse_qs

import pytest

from core import (
    account_settings,
    accounts,
    allowed_servers,
    auth,
    cast_permissions,
    device_keys,
    store,
)
from core.play_history import Account
from core.session import registry, still_signed_in
from media import JellyfinClient, PlexClient, ResolvedAccount, SubsonicClient
from media.login_errors import LoginFailed
from media.plex import PlexLogin
from routes.stream import status_events

HOME = "http://nav.home:4533"
OTHER = "https://nav.elsewhere"
PLEX = "plex://machine-1"

pytestmark = pytest.mark.real_session_ids


@pytest.fixture(autouse=True)
def hosted(monkeypatch):
    monkeypatch.setattr(auth, "HOSTED", True)
    for name in ("SERVER_URL", "SERVER_LOCK", "BEACON_OWN_LIBRARY", "BEACON_LIBRARY_URL"):
        monkeypatch.delenv(name, raising=False)


@pytest.fixture
def contacted(monkeypatch):
    """Which servers were asked anything, and who each says is signed in:
    `admins` are administrators, everybody is who their login names."""
    seen = []

    def ping(self):
        seen.append(self.base_url)
        return True

    for client in (SubsonicClient, JellyfinClient, PlexClient):
        monkeypatch.setattr(client, "ping", ping)

    async def resolve(media, hint=""):
        if isinstance(media, PlexClient):
            return ResolvedAccount("", True, False, PLEX)
        name = parse_qs(media._credential).get("u", [""])[0]
        return ResolvedAccount(name, name.startswith("admin"), True)

    monkeypatch.setattr("routes.devices.resolve_account", resolve)
    return seen


def sign_in(client, name, url=HOME, **changes):
    body = {"url": url, "credential": f"u={name}&t=t&s=s", "username": name, **changes}
    return client.post("/config", json=body)


def signed_in(client, name, url=HOME, **changes) -> dict:
    answer = sign_in(client, name, url, **changes)
    assert answer.status_code == 200, answer.text
    return {"X-Connect-Session": answer.json()["session"]}


def reason(answer):
    return answer.status_code, answer.json().get("reason")


def test_the_first_administrators_server_is_the_one(client, contacted):
    signed_in(client, "guest", OTHER)
    signed_in(client, "admin", HOME)
    contacted.clear()
    assert reason(sign_in(client, "guest", OTHER)) == (403, "server_not_allowed")
    assert contacted == []  # refused before anything was sent there
    signed_in(client, "guest", HOME)


def test_who_got_in_before_the_first_administrator_is_signed_out(client, contacted):
    guest = signed_in(client, "guest", OTHER)
    friend = signed_in(client, "friend", HOME)
    assert client.get("/status", headers=guest).status_code == 200
    signed_in(client, "admin", HOME)
    assert client.get("/status", headers=guest).status_code == 401
    assert client.get("/status", headers=friend).status_code == 200


def test_a_restart_does_not_take_a_guests_server_for_an_old_one(client, contacted):
    signed_in(client, "guest", OTHER)
    assert cast_permissions.known_accounts("subsonic", OTHER) == ["guest"]
    assert allowed_servers._state()["open"] is True


@pytest.mark.parametrize("url", ["https://nav.home:4533/", "HTTP://NAV.home:4533", "nav.home:4533"])
def test_one_server_written_differently_stays_one(url):
    cast_permissions.record_account("subsonic", HOME, "alice")
    assert allowed_servers.is_allowed("subsonic", url)


@pytest.mark.parametrize(
    "server_type, url",
    [
        ("jellyfin", HOME),
        ("subsonic", "http://nav.home:4534"),
        ("subsonic", "http://nav.home:4533/other"),
        ("subsonic", "http://nav.home:4533@evil.example"),
        ("subsonic", "http://evil.example/#nav.home:4533"),
    ],
)
def test_another_server_is_another_server(server_type, url):
    cast_permissions.record_account("subsonic", HOME, "alice")
    assert not allowed_servers.is_allowed(server_type, url)


def test_an_installation_from_before_keeps_every_server_in_use(client, contacted):
    cast_permissions.record_account("subsonic", HOME, "alice")
    accounts.settings("jellyfin", "http://jf", "bob").update(
        lambda data: data.update(accounts.identity("jellyfin", "http://jf", "bob"))
    )
    device_keys.create(Account("subsonic", "http://keyed", "carol"), "HA", None, scopes=("sync",))
    # Rules alone say nothing about anybody having signed in.
    cast_permissions.set_policy("subsonic", "http://rules", [], "allowlist", True)

    assert allowed_servers.is_allowed("subsonic", HOME)
    assert allowed_servers.is_allowed("jellyfin", "http://jf")
    assert allowed_servers.is_allowed("subsonic", "http://keyed")
    assert not allowed_servers.is_allowed("subsonic", "http://rules")
    # And no administrator can take the place of the first one any more.
    assert reason(sign_in(client, "admin", OTHER)) == (403, "server_not_allowed")


def test_the_own_library_and_server_url_are_always_allowed(client, contacted, monkeypatch):
    monkeypatch.setenv("BEACON_OWN_LIBRARY", "1")
    monkeypatch.setenv("BEACON_LIBRARY_URL", "http://127.0.0.1:7072")
    monkeypatch.setenv("SERVER_URL", "https://set.by.operator/")
    signed_in(client, "admin", "http://127.0.0.1:7072")
    assert allowed_servers.overview()["allowed"] == []
    signed_in(client, "guest", "http://set.by.operator")
    assert reason(sign_in(client, "guest", OTHER)) == (403, "server_not_allowed")


def test_the_desktop_app_signs_in_anywhere(client, contacted, monkeypatch):
    monkeypatch.setattr(auth, "HOSTED", False)
    signed_in(client, "admin", HOME)
    signed_in(client, "guest", OTHER)
    assert "login_servers" not in store.installation().read()


# ── the other ways to have connect ask a server ──────────────────────────────


def test_no_login_route_asks_a_server_that_is_not_allowed(client, monkeypatch, default_session):
    default_session.authenticated = False
    cast_permissions.record_account("subsonic", HOME, "alice")

    def nobody(*args, **kwargs):
        raise AssertionError("asked")

    monkeypatch.setattr("routes.jellyfin_auth.authenticate_by_name", nobody)
    monkeypatch.setattr("routes.jellyfin_auth.initiate_quick_connect", nobody)
    monkeypatch.setattr("routes.jellyfin_auth.check_quick_connect_authenticated", nobody)
    monkeypatch.setattr("routes.own_library._sign_in", nobody)
    who = {"url": OTHER, "username": "a", "password": "b", "secret": "s"}
    for path in (
        "/jellyfin/login",
        "/jellyfin/quickconnect/initiate",
        "/jellyfin/quickconnect/connect",
        "/own-library/sign-in",
    ):
        assert reason(client.post(path, json=who)) == (403, "server_not_allowed"), path


def test_somebody_signed_in_may_link_any_beacon_library(client, monkeypatch):
    cast_permissions.record_account("subsonic", HOME, "alice")
    monkeypatch.setattr("routes.own_library._sign_in", lambda *_: {"username": "a"})
    who = {"url": OTHER, "username": "a", "password": "b"}
    assert client.post("/own-library/sign-in", json=who).status_code == 200


# ── Plex ─────────────────────────────────────────────────────────────────────


def plex(client, token="tok", account_token="", url="http://plex.home:32400"):
    return client.post(
        "/config",
        json={
            "url": url,
            "server_type": "plex",
            "credential": token,
            "machine_identifier": "machine-1",
            "username": "sam",
            "plex_account_token": account_token,
        },
    )


@pytest.fixture
def plex_tv(monkeypatch):
    """account token -> what plex.tv says about the server token `tok`."""
    logins = {
        "owner": PlexLogin("sam", "machine-1", True),
        "friend": PlexLogin("fred", "machine-1", False),
        "elsewhere": PlexLogin("eve", "machine-2", True),
    }
    monkeypatch.setattr(
        "routes.devices.login_behind_server_token", lambda account, token: logins.get(account)
    )


def test_a_plex_server_goes_by_what_plex_tv_calls_it(client, contacted, plex_tv):
    assert plex(client, account_token="owner").status_code == 200
    assert allowed_servers.overview()["allowed"][0]["server_url"] == PLEX
    # Known again from its token, at whatever address.
    assert plex(client, url="https://1-2-3-4.plex.direct").status_code == 200


def test_a_server_calling_itself_by_another_ones_id_is_refused(client, contacted, plex_tv):
    plex(client, account_token="owner")
    # Its own word, and nobody at plex.tv to back it.
    assert reason(plex(client, token="forged")) == (401, "plex_unconfirmed")
    # plex.tv knows the login, for another server.
    assert reason(plex(client, token="hers", account_token="elsewhere")) == (
        403,
        "server_not_allowed",
    )


def test_only_the_servers_owner_is_its_administrator(client, contacted, plex_tv):
    owner = {"X-Connect-Session": plex(client, account_token="owner").json()["session"]}
    # The server at that address calls everybody an administrator.
    friend = plex(client, token="tok2", account_token="friend").json()["session"]
    again = plex(client, token="tok2").json()["session"]
    assert client.get("/login-servers", headers=owner).status_code == 200
    for key in (friend, again):
        assert client.get("/login-servers", headers={"X-Connect-Session": key}).status_code == 403


def test_a_plex_server_set_as_server_url_stays_allowed(client, contacted, monkeypatch):
    cast_permissions.record_account("subsonic", HOME, "alice")
    monkeypatch.setenv("SERVER_URL", "http://plex.home:32400")
    assert plex(client).status_code == 200
    assert allowed_servers.is_allowed("plex", PLEX)


# ── the administrator's list ─────────────────────────────────────────────────


@pytest.fixture
def admin(client, contacted):
    return signed_in(client, "admin", HOME)


ELSEWHERE = {"server_type": "subsonic", "server_url": OTHER}


def test_an_administrator_allows_a_refused_server_and_takes_it_back(client, admin):
    sign_in(client, "guest", OTHER)
    listed = client.get("/login-servers", headers=admin).json()
    assert [(e["address"], e["mine"]) for e in listed["allowed"]] == [(HOME, True)]
    assert [e["address"] for e in listed["asked"]] == [OTHER]

    listed = client.post("/login-servers", headers=admin, json=ELSEWHERE).json()
    assert [e["address"] for e in listed["allowed"]] == [HOME, OTHER]
    assert listed["asked"] == []
    guest = signed_in(client, "guest", OTHER)
    key = device_keys.create(Account("subsonic", OTHER, "guest"), "HA", None, scopes=("control",))
    key = {"X-Beacon-Device-Key": key["key"]}
    assert client.get("/device-link/v1/me", headers=key).status_code == 200

    listed = client.request("DELETE", "/login-servers", headers=admin, params=ELSEWHERE).json()
    assert [e["address"] for e in listed["allowed"]] == [HOME]
    assert client.get("/status", headers=guest).status_code == 401
    assert client.get("/device-link/v1/me", headers=key).status_code == 401
    assert reason(sign_in(client, "guest", OTHER)) == (403, "server_not_allowed")


def test_an_administrator_cannot_remove_the_server_they_are_on(client, admin):
    mine = {"server_type": "subsonic", "server_url": HOME}
    answer = client.request("DELETE", "/login-servers", headers=admin, params=mine)
    assert answer.status_code == 409
    assert allowed_servers.is_allowed("subsonic", HOME)


def test_only_servers_somebody_tried_can_be_allowed(client, admin):
    assert client.post("/login-servers", headers=admin, json=ELSEWHERE).status_code == 404


def test_only_an_administrator_sees_or_changes_the_list(client, admin):
    sign_in(client, "guest", OTHER)
    friend = signed_in(client, "friend", HOME)
    assert client.get("/login-servers", headers=friend).status_code == 403
    assert client.post("/login-servers", headers=friend, json=ELSEWHERE).status_code == 403
    gone = client.request("DELETE", "/login-servers", headers=friend, params=ELSEWHERE)
    assert gone.status_code == 403


def test_where_the_operator_has_decided_there_is_no_list(client, admin, monkeypatch):
    monkeypatch.setenv("SERVER_LOCK", "true")
    monkeypatch.setenv("SERVER_URL", HOME)
    assert client.get("/login-servers", headers=admin).status_code == 404


def test_strangers_cannot_fill_the_list(client, admin):
    for n in range(30):
        sign_in(client, "x", f"http://host-{n}")
    sign_in(client, "x", "http://user:pass@host")
    sign_in(client, "x", "javascript:alert(1)")
    sign_in(client, "x", "http://" + "a" * 400)
    asked = [e["address"] for e in allowed_servers.overview()["asked"]]
    assert len(asked) == 20
    assert asked[0] == "http://host-29"


def test_a_server_tried_again_is_listed_once(admin):
    for _ in range(3):
        with pytest.raises(LoginFailed):
            allowed_servers.check("subsonic", OTHER)
    assert len(allowed_servers.overview()["asked"]) == 1


def test_a_file_edited_by_hand_lets_nobody_in(admin):
    path = store.installation().path
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        json.dump({"login_servers": {"allowed": "everyone", "asked": [3]}}, f)
    assert not allowed_servers.is_allowed("subsonic", OTHER)
    assert allowed_servers.overview() == {"allowed": [], "asked": []}


# ── sessions ─────────────────────────────────────────────────────────────────


def test_the_devices_of_an_account_share_a_session_each_with_its_own_key(client, contacted):
    phone = signed_in(client, "alice")["X-Connect-Session"]
    laptop = signed_in(client, "alice", credential="u=alice&t=t2&s=s2")["X-Connect-Session"]
    bob = signed_in(client, "bob")["X-Connect-Session"]
    assert phone != laptop
    assert registry.by_key(phone) is registry.by_key(laptop)
    assert registry.by_key(phone) is not registry.by_key(bob)
    # A cover's address holds it, so a reload must not change it.
    registry._sessions.clear()
    registry._keys.clear()
    assert signed_in(client, "alice")["X-Connect-Session"] == phone


def test_naming_somebody_else_does_not_open_their_session(client, contacted):
    alice = signed_in(client, "alice")["X-Connect-Session"]
    key = signed_in(client, "bob", username="alice")["X-Connect-Session"]
    session = registry.by_key(key)
    assert session is not registry.by_key(alice)
    assert session.settings_identity == ("subsonic", HOME, "bob")
    assert session.display_name == "bob"


def test_a_login_with_two_user_names_is_refused(client, contacted):
    answer = sign_in(client, "alice", credential="u=alice&u=bob&t=t&s=s")
    assert reason(answer) == (401, "rejected")
    assert contacted == []


def test_the_keys_cannot_be_worked_out_from_the_login(client, contacted):
    key = signed_in(client, "alice")["X-Connect-Session"]
    store.installation_secrets().update(lambda data: data.pop("session_secret"))
    registry._keys.clear()
    # Another installation, the same login. The fallback would be the same
    # within one process.
    store.installation_secrets().update(lambda data: data.update(session_secret="other"))
    assert signed_in(client, "alice")["X-Connect-Session"] != key


def session_of(headers):
    return registry.by_key(headers["X-Connect-Session"])


def test_with_server_url_set_nobody_can_come_first_elsewhere(client, contacted, monkeypatch):
    monkeypatch.setenv("SERVER_URL", HOME)
    assert reason(sign_in(client, "admin", OTHER)) == (403, "server_not_allowed")
    signed_in(client, "guest", HOME)
    # Taken away again, it opens nothing.
    monkeypatch.delenv("SERVER_URL")
    assert reason(sign_in(client, "admin", OTHER)) == (403, "server_not_allowed")


def test_with_server_url_set_no_other_plex_server_can_come_first(
    client, contacted, plex_tv, monkeypatch
):
    monkeypatch.setenv("SERVER_URL", HOME)
    assert reason(plex(client, account_token="owner")) == (403, "server_not_allowed")


def test_a_first_login_that_fails_later_still_signs_the_others_out(client, contacted, monkeypatch):
    guest = signed_in(client, "guest", OTHER)

    def ping(self):
        if "wrong" in self.internal_url:
            raise LoginFailed("unreachable")
        return True

    monkeypatch.setattr(SubsonicClient, "ping", ping)
    answer = sign_in(client, "admin", HOME, internal_url="http://10.0.0.9:1/wrong")
    assert answer.status_code == 502
    assert client.get("/status", headers=guest).status_code == 401


def test_a_login_under_way_while_another_is_first_gets_nowhere(client, contacted, monkeypatch):
    real = allowed_servers.admit

    def admit(*args):
        first = real(*args)
        if args[1] == OTHER:
            real("subsonic", HOME, HOME, True, True)
        return first

    monkeypatch.setattr(allowed_servers, "admit", admit)
    assert reason(sign_in(client, "guest", OTHER)) == (403, "server_not_allowed")
    assert not any(s.authenticated for s in registry.all() if s.account_server_url == OTHER)


def test_removing_a_server_ends_what_is_playing_there(client, admin):
    sign_in(client, "guest", OTHER)
    client.post(
        "/login-servers", json={"server_type": "subsonic", "server_url": OTHER}, headers=admin
    )
    guest = session_of(signed_in(client, "guest", OTHER))
    stopped = []

    class Delivery:
        async def stop(self):
            stopped.append(True)

    guest.state.active_delivery = Delivery()
    guest.state.is_streaming = True
    client.delete(
        "/login-servers", params={"server_type": "subsonic", "server_url": OTHER}, headers=admin
    )
    assert stopped == [True]
    assert registry.by_stream_key(guest.stream_key) is None


def test_an_old_plex_login_does_not_make_an_administrator(client, contacted):
    cast_permissions.record_account("plex", PLEX, "owner")
    token = cast_permissions._token_key("bobtoken")
    accounts.server("plex", PLEX).update(lambda d: d.update({"plex_tokens": {token: "bob"}}))
    answer = sign_in(
        client, "bob", "https://evil.example", server_type="plex", credential="bobtoken"
    )
    assert reason(answer) == (401, "plex_unconfirmed")


def test_a_plex_account_shares_its_session_over_every_address(client, contacted, plex_tv):
    login = {"server_type": "plex", "credential": "tok", "plex_account_token": "owner"}
    lan = signed_in(client, "owner", "http://10.0.0.2:32400", **login)
    direct = signed_in(client, "owner", "https://x.plex.direct:32400", **login)
    assert session_of(lan) is session_of(direct)
    assert session_of(lan).account_username == "sam"


@pytest.mark.parametrize("server_type", ["subsonic", "foo", "subsonic "])
def test_the_name_in_the_request_is_not_asked_about(client, monkeypatch, server_type):
    monkeypatch.setattr(SubsonicClient, "ping", lambda self: True)
    # A server that tells its administrators about others.
    monkeypatch.setattr(
        SubsonicClient, "get_user", lambda self, name: {"username": name, "adminRole": False}
    )
    alice = signed_in(client, "alice")
    boss = signed_in(client, "alice", credential="u=boss&t=t&s=s", server_type=server_type)
    assert session_of(boss) is not session_of(alice)
    assert session_of(boss).account_username == "boss"


@pytest.mark.parametrize(
    "how", [lambda h: {"headers": h}, lambda h: {"params": {"session": h["X-Connect-Session"]}}]
)
def test_signing_out_ends_this_logins_key_only(client, contacted, how):
    phone = signed_in(client, "alice")
    laptop = signed_in(client, "alice", credential="u=alice&t=t2&s=s2")
    assert client.post("/sign-out", **how(phone)).status_code == 200
    assert client.get("/status", headers=phone).status_code == 401
    assert client.get("/status", headers=laptop).status_code == 200


@pytest.mark.parametrize("why, still_in", [("rejected", False), ("unreachable", True)])
async def test_a_login_the_server_no_longer_takes_ends(monkeypatch, why, still_in):
    session = await registry.get_or_create("s-x")
    session.authenticated = True
    asked = []

    class Media:
        def ping(self):
            asked.append(1)
            raise LoginFailed(why)

    registry.let_in("k", session, Media())
    registry.recheck("k")
    assert not registry._rechecks  # just signed in
    registry._keys["k"].checked -= 601
    registry.recheck("k")
    registry.recheck("k")
    await asyncio.gather(*registry._rechecks)
    assert asked == [1]
    assert (registry.by_key("k") is session) is still_in


async def test_the_event_stream_ends_with_the_sign_in():
    session = await registry.get_or_create("s-x")
    session.authenticated = True
    registry.let_in("k", session)
    events = (await status_events(session, still_signed_in(None, "k"))).body_iterator
    await anext(events)
    await anext(events)
    registry.forget_key("k")
    await session.event_bus.broadcast({"secret": 1})
    with pytest.raises(StopAsyncIteration):
        await anext(events)


@pytest.fixture
def jellyfin_max(monkeypatch, contacted):
    """A server that calls the account `max`, whatever was typed."""

    async def resolve(media, hint=""):
        return ResolvedAccount("max", False, True)

    monkeypatch.setattr("routes.devices.resolve_account", resolve)


def settings_of(client, name, headers):
    who = {"server_type": "jellyfin", "server_url": "http://jf", "username": name}
    return client.get("/account-settings", params=who, headers=headers)


def test_settings_are_found_under_the_name_as_typed(client, jellyfin_max):
    account_settings.save("jellyfin", "http://jf", "max@firma.de", {"locale": "de"})
    login = {"server_type": "jellyfin", "credential": "tok", "user_id": "1"}
    headers = signed_in(client, "max@firma.de", "http://jf", **login)
    assert settings_of(client, "max@firma.de", headers).json() == {"locale": "de"}
    assert settings_of(client, "somebody", headers).status_code == 403


def test_somebody_elses_settings_do_not_come_along(client, jellyfin_max):
    cast_permissions.record_account("jellyfin", "http://jf", "boss")
    account_settings.save("jellyfin", "http://jf", "boss", {"locale": "fr"})
    login = {"server_type": "jellyfin", "credential": "tok", "user_id": "1"}
    headers = signed_in(client, "boss", "http://jf", **login)
    assert settings_of(client, "max", headers).json() == {}


def test_a_strangers_settings_do_not_come_along_either(client, jellyfin_max):
    account_settings.save("jellyfin", "http://jf", "eve@firma.de", {"locale": "fr"})
    login = {"server_type": "jellyfin", "credential": "tok", "user_id": "1"}
    headers = signed_in(client, "eve@firma.de", "http://jf", **login)
    assert settings_of(client, "eve@firma.de", headers).json() == {}


def test_two_devices_at_two_addresses_of_a_plex_server_keep_their_settings(
    client, contacted, plex_tv
):
    login = {"server_type": "plex", "credential": "tok", "plex_account_token": "owner"}
    lan, direct = "http://10.0.0.2:32400", "https://x.plex.direct:32400"

    def who(url):
        return {"server_type": "plex", "server_url": url, "username": "sam"}

    desktop = signed_in(client, "sam", lan, **login)
    phone = signed_in(client, "sam", direct, **login)
    for url, headers in ((lan, desktop), (direct, phone)):
        body = {**who(url), "settings": {"locale": url[:5]}}
        assert client.post("/account-settings", json=body, headers=headers).status_code == 200
    for url, headers in ((lan, desktop), (direct, phone)):
        answer = client.get("/account-settings", params=who(url), headers=headers)
        assert answer.json() == {"locale": url[:5]}


def test_a_plex_server_nobody_confirmed_is_gone_once_the_login_closes(client, contacted, plex_tv):
    forged = {"X-Connect-Session": plex(client, token="forged").json()["session"]}
    assert client.get("/status", headers=forged).status_code == 200
    assert plex(client, account_token="owner").status_code == 200
    assert client.get("/status", headers=forged).status_code == 401
