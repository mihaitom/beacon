"""Tests for core/move_in_beacon.py: what Beacon itself keeps of an account
(play history, lyrics timing, presets, settings, casting rules) copied to
Beacon's own library when the account moves there."""

import json
import os
from types import SimpleNamespace

import httpx
import pytest

from core import (
    account_settings,
    accounts,
    cast_permissions,
    lyrics_offsets,
    lyrics_sheets,
    milkdrop_presets,
    move_in_beacon,
    play_history,
    server_link,
)
from core.play_history import Account
from media import ResolvedAccount
from media.jellyfin import JellyfinClient
from media.plex import PlexClient
from media.subsonic import SubsonicClient
from routes import own_library as own_library_route
from routes.play_history import Milestones
from tests.test_move_in import finished, no_jobs_left, server, song  # noqa: F401
from tests.test_own_library import library_api, own_library  # noqa: F401

# As typed at the login there; the linked server has it without the slash.
OLD = Account("subsonic", "https://Old.example/", "Thomas")
NEW = Account("subsonic", "http://127.0.0.1:7072", "thomas")
HERE = {
    "s1": {
        "albumId": "al1",
        "title": "Song (Remaster)",
        "artist": "Artist",
        "album": "Album",
        "duration": 201.0,
        "coverArtId": "al-1",
        "artistId": "ar1",
        "genre": "Rock",
    }
}


@pytest.fixture(autouse=True)
def stores(tmp_path, monkeypatch):
    monkeypatch.setattr(play_history, "_DIR", str(tmp_path / "play-history"))
    monkeypatch.setattr(play_history, "_last_recorded", {})


@pytest.fixture
def session(own_library):  # noqa: F811
    own_library.authenticated = True
    own_library.account_server_type, own_library.account_server_url, name = NEW
    own_library.account_username = name
    own_library.settings_identity = tuple(NEW)
    return own_library


@pytest.fixture
def linked(session, monkeypatch):
    """The old Navidrome, which answers getUser for the login it is given."""
    client = SubsonicClient("https://old.example", credential="u=thomas&t=a&s=b")
    client.server_software = "navidrome"
    client.link = SimpleNamespace(is_admin=True)
    monkeypatch.setattr(client, "get_user", lambda name: {"username": name, "adminRole": True})
    session.media.linked = {"old1": client}
    return client


def play(account, ts, song_id="", title="Song", source="beacon", **extra):
    entry = {"ts": ts, "song_id": song_id, "title": title, "artist": "Artist", **extra}
    with play_history.transaction() as conn:
        row = play_history.account_row(conn, account)
        play_history._insert_listens(conn, row, [{**entry, "source": source}])


def plays(account) -> list[dict]:
    items = play_history.history_page(account, limit=1000)["items"]
    return sorted(items, key=lambda item: item["ts"])


async def move(session, linked, song_ids=None, here=HERE):
    held = await move_in_beacon.find(session, linked, "old1")
    return await move_in_beacon.take(session, held, song_ids or {"o1": "s1"}, here)


async def test_the_history_comes_along_as_the_librarys_songs(session, linked):
    play(OLD, 100, "o1", album_id="oldal", cover_art_id="oldcover", artist_id="oldar", genre="Pop")
    play(OLD, 200, "gone", title="Only there", album_id="oldal", cover_art_id="c", duration=90)
    play(Account(*OLD[:2], "other"), 300, "o1")
    play(Account("jellyfin", OLD.server_url, OLD.username), 400, "o1")

    held = await move_in_beacon.find(session, linked, "old1")
    assert held.plays == 2 and held.songs == {"o1", "gone"}
    report = await move(session, linked)

    assert report["plays"] == 2
    found, gone = plays(NEW)
    # As the library shows it, or the charts would hold the song twice.
    assert (found["ts"], found["song_id"], found["title"], found["album_id"]) == (
        100,
        "s1",
        "Song (Remaster)",
        "al1",
    )
    assert (found["artist_id"], found["genre"], found["duration"]) == ("ar1", "Rock", 201)
    # Not found: the play counts, its ids lead nowhere here.
    assert (gone["title"], gone["duration"]) == ("Only there", 90)
    assert gone["song_id"] == gone["album_id"] == gone["artist_id"] == ""
    # Copied, not moved.
    assert [p["song_id"] for p in plays(OLD)] == ["o1", "gone"]


