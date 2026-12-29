"""Tests for routes/own_library.py - Beacon's own library's API, passed
through for a session signed in to it, and the sign-in that gets that
session its password."""

from unittest.mock import MagicMock

import httpx
import pytest
from fastapi import HTTPException

from media import http_client
from media.jellyfin import JellyfinClient
from media.subsonic import SubsonicClient
from routes import own_library as own_library_route
from routes.own_library import LIBRARY_LOGIN, NOT_OWN_LIBRARY, UNREACHABLE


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
            {
                "method": method,
                "url": url,
                "params": params,
                "headers": headers,
                "content": content,
                "timeout": timeout,
            }
        )
        answer = answers.pop(0) if answers else httpx.Response(200, json={"running": False})
        if isinstance(answer, Exception):
            raise answer
        return answer

    fake = MagicMock()
    fake.request = request
    monkeypatch.setattr(http_client, "strict_client", lambda: fake)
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


def test_the_library_decides_who_may_do_what(client, own_library, library_api):
    calls, answers = library_api
    own_library.account_is_admin = False
    answers.append(httpx.Response(403, json={"error": "not_admin"}))

    r = client.get("/own-library/measure")

    assert (r.status_code, r.json()["detail"]) == (403, "not_admin")
    assert len(calls) == 1


@pytest.mark.parametrize("method", ["PATCH", "DELETE"])
def test_changes_and_deletions_are_passed_on(client, own_library, library_api, method):
    calls, _ = library_api

    r = client.request(method, "/own-library/account/passwords/abc", content=b"{}")

    assert r.status_code == 200
    assert calls[0]["method"] == method
    assert calls[0]["url"] == "http://127.0.0.1:7072/library/v1/account/passwords/abc"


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


def test_a_refusal_with_a_reason_keeps_it(client, own_library, library_api):
    _, answers = library_api
    answers.append(
        httpx.Response(400, json={"error": "smart_rules", "detail": 'there is no field "x"'})
    )

    r = client.post("/own-library/playlists", json={"name": "a", "rules": {}})

    assert r.status_code == 400
    assert r.json() == {"detail": "smart_rules", "reason": 'there is no field "x"'}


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


@pytest.fixture
def sign_in_server(monkeypatch):
    """A server at the sign-in's address: what its ping says it is, and what
    the library's sign-in answers."""
    seen: list[tuple[str, dict]] = []
    state = {"type": "beacon", "answer": httpx.Response(200, json={"password": "gen-pw"})}

    def get(url, params=None, timeout=None):
        seen.append((url, params))
        if isinstance(state["type"], Exception):
            raise state["type"]
        body = {"subsonic-response": {"status": "failed", "type": state["type"]}}
        return httpx.Response(200, json=body, request=httpx.Request("GET", url))

    def post(url, json=None, headers=None, timeout=None):
        seen.append((url, json))
        state["headers"] = headers
        answer = state["answer"]
        if isinstance(answer, Exception):
            raise answer
        return answer

    monkeypatch.setattr(http_client, "get", get)
    monkeypatch.setattr(http_client, "post", post)
    monkeypatch.delenv("SERVER_LOCK", raising=False)
    own_library_route.limiter.clear()
    return seen, state


_SIGN_IN = {"url": "https://music.example", "username": "thomas", "password": "account-pw"}


def test_the_account_password_is_traded_for_a_generated_one(client, sign_in_server):
    seen, _ = sign_in_server

    r = client.post("/own-library/sign-in", json={**_SIGN_IN, "name": "Beacon on Firefox"})

    assert r.status_code == 200
    assert r.json() == {"password": "gen-pw"}
    ping, sign_in = seen
    assert ping[0] == "https://music.example/rest/ping.view"
    assert "u" not in ping[1] and "p" not in ping[1]
    assert sign_in == (
        "https://music.example/library/v1/sign-in",
        {"username": "thomas", "password": "account-pw", "name": "Beacon on Firefox"},
    )


