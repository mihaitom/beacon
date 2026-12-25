"""Tests for core/acoustid.py: looking songs up by their fingerprint, and the
administrator's key there. AcoustID is stood in for by a transport; its
answers are those its documentation shows."""

import asyncio
import json
import os
import stat
from datetime import UTC, datetime, timedelta
from itertools import pairwise
from urllib.parse import parse_qs

import httpx
import pytest

from core import acoustid
from core.store import installation_secrets

LIBRARY = "http://127.0.0.1:7072"
LINK = "https://acoustid.org/link?code=WT14-9E3S"


def error(code, status=400):
    body = {"status": "error", "error": {"code": code, "message": "no"}}
    return httpx.Response(status, json=body)


def link_state(state):
    expires = (datetime.now(UTC) + timedelta(minutes=10)).isoformat()
    return httpx.Response(200, json={"status": "ok", "key": {"state": state, "expires": expires}})


def a_link(url=LINK, key="UzBdV3X80J", minutes=10):
    expires = (datetime.now(UTC) + timedelta(minutes=minutes)).isoformat()
    link = {"code": "WT14-9E3S", "url": url, "expires": expires}
    return httpx.Response(200, json={"status": "ok", "user": {"apikey": key, "link": link}})


def results(*found):
    return httpx.Response(200, json={"status": "ok", "results": list(found)})


@pytest.fixture
def service(monkeypatch):
    """Answers by the path's last part, a list of them in turn; notes the
    requests and the pauses."""
    asked: list[httpx.Request] = []
    answers: dict = {}
    pauses: list[float] = []

    def handle(request):
        asked.append(request)
        answer = answers[request.url.path.rsplit("/", 1)[-1]]
        if isinstance(answer, list):
            answer = answer.pop(0) if len(answer) > 1 else answer[0]
        if isinstance(answer, Exception):
            raise answer
        return httpx.Response(answer.status_code, content=answer.content)

    async def sleep(seconds):
        pauses.append(seconds)

    client = httpx.AsyncClient(transport=httpx.MockTransport(handle))
    monkeypatch.setattr(acoustid, "_client", client)
    monkeypatch.setattr(acoustid.asyncio, "sleep", sleep)
    monkeypatch.setattr(acoustid, "_last_call", 0.0)
    monkeypatch.setenv("ACOUSTID_CLIENT_KEY", "app-key")
    asked_and = asked, answers, pauses
    return asked_and


@pytest.fixture
async def linked(service):
    service[1]["link_status"] = link_state("approved")
    await acoustid.enter_key(LIBRARY, "user-key")
    service[0].clear()
    return service


def kept_key():
    return acoustid._load(LIBRARY).get("key")


# ── the key ─────────────────────────────────────────────────────────────────


async def test_without_beacons_own_key_there_is_nothing_to_offer(service, monkeypatch):
    monkeypatch.delenv("ACOUSTID_CLIENT_KEY")
    monkeypatch.setattr(acoustid, "CLIENT_KEY", "")
    nothing = {"state": "unavailable", "url": "", "code": ""}
    assert await acoustid.state(LIBRARY) == nothing
    assert await acoustid.request_link(LIBRARY) == nothing
    assert await acoustid.enter_key(LIBRARY, "user-key") == nothing
    with pytest.raises(acoustid.KeyNeeded):
        await acoustid.listen(LIBRARY, [])
    assert service[0] == []


async def test_a_link_is_asked_for_shown_and_approved(service):
    asked, answers, _ = service
    answers["request_link"] = a_link()
    answers["link_status"] = link_state("pending")
    waiting = {"state": "linking", "url": LINK, "code": "WT14-9E3S"}

    assert await acoustid.request_link(LIBRARY) == waiting
    [request] = asked
    assert request.headers["Acoustid-App-Key"] == "app-key"
    assert dict(request.url.params) == {"device": "Beacon"}

    assert await acoustid.state(LIBRARY) == waiting
    assert asked[-1].headers["Acoustid-User-Key"] == "UzBdV3X80J"
    # Asked for again, the one that waits is shown again.
    assert await acoustid.request_link(LIBRARY) == waiting
    assert sum(r.url.path.endswith("request_link") for r in asked) == 1

    answers["link_status"] = link_state("approved")
    assert await acoustid.state(LIBRARY) == {"state": "linked", "url": "", "code": ""}
    before = len(asked)
    assert (await acoustid.state(LIBRARY))["state"] == "linked"
    assert len(asked) == before
    assert kept_key() == "UzBdV3X80J"