async def test_moving_again_adds_only_what_is_new(session, linked):
    play(OLD, 100, "o1")
    play(OLD, 200, "o2", title="Found later")
    await move(session, linked)
    play(NEW, 900, "s9", title="Played here since")
    play(OLD, 300, "o1")

    assert (await move_in_beacon.find(session, linked, "old1")).plays == 1
    later = {"o1": "s1", "o2": "s2"}
    report = await move(session, linked, later)

    assert report["plays"] == 1
    assert [(p["ts"], p["song_id"]) for p in plays(NEW)] == [
        (100, "s1"),
        (200, "s2"),
        (300, "s1"),
        (900, "s9"),
    ]


async def test_an_import_the_library_has_of_its_own_is_not_offered_again(session, linked):
    """Both accounts fetched the same ListenBrainz history, each with its
    own ids: moving would join the twins, so there is nothing to offer."""
    play(OLD, 50, title="Imported", source="listenbrainz")
    play(OLD, 60, title="Only there", source="listenbrainz")
    play(OLD, 100, "o1")
    play(NEW, 50, title="IMPORTED", source="listenbrainz")

    held = await move_in_beacon.find(session, linked, "old1")
    assert held.plays == 2
    assert (await move(session, linked))["plays"] == 2
    assert (await move_in_beacon.find(session, linked, "old1")).plays == 0


async def test_plays_made_through_the_linked_server_become_the_librarys(session, linked):
    play(NEW, 100, "srv:old1:o1")
    play(NEW, 200, "srv:else:o1")
    held = await move_in_beacon.find(session, linked, "old1")
    assert held.songs == {"o1"}
    await move(session, linked)
    assert [p["song_id"] for p in plays(NEW)] == ["s1", "srv:else:o1"]
    assert [p["title"] for p in plays(NEW)] == ["Song (Remaster)", "Song"]


async def test_imports_keep_to_the_time_before_beacons_own_plays(session, linked):
    play(OLD, 50, title="Imported", source="lastfm")
    play(OLD, 100, "o1")
    # Imported in the library before the move: one the old account has too,
    # one from a time its own plays cover.
    play(NEW, 50, title="IMPORTED", source="listenbrainz")
    play(NEW, 150, title="Covered", source="listenbrainz")
    play(NEW, 500, "s9")
    await move(session, linked)
    assert [p["ts"] for p in plays(NEW)] == [50, 100, 500]


async def test_no_milestone_is_celebrated_again(session, linked):
    play(OLD, 100, "o1")
    play_history.save_milestones(OLD, {"plays": 5000, "streak": 30})
    play_history.save_milestones(NEW, {"plays": 100, "hours": 7, "streak": 2})
    await move(session, linked)
    assert play_history.milestones(NEW) == {"plays": 5000, "hours": 7, "streak": 30}


async def test_lyrics_timing_follows_the_song(session, linked):
    lyrics_offsets.save(OLD, {"o1": 0.4, "o2": -1.0, "o3": 0.0, "gone": 2.0})
    lyrics_offsets.save(NEW, {"s2": 0.0, "srv:old1:o4": 0.7})
    report = await move(session, linked, {"o1": "s1", "o2": "s2", "o3": "s3", "o4": "s4"})
    got = lyrics_offsets.load(NEW)
    # s2 was set back here: the newer word. o3 was never off.
    assert {k: got.get(k) for k in ("s1", "s2", "s3", "s4")} == {
        "s1": 0.4,
        "s2": 0.0,
        "s3": None,
        "s4": 0.7,
    }
    assert report["lyrics"] == 2


async def test_the_lyrics_sheet_follows_the_song(session, linked):
    def pick(sheet_id):
        return {"source": "NetEase", "id": sheet_id, "picked": True}

    lyrics_sheets.save(OLD, {"o1": pick("1"), "o2": pick("2"), "gone": pick("3")})
    lyrics_sheets.save(NEW, {"s2": pick("here"), "srv:old1:o4": pick("4")})
    await move(session, linked, {"o1": "s1", "o2": "s2", "o4": "s4"})
    got = lyrics_sheets.load(NEW)
    assert {k: got[k]["id"] for k in ("s1", "s2", "s4")} == {"s1": "1", "s2": "here", "s4": "4"}
    assert "gone" not in got