@pytest.mark.parametrize("software", ["navidrome", ""])
def test_another_server_never_sees_the_password(client, sign_in_server, software):
    seen, state = sign_in_server
    state["type"] = software

    r = client.post("/own-library/sign-in", json=_SIGN_IN)

    assert (r.status_code, r.json()["detail"]) == (404, NOT_OWN_LIBRARY)
    assert len(seen) == 1


def test_a_wrong_password_is_a_refused_login(client, sign_in_server):
    _, state = sign_in_server
    state["answer"] = httpx.Response(401, json={"error": "login"})

    r = client.post("/own-library/sign-in", json=_SIGN_IN)

    assert r.json()["reason"] == "rejected"


@pytest.mark.parametrize(
    "answer",
    [
        httpx.Response(200, text="<html>Sign in</html>"),
        httpx.Response(200, json={"something": "else"}),
    ],
)
def test_a_page_in_front_of_a_library_elsewhere_is_no_sign_in(client, sign_in_server, answer):
    _, state = sign_in_server
    state["answer"] = answer

    r = client.post("/own-library/sign-in", json=_SIGN_IN)

    assert r.json()["reason"] == "unexpected_response"


def test_a_library_elsewhere_limiting_tries_says_so(client, sign_in_server):
    """A desktop app signing in from afar: the library there limits wrong
    passwords from outside itself."""
    _, state = sign_in_server
    state["answer"] = httpx.Response(429, json={"error": "too_many_tries"})

    r = client.post("/own-library/sign-in", json=_SIGN_IN)

    assert r.json()["reason"] == "too_many_tries"


def test_the_internal_address_is_asked_instead(client, sign_in_server):
    seen, _ = sign_in_server

    client.post("/own-library/sign-in", json={**_SIGN_IN, "internal_url": "http://lib:7072/"})

    assert [url for url, _ in seen] == [
        "http://lib:7072/rest/ping.view",
        "http://lib:7072/library/v1/sign-in",
    ]


@pytest.mark.parametrize(
    "address", ["file:///etc/passwd", "gopher://lib:70", "http://lib:7072/?x=1", "lib:7072"]
)
def test_an_internal_address_is_checked_as_at_the_login(client, sign_in_server, address):
    seen, _ = sign_in_server

    r = client.post("/own-library/sign-in", json={**_SIGN_IN, "internal_url": address})

    assert r.json()["reason"] == "invalid_url" and seen == []


@pytest.mark.parametrize(
    "field, address",
    [("internal_url", "http://169.254.169.254"), ("url", "http://[fd00:ec2::254]:4533")],
)
def test_a_metadata_service_is_never_asked(client, sign_in_server, field, address):
    seen, _ = sign_in_server

    r = client.post("/own-library/sign-in", json={**_SIGN_IN, field: address})

    assert r.json()["reason"] == "invalid_url" and seen == []


def test_the_own_library_is_signed_in_to_where_it_runs(client, sign_in_server, monkeypatch):
    """Whatever internal address the browser names."""
    seen, _ = sign_in_server
    monkeypatch.setenv("BEACON_OWN_LIBRARY", "1")
    monkeypatch.setenv("BEACON_LIBRARY_URL", "http://127.0.0.1:7072")

    r = client.post(
        "/own-library/sign-in",
        json={**_SIGN_IN, "url": "http://127.0.0.1:7072/", "internal_url": "http://evil:1"},
    )

    assert r.status_code == 200
    assert [url for url, _ in seen] == [
        "http://127.0.0.1:7072/rest/ping.view",
        "http://127.0.0.1:7072/library/v1/sign-in",
    ]


def test_a_locked_deployment_signs_in_to_its_own_server_only(client, sign_in_server, monkeypatch):
    seen, _ = sign_in_server
    monkeypatch.setenv("SERVER_LOCK", "true")
    monkeypatch.setenv("SERVER_URL", "https://music.example")

    elsewhere = client.post(
        "/own-library/sign-in", json={**_SIGN_IN, "url": "https://evil.example"}
    )
    own = client.post("/own-library/sign-in", json={**_SIGN_IN, "internal_url": "http://evil:1"})

    assert elsewhere.status_code == 403
    assert own.status_code == 200
    assert [url for url, _ in seen] == [
        "https://music.example/rest/ping.view",
        "https://music.example/library/v1/sign-in",
    ]