@pytest.mark.parametrize("end", ["declined", "expired", "revoked", "unknown"])
async def test_a_link_that_came_to_nothing_is_forgotten(service, end):
    _, answers, _ = service
    answers["request_link"] = a_link()
    answers["link_status"] = link_state(end)
    await acoustid.request_link(LIBRARY)
    assert (await acoustid.state(LIBRARY))["state"] == "unlinked"
    assert kept_key() is None


async def test_a_waiting_link_outlives_a_failed_question_until_it_is_over(service):
    _, answers, _ = service
    answers["link_status"] = httpx.ConnectError("down")
    answers["request_link"] = a_link()
    await acoustid.request_link(LIBRARY)
    assert (await acoustid.state(LIBRARY))["state"] == "linking"

    await acoustid.forget_key(LIBRARY)
    answers["request_link"] = a_link(minutes=-1)
    await acoustid.request_link(LIBRARY)
    assert (await acoustid.state(LIBRARY))["state"] == "unlinked"


@pytest.mark.parametrize(
    "answer",
    [
        a_link(url="https://acoustid.org.evil.example/link"),
        a_link(url="javascript:alert(1)"),
        a_link(key="not a key"),
        httpx.Response(200, json={"status": "ok"}),
        httpx.Response(200, text="<html>"),
        error(4),
    ],
)
async def test_an_answer_that_is_no_link_is_not_passed_on(service, answer):
    service[1]["request_link"] = answer
    with pytest.raises(acoustid.Unavailable):
        await acoustid.request_link(LIBRARY)
    assert kept_key() is None


async def test_a_pasted_key_is_kept_only_when_acoustid_knows_it(service):
    asked, answers, _ = service
    answers["link_status"] = link_state("unknown")
    for key in ("user-key", "no key\r\nX: y", "k" * 65):
        with pytest.raises(acoustid.KeyRejected):
            await acoustid.enter_key(LIBRARY, key)
    # What cannot be one is not sent.
    assert len(asked) == 1
    assert kept_key() is None

    answers["link_status"] = link_state("approved")
    assert (await acoustid.enter_key(LIBRARY, " user-key "))["state"] == "linked"
    assert kept_key() == "user-key"


async def test_the_key_is_kept_privately_and_per_library(linked):
    path = installation_secrets().path
    assert "user-key" in json.dumps(installation_secrets().read())
    if os.name == "posix":
        assert stat.S_IMODE(os.stat(path).st_mode) == 0o600
    assert (await acoustid.state("https://other.example"))["state"] == "unlinked"
    assert (await acoustid.forget_key(LIBRARY))["state"] == "unlinked"
    assert "acoustid" not in installation_secrets().read()


async def test_a_key_entered_meanwhile_is_not_overwritten(service):
    acoustid._save(LIBRARY, {"key": "new", "state": "linked"})
    acoustid._save(LIBRARY, None, instead_of="old")
    assert kept_key() == "new"


async def test_no_key_shows_up_in_the_log_or_a_url(linked, caplog):
    asked, answers, _ = linked
    caplog.set_level("DEBUG")
    answers["lookup"] = error(6)
    answers["link_status"] = link_state("revoked")
    with pytest.raises(acoustid.KeyNeeded):
        await acoustid.listen(LIBRARY, [song("a")])
    assert "user-key" not in caplog.text and "app-key" not in caplog.text
    assert not any("key" in str(request.url) for request in asked)


# ── looking up ──────────────────────────────────────────────────────────────


def song(id, fingerprint="AQAB", duration=200.4):
    return {"id": id, "fingerprint": fingerprint, "duration": duration}


