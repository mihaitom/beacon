"""Tests for the access through a login page in front of the media server:
core/media_gate.py, core/login_access.py, and what /config, the Jellyfin
login, app keys and speakers make of it."""

import asyncio
import base64
import hashlib
import json
import os
from urllib.parse import urlsplit

import httpx
import pytest
from fastapi.testclient import TestClient

from core import accounts, login_access, media_gate, media_login
from core.log_redaction import redact
from media import JellyfinClient, SubsonicClient
from media.login_errors import LoginFailed
from routes import own_library

SERVER = "https://music.example"
LOGIN_PAGE = "https://auth.example/login"
BASIC = {"kind": "basic", "username": "alice", "password": "app-password"}
TOKEN = {
    "kind": "headers",
    "headers": {"CF-Access-Client-Id": "id", "CF-Access-Client-Secret": "secret"},
}
BASIC_HEADER = "Basic " + base64.b64encode(b"alice:app-password").decode()

# conftest.py replaces them for everybody else.
_SUBSONIC_PING = SubsonicClient.ping
_JELLYFIN_PING = JellyfinClient.ping
_GATE_CLIENT = media_gate.Gate._get_client


class World:
    """A media server behind Authentik as measured in the plan: the session
    cookie comes with the redirect only, and an app password known from the
    last minute gets in without signing its session in."""

    def __init__(self):
        self.requests: list[httpx.Request] = []
        self.reached: list[httpx.Request] = []
        self.sessions: set[str] = set()
        self.issued = 0
        self.password_known = False
        self.trusts_proxy = False
        self.users = {"alice": "secret"}
        self.proxy_user = "alice"
        self.same_host_login = False
        self.open_to_all = False
        self.web_login_status = 200
        self.answers_about_itself = False
        self.answers: dict[str, httpx.Response] = {}

    def __call__(self, request: httpx.Request) -> httpx.Response:
        self.requests.append(request)
        if request.url.host == "nd.lan":
            return self._server(request)
        if request.url.host != "music.example":
            return httpx.Response(200, headers={"content-type": "text/html"}, text="<html>")
        if not self._let_in(request):
            self.issued += 1
            where = (
                "/outpost.goauthentik.io/start" if self.same_host_login else f"{LOGIN_PAGE}?rd=x"
            )
            cookie = f"authentik_proxy_x=s{self.issued}; Domain=example; Path=/"
            return httpx.Response(302, headers={"location": where, "set-cookie": cookie})
        self.reached.append(request)
        return self._server(request)

    def _let_in(self, request) -> bool:
        if self.open_to_all:
            return True
        cookies = dict(
            part.strip().split("=", 1)
            for part in request.headers.get("cookie", "").split(";")
            if "=" in part
        )
        session = cookies.get("authentik_proxy_x", "")
        if session in self.sessions:
            return True
        if request.headers.get("cf-access-client-secret") == "secret":
            return True
        if request.headers.get("authorization") != BASIC_HEADER:
            return False
        if not self.password_known:
            self.password_known = True
            if session:
                self.sessions.add(session)
        return True

    def _server(self, request) -> httpx.Response:
        path = request.url.path
        if path in self.answers:
            return self.answers[path]
        if path == "/auth/login":
            if request.method == "GET" or self.web_login_status != 200:
                return httpx.Response(405 if request.method == "GET" else self.web_login_status)
            sent = json.loads(request.content)
            if self.users.get(sent["username"]) != sent["password"]:
                return httpx.Response(401)
            return httpx.Response(200, json={"token": "jwt"})
        if path.startswith("/rest/"):
            return self._subsonic(path, request.url.params)
        if path == "/Users/AuthenticateByName" and request.method == "GET":
            return httpx.Response(405)
        if path == "/Users/AuthenticateByName":
            sent = json.loads(request.content)
            if self.users.get(sent["Username"]) != sent["Pw"]:
                return httpx.Response(401)
            return httpx.Response(200, json={"AccessToken": "jf", "User": {"Id": "u1"}})
        if path.startswith("/QuickConnect/"):
            return httpx.Response(200, json={"Secret": "s", "Code": "1", "Authenticated": True})
        if path == "/Users/AuthenticateWithQuickConnect":
            user = {"Id": "u1", "Name": "alice"}
            return httpx.Response(200, json={"AccessToken": "jf", "User": user})
        if 'Token="jf"' not in request.headers.get("authorization", ""):
            return httpx.Response(401)
        return httpx.Response(200, json={"Id": "u1", "Name": "alice", "Policy": {}})

    def _subsonic(self, path, params) -> httpx.Response:
        def answer(**body):
            return httpx.Response(200, json={"subsonic-response": body})

        name = self.proxy_user if self.trusts_proxy else params.get("u", "")
        if not self.trusts_proxy:
            right = f"{self.users.get(name)}{params.get('s')}".encode()
            if params.get("t") != hashlib.md5(right).hexdigest():
                return answer(status="failed", error={"code": 40})
        if path == "/rest/getUser.view":
            if params["username"] != name and not self.answers_about_itself:
                return answer(status="failed", error={"code": 50})
            return answer(status="ok", user={"username": name, "adminRole": False})
        return answer(status="ok", type="navidrome")