async def test_lyrics_timing_keeps_its_sheet_and_spares_a_pick_made_here(session, linked):
    def sheet(sheet_id):
        return {"source": "NetEase", "id": sheet_id}

    lyrics_offsets.save(OLD, {"o1": 0.4, "o2": 0.6}, {"o1": sheet("1"), "o2": sheet("2")})
    lyrics_sheets.save(NEW, {"s2": {**sheet("here"), "picked": True}})
    report = await move(session, linked, {"o1": "s1", "o2": "s2"})
    assert lyrics_offsets.find(NEW, "s1") == (0.4, sheet("1"))
    assert lyrics_offsets.find(NEW, "s2") is None
    assert report["lyrics"] == 1


async def test_timing_put_back_through_the_linked_server_stays_back(session, linked):
    lyrics_offsets.save(OLD, {"o1": 0.4})
    lyrics_offsets.save(NEW, {"srv:old1:o1": 0.0})
    held = await move_in_beacon.find(session, linked, "old1")
    await move_in_beacon.matched(held, {"o1": "s1"})
    report = await move(session, linked)
    assert (held.lyrics, report["lyrics"]) == (0, 0)
    assert "s1" not in lyrics_offsets.load(NEW)


async def test_presets_come_along(session, linked):
    milkdrop_presets.put(OLD, "p1", "Mine", {"a": 1})
    await move(session, linked)
    assert milkdrop_presets.get(NEW, "p1")["preset"] == {"a": 1}


async def test_a_preset_deleted_there_is_not_deleted_here(session, linked):
    milkdrop_presets.put(NEW, "p1", "Mine", {"a": 1})
    milkdrop_presets.put(OLD, "p1", "Mine", {"a": 1})
    milkdrop_presets.put(OLD, "p1", "Mine", None)
    held = await move_in_beacon.find(session, linked, "old1")
    report = await move(session, linked)
    assert (held.presets, report["presets"]) == (0, 0)
    assert milkdrop_presets.get(NEW, "p1")["preset"] == {"a": 1}


async def test_the_check_promises_no_more_presets_than_fit(session, linked, monkeypatch):
    monkeypatch.setattr(milkdrop_presets, "MAX_PER_ACCOUNT", 2)
    milkdrop_presets.put(NEW, "here", "Here", {"a": 1})
    # A change to the one already here needs no room.
    newer = {"name": "Newer", "preset": {"a": 2}, "updated_at": 2**50}
    for preset in ("p1", "here"):
        milkdrop_presets.merge(OLD, [{**newer, "id": preset}])
    monkeypatch.setattr(milkdrop_presets, "MAX_PER_ACCOUNT", 3)
    milkdrop_presets.merge(OLD, [{**newer, "id": "p2"}])
    monkeypatch.setattr(milkdrop_presets, "MAX_PER_ACCOUNT", 2)
    held = await move_in_beacon.find(session, linked, "old1")
    report = await move(session, linked)
    assert (held.presets, report["presets"]) == (2, 2)
    assert milkdrop_presets.get(NEW, "here")["preset"] == {"a": 2}


async def test_settings_fill_what_is_not_set_here(session, linked):
    account_settings.save(
        *OLD,
        {
            "locale": "de",
            "listenbrainzUsername": "tom",
            "libraryFolders": ["7"],
            "releaseNotesSeen": "1.0.0",
            "speakerEqualizers": {"sonos:a": {"gains": [1]}, "sonos:b": {"gains": [2]}},
            "customThemes": [{"id": "t1", "name": "Old"}, {"id": "t2", "name": "Both, old"}],
        },
    )
    account_settings.save(
        *NEW,
        {
            "locale": "en",
            "speakerEqualizers": {"sonos:b": {"gains": [9]}},
            "customThemes": [{"id": "t2", "name": "Both, new"}],
        },
    )
    held = await move_in_beacon.find(session, linked, "old1")
    assert held.settings == 3
    await move(session, linked)
    assert account_settings.load(*NEW) == {
        "locale": "en",
        "listenbrainzUsername": "tom",
        "speakerEqualizers": {"sonos:a": {"gains": [1]}, "sonos:b": {"gains": [9]}},
        "customThemes": [{"id": "t2", "name": "Both, new"}, {"id": "t1", "name": "Old"}],
    }