async def test_what_a_song_is_heard_as(linked):
    asked, answers, _ = linked
    answers["lookup"] = results(
        {"score": 0.7, "id": "t2", "recordings": [{"id": "r3"}]},
        {
            "score": 0.98,
            "id": "t1",
            "recordings": [
                {"id": "r1"},
                {"id": "r2"},
            ],
        },
        {"score": 0.3, "id": "t3", "recordings": [{"id": "r9"}]},
        {"score": 0.99, "id": "t4"},
    )
    heard = await acoustid.listen(LIBRARY, [song("a")])
    assert heard["a"].recordings == ["r1", "r2", "r3"]

    [request] = asked
    assert request.method == "POST"
    assert request.headers["Acoustid-User-Key"] == "user-key"
    assert parse_qs(request.content.decode()) == {
        "duration": ["200"],
        "fingerprint": ["AQAB"],
        "meta": ["recordings"],
    }


async def test_a_song_without_a_fingerprint_is_not_looked_up(linked):
    asked, answers, _ = linked
    answers["lookup"] = results()
    heard = await acoustid.listen(LIBRARY, [song("a", ""), song("b", duration=0), song("c")])
    assert {id: h.recordings for id, h in heard.items()} == {"a": [], "b": [], "c": []}
    assert len(asked) == 1


@pytest.mark.parametrize("code", [3, 7, 8])
async def test_a_song_acoustid_refuses_does_not_stop_the_others(linked, code):
    _, answers, _ = linked
    good = results({"score": 0.95, "id": "t1", "recordings": [{"id": "r1"}]})
    answers["lookup"] = [good, error(code), good]
    heard = await acoustid.listen(LIBRARY, [song("a"), song("b"), song("c")])
    assert {id: h.recordings for id, h in heard.items()} == {"a": ["r1"], "b": [], "c": ["r1"]}
    assert kept_key() == "user-key"


async def test_a_sound_is_called_by_the_plainest_title_of_the_likeliest(linked):
    def named(*titles):
        return [{"id": title or "none", "title": title} for title in titles]

    linked[1]["lookup"] = results(
        {"score": 0.7, "id": "t2", "recordings": named("Un")},
        {"score": 0.98, "id": "t1", "recordings": named("Песня (club mix)", "", "Песня")},
    )
    heard = await acoustid.listen(LIBRARY, [song("a")])
    titles = [s["title"] for s in heard["a"].songs]
    assert titles == ["Песня", "Песня (club mix)", "", "Un"]


def test_of_one_title_the_artist_with_most_recordings_comes_first():
    songs = [
        {"id": str(i), "title": "Sorry", "artists": [{"id": "", "name": name}]}
        for i, name in enumerate(["The Hangovers", "Madonna", "Madonna"])
    ]
    assert acoustid._plainest_first(songs)[0]["artists"][0]["name"] == "Madonna"


def test_what_most_recordings_are_called_comes_first():
    titles = ["Bliss", "Guarantee (remix)", "", "Guarantee", "guarantee"]
    songs = [{"id": str(n), "title": title} for n, title in enumerate(titles)]
    ordered = [s["title"] for s in acoustid._plainest_first(songs)]
    assert ordered == ["Guarantee", "guarantee", "Guarantee (remix)", "Bliss", ""]


async def test_three_requests_a_second_for_all_together(linked, monkeypatch):
    _, answers, _ = linked
    answers["lookup"] = results()
    now, started = [100.0], []

    async def sleep(seconds):
        now[0] += seconds

    monkeypatch.setattr(acoustid.time, "monotonic", lambda: now[0])
    monkeypatch.setattr(acoustid.asyncio, "sleep", sleep)
    real = acoustid._turn

    async def turn():
        await real()
        started.append(now[0])

    monkeypatch.setattr(acoustid, "_turn", turn)
    await asyncio.gather(
        acoustid.listen(LIBRARY, [song(str(i)) for i in range(5)]),
        acoustid.listen(LIBRARY, [song(str(i)) for i in range(5)]),
    )
    started.sort()
    assert len(started) == 10
    assert all(b - a >= 1 / 3 for a, b in pairwise(started))