class _Unread(httpx.AsyncByteStream):
    """A body still on its way, as from a real server."""

    def __init__(self, answer):
        self._body = answer.content

    async def __aiter__(self):
        yield self._body


@pytest.fixture
def world(monkeypatch):
    monkeypatch.delenv("SERVER_LOCK", raising=False)
    fake = World()

    async def unread(request):
        # Lets requests arriving together overtake each other.
        await asyncio.sleep(0)
        answer = fake(request)
        return httpx.Response(answer.status_code, headers=answer.headers, stream=_Unread(answer))

    def gate_client(self):
        if self._client is None:
            self._client = httpx.AsyncClient(
                transport=httpx.MockTransport(unread), follow_redirects=False
            )
        return self._client

    monkeypatch.setattr(media_gate.Gate, "_get_client", gate_client)
    return fake


async def _read(gate, target="/rest/ping.view", headers=(), method="GET", body=b""):
    response = await gate.request(method, target, list(headers), body)
    await response.aread()
    return response


JELLYFIN_LOGIN = [("authorization", 'MediaBrowser Token="jf"')]


# ── the gate ─────────────────────────────────────────────────────────────────


async def test_jellyfins_own_login_travels_next_to_the_session(world):
    gate = media_gate.gate_for(SERVER, BASIC)
    response = await _read(gate, "/Users/Me", JELLYFIN_LOGIN)
    assert response.status_code == 200
    assert world.reached[-1].headers["authorization"] == 'MediaBrowser Token="jf"'


async def test_the_session_is_kept(world):
    gate = media_gate.gate_for(SERVER, BASIC)
    await _read(gate, "/Users/Me", JELLYFIN_LOGIN)
    before = len(world.requests)
    await _read(gate, "/Users/Me", JELLYFIN_LOGIN)
    assert len(world.requests) == before + 1


async def test_an_expired_session_is_renewed_and_the_request_repeated(world):
    gate = media_gate.gate_for(SERVER, BASIC)
    await _read(gate, "/Users/Me", JELLYFIN_LOGIN)
    world.sessions.clear()
    world.password_known = False
    response = await _read(gate, "/Items", JELLYFIN_LOGIN, "POST", b"body")
    assert response.status_code == 200
    assert world.reached[-1].method == "POST"
    assert world.reached[-1].content == b"body"


async def test_requests_arriving_together_sign_in_once(world):
    gate = media_gate.gate_for(SERVER, BASIC)
    await asyncio.gather(*(_read(gate, "/Users/Me", JELLYFIN_LOGIN) for _ in range(8)))
    assert world.issued == 1


async def test_requests_running_into_an_expired_session_renew_it_once(world):
    gate = media_gate.gate_for(SERVER, BASIC)
    await _read(gate, "/Users/Me", JELLYFIN_LOGIN)
    world.sessions.clear()
    world.password_known = False
    await asyncio.gather(*(_read(gate, "/Users/Me", JELLYFIN_LOGIN) for _ in range(8)))
    assert len(world.sessions) == 1


async def test_a_revoked_password_is_tried_once_by_requests_arriving_together(world, monkeypatch):
    gate = media_gate.gate_for(SERVER, BASIC)
    await _read(gate, "/Users/Me", JELLYFIN_LOGIN)
    world.sessions.clear()
    monkeypatch.setitem(globals(), "BASIC_HEADER", "Basic other")
    world.requests.clear()
    results = await asyncio.gather(
        *(_read(gate, "/Users/Me", JELLYFIN_LOGIN) for _ in range(8)), return_exceptions=True
    )
    assert {getattr(r, "reason", None) for r in results} == {"access_rejected"}
    tried = [r for r in world.requests if r.headers.get("authorization", "").startswith("Basic")]
    assert len(tried) == 1