def restrict(account=OLD):
    cast_permissions.set_policy(
        account.server_type,
        account.server_url,
        ["kid"],
        "blocklist",
        True,
        "listed",
        ["thomas"],
        ["10.0.0.0/8"],
    )


async def test_an_administrator_brings_the_casting_rules(session, linked):
    restrict()
    report = await move(session, linked)
    assert report["castRules"] is True
    target = NEW[:2]
    assert cast_permissions.policy(*target) == ("blocklist", True)
    assert cast_permissions.allowed_accounts(*target) == ["kid"]
    assert cast_permissions.outside_policy(*target) == ("listed", ["thomas"])
    assert cast_permissions.home_networks(*target) == ["10.0.0.0/8"]


@pytest.mark.parametrize("case", ["no admin here", "no admin there", "rules here"])
async def test_casting_rules_stay_otherwise(session, linked, case):
    restrict()
    if case == "no admin here":
        session.account_is_admin = False
    elif case == "no admin there":
        linked.link.is_admin = False
    else:
        cast_permissions.set_policy(*NEW[:2], ["guest"], "allowlist", False)
    before = cast_permissions.policy(*NEW[:2])
    report = await move(session, linked)
    assert report["castRules"] is False
    assert cast_permissions.policy(*NEW[:2]) == before


async def test_rules_gone_or_made_since_the_check_do_not_stop_the_rest(session, linked):
    play(OLD, 100, "o1")
    restrict()
    held = await move_in_beacon.find(session, linked, "old1")
    assert held.cast_rules
    cast_permissions.set_policy(*NEW[:2], ["guest"], "allowlist", False)
    report = await move_in_beacon.take(session, held, {"o1": "s1"}, HERE)
    assert (report["plays"], report["castRules"]) == (1, False)
    assert cast_permissions.allowed_accounts(*NEW[:2]) == ["guest"]

    os.remove(accounts.server(*OLD[:2]).path)
    report = await move_in_beacon.take(session, held, {"o1": "s1"}, HERE)
    assert (report["plays"], report["castRules"]) == (0, False)


async def test_what_is_not_wanted_stays(session, linked):
    play(OLD, 100, "o1")
    lyrics_offsets.save(OLD, {"o1": 0.4})
    milkdrop_presets.put(OLD, "p1", "Mine", {"a": 1})
    account_settings.save(*OLD, {"locale": "de"})
    restrict()
    held = await move_in_beacon.find(session, linked, "old1")
    everything = {
        "history": True,
        "confirmed": True,
        "plays": 1,
        "lyrics": 1,
        "settings": 1,
        "presets": 1,
        "castRules": True,
    }
    nothing = {
        **dict.fromkeys(everything, 0),
        "history": True,
        "confirmed": True,
        "castRules": False,
    }
    assert held.report() == everything

    async def take(**want):
        choice = move_in_beacon.Choice(
            **{"plays": False, "settings": False, "cast_rules": False, **want}
        )
        return await move_in_beacon.take(session, held, {"o1": "s1"}, HERE, choice)

    assert await take() == nothing
    assert (plays(NEW), lyrics_offsets.load(NEW), milkdrop_presets.index(NEW)) == ([], {}, [])
    assert account_settings.load(*NEW) == {}
    assert not cast_permissions.is_restricted(*NEW[:2])
    # Each on its own, later on.
    assert await take(plays=True) == {**nothing, "plays": 1}
    assert await take(settings=True) == {**nothing, "lyrics": 1, "settings": 1, "presets": 1}
    assert await take(cast_rules=True) == {**nothing, "castRules": True}

    # All taken: the next check finds nothing new.
    held = await move_in_beacon.find(session, linked, "old1")
    await move_in_beacon.matched(held, {"o1": "s1"})
    assert held.report() == nothing


async def test_the_check_promises_what_then_comes(session, linked):
    play(OLD, 50, title="Before", source="lastfm")
    play(OLD, 150, title="Covered since", source="lastfm")
    play(OLD, 200, "o1")
    play(NEW, 100, "s9")
    lyrics_offsets.save(OLD, {"o1": 0.4})
    lyrics_offsets.save(NEW, {"srv:old1:o2": 0.7, "srv:old1:o3": 0.0, "srv:else:o4": 1.0})
    held = await move_in_beacon.find(session, linked, "old1")
    assert (held.plays, held.lyrics) == (2, 2)
    assert held.songs == {"o1", "o2"}
    report = await move_in_beacon.take(session, held, {"o1": "s1", "o2": "s2"}, HERE)
    assert (report["plays"], report["lyrics"]) == (2, 2)