async def test_a_busy_acoustid_is_asked_again_ever_later(linked):
    asked, answers, pauses = linked
    answers["lookup"] = [error(14, 429), error(14, 429), results({"score": 1, "recordings": []})]
    await acoustid.listen(LIBRARY, [song("a")])
    waits = [pause for pause in pauses if pause >= 1]
    assert len(waits) == 2 and waits[1] > waits[0]

    asked.clear()
    answers["lookup"] = error(14, 429)
    with pytest.raises(acoustid.Unavailable):
        await acoustid.listen(LIBRARY, [song("a")])
    assert len(asked) == 3


async def test_a_lookup_that_asks_for_a_key(linked):
    linked[1]["lookup"] = error(21)
    with pytest.raises(acoustid.KeyNeeded):
        await acoustid.listen(LIBRARY, [song("a")])
    assert kept_key() == "user-key"


async def test_a_refused_key_goes_only_when_acoustid_says_it_is_gone(linked):
    _, answers, _ = linked
    answers["lookup"] = error(6)
    with pytest.raises(acoustid.Unavailable):
        await acoustid.listen(LIBRARY, [song("a")])
    assert kept_key() == "user-key"

    answers["link_status"] = link_state("revoked")
    with pytest.raises(acoustid.KeyNeeded):
        await acoustid.listen(LIBRARY, [song("a")])
    assert kept_key() is None


async def test_without_a_key_nothing_is_looked_up(service):
    with pytest.raises(acoustid.KeyNeeded):
        await acoustid.listen(LIBRARY, [song("a")])
    assert service[0] == []


@pytest.mark.parametrize(
    "answer",
    [httpx.ConnectError("down"), httpx.Response(502, text="<html>"), httpx.Response(200, json=[])],
)
async def test_no_answer_is_not_nothing_heard(linked, answer):
    linked[1]["lookup"] = answer
    with pytest.raises(acoustid.Unavailable):
        await acoustid.listen(LIBRARY, [song("a")])


async def test_a_busy_server_in_front_of_it_is_asked_again(linked):
    page = httpx.Response(503, text="<html>try later</html>")
    linked[1]["lookup"] = [page, results({"score": 1, "recordings": [{"id": "r"}]})]
    assert (await acoustid.listen(LIBRARY, [song("a")]))["a"].recordings == ["r"]
    linked[1]["lookup"] = httpx.Response(200, text="<html>hello</html>")
    with pytest.raises(acoustid.Unavailable):
        await acoustid.listen(LIBRARY, [song("a")])


async def test_a_result_without_a_score_is_left_out(linked):
    linked[1]["lookup"] = results({"score": "high", "recordings": [{"id": "r"}]})
    assert (await acoustid.listen(LIBRARY, [song("a")]))["a"].recordings == []


async def test_a_known_id_is_looked_up_without_a_fingerprint(linked):
    asked, answers, _ = linked
    recording = {"id": "r1", "title": "Harbour", "artists": [{"id": "a1", "name": "The Piers"}]}
    answers["lookup"] = results({"id": "t1", "score": 1.0, "recordings": [recording]})
    heard = await acoustid.listen(LIBRARY, [{"id": "s1", "acoustid": "t1"}])
    [request] = asked
    form = parse_qs(request.content.decode())
    assert form["trackid"] == ["t1"] and "fingerprint" not in form
    assert (heard["s1"].id, heard["s1"].sure, heard["s1"].songs) == ("t1", True, [recording])


async def test_a_sound_that_is_only_much_alike_is_not_sure(linked):
    linked[1]["lookup"] = results({"id": "t1", "score": 0.85, "recordings": [{"id": "r1"}]})
    song = {"id": "s1", "fingerprint": "AQ", "duration": 200}
    heard = (await acoustid.listen(LIBRARY, [song]))["s1"]
    assert (heard.sure, heard.recordings) == (False, ["r1"])