async def test_jellyfins_login_is_the_only_one_where_no_login_page_is_in_the_way(world):
    world.open_to_all = True
    await _read(media_gate.gate_for(SERVER, BASIC), "/Users/Me", JELLYFIN_LOGIN)
    assert world.reached[-1].headers.get_list("authorization") == [JELLYFIN_LOGIN[0][1]]


async def test_whether_a_login_page_is_there_is_asked_once(world):
    world.open_to_all = True
    gate = media_gate.gate_for(SERVER, BASIC)
    await asyncio.gather(*(_read(gate, "/Users/Me", JELLYFIN_LOGIN) for _ in range(8)))
    assert len(world.requests) == 9


async def test_redirects_are_never_followed_by_itself(monkeypatch):
    gate = media_gate.Gate(SERVER, BASIC)
    assert _GATE_CLIENT(gate).follow_redirects is False
    await gate.aclose()


async def test_nothing_is_compressed_that_was_not_asked_for(world):
    await _read(media_gate.gate_for(SERVER, BASIC))
    assert world.reached[-1].headers["accept-encoding"] == "identity"


async def test_without_a_session_the_password_gets_navidrome_through(world):
    world.password_known = True
    gate = media_gate.gate_for(SERVER, BASIC)
    assert (await _read(gate)).status_code == 200
    assert world.reached[-1].headers["authorization"] == BASIC_HEADER


async def test_without_a_session_jellyfin_has_to_wait_and_then_recovers(world, monkeypatch):
    world.password_known = True
    gate = media_gate.gate_for(SERVER, BASIC)
    with pytest.raises(LoginFailed) as failed:
        await _read(gate, "/Users/Me", JELLYFIN_LOGIN)
    assert failed.value.reason == "rate_limited"
    world.password_known = False
    gate._busy_until = 0.0
    assert (await _read(gate, "/Users/Me", JELLYFIN_LOGIN)).status_code == 200


async def test_a_wrong_password_is_tried_once_and_not_again(world):
    gate = media_gate.gate_for(SERVER, {**BASIC, "password": "wrong"})
    for _ in range(5):
        with pytest.raises(LoginFailed) as failed:
            await _read(gate)
        assert failed.value.reason == "access_rejected"
    assert sum("authorization" in r.headers for r in world.requests) == 1


@pytest.mark.parametrize("access", [BASIC, TOKEN, {**BASIC, "password": "wrong"}])
async def test_nothing_goes_to_the_login_page(world, access):
    gate = media_gate.gate_for(SERVER, media_gate.checked_access(access))
    try:
        await _read(gate)
    except LoginFailed:
        pass
    assert {r.url.host for r in world.requests} == {"music.example"}


async def test_a_login_page_starting_on_the_same_host_is_recognised(world):
    world.same_host_login = True
    gate = media_gate.gate_for(SERVER, BASIC)
    assert (await _read(gate, "/Users/Me", JELLYFIN_LOGIN)).status_code == 200


async def test_a_service_token_goes_with_every_request(world):
    gate = media_gate.gate_for(SERVER, media_gate.checked_access(TOKEN))
    await _read(gate, "/Users/Me", JELLYFIN_LOGIN)
    assert len(world.requests) == 1
    assert world.reached[0].headers["cf-access-client-id"] == "id"


async def test_a_refused_service_token_is_sent_once(world):
    access = media_gate.checked_access({"kind": "headers", "headers": {"x-token": "no"}})
    with pytest.raises(LoginFailed):
        await _read(media_gate.gate_for(SERVER, access))
    assert len(world.requests) == 1


async def test_other_cookies_stay_behind(world):
    gate = media_gate.gate_for(SERVER, BASIC)
    await _read(gate, headers=[("cookie", "nd-player-a=1; beacon=private")])
    cookie = world.reached[-1].headers["cookie"]
    assert "nd-player-a=1" in cookie
    assert "private" not in cookie


async def test_redirects_lead_back_through_the_gate_only_on_the_same_origin(world):
    gate = media_gate.gate_for(SERVER, BASIC)
    world.answers["/a"] = httpx.Response(302, headers={"location": "/b?c=d"})
    world.answers["/e"] = httpx.Response(302, headers={"location": "http://music.example/b"})
    inside = dict(gate.response_headers(await _read(gate, "/a")))
    outside = dict(gate.response_headers(await _read(gate, "/e")))
    assert inside["location"] == f"{gate.address}/b?c=d"
    assert outside["location"] == "http://music.example/b"