async def test_the_last_imports_outcome_comes_along_unless_there_is_one(session, linked):
    play_history.replace_imported(OLD, "lastfm", [{"ts": 50, "title": "T", "artist": "A"}])
    await move(session, linked)
    assert play_history.import_state(NEW)["source"] == "lastfm"
    play_history.mark_import_failed(NEW, "listenbrainz", "x")
    await move(session, linked)
    assert play_history.import_state(NEW)["source"] == "listenbrainz"


# ── on a desktop paired with a server ────────────────────────────────────────


@pytest.fixture
def paired(monkeypatch):
    monkeypatch.setattr(server_link, "wake", lambda *_, **__: None)
    server_link._write({"url": "http://server", "key": "k", "account": NEW._asdict()})


async def test_the_paired_server_hears_of_presets_and_milestones(session, linked, paired):
    milkdrop_presets.put(OLD, "p1", "Mine", {"a": 1})
    play_history.save_milestones(OLD, {"plays": 5000})
    await move(session, linked)
    pending = server_link._read()
    assert set(pending["pending_milkdrop_presets"]) == {"p1"}
    # Whole, or the server's route refuses it.
    assert Milestones(**pending["pending_milestones"]).plays == 5000


async def test_a_song_found_by_a_later_move_reaches_the_server(session, linked, paired):
    play(OLD, 100, "o1")
    play(OLD, 200, "o2", title="Later")
    play(NEW, 300, "srv:old1:o3")
    server_side = Account("subsonic", "https://music.example", "thomas")

    def sync() -> list[str]:
        """What unsent plays there are, sent as server_link does it."""
        rows = play_history.unsent_listens(NEW, 100)
        # One database stands in for both sides, so the ids get a mark.
        theirs = [{**row, "id": row["id"][::-1]} for row in rows]
        play_history.receive_listens(server_side, theirs)
        play_history.mark_sent([row["id"] for row in rows])
        return [row["song_id"] for row in rows]

    sync()
    await move(session, linked, {"o1": "s1"})
    assert sync() == ["s1", ""]
    assert [p["song_id"] for p in plays(server_side)] == ["s1", "", "srv:old1:o3"]

    await move(session, linked, {"o1": "s1", "o2": "s2", "o3": "s3"})
    assert sync() == ["s2", "s3"]
    assert [p["song_id"] for p in plays(server_side)] == ["s1", "s2", "s3"]
    # Nothing new: nothing sent again.
    await move(session, linked, {"o1": "s1", "o2": "s2", "o3": "s3"})
    assert sync() == []


def test_a_play_once_named_is_not_renamed_from_outside():
    entry = {"id": "a" * 32, "ts": 100, "song_id": "s1", "title": "T", "artist": "A"}
    play_history.receive_listens(NEW, [entry])
    play_history.receive_listens(NEW, [{**entry, "song_id": "s2", "title": "Other"}])
    other = Account(*NEW[:2], "guest")
    play_history.receive_listens(NEW, [{**entry, "id": "b" * 32, "ts": 900, "song_id": ""}])
    play_history.receive_listens(other, [{**entry, "id": "b" * 32, "ts": 900}])
    assert [(p["song_id"], p["title"]) for p in plays(NEW)] == [("s1", "T"), ("", "T")]


# ── whose history it is ──────────────────────────────────────────────────────


async def test_only_the_account_the_login_belongs_to(session, linked, monkeypatch):
    """The name typed when linking is anybody's to choose, and an
    administrator may ask getUser about others."""
    play(OLD, 100, "o1")
    linked._credential = "u=guest&t=a&s=b"
    assert (await move_in_beacon.find(session, linked, "old1")).plays == 0

    # Nor without a name in the login, or a server that does not say.
    linked._credential = "apiKey=abc"
    assert (await move_in_beacon.find(session, linked, "old1")).plays == 0
    linked._credential = "u=thomas&t=a&s=b"
    play(Account(*OLD[:2], "somebody"), 100, "o1")
    for answer in ({}, {"username": "somebody"}):
        monkeypatch.setattr(linked, "get_user", lambda name, answer=answer: answer)
        assert (await move_in_beacon.find(session, linked, "old1")).plays == 0