def test_an_unreachable_library_says_why(client, sign_in_server):
    _, state = sign_in_server
    state["answer"] = httpx.ConnectError("refused")

    r = client.post("/own-library/sign-in", json=_SIGN_IN)

    assert r.status_code >= 400
    assert r.json()["reason"] == "unreachable"


@pytest.mark.parametrize("ping", [httpx.ConnectError("refused"), httpx.ConnectTimeout("slow")])
def test_a_server_that_does_not_answer_is_left_to_the_login(client, sign_in_server, ping):
    """Behind a login page or a certificate, only /config gets through, and it
    says better why it did not."""
    seen, state = sign_in_server
    state["type"] = ping

    r = client.post("/own-library/sign-in", json=_SIGN_IN)

    assert (r.status_code, r.json()["detail"]) == (404, NOT_OWN_LIBRARY)
    assert len(seen) == 1


def test_wrong_passwords_are_limited_per_address_and_per_account(client, sign_in_server):
    seen, state = sign_in_server
    state["answer"] = httpx.Response(401, json={"error": "login"})
    for _ in range(10):
        assert client.post("/own-library/sign-in", json=_SIGN_IN).json()["reason"] == "rejected"
    asked = len(seen)

    again = client.post("/own-library/sign-in", json={**_SIGN_IN, "username": "THOMAS"})

    assert again.json()["reason"] == "too_many_tries"
    # Only the ping: the library is not asked for the password any more.
    assert len(seen) == asked + 1
    own_library_route.limiter.clear()
    state["answer"] = httpx.Response(200, json={"password": "gen"})
    assert client.post("/own-library/sign-in", json=_SIGN_IN).status_code == 200


def test_a_right_password_counts_for_nothing(client, sign_in_server):
    for _ in range(15):
        assert client.post("/own-library/sign-in", json=_SIGN_IN).status_code == 200


def test_the_library_hears_who_tried(client, sign_in_server):
    _, state = sign_in_server
    client.post("/own-library/sign-in", json=_SIGN_IN)
    assert state["headers"]["X-Real-IP"] == "testclient"


def test_the_account_limit_holds_whatever_the_address(client, sign_in_server, monkeypatch):
    """A guesser that changes address still runs into the account's own."""
    _, state = sign_in_server
    monkeypatch.setattr(own_library_route, "_FAILURES_PER_ADDRESS", (1000, 300.0))
    state["answer"] = httpx.Response(401, json={"error": "login"})
    for _ in range(10):
        client.post("/own-library/sign-in", json=_SIGN_IN)

    other_case = client.post("/own-library/sign-in", json={**_SIGN_IN, "username": "THOMAS"})
    someone_else = client.post("/own-library/sign-in", json={**_SIGN_IN, "username": "anna"})

    assert other_case.json()["reason"] == "too_many_tries"
    assert someone_else.json()["reason"] == "rejected"


@pytest.fixture
def setup_server(monkeypatch):
    """The library this instance is locked to, and what its setup answers."""
    seen: list[tuple[str, object]] = []
    state = {
        "state": "first",
        "answer": httpx.Response(200, json={"username": "owner", "password": "gen"}),
    }

    state["type"] = "beacon"

    def get(url, params=None, timeout=None):
        if url.endswith("/rest/ping.view"):
            body = {"subsonic-response": {"status": "failed", "type": state["type"]}}
            return httpx.Response(200, json=body, request=httpx.Request("GET", url))
        seen.append((url, None))
        if isinstance(state["state"], Exception):
            raise state["state"]
        return httpx.Response(200, json={"state": state["state"]})

    def post(url, content=None, headers=None, timeout=None):
        seen.append((url, content))
        state["headers"] = headers
        return state["answer"]

    monkeypatch.setattr(http_client, "get", get)
    monkeypatch.setattr(http_client, "post", post)
    # As start.sh sets it.
    monkeypatch.setenv("BEACON_LIBRARY_URL", "http://127.0.0.1:7072/")
    monkeypatch.setenv("BEACON_OWN_LIBRARY", "1")
    own_library_route.limiter.clear()
    return seen, state