def test_every_access_has_its_own_gate():
    mine = media_gate.gate_for(SERVER, BASIC)
    assert media_gate.gate_for(f"{SERVER}:443/music", BASIC) is mine
    assert media_gate.gate_for(SERVER, {**BASIC, "username": "bob"}) is not mine
    assert media_gate.gate_for("https://other.example", BASIC) is not mine


@pytest.mark.parametrize(
    "access",
    [
        {},
        {"kind": "basic", "username": "a:b", "password": "x"},
        {"kind": "basic", "username": "a", "password": ""},
        {"kind": "headers", "headers": {}},
        {"kind": "headers", "headers": {"Host": "x"}},
        {"kind": "headers", "headers": {"Cookie": "x"}},
        {"kind": "headers", "headers": {"Remote-User": "admin"}},
        {"kind": "headers", "headers": {"X-authentik-username": "admin"}},
        {"kind": "headers", "headers": {"X-Ok": "a\r\nRemote-User: admin"}},
        {"kind": "headers", "headers": {"X Bad": "a"}},
    ],
)
def test_what_cannot_be_an_access_is_refused(access):
    with pytest.raises(LoginFailed) as failed:
        media_gate.checked_access(access)
    assert failed.value.reason == "access_invalid"


def test_log_lines_do_not_open_a_gate():
    address = media_gate.address_for(SERVER, BASIC)
    secret = media_gate.gate_for(SERVER, BASIC).secret
    assert secret not in redact(f"GET {address}/rest/stream.view?id=1")


# ── the gate's routes ────────────────────────────────────────────────────────


@pytest.fixture
def local(client):
    """connect as ffmpeg and its own clients reach it."""
    return TestClient(client.app, client=("127.0.0.1", 5000))


def test_audio_comes_through_with_its_range(world, local):
    world.answers["/rest/stream.view"] = httpx.Response(
        206, headers={"content-range": "bytes 2-4/9", "content-type": "audio/flac"}, content=b"abc"
    )
    path = urlsplit(media_gate.address_for(SERVER, BASIC)).path
    r = local.get(f"{path}/rest/stream.view?id=a%2Fb", headers={"Range": "bytes=2-4"})
    assert (r.status_code, r.content) == (206, b"abc")
    assert r.headers["content-range"] == "bytes 2-4/9"
    assert world.reached[-1].headers["range"] == "bytes=2-4"
    assert "a%2Fb" in str(world.reached[-1].url)


def test_an_encoded_slash_stays_one(world, local):
    path = urlsplit(media_gate.address_for(SERVER, BASIC)).path
    local.get(f"{path}/Items/a%2Fb/Download")
    assert world.reached[-1].url.raw_path == b"/Items/a%2Fb/Download"


def test_the_login_pages_cookie_stays_in_the_gate(world, local):
    world.answers["/x"] = httpx.Response(
        200, headers=[("set-cookie", "authentik_proxy_x=1"), ("set-cookie", "nd-player-a=2")]
    )
    path = urlsplit(media_gate.address_for(SERVER, BASIC)).path
    assert local.get(f"{path}/x").headers.get_list("set-cookie") == ["nd-player-a=2"]


def test_the_gate_is_only_for_this_machine(world, local, client):
    path = urlsplit(media_gate.address_for(SERVER, BASIC)).path
    assert local.get(f"{path}/rest/ping.view").status_code == 200
    from_outside = TestClient(client.app, client=("192.168.1.9", 5000))
    assert from_outside.get(f"{path}/rest/ping.view").status_code == 404
    assert local.get("/media-gate/guess/rest/ping.view").status_code == 404


def test_the_gate_unused_for_longest_makes_room_and_is_closed(world, local, monkeypatch):
    monkeypatch.setattr(media_gate, "_MAX_GATES", 2)

    def ping(gate):
        return local.get(f"{urlsplit(gate.address).path}/rest/ping.view").status_code

    used, idle = (media_gate.gate_for(SERVER, {**BASIC, "username": n}) for n in "ab")
    world.open_to_all = True
    assert [ping(idle), ping(used)] == [200, 200]
    client = idle._client
    media_gate.gate_for(SERVER, BASIC)
    assert [ping(idle), ping(used)] == [404, 200]
    assert client.is_closed


