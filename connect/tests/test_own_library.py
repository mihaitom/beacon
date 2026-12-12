"""Tests for routes/own_library.py - Beacon's own library's API, passed
through for the admin of a session signed in to it."""

from unittest.mock import MagicMock

import httpx
import pytest

from media import http_client
from media.jellyfin import JellyfinClient
from media.subsonic import SubsonicClient
from routes.own_library import LIBRARY_LOGIN, NOT_ADMIN, NOT_OWN_LIBRARY, UNREACHABLE


@pytest.fixture
def own_library(default_session):
    media = SubsonicClient(
        "https://music.example",
        credential="u=thomas&t=abc&s=xyz",
        internal_url="http://127.0.0.1:7072",
    )
    media.server_software = "beacon"
    default_session.media = media
    default_session.account_is_admin = True
    return default_session


@pytest.fixture
def library_api(monkeypatch):
    """Stands in for the library: records each request and answers with
    whatever the test queued (a plain 200 by default)."""
    calls: list[dict] = []
    answers: list[httpx.Response | Exception] = []

    def request(method, url, params=None, headers=None, content=None, timeout=None):
        calls.append(
            {"method": method, "url": url, "params": params, "headers": headers, "content": content}
        )
        answer = answers.pop(0) if answers else httpx.Response(200, json={"running": False})
        if isinstance(answer, Exception):
            raise answer
        return answer

    fake = MagicMock()
    fake.request = request
    monkeypatch.setattr(http_client, "client", lambda: fake)
    return calls, answers


def test_a_call_goes_to_the_library_as_the_sessions_account(client, own_library, library_api):
    calls, _ = library_api

    r = client.post("/own-library/measure", json={"loudness": True})

    assert r.status_code == 200
    assert r.json() == {"running": False}
    [call] = calls
    assert call["method"] == "POST"
    assert call["url"] == "http://127.0.0.1:7072/library/v1/measure"
    assert call["params"]["u"] == "thomas" and call["params"]["t"] == "abc"
    assert call["content"] == b'{"loudness":true}'


def test_the_root_is_the_librarys_info(client, own_library, library_api):
    calls, _ = library_api
    assert client.get("/own-library/").status_code == 200
    assert calls[0]["url"] == "http://127.0.0.1:7072/library/v1/"
    assert calls[0]["content"] is None


def test_only_an_admin_gets_through(client, own_library, library_api):
    calls, _ = library_api
    own_library.account_is_admin = False

    r = client.get("/own-library/measure")

    assert r.status_code == 403
    assert r.json()["detail"] == NOT_ADMIN
    assert calls == []


@pytest.mark.parametrize("software", ["navidrome", ""])
def test_another_server_has_no_own_library(client, own_library, library_api, software):
    calls, _ = library_api
    own_library.media.server_software = software

    r = client.get("/own-library/measure")

    assert r.status_code == 404
    assert r.json()["detail"] == NOT_OWN_LIBRARY
    assert calls == []


def test_a_jellyfin_session_has_no_own_library(client, own_library, library_api):
    calls, _ = library_api
    own_library.media = JellyfinClient("http://jf:8096", "token", "user")

    assert client.get("/own-library/measure").status_code == 404
    assert calls == []


@pytest.mark.parametrize("path", ["..%2Fsecrets", "measure%2F..%2F..", "a.b", "measure/"])
def test_a_path_cannot_lead_outside_the_api(client, own_library, library_api, path):
    calls, _ = library_api
    assert client.get(f"/own-library/{path}").status_code == 404
    assert calls == []


def test_the_librarys_refusal_of_the_credential_does_not_sign_the_listener_out(
    client, own_library, library_api
):
    _, answers = library_api
    answers.append(httpx.Response(401, json={"error": "login"}))

    r = client.get("/own-library/measure")

    assert r.status_code == 502
    assert r.json()["detail"] == LIBRARY_LOGIN


def test_the_librarys_own_refusals_keep_their_key(client, own_library, library_api):
    _, answers = library_api
    answers.append(httpx.Response(409, json={"error": "running"}))
    answers.append(httpx.Response(403, json={"error": "not_admin"}))
    answers.append(httpx.Response(400, text="not json"))

    first = client.post("/own-library/measure", json={"loudness": True})
    second = client.get("/own-library/measure")
    third = client.post("/own-library/measure", json={})

    assert (first.status_code, first.json()["detail"]) == (409, "running")
    assert (second.status_code, second.json()["detail"]) == (403, "not_admin")
    assert (third.status_code, third.json()["detail"]) == (400, "http_400")


@pytest.mark.parametrize(
    "answer", [httpx.ConnectError("refused"), httpx.Response(500, json={"error": "internal"})]
)
def test_a_library_that_cannot_answer_is_a_502(client, own_library, library_api, answer):
    _, answers = library_api
    answers.append(answer)

    r = client.get("/own-library/measure")

    assert r.status_code == 502
    assert r.json()["detail"] == UNREACHABLE


def test_a_huge_body_is_not_passed_on(client, own_library, library_api):
    calls, _ = library_api
    r = client.post("/own-library/measure", content=b"x" * (2 << 20))
    assert r.status_code == 413
    assert calls == []