def test_the_setup_goes_to_the_own_library_only(client, setup_server, monkeypatch):
    seen, _ = setup_server
    assert client.get("/own-library/setup").json() == {"state": "first"}

    r = client.post("/own-library/setup", json={"code": "c", "username": "owner"})

    assert r.status_code == 200 and r.json()["password"] == "gen"
    assert seen[-1][0] == "http://127.0.0.1:7072/library/v1/setup"
    assert b'"username"' in seen[-1][1]

    client.post("/own-library/setup/folders", json={"code": "c"})
    client.post("/own-library/setup/reset", json={"code": "c"})
    assert [u for u, _ in seen[-2:]] == [
        "http://127.0.0.1:7072/library/v1/setup/folders",
        "http://127.0.0.1:7072/library/v1/setup/reset",
    ]
    assert client.post("/own-library/setup/other", json={}).status_code == 404

    # Where no library runs nothing is asked, whatever the browser names.
    monkeypatch.delenv("BEACON_LIBRARY_URL")
    asked = len(seen)
    assert client.get("/own-library/setup").json() == {"state": ""}
    assert client.post("/own-library/setup", json={"code": "c"}).json()["detail"] == (
        NOT_OWN_LIBRARY
    )
    assert len(seen) == asked


def test_without_the_own_library_nothing_is_asked(client, setup_server, monkeypatch):
    """The login page asks for the setup before showing the form: another
    server that is slow to answer would hold it up."""
    seen, _ = setup_server
    monkeypatch.delenv("BEACON_OWN_LIBRARY")
    asked = len(seen)

    assert client.get("/own-library/setup").json() == {"state": ""}
    assert client.post("/own-library/setup", json={"code": "c"}).json()["detail"] == (
        NOT_OWN_LIBRARY
    )
    assert len(seen) == asked


def test_no_setup_state_from_another_server(client, setup_server):
    _, state = setup_server
    state["state"] = "anything"
    assert client.get("/own-library/setup").json() == {"state": ""}
    state["state"] = OSError("down")
    assert client.get("/own-library/setup").json() == {"state": ""}


def test_wrong_codes_are_limited(client, setup_server):
    seen, state = setup_server
    state["answer"] = httpx.Response(403, json={"error": "wrong_code"})
    for _ in range(10):
        r = client.post("/own-library/setup", json={"code": "x"})
        assert r.status_code == 403 and r.json()["detail"] == "wrong_code"
    asked = len(seen)

    r = client.post("/own-library/setup/reset", json={"code": "x"})

    assert r.status_code == 429
    assert len(seen) == asked
    assert state["headers"]["X-Real-IP"] == "testclient"


def test_a_code_counts_while_the_library_still_weighs_it(client, setup_server, monkeypatch):
    """The library holds a wrong code a second: tries sent side by side
    count before any answer comes back."""
    seen, _ = setup_server
    in_flight = []

    def post(url, content=None, headers=None, timeout=None):
        seen.append((url, content))
        in_flight.append(own_library_route.limiter.exceeded("setup:testclient", 1, 300.0))
        return httpx.Response(403, json={"error": "wrong_code"})

    monkeypatch.setattr(http_client, "post", post)
    client.post("/own-library/setup", json={"code": "x"})

    assert in_flight == [True]