def test_a_speaker_gets_an_address_for_one_cover(world, client, monkeypatch):
    monkeypatch.setattr(media_gate, "get_local_ip", lambda: "10.0.0.2")
    world.answers["/rest/getCoverArt.view"] = httpx.Response(
        200, headers={"content-type": "image/jpeg", "x-secret": "1"}, content=b"jpg"
    )
    media = media_login.build_client("subsonic", SERVER, "u=alice&t=1&s=2", access=BASIC)
    url = media_gate.cover_for_device(media.get_cover_art_url("al-1", internal=True), None)
    assert "media-gate" not in url and "alice" not in url
    assert url.startswith("http://10.0.0.2:")
    speaker = TestClient(client.app, client=("10.0.0.9", 5000))
    r = speaker.get(urlsplit(url).path)
    assert r.content == b"jpg"
    assert "x-secret" not in r.headers
    assert speaker.get(urlsplit(url).path + "0").status_code == 404


def test_a_cover_address_gives_out_nothing_but_pictures(world, client, monkeypatch):
    monkeypatch.setattr(media_gate, "get_local_ip", lambda: "10.0.0.2")
    address = media_gate.address_for(SERVER, BASIC)
    url = media_gate.cover_for_device(f"{address}/rest/getUser.view?username=alice", None)
    assert client.get(urlsplit(url).path).status_code == 404


def test_a_cover_without_a_gate_stays_as_it_is():
    assert media_gate.cover_for_device(f"{SERVER}/cover", "10.0.0.9") == f"{SERVER}/cover"
    assert media_gate.cover_for_device(None, "10.0.0.9") is None


# ── the sealed store ─────────────────────────────────────────────────────────


def _store(password="secret", access=BASIC, username="alice"):
    return login_access.store("subsonic", SERVER, username, password, access)


def _by_password(password="secret", username="alice", url=SERVER):
    return login_access.open_with_password("subsonic", url, username, password)


def test_the_password_or_the_devices_key_opens_it():
    key = _store()
    assert _by_password() == (BASIC, key)
    assert _by_password(username="Alice") == (BASIC, key)
    assert login_access.open_with_key("subsonic", SERVER, key) == BASIC


def test_nothing_else_does():
    key = _store()
    assert _by_password("wrong") is None
    assert _by_password("") is None
    assert _by_password(username="bob") is None
    assert _by_password(url="https://evil.example") is None
    assert login_access.open_with_key("subsonic", "https://evil.example", key) is None
    assert login_access.open_with_key("subsonic", SERVER, key[:-6] + "AAAAA=") is None
    assert login_access.open_with_key("subsonic", SERVER, "nonsense") is None


def test_an_entry_moved_to_another_server_does_not_open():
    key = _store()
    stored = accounts.secrets("subsonic", SERVER, "alice").read()
    accounts.secrets("subsonic", "https://evil.example", "alice").replace(stored)
    assert login_access.open_with_key("subsonic", "https://evil.example", key) is None


def test_the_file_gives_nothing_away():
    _store()
    with open(accounts.secrets("subsonic", "https://music.example", "alice").path) as f:
        stored = f.read()
    assert "app-password" not in stored and "secret" not in stored
    assert (
        os.name == "nt"
        or os.stat(accounts.secrets("subsonic", "https://music.example", "alice").path).st_mode
        & 0o077
        == 0
    )


def test_a_new_access_reaches_the_accounts_other_devices():
    key = _store()
    newer = {**BASIC, "password": "newer"}
    assert _store(access=newer) == key
    assert login_access.open_with_key("subsonic", SERVER, key) == newer


def test_quick_connect_does_not_push_the_passwords_entry_out():
    _store()
    keys = [_store(password="") for _ in range(login_access._MAX_ENTRIES_PER_ACCOUNT + 1)]
    assert _by_password() is not None
    assert login_access.open_with_key("subsonic", SERVER, keys[0]) is None
    assert login_access.open_with_key("subsonic", SERVER, keys[-1]) == BASIC


def test_guessing_passwords_is_limited():
    _store()
    for n in range(login_access._MAX_WRONG_PASSWORDS):
        assert _by_password(f"wrong{n}") is None
    with pytest.raises(LoginFailed) as failed:
        _by_password()
    assert failed.value.reason == "too_many_tries"


# ── signing in ───────────────────────────────────────────────────────────────


def _credential(username="alice", password="secret"):
    return f"u={username}&t={hashlib.md5(f'{password}salt'.encode()).hexdigest()}&s=salt"