async def test_a_jellyfin_names_its_account_itself(session, monkeypatch):
    play(Account("jellyfin", "http://jelly:8096", "Thomas"), 100, "o1")
    linked = JellyfinClient("http://jelly:8096", token="t", user_id="u")

    async def who(name):
        return ResolvedAccount(name, False, True)

    monkeypatch.setattr(move_in_beacon, "resolve_account", lambda *_: who("thomas"))
    assert (await move_in_beacon.find(session, linked, "old1")).plays == 1
    monkeypatch.setattr(move_in_beacon, "resolve_account", lambda *_: who("guest"))
    assert (await move_in_beacon.find(session, linked, "old1")).plays == 0


async def test_a_plex_account_is_known_from_its_login_at_plex_tv(session, monkeypatch):
    play(Account("plex", "plex://machine", "Thomas"), 100, "o1")
    linked = PlexClient("https://1-2-3.plex.direct:32400", token="server-token")

    async def who(*_):
        return ResolvedAccount("", False, False, "plex://machine")

    monkeypatch.setattr(move_in_beacon, "resolve_account", who)
    held = await move_in_beacon.find(session, linked, "old1")
    assert (held.plays, held.report()["confirmed"]) == (0, False)
    cast_permissions.remember_plex_account("server-token", "plex://machine", "Thomas")
    linked.link = SimpleNamespace(is_admin=True)
    for address in ("plex://machine", "https://1-2-3.plex.direct:32400"):
        cast_permissions.set_policy("plex", address, [], "blocklist", True)
    # Rules made at a Plex login go by the server's id.
    held = await move_in_beacon.find(session, linked, "old1")
    assert held.cast_rules == ("plex", "plex://machine")
    assert held.report()["confirmed"] is True
    assert (await move_in_beacon.find(session, linked, "old1")).plays == 1


async def test_nothing_goes_to_whoever_took_over_the_session(session, linked):
    play(OLD, 100, "o1")
    held = await move_in_beacon.find(session, linked, "old1")
    session.account_username = "guest"
    report = await move_in_beacon.take(session, held, {"o1": "s1"}, HERE)
    assert report["plays"] == 0
    assert plays(Account(*NEW[:2], "guest")) == []


# ── in the move itself ───────────────────────────────────────────────────────


def test_the_move_takes_it_and_says_so(client, linked, library_api, server):  # noqa: F811
    calls, answers = library_api
    play(OLD, 100, "o1")
    # No mark on it there: sent because the history names it.
    server(songs=[song("o1"), song("plain")])

    answers.append(httpx.Response(200, json={"doneAt": 0}))
    state = finished(client, client.post("/own-library/move-in/check", json={"server": "old1"}))
    assert [s["ref"] for s in json.loads(calls[0]["content"])["songs"]] == ["o1"]
    assert state["report"]["beacon"] == {
        "history": True,
        "confirmed": True,
        "plays": 1,
        "lyrics": 0,
        "settings": 0,
        "presets": 0,
        "castRules": False,
    }
    assert plays(NEW) == []  # a check changes nothing

    answers.append(
        httpx.Response(200, json={"doneAt": 5, "songIds": {"o1": "s1"}, "songsHere": HERE})
    )
    state = finished(client, client.post("/own-library/move-in", json={"server": "old1"}))
    assert state["state"] == "done"
    assert set(state["report"]) == {"doneAt", "beacon"}
    assert state["report"]["beacon"]["plays"] == 1
    assert [p["song_id"] for p in plays(NEW)] == ["s1"]


def test_marks_are_moved_even_when_this_fails(
    client,
    linked,
    library_api,  # noqa: F811
    server,  # noqa: F811
    monkeypatch,
):
    _, answers = library_api
    server()

    def broken(*_args):
        raise OSError("disk full")

    monkeypatch.setattr(play_history, "adopt", broken)
    answers += [httpx.Response(200, json={}), httpx.Response(200, json={"doneAt": 5})]
    finished(client, client.post("/own-library/move-in/check", json={"server": "old1"}))
    state = finished(client, client.post("/own-library/move-in", json={"server": "old1"}))
    assert state["state"] == "done"
    assert state["report"] == {"doneAt": 5, "beacon": None}
    assert own_library_route._jobs[next(iter(own_library_route._jobs))]["held"] is None