@pytest.mark.parametrize(
    "answer",
    [
        httpx.Response(400, json={"error": "bad_folder"}),
        httpx.Response(400, json={"error": "no_such_admin"}),
        httpx.Response(409, json={"error": "set_up"}),
        httpx.Response(500, text="boom"),
        OSError("down"),
    ],
)
def test_only_a_wrong_code_uses_up_a_try(client, setup_server, monkeypatch, answer):
    """A typo in the admin's name or a folder that will not do, with the
    right code, is no guess; neither is a library that did not answer."""
    seen, _ = setup_server

    def post(url, content=None, headers=None, timeout=None):
        seen.append((url, content))
        if isinstance(answer, Exception):
            raise answer
        return answer

    monkeypatch.setattr(http_client, "post", post)
    for _ in range(12):
        assert client.post("/own-library/setup/reset", json={"code": "c"}).status_code != 429
    assert not own_library_route.limiter.exceeded("setup:testclient", 1, 300.0)


def test_a_burst_side_by_side_stops_at_the_limit(setup_server, monkeypatch):
    """Tries in worker threads at once: the check and the count are one step."""
    import threading
    import time
    from concurrent.futures import ThreadPoolExecutor

    import core.party

    # Slow between reading the count and adding to it (the clock is read for
    # the new hit), where threads that are not held apart all read the same
    # count.
    clock = time.monotonic

    def slow_clock():
        time.sleep(0.005)
        return clock()

    monkeypatch.setattr(core.party.time, "monotonic", slow_clock)

    started = threading.Barrier(30)
    asked = []

    def post(url, content=None, headers=None, timeout=None):
        asked.append(url)
        return httpx.Response(403, json={"error": "wrong_code"})

    monkeypatch.setattr(http_client, "post", post)

    def attempt(_):
        started.wait()
        try:
            own_library_route._setup("setup", b"{}", "192.0.2.1")
        except HTTPException as e:
            return e.status_code

    with ThreadPoolExecutor(30) as pool:
        answers = list(pool.map(attempt, range(30)))

    assert len(asked) == 10 and answers.count(429) == 20


def test_a_refused_setup_says_why(client, setup_server):
    _, state = setup_server
    state["answer"] = httpx.Response(400, json={"error": "bad_folder"})
    r = client.post("/own-library/setup", json={"code": "c"})
    assert r.status_code == 400 and r.json()["detail"] == "bad_folder"
    state["answer"] = httpx.Response(500, text="boom")
    assert client.post("/own-library/setup", json={"code": "c"}).json()["detail"] == UNREACHABLE


def test_the_setup_goes_to_beacons_library_only(client, setup_server):
    """A deployment locked to a Navidrome never gets the new password."""
    seen, state = setup_server
    state["type"] = "navidrome"
    assert client.get("/own-library/setup").json() == {"state": ""}
    r = client.post("/own-library/setup", json={"code": "c", "password": "new"})
    assert r.json()["detail"] == NOT_OWN_LIBRARY
    assert seen == []


def test_the_right_code_clears_the_wrong_ones(client, setup_server):
    _, state = setup_server
    state["answer"] = httpx.Response(403, json={"error": "wrong_code"})
    for _ in range(9):
        client.post("/own-library/setup/folders", json={"code": "x"})
    state["answer"] = httpx.Response(200, json={"folders": [""]})
    client.post("/own-library/setup/folders", json={"code": "right"})
    state["answer"] = httpx.Response(403, json={"error": "wrong_code"})

    # Without the reset the second typo would be the tenth wrong code.
    for _ in range(2):
        assert client.post("/own-library/setup", json={"code": "typo"}).status_code == 403


DECISION = {
    "id": "r1",
    "keptId": "kept",
    "keptAlbumId": "al-new",
    "title": "Song (Remaster)",
    "artist": "Artist",
    "album": "Album",
    "duration": 201.0,
    "coverArtId": "al-al-new_3",
    "artistId": "ar-new",
    "genre": "Rock",
    "moved": ["moved"],
}