@pytest.fixture
def signing_in(world, client, monkeypatch):
    """connect's own requests end up at the gate or at the fake server."""
    monkeypatch.setattr(SubsonicClient, "ping", _SUBSONIC_PING)
    monkeypatch.setattr(JellyfinClient, "ping", _JELLYFIN_PING)
    local = TestClient(client.app, client=("127.0.0.1", 5000), follow_redirects=False)

    def route(request: httpx.Request) -> httpx.Response:
        if request.url.host != "127.0.0.1":
            return world(request)
        target = request.url.raw_path.decode()
        r = local.request(
            request.method, target, headers=dict(request.headers), content=request.content
        )
        headers = {k: v for k, v in r.headers.items() if k != "content-encoding"}
        return httpx.Response(r.status_code, headers=headers, content=r.content)

    pool = httpx.Client(transport=httpx.MockTransport(route), follow_redirects=True)
    monkeypatch.setattr("media.http_client.client", lambda: pool)
    bridge_pool = httpx.AsyncClient(transport=httpx.MockTransport(route), follow_redirects=True)
    monkeypatch.setattr("media.jellyfin_bridge._get_client", lambda: bridge_pool)

    def post(username="alice", password="secret", **fields):
        credential = _credential(username, password)
        body = {"url": SERVER, "credential": credential, "username": username, **fields}
        return client.post("/config", json=body)

    return post


def test_without_an_access_the_login_page_is_named(signing_in):
    r = signing_in()
    assert r.json()["reason"] == "login_page"


def test_an_entered_access_signs_in_and_is_kept(signing_in, client, default_session):
    r = _config(client, "secret", access=BASIC)
    assert r.status_code == 200, r.text
    assert media_gate.is_gate_address(default_session.media.internal_url)
    assert default_session.account_username == "alice"
    assert _by_password()[0] == BASIC
    again = signing_in(access_key=r.json()["access_key"])
    assert again.status_code == 200


def _config(client, password, sent=None, **fields):
    body = {"url": SERVER, "credential": _credential("alice", password), "username": "alice"}
    return client.post("/config", json={**body, "password": sent or password, **fields})


def test_a_new_device_needs_only_the_password(signing_in, client):
    first = _config(client, "secret", access=BASIC).json()
    assert _config(client, "secret").json()["access_key"] == first["access_key"]


def test_a_wrong_password_sends_no_access(signing_in, client, world):
    _config(client, "secret", access=BASIC)
    world.requests.clear()
    r = _config(client, "wrong")
    assert r.json()["reason"] == "login_page"
    assert not any(
        "authorization" in q.headers or "cookie" in q.headers
        for q in world.requests
        if q.url.host == "music.example"
    )


def test_the_right_password_next_to_another_login_opens_nothing(signing_in, client):
    _config(client, "secret", access=BASIC)
    assert _config(client, "wrong", sent="secret").json()["reason"] == "login_page"


def test_a_refused_access_is_not_kept(signing_in, client):
    r = _config(client, "secret", access={**BASIC, "password": "wrong"})
    assert r.json()["reason"] == "access_rejected"
    assert _by_password() is None


def test_a_new_access_has_to_work_even_with_an_internal_address(signing_in, client):
    inside = {"internal_url": "http://nd.lan:4533"}
    assert _config(client, "secret", access=BASIC, **inside).status_code == 200
    r = _config(client, "secret", access={**BASIC, "password": "wrong"})
    assert r.json()["reason"] == "access_rejected"


def test_the_login_page_is_not_taken_for_the_servers_address(signing_in, client, world):
    world.open_to_all = True
    inside = {"internal_url": "http://nd.lan:4533"}
    assert _config(client, "secret", **inside).status_code == 200
    world.open_to_all = False
    r = _config(client, "secret")
    assert r.status_code == 200
    assert "resolved_url" not in r.json()


def test_a_login_the_server_refuses_keeps_no_access(signing_in, client):
    r = _config(client, "wrong", access=BASIC)
    assert r.json()["reason"] == "rejected"
    assert _by_password("wrong") is None


def test_an_access_needs_https(signing_in, client):
    r = _config(client, "secret", access=BASIC, url="http://music.example")
    assert r.json()["reason"] == "access_needs_https"


def test_a_stored_access_is_not_sent_without_https_either(signing_in, client, world):
    key = _config(client, "secret", access=BASIC).json()["access_key"]
    world.requests.clear()
    for opened_with in ({"access_key": key}, {}):
        r = _config(client, "secret", url="http://music.example", **opened_with)
        assert r.json()["reason"] == "login_page"
    assert not any("authorization" in q.headers or "cookie" in q.headers for q in world.requests)


def test_navidromes_web_login_checks_the_password_instead(signing_in, client, world):
    world.trusts_proxy = True
    assert _config(client, "secret", access=BASIC).status_code == 200
    assert _by_password() is not None


def test_a_password_navidrome_refuses_does_not_sign_in(signing_in, client, world, default_session):
    default_session.authenticated = False
    world.trusts_proxy = True
    r = _config(client, "typo", access=BASIC)
    assert (r.status_code, r.json()["reason"]) == (401, "rejected")
    assert default_session.authenticated is False
    assert _by_password("typo") is None


def test_a_password_nobody_could_check_seals_nothing(signing_in, client, world):
    world.trusts_proxy = True
    world.web_login_status = 429
    r = _config(client, "secret", access=BASIC)
    assert r.status_code == 200
    assert _by_password() is None
    assert login_access.open_with_key("subsonic", SERVER, r.json()["access_key"]) == BASIC


@pytest.mark.parametrize("answers_about_itself", [True, False])
def test_the_login_pages_user_has_to_be_the_one_typed_in(
    signing_in, client, world, answers_about_itself
):
    world.trusts_proxy = True
    world.answers_about_itself = answers_about_itself
    world.proxy_user = "bob"
    r = _config(client, "secret", access=BASIC)
    assert r.json()["reason"] == "other_account"
    assert _by_password() is None


def test_server_lock_allows_no_access(signing_in, client, world, monkeypatch):
    key = _config(client, "secret", access=BASIC).json()["access_key"]
    monkeypatch.setenv("SERVER_LOCK", "true")
    monkeypatch.setattr("routes.devices._SERVER_LOCK", True)
    assert _config(client, "secret", access=BASIC).status_code == 403
    assert _config(client, "secret", access_key=key).json()["reason"] == "login_page"
    body = {"url": SERVER, "username": "alice", "password": "secret", "access": BASIC}
    assert client.post("/jellyfin/login", json=body).status_code == 403


@pytest.fixture
def another_beacon(signing_in, world):
    """A Beacon's library behind the login page."""
    own_library.limiter.clear()
    answer = {"status": "failed", "type": "beacon", "error": {"code": 10}}
    world.answers["/rest/ping.view"] = httpx.Response(200, json={"subsonic-response": answer})
    generated = {"username": "alice", "password": "generated", "admin": False}
    world.answers["/library/v1/sign-in"] = httpx.Response(200, json=generated)
    return world


def _beacon(client, **fields):
    body = {"url": SERVER, "username": "alice", "password": "secret", **fields}
    return client.post("/own-library/sign-in", json=body)


def test_another_beacon_signs_in_through_the_login_page(another_beacon, client, default_session):
    assert _beacon(client).status_code == 404
    signed_in = _beacon(client, access=BASIC).json()
    assert signed_in["password"] == "generated"

    # The generated password opens nothing: the key has to.
    del another_beacon.answers["/rest/ping.view"]
    another_beacon.users["alice"] = "generated"
    r = _config(client, "generated", access_key=signed_in["access_key"])
    assert r.status_code == 200, r.text
    assert media_gate.is_gate_address(default_session.media.internal_url)


def test_another_beacon_needs_only_the_password_on_a_new_device(another_beacon, client):
    first = _beacon(client, access=BASIC).json()
    assert _beacon(client).json()["access_key"] == first["access_key"]


def test_another_beacon_refusing_the_password_keeps_no_access(another_beacon, client):
    another_beacon.answers["/library/v1/sign-in"] = httpx.Response(401, json={"error": "login"})
    assert _beacon(client, access=BASIC).json()["reason"] == "rejected"
    assert _by_password() is None


def test_an_access_for_another_beacon_has_to_work_despite_an_internal_address(
    another_beacon, client
):
    wrong = {**BASIC, "password": "wrong"}
    assert _beacon(client, access=wrong, internal_url="http://nd.lan:7070").status_code == 404
    assert _by_password() is None


def test_server_lock_allows_no_access_to_another_beacon(another_beacon, client, monkeypatch):
    monkeypatch.setenv("SERVER_LOCK", "true")
    assert _beacon(client, access=BASIC).status_code == 403


def _jellyfin(client, password="secret", **fields):
    body = {"url": SERVER, "username": "alice", "password": password, **fields}
    return client.post("/jellyfin/login", json=body)


def test_jellyfin_signs_in_through_the_login_page(signing_in, client, default_session):
    assert _jellyfin(client).json()["reason"] == "login_page"
    login = _jellyfin(client, access=BASIC).json()
    assert login["token"] == "jf"
    body = {"url": SERVER, "credential": "jf", "user_id": "u1", "server_type": "jellyfin"}
    r = client.post("/config", json={**body, "access_key": login["access_key"]})
    assert r.status_code == 200, r.text
    assert media_gate.is_gate_address(default_session.media.internal_url)
    assert _jellyfin(client).json()["access_key"] == login["access_key"]