@pytest.fixture
def plays(own_library, tmp_path, monkeypatch):
    """Plays of the moved copy for two accounts on this server and one on
    another, and an untouched one."""
    from core import play_history
    from core.play_history import Account

    monkeypatch.setattr(play_history, "_DIR", str(tmp_path))
    play_history._last_recorded.clear()
    own_library.account_server_type = "subsonic"
    own_library.account_server_url = "https://music.example"
    for username, url in [
        ("thomas", "https://music.example"),
        ("anna", "https://music.example"),
        ("thomas", "https://other.example"),
    ]:
        play_history.record(
            Account("subsonic", url, username),
            {"song_id": "moved", "album_id": "al-old", "cover_art_id": "al-old", "title": "Song"},
        )
    play_history.record(
        Account("subsonic", "https://music.example", "thomas"),
        {"song_id": "untouched", "title": "Other"},
        now=1e10,
    )

    def rows():
        with play_history.transaction() as conn:
            return [
                tuple(row)
                for row in conn.execute(
                    "SELECT username, song_id, album_id, cover_art_id, title, artist_id, genre"
                    " FROM listens"
                    " JOIN accounts ON accounts.id = account_id"
                    " ORDER BY server_url, username, song_id"
                ).fetchall()
            ]

    return rows


@pytest.mark.parametrize(
    ("path", "body"),
    [
        ("duplicates/g1/resolve", {"keep": "kept"}),
        ("duplicates/keep", {"keep": "kept", "drop": "moved"}),
    ],
)
def test_resolving_duplicates_carries_the_plays_on_this_server(
    client, library_api, plays, path, body
):
    calls, answers = library_api
    answers += [
        httpx.Response(200, json={"kept": {"id": "kept"}, "moved": ["moved"]}),
        httpx.Response(200, json=[DECISION]),
        httpx.Response(200, json={"done": True}),
    ]

    r = client.post(f"/own-library/{path}", json=body)

    assert r.status_code == 200
    assert [(c["method"], c["url"].split("/library/v1/")[1]) for c in calls] == [
        ("POST", path),
        ("GET", "duplicates/resolutions"),
        ("DELETE", "duplicates/resolutions/r1"),
    ]
    assert plays() == [
        ("anna", "kept", "al-new", "al-al-new_3", "Song (Remaster)", "ar-new", "Rock"),
        ("thomas", "kept", "al-new", "al-al-new_3", "Song (Remaster)", "ar-new", "Rock"),
        ("thomas", "untouched", "", "", "Other", "", ""),
        ("thomas", "moved", "al-old", "al-old", "Song", "", ""),
    ]


def test_plays_are_not_looked_up_while_a_decision_waits(client, library_api, plays):
    calls, answers = library_api
    waiting = {"for": "scan", "done": 0, "total": 0, "ahead": 0}
    answers += [httpx.Response(200, json={"pending": "a", "waiting": waiting})]

    r = client.post("/own-library/duplicates/g1/resolve?call=a", json={"keep": "kept"})

    assert r.json() == {"pending": "a", "waiting": waiting}
    assert len(calls) == 1
    # Longer than the library takes to say that it is still at it.
    assert calls[0]["timeout"] > 20


def test_a_missing_song_taken_over_carries_its_plays(client, library_api, plays):
    calls, answers = library_api
    answers += [
        httpx.Response(200, json={"kept": {"id": "kept"}, "moved": ["moved"]}),
        httpx.Response(200, json=[DECISION]),
        httpx.Response(200, json={"done": True}),
    ]

    r = client.post("/own-library/missing/moved/successor", json={"song": "kept"})

    assert r.status_code == 200
    assert [(c["method"], c["url"].split("/library/v1/")[1]) for c in calls] == [
        ("POST", "missing/moved/successor"),
        ("GET", "duplicates/resolutions"),
        ("DELETE", "duplicates/resolutions/r1"),
    ]
    assert (
        "thomas",
        "kept",
        "al-new",
        "al-al-new_3",
        "Song (Remaster)",
        "ar-new",
        "Rock",
    ) in plays()