def test_jellyfin_refusing_the_password_keeps_no_access(signing_in, client):
    assert _jellyfin(client, "wrong", access=BASIC).json()["reason"] == "rejected"
    assert login_access.open_with_password("jellyfin", SERVER, "alice", "wrong") is None


def test_quick_connect_goes_through_too(signing_in, client):
    fields = {"url": SERVER, "access": BASIC}
    missing = client.post("/jellyfin/quickconnect/initiate", json={"url": SERVER})
    assert missing.json()["reason"] == "login_page"
    started = client.post("/jellyfin/quickconnect/initiate", json=fields).json()
    done = client.post(
        "/jellyfin/quickconnect/connect", json={**fields, "secret": started["secret"]}
    ).json()
    assert login_access.open_with_key("jellyfin", SERVER, done["access_key"]) == BASIC


# ── what is made from a signed-in session ────────────────────────────────────


def test_an_app_key_carries_the_access(world):
    media = media_login.build_client("subsonic", SERVER, "u=alice", access=BASIC)
    again = media_login.client_for(media_login.capture(media))
    assert again.internal_url == media.internal_url
    assert media_login.at_login_address(media) is media


def test_server_lock_takes_the_access_from_an_app_key(world, monkeypatch):
    login = media_login.capture(
        media_login.build_client("subsonic", SERVER, "u=alice", access=BASIC)
    )
    monkeypatch.setenv("SERVER_LOCK", "true")
    assert media_login.client_for(login).internal_url == SERVER


def test_an_internal_address_is_asked_without_the_access(world):
    inside = media_login.build_client(
        "subsonic", SERVER, "u=alice", internal_url="http://nd.lan:4533", access=BASIC
    )
    assert inside.internal_url == "http://nd.lan:4533"
    assert media_gate.is_gate_address(media_login.at_login_address(inside).internal_url)


def test_shared_caches_know_the_server_not_the_gate(world):
    from routes import coverart

    behind = media_login.build_client("subsonic", SERVER, "u=alice", access=BASIC)
    direct = media_login.build_client("subsonic", SERVER, "u=alice")
    assert coverart._scope(behind) == coverart._scope(direct)
    # Otherwise any address on this machine would count as the media server.
    assert coverart._media_hosts(behind) == {"music.example"}


def test_a_picture_of_the_servers_own_goes_through_the_gate(world):
    media = media_login.build_client("subsonic", SERVER, "u=alice", access=BASIC)
    assert media_gate.is_gate_address(media_gate.through_gate(f"{SERVER}/img/1", media))
    for other in ("https://cdn.example/1", "http://music.example/img/1"):
        assert media_gate.through_gate(other, media) == other


async def test_the_servers_artist_pictures_are_fetched_through_the_gate(world, monkeypatch):
    from routes import coverart

    asked = []

    def picture(request):
        asked.append(str(request.url))
        return httpx.Response(200, headers={"content-type": "image/jpeg"}, content=b"jpg")

    fetcher = httpx.AsyncClient(transport=httpx.MockTransport(picture))
    monkeypatch.setattr(coverart, "_image_client", fetcher)
    media = media_login.build_client("subsonic", SERVER, "u=alice", access=BASIC)
    assert await coverart._fetch_image_url(f"{SERVER}/img/1", media)
    assert media_gate.is_gate_address(asked[0])


async def test_a_picture_redirected_within_the_server_is_followed(world, monkeypatch):
    from routes import coverart

    media = media_login.build_client("subsonic", SERVER, "u=alice", access=BASIC)
    gate = media_gate.gate_for(SERVER, BASIC)
    asked = []

    def picture(request):
        asked.append(str(request.url))
        if len(asked) == 1:
            return httpx.Response(302, headers={"location": f"{gate.address}/img/2?a=b"})
        return httpx.Response(200, headers={"content-type": "image/jpeg"}, content=b"jpg")

    fetcher = httpx.AsyncClient(transport=httpx.MockTransport(picture))
    monkeypatch.setattr(coverart, "_image_client", fetcher)
    assert await coverart._fetch_image_url(f"{SERVER}/img/1", media)
    assert asked[1] == f"{gate.address}/img/2?a=b"
    # Nobody gets in by naming a gate.
    asked.clear()
    assert await coverart._fetch_image_url(f"{gate.address}/img/1", media) is None
    assert asked == []