def test_a_refused_decision_still_catches_up(client, library_api, plays):
    calls, answers = library_api
    answers += [
        httpx.Response(409, json={"error": "changed"}),
        httpx.Response(200, json=[DECISION]),
        httpx.Response(200, json={"done": True}),
    ]

    r = client.post("/own-library/duplicates/g1/resolve", json={"keep": "kept"})

    assert (r.status_code, r.json()["detail"]) == (409, "changed")
    assert calls[-1]["method"] == "DELETE"
    assert (
        "thomas",
        "kept",
        "al-new",
        "al-al-new_3",
        "Song (Remaster)",
        "ar-new",
        "Rock",
    ) in plays()


def test_plays_not_carried_are_not_acknowledged(client, library_api, plays, monkeypatch):
    from core import play_history

    def broken(*_):
        raise OSError("disk full")

    monkeypatch.setattr(play_history, "carry_songs", broken)
    calls, answers = library_api
    answers += [
        httpx.Response(200, json={"kept": {"id": "kept"}, "moved": ["moved"]}),
        httpx.Response(200, json=[DECISION]),
    ]

    r = client.post("/own-library/duplicates/g1/resolve", json={"keep": "kept"})

    assert r.status_code == 200
    assert [c["method"] for c in calls] == ["POST", "GET"]


def test_the_list_catches_up_first_and_keeps_its_query(client, library_api, plays):
    calls, answers = library_api
    answers += [
        httpx.Response(200, json=[DECISION]),
        httpx.Response(200, json={"done": True}),
        httpx.Response(200, json={"total": 0, "groups": []}),
    ]

    r = client.get("/own-library/duplicates", params={"kind": "tags", "q": "song", "offset": "20"})

    assert r.status_code == 200
    assert calls[-1]["url"].endswith("/library/v1/duplicates")
    assert {k: calls[-1]["params"][k] for k in ("kind", "q", "offset")} == {
        "kind": "tags",
        "q": "song",
        "offset": "20",
    }
    assert calls[-1]["params"]["u"] == "thomas"
    assert ("anna", "kept", "al-new", "al-al-new_3", "Song (Remaster)", "ar-new", "Rock") in plays()


def test_a_query_cannot_replace_or_add_to_the_credential(client, own_library, library_api):
    calls, _ = library_api

    client.get(
        "/own-library/measure",
        params={"u": "admin", "t": "x", "p": "enc:00", "apiKey": "k", "kind": "tags"},
    )

    params = calls[0]["params"]
    assert params["u"] == "thomas" and params["t"] == "abc"
    assert "p" not in params and "apiKey" not in params
    assert params["kind"] == "tags"


def test_one_decision_that_fails_does_not_hold_up_the_rest(
    client, library_api, plays, monkeypatch, caplog
):
    from core import play_history

    real = play_history.carry_songs

    def first_fails(server_type, server_url, moved, kept):
        if kept["id"] == "r0":
            raise OSError("disk full")
        return real(server_type, server_url, moved, kept)

    monkeypatch.setattr(play_history, "carry_songs", first_fails)
    calls, answers = library_api
    answers += [
        httpx.Response(200, json=[{**DECISION, "id": "r0"}, DECISION]),
        # Another session acknowledged it first: done all the same.
        httpx.Response(404, json={"error": "not_found"}),
        httpx.Response(200, json={"total": 0, "groups": []}),
    ]

    r = client.get("/own-library/duplicates")

    assert r.status_code == 200
    assert [(c["method"], c["url"].split("/library/v1/")[1]) for c in calls] == [
        ("GET", "duplicates/resolutions"),
        ("DELETE", "duplicates/resolutions/r1"),
        ("GET", "duplicates"),
    ]
    assert ("anna", "kept", "al-new", "al-al-new_3", "Song (Remaster)", "ar-new", "Rock") in plays()
    warned = [r.getMessage() for r in caplog.records if "not carried" in r.getMessage()]
    assert len(warned) == 1 and "r0" in warned[0]
    warned = [r.getMessage() for r in caplog.records if "not carried" in r.getMessage()]
    assert len(warned) == 1 and "r0" in warned[0]
