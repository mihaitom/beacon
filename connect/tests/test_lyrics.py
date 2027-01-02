"""Tests for the remote-lyrics endpoints (/lyrics/search, /lyrics/auto,
/lyrics/by-remote-id) and the shared search-result ranking."""

import asyncio
import logging
import time
from unittest.mock import AsyncMock, patch

import pytest

import lyrics.lookup as lyrics_lookup
from core import lookups_allowed, server_link
from core.mix_engine import MixItem
from lyrics import (
    ACTIVE_SOURCES,
    LyricSource,
    artist_matches,
    has_sung_lines,
    order_search_results,
)
from lyrics.lookup import GET_FETCHERS, SEARCH_FETCHERS, parse_sources, reset_cache
from lyrics.shared import (
    has_word_timing,
    parse_lyrics,
    spaced_as_in,
    with_timed_words,
    without_word_timing,
)


@pytest.fixture(autouse=True)
def _empty_cache():
    """The endpoints' cache is module-level and outlives one request, so
    without this a test asking what an earlier one already asked is
    answered by that test's fixtures instead of by its own."""
    reset_cache()
    yield
    reset_cache()


# ── order_search_results ───────────────────────────────────────────────────


def test_order_search_results_prefers_exact_match():
    results = [
        {
            "artist": "Some Artist",
            "id": "1",
            "isSync": False,
            "name": "Totally Different",
        },
        {"artist": "The Artist", "id": "2", "isSync": False, "name": "Exact Song"},
    ]
    ranked = order_search_results({"artist": "The Artist", "name": "Exact Song"}, results)
    assert ranked[0]["id"] == "2"
    assert ranked[0]["score"] < ranked[1]["score"]


def test_order_search_results_prefers_synced_on_tie():
    results = [
        {"artist": "A", "id": "unsynced", "isSync": False, "name": "Song"},
        {"artist": "A", "id": "synced", "isSync": True, "name": "Song"},
    ]
    ranked = order_search_results({"artist": "A", "name": "Song"}, results)
    assert ranked[0]["id"] == "synced"


def test_order_search_results_ranks_by_name_only_when_no_artist_given():
    results = [
        {"artist": "Anyone", "id": "1", "isSync": False, "name": "Totally Different"},
        {"artist": "Someone Else", "id": "2", "isSync": False, "name": "Exact Song"},
    ]
    ranked = order_search_results({"name": "Exact Song"}, results)
    assert ranked[0]["id"] == "2"


def test_order_search_results_treats_a_missing_result_field_as_maximally_different():
    results = [
        {"id": "1", "isSync": False},  # no name/artist fields at all
        {"artist": "The Artist", "id": "2", "isSync": False, "name": "Exact Song"},
    ]
    ranked = order_search_results({"artist": "The Artist", "name": "Exact Song"}, results)
    assert ranked[0]["id"] == "2"
    assert ranked[-1]["id"] == "1"


def test_order_search_results_prefers_the_recording_of_the_right_length():
    """A radio edit and an album version share a title and artist exactly,
    so the only thing telling them apart is how long they run — and lyrics
    fetched for the wrong one drift further out of sync the longer the
    song plays."""
    results = [
        {"artist": "A", "id": "radio-edit", "isSync": True, "name": "Song", "duration": 180},
        {"artist": "A", "id": "album", "isSync": True, "name": "Song", "duration": 245},
    ]

    ranked = order_search_results({"artist": "A", "name": "Song", "duration": 244}, results)

    assert ranked[0]["id"] == "album"


def test_order_search_results_puts_length_before_synced_lyrics():
    # Timed lyrics for a different edit are worse than untimed ones for
    # this one.
    results = [
        {"artist": "A", "id": "wrong-length", "isSync": True, "name": "Song", "duration": 300},
        {"artist": "A", "id": "right-length", "isSync": False, "name": "Song", "duration": 200},
    ]

    ranked = order_search_results({"artist": "A", "name": "Song", "duration": 200}, results)

    assert ranked[0]["id"] == "right-length"


def test_order_search_results_tolerates_a_few_seconds_of_tag_imprecision():
    # Tagged durations are routinely a second or two out; that is not a
    # different recording.
    results = [
        {"artist": "A", "id": "close", "isSync": False, "name": "Song", "duration": 197},
        {"artist": "A", "id": "exact-name", "isSync": False, "name": "Song", "duration": 260},
    ]

    ranked = order_search_results({"artist": "A", "name": "Song", "duration": 200}, results)

    assert ranked[0]["id"] == "close"


def test_order_search_results_ranks_an_unknown_length_between_match_and_mismatch():
    """Some providers return no duration at all (NetEase's search). That is
    not evidence of a good match, but it isn't evidence of a bad one
    either."""
    results = [
        {"artist": "A", "id": "mismatch", "isSync": True, "name": "Song", "duration": 400},
        {"artist": "A", "id": "unknown", "isSync": False, "name": "Song"},
        {"artist": "A", "id": "match", "isSync": False, "name": "Song", "duration": 200},
    ]

    ranked = order_search_results({"artist": "A", "name": "Song", "duration": 200}, results)

    assert [r["id"] for r in ranked] == ["match", "unknown", "mismatch"]


def test_order_search_results_ignores_length_when_the_track_has_none():
    # Radio streams and anything else without a known duration must rank
    # exactly as they did before.
    results = [
        {"artist": "A", "id": "plain", "isSync": False, "name": "Song", "duration": 100},
        {"artist": "A", "id": "synced", "isSync": True, "name": "Song", "duration": 400},
    ]

    ranked = order_search_results({"artist": "A", "name": "Song"}, results)

    assert ranked[0]["id"] == "synced"


# ── artist_matches / has_sung_lines ───────────────────────────────────────


def test_order_search_results_puts_an_isrc_match_ahead_of_a_closer_name():
    # The tags call it a remaster, a search hit happens to be titled the
    # same - but only the ISRC match is provably this recording.
    params = {"name": "Song (Remastered)", "artist": "Artist", "duration": 200}
    results = [
        {"name": "Song (Remastered)", "artist": "Artist", "isSync": True, "duration": 200},
        {"name": "Song", "artist": "Artist", "isSync": True, "duration": 200, "_exact": True},
    ]

    ranked = order_search_results(params, results)

    assert ranked[0].get("_exact")
    assert ranked[0]["score"] == 0.0


def test_order_search_results_still_prefers_the_right_length_to_an_isrc_match():
    # Length stays first: an ISRC can be shared by tracks a tagger got wrong,
    # and a sheet timed for another edit drifts however it was found.
    params = {"name": "Song", "artist": "Artist", "duration": 200}
    results = [
        {"name": "Song", "artist": "Artist", "isSync": True, "duration": 260, "_exact": True},
        {"name": "Song", "artist": "Artist", "isSync": True, "duration": 201},
    ]

    assert order_search_results(params, results)[0]["duration"] == 201


def test_order_search_results_ignores_where_the_featured_artist_is_credited():
    """The tags say "Gotye feat. Kimbra", the provider puts the credit in
    the title instead - the same recording, scored 0.57 and so refused
    automatically while the picker listed it (2026-10-20)."""
    results = [
        {"artist": "Gotye", "name": "Somebody That I Used to Know (feat. Kimbra)"},
    ]
    params = {"artist": "Gotye feat. Kimbra", "name": "Somebody That I Used to Know"}
    assert order_search_results(params, results)[0]["score"] == 0.0

    params = {"artist": "Dua Lipa", "name": "Levitating [ft. DaBaby]"}
    results = [{"artist": "Dua Lipa featuring DaBaby", "name": "Levitating"}]
    assert order_search_results(params, results)[0]["score"] == 0.0


def test_order_search_results_does_not_mistake_a_word_for_a_credit():
    # "Left" and "Feather" start like the credit words; only a word of
    # its own is one.
    results = [{"artist": "A", "name": "Feather"}]
    assert order_search_results({"artist": "A", "name": "Feather"}, results)[0]["score"] == 0.0
    results = [{"artist": "A", "name": "Left Behind"}]
    assert order_search_results({"artist": "A", "name": "Left"}, results)[0]["score"] > 0.0


@pytest.mark.parametrize(
    "artist, name, found_artist, found_name",
    [
        ("Sia", "Cheap Thrills", "Sia, Sean Paul", "Cheap Thrills"),
        ("Nick Cave & The Bad Seeds", "Song", "Nick Cave", "Song"),
        ("The Weeknd", "Song", "Weeknd & Daft Punk", "Song"),
        ("The Beatles", "Help! - Remastered 2009", "The Beatles", "Help!"),
        ("David Bowie", "Heroes", "David Bowie", "Heroes - 2017 Remaster"),
        ("A", "Song", "A", "Song (Remastered 2011)"),
    ],
)
def test_order_search_results_sees_past_extra_artists_and_remasters(
    artist, name, found_artist, found_name
):
    results = [{"artist": found_artist, "name": found_name}]
    assert order_search_results({"artist": artist, "name": name}, results)[0]["score"] <= 0.05


@pytest.mark.parametrize(
    "artist, name, found_artist, found_name",
    [
        ("Queen", "Song", "Queen Latifah", "Song"),
        ("A", "Song", "A", "Song - Live"),
        ("A", "Song", "A", "Song (Live / Remastered 2011)"),
        ("A", "Song", "A", "Song (Remix)"),
        ("A", "Song", "A", "Song (Acoustic)"),
    ],
)
def test_order_search_results_still_tells_other_artists_and_versions_apart(
    artist, name, found_artist, found_name
):
    results = [{"artist": found_artist, "name": found_name}]
    assert order_search_results({"artist": artist, "name": name}, results)[0]["score"] > 0.3


@pytest.mark.parametrize("known", [None, False])
@pytest.mark.parametrize("name, other", [("Love", "Real Love"), ("Home", "Coming Home")])
def test_order_search_results_puts_the_title_before_a_synced_other_song(name, other, known):
    results = [
        {"artist": "A", "isSync": True, "name": other, "duration": 200},
        {"artist": "A", "isSync": known, "name": name, "duration": 200},
    ]
    params = {"artist": "A", "name": name, "duration": 200}
    assert order_search_results(params, results)[0]["name"] == name


def test_order_search_results_keeps_synced_first_among_spellings_of_a_title():
    results = [
        {"artist": "A", "isSync": False, "name": "Dont Stop"},
        {"artist": "A", "isSync": True, "name": "Don't Stop!"},
    ]
    assert order_search_results({"artist": "A", "name": "Dont Stop"}, results)[0]["isSync"]


def test_order_search_results_refuses_the_vocal_version_for_an_instrumental():
    name = "A Rather Long Title for a Song (Instrumental)"
    results = [
        {"artist": "A", "name": "A Rather Long Title for a Song"},
        {"artist": "A", "name": "A Rather Long Title for a Song - Instrumental"},
    ]
    ranked = order_search_results({"artist": "A", "name": name}, results)
    assert [r["score"] > lyrics_lookup.MATCH_THRESHOLD for r in ranked] == [False, True]
    # A title that merely has the word in it is none.
    results = [{"artist": "A", "name": "Instrumental Illness"}]
    assert (
        order_search_results({"artist": "A", "name": "Instrumental Illness"}, results)[0]["score"]
        == 0
    )


def test_artist_matches_accepts_the_same_act_billed_differently():
    # A featured artist, a dropped article, a spacing difference — all the
    # same act, and all of them fail a plain similarity check.
    assert artist_matches("Dua Lipa", "Dua Lipa, Gwen Stefani")
    assert artist_matches("The Weeknd", "Weeknd")
    assert artist_matches("Massappeals", "Mass Appeals")
    assert artist_matches("Simon & Garfunkel", "Simon and Garfunkel")


def test_artist_matches_rejects_somebody_else():
    """The case this exists for: "Drowning in Beauty" by Massappeals was
    matched to Amanda Palmer's "Drowning in the Sound" (2026-08-27),
    because the two names happen to share most of their letters and the
    general threshold is lenient enough for a title to differ."""
    assert not artist_matches("Massappeals", "Amanda Palmer")
    assert not artist_matches("Dua Lipa", "Olivia Newton-John")
    assert not artist_matches("Queen", "Adam Lambert")


def test_artist_matches_says_yes_when_there_is_nothing_to_compare():
    # A search by title alone must not be filtered out by a rule about
    # artists.
    assert artist_matches(None, "Anyone")
    assert artist_matches("Anyone", "")


def test_has_sung_lines_sees_actual_lyrics():
    assert has_sung_lines("[00:13.06] Common love isn't for us")
    assert has_sung_lines("Just some plain words")
    # Credits followed by the real thing is a normal sheet.
    assert has_sung_lines("[00:00.00] 作词 : X\n[00:13.06] Common love isn't for us")


def test_has_sung_lines_rejects_a_sheet_that_is_only_credits():
    """What NetEase returns for a song it has no words for (verified
    2026-08-27 on "Drowning in Beauty"): the songwriter and composer, and
    nothing else. Showing those two lines as the lyrics is worse than
    saying there are none."""
    assert not has_sung_lines("[00:00.00-1] 作词 : Darryl Reid\n[00:00.00-1] 作曲 : Darryl Reid")
    assert not has_sung_lines("[ar:Some Artist]\n[ti:Some Title]")
    assert not has_sung_lines("")


@pytest.mark.parametrize(
    "sheet, sung",
    [
        ("[00:12.00]Elle me dit : viens danser\n[00:15.00]Encore", 2),
        ("Elle me dit : viens danser\nEncore", 2),
        ("[00:12.00]Lui : Bonjour\n[00:15.00]Elle : Bonsoir", 2),
        ("Lui : Bonjour\nElle : Bonsoir", 2),
        ("[00:12.00]Music : la la\n[01:40.00]Music : la la la", 2),
        ("[00:00.00]Ukulele : X\n[00:04.00]Executive Producer : Y\n[00:12.00]First line", 1),
        ("混音工程师 : X\nComposer : Y\nFirst line", 1),
    ],
)
def test_only_roles_before_a_colon_are_credits(sheet, sung):
    """French puts a space before every colon. The same sheets as in
    parseLrc.test.ts: both sides have to agree on them."""
    assert len(parse_lyrics(sheet)[1]) == sung
    assert has_sung_lines(sheet)


def test_has_sung_lines_rejects_neteases_instrumental_placeholder():
    # Verbatim from NetEase (Nils Frahm, "Says"; 2026-10-11): a timed line
    # that reads like lyrics and only says "pure music, please enjoy".
    assert not has_sung_lines("[00:00.00] 作曲 : Nils Oliver Frahm\n[00:05.00]纯音乐，请欣赏\n")
    assert not has_sung_lines("[00:05.00]纯音乐，请欣赏")
    assert not has_sung_lines("[00:00.00]纯音乐，请欣赏\n[00:05.00] 作曲 : X")
    assert not has_sung_lines("[ar:Some Artist]\n作词 : X")


# ── parse_lyrics ───────────────────────────────────────────────────────────


def test_parse_lyrics_times_a_synced_sheet():
    synced, lines = parse_lyrics("[00:01.50] First line\n[00:10.00] Second line")
    assert synced is True
    assert lines == [
        {"time": 1.5, "text": "First line"},
        {"time": 10.0, "text": "Second line"},
    ]


def test_parse_lyrics_repeats_a_shared_chorus_line():
    _, lines = parse_lyrics("[00:10.00][00:40.00]Chorus")
    assert lines == [{"time": 10.0, "text": "Chorus"}, {"time": 40.0, "text": "Chorus"}]


def test_parse_lyrics_reads_a_colon_before_the_fraction():
    _, lines = parse_lyrics("[00:10:50]First")
    assert lines == [{"time": 10.5, "text": "First"}]


def test_parse_lyrics_reads_spaces_around_the_tags():
    _, lines = parse_lyrics(" [00:10.00] [00:40.00]Chorus")
    assert lines == [{"time": 10.0, "text": "Chorus"}, {"time": 40.0, "text": "Chorus"}]


def test_parse_lyrics_leaves_headers_out_of_an_untimed_sheet():
    _, lines = parse_lyrics("[ti:Song]\n[AR: Someone]\n[Chorus]\n[Chorus: Both]\nLa la")
    assert [line["text"] for line in lines] == ["[Chorus]", "[Chorus: Both]", "La la"]


def test_parse_lyrics_sorts_lines_by_time():
    _, lines = parse_lyrics("[00:40.00] Later\n[00:10.00] Earlier")
    assert [line["time"] for line in lines] == [10.0, 40.0]


def test_parse_lyrics_reads_plain_text_as_unsynced():
    synced, lines = parse_lyrics("Just words\nMore words")
    assert synced is False
    assert lines == [{"time": 0.0, "text": "Just words"}, {"time": 0.0, "text": "More words"}]


def test_parse_lyrics_leaves_credits_out():
    _, lines = parse_lyrics("[00:00.00] 作词 : X\n[00:13.06] Common love isn't for us")
    assert lines == [{"time": 13.06, "text": "Common love isn't for us"}]


# ── _parse_sources ────────────────────────────────────────────────────────


def test_parse_sources_defaults_to_all():
    assert parse_sources(None) == list(ACTIVE_SOURCES)
    assert parse_sources("") == list(ACTIVE_SOURCES)


def test_parse_sources_filters_unknown():
    assert parse_sources("lrclib.net,unknown,NetEase") == [
        LyricSource.LRCLIB,
        LyricSource.NETEASE,
    ]


def test_parse_sources_falls_back_to_all_when_nothing_recognized():
    assert parse_sources("unknown") == list(ACTIVE_SOURCES)


def test_simpmusic_is_never_asked():
    # Its API only answers its own app (403 for everyone else, 2026-10-11).
    # An app that still has it in its stored selection must not reach it.
    assert LyricSource.SIMPMUSIC not in parse_sources(None)
    assert parse_sources("lrclib.net,SimpMusic") == [LyricSource.LRCLIB]


async def test_party_fallback_does_not_ask_a_disabled_source():
    simpmusic = AsyncMock(return_value=None)
    others = {source: AsyncMock(return_value=None) for source in ACTIVE_SOURCES}
    with patch.dict(SEARCH_FETCHERS, {**others, LyricSource.SIMPMUSIC: simpmusic}):
        await lyrics_lookup.auto_for_party(
            {"title": "Song", "artist": "Artist"}, lookups_allowed.lyric_sources(None)
        )

    simpmusic.assert_not_awaited()
    assert all(fetch.await_count == 1 for fetch in others.values())


def test_by_remote_id_does_not_ask_a_disabled_source(client):
    fetch = AsyncMock(return_value="[00:01.00] a line")
    with patch.dict(GET_FETCHERS, {LyricSource.SIMPMUSIC: fetch}):
        r = client.get("/lyrics/by-remote-id", params={"source": "SimpMusic", "id": "abc"})

    assert r.status_code == 200
    assert r.json() is None
    fetch.assert_not_awaited()


# ── /lyrics/search ────────────────────────────────────────────────────────


def test_search_groups_results_by_source(client):
    lrclib_results = AsyncMock(
        return_value=[{"id": "1", "name": "Song", "source": "lrclib.net", "_lyrics": "a line"}]
    )
    netease_results = AsyncMock(return_value=None)

    with patch.dict(
        SEARCH_FETCHERS,
        {LyricSource.LRCLIB: lrclib_results, LyricSource.NETEASE: netease_results},
    ):
        r = client.get("/lyrics/search", params={"name": "Song", "artist": "Artist"})

    assert r.status_code == 200
    data = r.json()
    assert data["lrclib.net"] == [
        {"id": "1", "name": "Song", "source": "lrclib.net", "hasWords": False}
    ]
    assert data["NetEase"] == []


def test_search_respects_sources_param(client):
    lrclib_results = AsyncMock(return_value=[])
    netease_results = AsyncMock(return_value=[])

    with patch.dict(
        SEARCH_FETCHERS,
        {LyricSource.LRCLIB: lrclib_results, LyricSource.NETEASE: netease_results},
    ):
        r = client.get("/lyrics/search", params={"name": "Song", "sources": "lrclib.net"})

    assert r.status_code == 200
    assert "lrclib.net" in r.json()
    assert "NetEase" not in r.json()
    lrclib_results.assert_awaited_once()
    netease_results.assert_not_awaited()


async def test_search_asks_every_source_at_once():
    """One that hangs must not keep the others from being asked. Each of the
    two answers only once the other was asked, which one after another never
    happens."""
    asked = {LyricSource.LRCLIB: asyncio.Event(), LyricSource.NETEASE: asyncio.Event()}

    def fetcher(own, other):
        async def search(params):
            asked[own].set()
            await asyncio.wait_for(asked[other].wait(), 2)
            if own is LyricSource.NETEASE:
                raise RuntimeError("down")
            return [{"artist": "A", "id": "1", "name": "S", "source": "lrclib", "_lyrics": "La"}]

        return search

    one, other = asked
    params = {"name": "S", "artist": "A", "album": None, "duration": None}
    with patch.dict(SEARCH_FETCHERS, {one: fetcher(one, other), other: fetcher(other, one)}):
        results, reachable = await lyrics_lookup._do_search(params, [one, other])
    assert [hit["id"] for hit in results[one.value]] == ["1"]
    assert results[other.value] == []
    assert reachable is False


def test_search_reports_a_lookup_no_provider_answered_as_unavailable(client, caplog):
    # Not an empty 200: "we asked and there is nothing" and "we could not
    # ask" are different answers, and only the first one is a fact about the
    # song. The frontend remembers what a 200 tells it (see
    # stores/lyrics.ts), so a five-second provider outage would otherwise
    # leave songs marked as having no lyrics long after it ended.
    failing = AsyncMock(side_effect=RuntimeError("provider down"))
    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: failing}),
        caplog.at_level(logging.WARNING, logger="connect.lyrics"),
    ):
        r = client.get("/lyrics/search", params={"name": "Song", "sources": "lrclib.net"})

    assert r.status_code == 503
    assert "provider down" in caplog.text


def test_search_still_answers_with_what_the_reachable_providers_found(client):
    # One provider down is not the same as none answering — whatever came
    # back is worth showing, it just isn't worth remembering (see
    # test_search_does_not_remember_a_partial_answer).
    found = AsyncMock(
        return_value=[{"id": "1", "name": "Song", "source": "lrclib.net", "_lyrics": "a line"}]
    )
    failing = AsyncMock(side_effect=RuntimeError("provider down"))

    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: found, LyricSource.NETEASE: failing}):
        r = client.get("/lyrics/search", params={"name": "Song", "sources": "lrclib.net,NetEase"})

    assert r.status_code == 200
    assert r.json()["lrclib.net"] == [
        {"id": "1", "name": "Song", "source": "lrclib.net", "hasWords": False}
    ]
    assert r.json()["NetEase"] == []


def test_search_strips_the_sheet_from_its_answer_and_seeds_it_for_a_tap(client):
    # lrclib's search response carries the full sheet, but the app's
    # candidate list is deliberately metadata only — the sheet goes into the
    # by-remote-id cache instead, so the tap that picks this candidate is
    # answered without a second request.
    found = AsyncMock(
        return_value=[
            {
                "artist": "Artist",
                "id": "1",
                "isSync": True,
                "name": "Song",
                "source": "lrclib.net",
                "duration": 200,
                "_lyrics": "[00:01.00] a line",
            }
        ]
    )
    fetch = AsyncMock(return_value="should not be asked for")

    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: found}),
        patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: fetch}),
    ):
        r = client.get("/lyrics/search", params={"name": "Song", "sources": "lrclib.net"})
        assert "_lyrics" not in r.json()["lrclib.net"][0]

        picked = client.get("/lyrics/by-remote-id", params={"source": "lrclib.net", "id": "1"})

    assert picked.json() == "[00:01.00] a line"
    fetch.assert_not_awaited()


def test_search_leaves_out_candidates_whose_sheet_has_no_words(client):
    # lrclib's search already says what each candidate's sheet holds, so one
    # that would show nothing when picked is not offered in the first place.
    found = AsyncMock(
        return_value=[
            {"id": "words", "name": "Song", "source": "lrclib.net", "_lyrics": "[00:01.00] a line"},
            {"id": "instrumental", "name": "Song", "source": "lrclib.net", "_lyrics": None},
            {"id": "credits", "name": "Song", "source": "lrclib.net", "_lyrics": "作词 : X"},
        ]
    )

    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: found}):
        r = client.get("/lyrics/search", params={"name": "Song", "sources": "lrclib.net"})

    assert [c["id"] for c in r.json()["lrclib.net"]] == ["words"]


def _netease_candidate(remote_id: str) -> dict:
    return {
        "artist": "Artist",
        "id": remote_id,
        "isSync": None,
        "name": "Song",
        "source": "NetEase",
    }


def test_search_checks_neteases_candidates_for_words(client):
    # NetEase's search covers its whole catalogue, and most hits for an
    # instrumental act carry nothing, only credits or a "pure music" line
    # (sampled 2026-10-11) - each of which used to be offered and then
    # showed nothing when picked.
    sheets = {
        "timed": "[00:00.00] 作词 : X\n[00:13.06] a line",
        "plain": "a line",
        "empty": None,
        "credits": "[00:00.00-1] 作词 : X\n[00:00.00-1] 作曲 : X",
        "pure-music": "[00:00.00] 作曲 : X\n[00:05.00]纯音乐，请欣赏",
    }
    search = AsyncMock(return_value=[_netease_candidate(remote_id) for remote_id in sheets])
    fetch = AsyncMock(side_effect=lambda remote_id: sheets[remote_id])

    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.NETEASE: search}),
        patch.dict(GET_FETCHERS, {LyricSource.NETEASE: fetch}),
    ):
        r = client.get("/lyrics/search", params={"name": "Song", "sources": "NetEase"})
        candidates = r.json()["NetEase"]
        assert [c["id"] for c in candidates] == ["timed", "plain"]
        # Fetched anyway, so no longer unknown.
        assert [c["isSync"] for c in candidates] == [True, False]
        assert all("_lyrics" not in c for c in candidates)

        # The tap is answered from what the check already fetched.
        picked = client.get("/lyrics/by-remote-id", params={"source": "NetEase", "id": "timed"})

    assert picked.json() == sheets["timed"]
    assert fetch.await_count == len(sheets)


def test_search_keeps_a_candidate_it_could_not_check_and_does_not_remember(client):
    # A fetch that failed says nothing about the song: the candidate stays
    # in, unchecked, and the answer is asked again next time rather than
    # kept for a month without whatever the check would have let through.
    search = AsyncMock(return_value=[_netease_candidate("1"), _netease_candidate("2")])
    fetch = AsyncMock(side_effect=lambda remote_id: _raise_for(remote_id, "1", "a line"))
    params = {"name": "Song", "sources": "NetEase"}

    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.NETEASE: search}),
        patch.dict(GET_FETCHERS, {LyricSource.NETEASE: fetch}),
    ):
        candidates = client.get("/lyrics/search", params=params).json()["NetEase"]
        client.get("/lyrics/search", params=params)

    assert [(c["id"], c["isSync"]) for c in candidates] == [("1", None), ("2", False)]
    assert search.await_count == 2


def _raise_for(remote_id: str, failing_id: str, sheet: str) -> str:
    if remote_id == failing_id:
        raise RuntimeError("provider down")
    return sheet


def test_a_prefilled_sheet_is_forgotten_with_the_track(client):
    # The prefill is for the picker session on one track, not a fact to keep
    # for a month: once the track is over, the frontend has dropped its
    # candidate list and a tap runs a fresh lookup.
    found = AsyncMock(
        return_value=[
            {
                "artist": "Artist",
                "id": "1",
                "isSync": True,
                "name": "Song",
                "source": "lrclib.net",
                "duration": 200,
                "_lyrics": "[00:01.00] a line",
            }
        ]
    )
    fetch = AsyncMock(return_value="[00:01.00] fetched")

    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: found}),
        patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: fetch}),
    ):
        client.get("/lyrics/search", params={"name": "Song", "sources": "lrclib.net"})
        # While the track is playing, the tap is answered from the prefill.
        during = client.get("/lyrics/by-remote-id", params={"source": "lrclib.net", "id": "1"})
        assert during.json() == "[00:01.00] a line"
        fetch.assert_not_awaited()

        # Wind the entry past its expiry, the way the clock would after the
        # track has run its length.
        for key, (_expires, value) in list(lyrics_lookup._cache.items()):
            if key[0] == "by-remote-id":
                lyrics_lookup._cache[key] = (time.monotonic() - 1, value)

        after = client.get("/lyrics/by-remote-id", params={"source": "lrclib.net", "id": "1"})

    assert after.json() == "[00:01.00] fetched"
    fetch.assert_awaited_once_with("1")


# ── /lyrics/auto ──────────────────────────────────────────────────────────


def test_auto_returns_best_match_lyrics(client):
    search_result = [
        {
            "artist": "Artist",
            "id": "42",
            "isSync": True,
            "name": "Song",
            "source": "lrclib.net",
        }
    ]
    search_fn = AsyncMock(return_value=search_result)
    get_fn = AsyncMock(return_value="[00:01.00]La la la")

    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: search_fn}),
        patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: get_fn}),
    ):
        r = client.get(
            "/lyrics/auto",
            params={"name": "Song", "artist": "Artist", "sources": "lrclib.net"},
        )

    assert r.status_code == 200
    body = r.json()
    assert body["lyrics"] == "[00:01.00]La la la"
    assert body["source"] == "lrclib.net"
    get_fn.assert_awaited_once_with("42")


def test_auto_uses_the_sheet_from_search_without_fetching_it(client):
    # The search already handed over the very sheet the by-id fetch would
    # return, so /auto must not ask for it a second time.
    search_result = [
        {
            "artist": "Artist",
            "id": "42",
            "isSync": True,
            "name": "Song",
            "source": "lrclib.net",
            "_lyrics": "[00:01.00]La la la",
        }
    ]
    search_fn = AsyncMock(return_value=search_result)
    get_fn = AsyncMock(return_value="[00:09.00] fetched instead")

    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: search_fn}),
        patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: get_fn}),
    ):
        r = client.get(
            "/lyrics/auto",
            params={"name": "Song", "artist": "Artist", "sources": "lrclib.net"},
        )

    assert r.status_code == 200
    assert r.json()["lyrics"] == "[00:01.00]La la la"
    get_fn.assert_not_awaited()


def test_auto_passes_the_isrc_on_to_the_providers(client):
    search = AsyncMock(return_value=[])
    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCRED: search}):
        client.get(
            "/lyrics/auto",
            params={"name": "Song", "sources": "lrc.red", "isrc": ["A1", "B2"]},
        )

    assert search.await_args.args[0]["isrc"] == ["A1", "B2"]


def test_auto_takes_an_isrc_match_whatever_its_title_and_billing(client):
    # Found by ISRC means this recording: a title or artist that reads
    # differently in lrc.red than in the tags is no reason to discard it.
    search = AsyncMock(
        return_value=[
            {
                "artist": "Künstler feat. Jemand Ganz Anderes",
                "id": "ISRC1",
                "isSync": True,
                "name": "Ein ganz anderer Titel",
                "source": "lrc.red",
                "_lyrics": "[00:01.00] a line",
                "_exact": True,
            }
        ]
    )
    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCRED: search}):
        r = client.get(
            "/lyrics/auto",
            params={"name": "Song", "artist": "Artist", "sources": "lrc.red", "isrc": "ISRC1"},
        )

    assert r.json()["id"] == "ISRC1"
    assert "_exact" not in r.json()


def test_the_isrc_does_not_split_a_songs_cache_entry(client):
    # Party mode's fallback asks without one; it must be answered from the
    # host's own lookup rather than asking every provider again.
    search = AsyncMock(return_value=[])
    params = {"name": "Song", "artist": "Artist", "sources": "lrc.red"}
    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCRED: search}):
        client.get("/lyrics/auto", params={**params, "isrc": "ISRC1"})
        client.get("/lyrics/auto", params=params)

    assert search.await_count == 1


def test_search_keeps_internal_markers_out_of_its_answer(client):
    found = AsyncMock(
        return_value=[
            {
                "id": "ISRC1",
                "name": "Song",
                "source": "lrc.red",
                "_lyrics": "a line",
                "_exact": True,
            }
        ]
    )
    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCRED: found}):
        r = client.get("/lyrics/search", params={"name": "Song", "sources": "lrc.red"})

    assert r.json()["lrc.red"] == [
        {"id": "ISRC1", "name": "Song", "source": "lrc.red", "hasWords": False}
    ]


def test_auto_returns_none_when_no_results(client):
    with patch.dict(
        SEARCH_FETCHERS, {LyricSource.LRCLIB: AsyncMock(return_value=None)}, clear=False
    ):
        r = client.get("/lyrics/auto", params={"name": "Song", "sources": "lrclib.net"})

    assert r.status_code == 200
    assert r.json() is None


def test_auto_returns_none_when_match_below_threshold(client):
    search_result = [
        {
            "artist": "Completely Unrelated",
            "id": "1",
            "isSync": False,
            "name": "Nothing Alike",
            "source": "lrclib.net",
        }
    ]
    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: AsyncMock(return_value=search_result)}):
        r = client.get(
            "/lyrics/auto",
            params={"name": "Song", "artist": "Artist", "sources": "lrclib.net"},
        )

    assert r.status_code == 200
    assert r.json() is None


def test_auto_takes_the_best_named_match_among_the_well_ranked(client):
    """Ranking leads with the recording's length, so the top entry can be
    one that matches this edit while being titled differently enough to
    fail the name threshold. The next one down may still be a good match —
    checking only the top entry used to discard the whole search, and so
    did stopping the walk at the first candidate over the threshold. The
    good one is unsynced so that it really does rank second."""
    search_result = [
        {
            "artist": "Artist",
            "id": "odd-title",
            "isSync": True,
            "name": "Song (Extended Mix Remastered 2011 Version)",
            "source": "lrclib.net",
            "duration": 200,
        },
        {
            "artist": "Artist",
            "id": "good",
            "isSync": False,
            "name": "Song",
            "source": "lrclib.net",
            "duration": 200,
        },
    ]
    get_fn = AsyncMock(return_value="[00:01.00]La la la")

    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: AsyncMock(return_value=search_result)}),
        patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: get_fn}),
    ):
        r = client.get(
            "/lyrics/auto",
            params={
                "name": "Song",
                "artist": "Artist",
                "duration": 200,
                "sources": "lrclib.net",
            },
        )

    assert r.status_code == 200
    assert r.json()["id"] == "good"
    get_fn.assert_awaited_once_with("good")


def test_auto_prefers_the_candidate_whose_length_fits(client):
    search_result = [
        {
            "artist": "Artist",
            "id": "radio-edit",
            "isSync": True,
            "name": "Song",
            "source": "lrclib.net",
            "duration": 180,
        },
        {
            "artist": "Artist",
            "id": "album",
            "isSync": True,
            "name": "Song",
            "source": "lrclib.net",
            "duration": 245,
        },
    ]
    get_fn = AsyncMock(return_value="[00:01.00]La la la")

    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: AsyncMock(return_value=search_result)}),
        patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: get_fn}),
    ):
        r = client.get(
            "/lyrics/auto",
            params={
                "name": "Song",
                "artist": "Artist",
                "duration": 244,
                "sources": "lrclib.net",
            },
        )

    assert r.json()["id"] == "album"


@pytest.mark.parametrize("exact", [False, True], ids=["by name", "by ISRC"])
def test_auto_takes_no_other_version_even_if_there_is_nothing_else(client, exact):
    async def found(params):
        return [
            {
                "artist": "Artist",
                "id": "live",
                "isSync": True,
                "name": "Song",
                "source": "lrclib.net",
                "duration": 300,
                "score": 0,
                "_lyrics": "[00:01.00]live",
                "_exact": exact,
            }
        ]

    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: found}):
        params = {"name": "Song", "artist": "Artist", "sources": "lrclib.net"}
        assert client.get("/lyrics/auto", params={**params, "duration": 200}).json() is None
        # It is still there to be picked, and taken where its length fits.
        listed = client.get("/lyrics/search", params={**params, "duration": 200}).json()
        assert [item["id"] for item in listed["lrclib.net"]] == ["live"]
        assert client.get("/lyrics/auto", params={**params, "duration": 300}).json()["id"] == "live"


def test_auto_passes_over_a_result_that_is_only_credits(client):
    """A match can be the right song and still have no usable words —
    NetEase answers with just the songwriter for tracks it has no lyrics
    for. The next candidate gets a turn instead."""
    search_result = [
        {
            "artist": "Artist",
            "id": "credits-only",
            "isSync": True,
            "name": "Song",
            "source": "lrclib.net",
            "duration": 200,
        },
        {
            "artist": "Artist",
            "id": "real",
            "isSync": True,
            "name": "Song",
            "source": "lrclib.net",
            "duration": 200,
        },
    ]
    bodies = {
        "credits-only": "[00:00.00-1] 作词 : Someone\n[00:00.00-1] 作曲 : Someone",
        "real": "[00:12.00] Actual words",
    }
    get_fn = AsyncMock(side_effect=lambda song_id: bodies[song_id])

    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: AsyncMock(return_value=search_result)}),
        patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: get_fn}),
    ):
        r = client.get(
            "/lyrics/auto",
            params={"name": "Song", "artist": "Artist", "duration": 200, "sources": "lrclib.net"},
        )

    assert r.json()["id"] == "real"


def test_auto_does_not_fetch_what_the_search_says_has_no_lyrics(client):
    search_result = [
        {
            "artist": "Artist",
            "id": str(i),
            "isSync": False,
            "name": "Song",
            "source": "lrclib.net",
            "_lyrics": None,
        }
        for i in range(3)
    ]
    get_fn = AsyncMock(return_value=None)
    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: AsyncMock(return_value=search_result)}),
        patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: get_fn}),
    ):
        r = client.get(
            "/lyrics/auto",
            params={"name": "Song", "artist": "Artist", "sources": "lrclib.net"},
        )

    assert r.json() is None
    get_fn.assert_not_awaited()


def test_auto_returns_nothing_when_every_candidate_is_only_credits(client):
    search_result = [
        {
            "artist": "Artist",
            "id": "credits-only",
            "isSync": True,
            "name": "Song",
            "source": "lrclib.net",
        }
    ]
    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: AsyncMock(return_value=search_result)}),
        patch.dict(
            GET_FETCHERS,
            {LyricSource.LRCLIB: AsyncMock(return_value="[00:00.00] 作词 : Someone")},
        ),
    ):
        r = client.get(
            "/lyrics/auto",
            params={"name": "Song", "artist": "Artist", "sources": "lrclib.net"},
        )

    # Better than two names presented as the song's words.
    assert r.json() is None


def test_auto_refuses_a_close_title_by_a_different_artist(client):
    """The general threshold is lenient enough for "Drowning in Beauty" by
    Massappeals to match Amanda Palmer's "Drowning in the Sound" — those
    two names score 0.50 against each other. Lyrics by the wrong artist are
    the wrong song's words however close the title reads."""
    search_result = [
        {
            "artist": "Amanda Palmer",
            "id": "wrong-artist",
            "isSync": True,
            "name": "Drowning in the Sound",
            "source": "NetEase",
        }
    ]
    get_fn = AsyncMock(return_value="[00:14.09] You worship the sun")

    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.NETEASE: AsyncMock(return_value=search_result)}),
        patch.dict(GET_FETCHERS, {LyricSource.NETEASE: get_fn}),
    ):
        r = client.get(
            "/lyrics/auto",
            params={"name": "Drowning in Beauty", "artist": "Massappeals", "sources": "NetEase"},
        )

    assert r.json() is None
    get_fn.assert_not_awaited()


def test_auto_skips_a_source_whose_search_fails(client):
    """One provider erroring must not abort the whole /auto lookup — the
    others still get a chance."""
    failing = AsyncMock(side_effect=RuntimeError("provider down"))
    good_result = [
        {"artist": "Artist", "id": "42", "isSync": True, "name": "Song", "source": "NetEase"}
    ]
    with (
        patch.dict(
            SEARCH_FETCHERS,
            {
                LyricSource.LRCLIB: failing,
                LyricSource.NETEASE: AsyncMock(return_value=good_result),
            },
        ),
        patch.dict(
            GET_FETCHERS,
            {LyricSource.NETEASE: AsyncMock(return_value="[00:01.00]La la la")},
        ),
    ):
        r = client.get(
            "/lyrics/auto",
            params={"name": "Song", "artist": "Artist", "sources": "lrclib.net,NetEase"},
        )

    assert r.json()["lyrics"] == "[00:01.00]La la la"


def test_auto_reports_a_failed_fetch_of_the_winning_match_as_unavailable(client, caplog):
    search_result = [
        {"artist": "Artist", "id": "42", "isSync": True, "name": "Song", "source": "lrclib.net"}
    ]
    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: AsyncMock(return_value=search_result)}),
        patch.dict(
            GET_FETCHERS, {LyricSource.LRCLIB: AsyncMock(side_effect=RuntimeError("timeout"))}
        ),
        caplog.at_level(logging.WARNING, logger="connect.lyrics"),
    ):
        r = client.get(
            "/lyrics/auto",
            params={"name": "Song", "artist": "Artist", "sources": "lrclib.net"},
        )

    # A match was found and its lyrics could not be fetched — that is a
    # failure to ask, not a song without lyrics.
    assert r.status_code == 503
    assert "timeout" in caplog.text


def test_auto_returns_none_when_the_matched_source_has_no_lyrics_body(client):
    """A real match, but the actual lyrics-by-id fetch comes back empty —
    distinct from the fetch raising (covered above)."""
    search_result = [
        {"artist": "Artist", "id": "42", "isSync": True, "name": "Song", "source": "lrclib.net"}
    ]
    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: AsyncMock(return_value=search_result)}),
        patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: AsyncMock(return_value=None)}),
    ):
        r = client.get(
            "/lyrics/auto",
            params={"name": "Song", "artist": "Artist", "sources": "lrclib.net"},
        )

    assert r.json() is None


# ── /lyrics/by-remote-id ──────────────────────────────────────────────────


def test_by_remote_id_returns_lyrics(client):
    get_fn = AsyncMock(return_value="[00:01.00]La la la")
    with patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: get_fn}):
        r = client.get("/lyrics/by-remote-id", params={"source": "lrclib.net", "id": "42"})

    assert r.status_code == 200
    assert r.json() == "[00:01.00]La la la"
    get_fn.assert_awaited_once_with("42")


def test_by_remote_id_returns_none_for_unknown_source(client):
    r = client.get("/lyrics/by-remote-id", params={"source": "Genius", "id": "42"})
    assert r.status_code == 200
    assert r.json() is None


def test_by_remote_id_reports_a_failed_fetch_as_unavailable(client, caplog):
    # Picking a candidate by hand and having the fetch fail must not be
    # recorded as "this song has no lyrics" — that is what the frontend
    # would store for a 200 answering null.
    with (
        patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: AsyncMock(side_effect=RuntimeError("boom"))}),
        caplog.at_level(logging.WARNING, logger="connect.lyrics"),
    ):
        r = client.get("/lyrics/by-remote-id", params={"source": "lrclib.net", "id": "42"})

    assert r.status_code == 503
    assert "boom" in caplog.text


# ── Caching ───────────────────────────────────────────────────────────────


def test_auto_answers_a_repeat_lookup_without_asking_the_providers(client):
    # The point of the cache: every lookup here is up to three searches plus
    # a fetch against third-party services, carrying this deployment's
    # listening habits off it. A second device asking for the same song must
    # not repeat that.
    search = AsyncMock(
        return_value=[
            {"artist": "Artist", "id": "1", "isSync": True, "name": "Song", "source": "lrclib.net"}
        ]
    )
    fetch = AsyncMock(return_value="[00:01.00] a line")
    params = {"name": "Song", "artist": "Artist", "sources": "lrclib.net"}

    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: search}),
        patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: fetch}),
    ):
        first = client.get("/lyrics/auto", params=params)
        second = client.get("/lyrics/auto", params=params)

    assert first.json() == second.json()
    assert first.json()["lyrics"] == "[00:01.00] a line"
    assert search.await_count == 1
    assert fetch.await_count == 1


def test_auto_remembers_that_a_song_has_no_lyrics(client):
    # A song nothing has is by far the most repeated lookup there is - it
    # comes back around on every replay.
    search = AsyncMock(return_value=[])
    params = {"name": "Obscure", "artist": "Nobody", "sources": "lrclib.net"}

    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: search}):
        assert client.get("/lyrics/auto", params=params).json() is None
        assert client.get("/lyrics/auto", params=params).json() is None

    assert search.await_count == 1


def test_auto_does_not_remember_nothing_found_while_a_provider_was_down(client):
    # "No lyrics" produced while a provider was unreachable says nothing
    # about the song - remembering it would blank the lyrics for a day over
    # one bad moment. It is reported as unavailable rather than as a miss,
    # and asked again next time.
    failing = AsyncMock(side_effect=RuntimeError("provider down"))
    params = {"name": "Song", "artist": "Artist", "sources": "lrclib.net"}

    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: failing}):
        assert client.get("/lyrics/auto", params=params).status_code == 503
        assert client.get("/lyrics/auto", params=params).status_code == 503

    assert failing.await_count == 2


def test_auto_keeps_a_hit_even_when_another_provider_failed(client):
    # A provider that could not be reached cannot make the lyrics that were
    # found any less correct.
    found = AsyncMock(
        return_value=[
            {"artist": "Artist", "id": "1", "isSync": True, "name": "Song", "source": "lrclib.net"}
        ]
    )
    failing = AsyncMock(side_effect=RuntimeError("provider down"))
    fetch = AsyncMock(return_value=_TIMED)
    params = {"name": "Song", "artist": "Artist", "sources": "lrclib.net,NetEase"}

    with (
        patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: found, LyricSource.NETEASE: failing}),
        patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: fetch}),
    ):
        assert client.get("/lyrics/auto", params=params).json()["lyrics"] == _CLEAN
        assert client.get("/lyrics/auto", params=params).json()["lyrics"] == _CLEAN

    assert found.await_count == 1


def test_a_different_set_of_providers_is_a_different_lookup(client):
    # Asking lrclib alone and asking it together with NetEase are different
    # questions - the frontend changes that set from Settings, and the
    # answer legitimately differs.
    search = AsyncMock(return_value=[])

    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: search, LyricSource.NETEASE: search}):
        client.get("/lyrics/auto", params={"name": "Song", "sources": "lrclib.net"})
        client.get("/lyrics/auto", params={"name": "Song", "sources": "lrclib.net,NetEase"})

    # Once for the first lookup, twice more for the second's two providers.
    assert search.await_count == 3


def test_search_does_not_remember_a_partial_answer(client):
    # Whatever the reachable providers returned is fine to show now, but
    # keeping it would hide the missing provider's results for as long as
    # the entry lives.
    found = AsyncMock(
        return_value=[{"id": "1", "name": "Song", "source": "lrclib.net", "_lyrics": "a line"}]
    )
    failing = AsyncMock(side_effect=RuntimeError("provider down"))
    params = {"name": "Song", "sources": "lrclib.net,NetEase"}

    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: found, LyricSource.NETEASE: failing}):
        client.get("/lyrics/search", params=params)
        client.get("/lyrics/search", params=params)

    assert found.await_count == 2


def test_by_remote_id_is_cached_but_a_failed_fetch_is_not(client):
    fetch = AsyncMock(return_value="[00:01.00] a line")
    with patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: fetch}):
        client.get("/lyrics/by-remote-id", params={"source": "lrclib.net", "id": "1"})
        client.get("/lyrics/by-remote-id", params={"source": "lrclib.net", "id": "1"})
    assert fetch.await_count == 1

    failing = AsyncMock(side_effect=RuntimeError("provider down"))
    with patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: failing}):
        client.get("/lyrics/by-remote-id", params={"source": "lrclib.net", "id": "2"})
        client.get("/lyrics/by-remote-id", params={"source": "lrclib.net", "id": "2"})
    assert failing.await_count == 2


def test_the_cache_gives_up_its_least_recently_used_entry(client, monkeypatch):
    monkeypatch.setattr(lyrics_lookup, "_CACHE_MAX_BYTES", 200)
    fetch = AsyncMock(return_value="x" * 100)

    with patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: fetch}):
        for remote_id in ["a", "b", "c"]:
            client.get("/lyrics/by-remote-id", params={"source": "lrclib.net", "id": remote_id})
        assert fetch.await_count == 3

        # "c" is the newest thing there is; "a" was pushed out.
        client.get("/lyrics/by-remote-id", params={"source": "lrclib.net", "id": "c"})
        assert fetch.await_count == 3
        client.get("/lyrics/by-remote-id", params={"source": "lrclib.net", "id": "a"})
        assert fetch.await_count == 4


def test_a_cache_of_nothing_but_misses_is_still_bounded(client, monkeypatch):
    # A remembered "this song has no lyrics" is four bytes of answer against
    # a key carrying the whole song's metadata, so an entry has to be
    # charged for both - otherwise a library full of songs nothing has
    # grows the cache without limit whatever the budget says.
    monkeypatch.setattr(lyrics_lookup, "_CACHE_MAX_BYTES", 400)
    search = AsyncMock(return_value=[])

    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: search}):
        for i in range(20):
            client.get("/lyrics/auto", params={"name": f"Song {i}", "sources": "lrclib.net"})

    assert lyrics_lookup._cache_bytes <= 400
    assert len(lyrics_lookup._cache) < 20


def test_an_answer_is_forgotten_once_its_time_is_up(client):
    # Set the expiry back by hand rather than moving the process clock: the
    # event loop reads the same clock, and winding it forward under a
    # running one is a good way to get a flaky test instead of a failing one.
    search = AsyncMock(return_value=[])
    params = {"name": "Song", "artist": "Artist", "sources": "lrclib.net"}

    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCLIB: search}):
        client.get("/lyrics/auto", params=params)
        assert search.await_count == 1

        for key, (_expires, value) in list(lyrics_lookup._cache.items()):
            lyrics_lookup._cache[key] = (time.monotonic() - 1, value)

        client.get("/lyrics/auto", params=params)

    assert search.await_count == 2


def test_a_found_answer_outlives_a_miss(client):
    # Lyrics that exist do not stop existing; a song nothing has today may
    # well be added tomorrow.
    assert lyrics_lookup._CACHE_TTL > lyrics_lookup._NEGATIVE_CACHE_TTL


# ── Where a song's singing starts (DJ mixes) ──────────────────────────────


def _found(lyrics: str) -> AsyncMock:
    return AsyncMock(
        return_value=[
            {
                "id": "1",
                "name": "Song",
                "artist": "Artist",
                "source": "lrclib.net",
                "_lyrics": lyrics,
            }
        ]
    )


@pytest.mark.parametrize(
    ("lyrics", "starts"),
    [
        ("[00:00.50]\n[00:12.30] First line\n[00:15.00] Second", 12.3),
        ("First line\nSecond line", None),  # not synced: no time to end on
    ],
)
async def test_first_sung_line_is_where_the_first_synced_words_are(lyrics, starts):
    others = {source: AsyncMock(return_value=None) for source in ACTIVE_SOURCES}
    with patch.dict(SEARCH_FETCHERS, {**others, LyricSource.LRCLIB: _found(lyrics)}):
        item = MixItem("s", 0, duration=200.0, artist="Artist", title="Song")
        assert await lyrics_lookup.first_sung_line(item, list(ACTIVE_SOURCES)) == starts


async def test_first_sung_line_asks_nobody_without_artist_and_title():
    fetch = AsyncMock(return_value=None)
    with patch.dict(SEARCH_FETCHERS, {source: fetch for source in ACTIVE_SOURCES}):
        item = MixItem("s", 0, title="Song")
        assert await lyrics_lookup.first_sung_line(item, list(ACTIVE_SOURCES)) is None
    fetch.assert_not_awaited()


# ── Party fallback and the lookup underneath ────────────────────────────────


@pytest.mark.parametrize(
    ("found", "expected"),
    [
        (
            {"lyrics": "[00:01.00] Hello", "source": "NetEase", "id": "1"},
            {
                "synced": True,
                "lines": [{"time": 1.0, "text": "Hello"}],
                "sheet": {"source": "NetEase", "id": "1"},
            },
        ),
        ({"lyrics": "   "}, None),
        (None, None),
    ],
)
async def test_the_party_fallback_hands_out_lines_or_nothing(found, expected):
    with patch.object(lyrics_lookup, "auto", AsyncMock(return_value=found)):
        got = await lyrics_lookup.auto_for_party(
            {"title": "Song", "artist": "Artist"}, list(ACTIVE_SOURCES)
        )
    assert got == expected


async def test_apps_get_nothing_where_no_lyrics_were_picked():
    found = AsyncMock(return_value={"synced": True, "lines": [], "sheet": None})
    song = {"title": "Song", "artist": "Artist"}
    sheet = {"source": "none", "id": "none", "picked": True}
    with patch.object(lyrics_lookup, "auto_for_party", found):
        assert await lyrics_lookup.lyrics_for_apps(sheet, song, list(ACTIVE_SOURCES)) is None
        found.assert_not_awaited()
        assert await lyrics_lookup.lyrics_for_apps(
            {**sheet, "picked": False}, song, list(ACTIVE_SOURCES)
        )


async def test_a_song_asked_for_without_its_isrc_does_not_hide_what_that_finds():
    hit = {"artist": "Artist", "id": "US1", "isSync": True, "name": "Song", "duration": 200}
    hit |= {"source": "lrc.red", "_lyrics": "[00:01.00]hi", "_exact": True}
    search = AsyncMock(side_effect=lambda params: [hit] if params.get("isrc") else None)
    song = {"title": "Song", "artist": "Artist", "duration": 200}
    sources = [LyricSource.LRCRED]
    with patch.dict(SEARCH_FETCHERS, {LyricSource.LRCRED: search}):
        assert await lyrics_lookup.auto_for_party(song, sources) is None
        assert await lyrics_lookup.auto_for_party({**song, "isrc": ["US1"]}, sources)
        # And the other way round it is shared.
        assert await lyrics_lookup.auto_for_party(song, sources)
    assert search.await_count == 2


def _times(sheet: str) -> list[str]:
    return [line[:11] for line in sheet.splitlines()]


def test_a_pause_waits_for_every_line_still_running():
    lines = [(10_000, 15_000, [(10_000, "one")]), (14_000, 20_000, [(14_000, "two")])]
    sheet = with_timed_words("[00:10.00]one\n[00:13.00]\n[00:14.00]two", lines)
    assert _times(sheet) == ["[00:10.000]", "[00:14.000]", "[00:20.000]"]


@pytest.mark.parametrize(
    ("text", "words", "spaced"),
    [
        ("I don\u2019t know", ["I", "don't", "know"], "I don\u2019t know"),
        ("I do not know", ["I", "dunno"], "I dunno"),
        ("I don't", ["I ", "dunno"], "I dunno"),
        ("\u6211\u4e0d\u77e5\u9053", ["\u6211", "\u77e5", "\u4e0d"], "\u6211\u77e5\u4e0d"),
    ],
)
def test_words_that_are_not_quite_the_lines_keep_their_spaces(text, words, spaced):
    found = spaced_as_in(text, list(enumerate(words)))
    assert "".join(word for _, word in found).strip() == spaced


async def test_a_lookup_that_breaks_is_unavailable_and_asked_again_next_time():
    produce = AsyncMock(side_effect=[RuntimeError("parser crashed"), ({"lyrics": "x"}, True)])
    key = ("auto", "song-that-breaks")
    first = await lyrics_lookup._lookup(key, produce)
    assert first is lyrics_lookup.UNAVAILABLE
    assert await lyrics_lookup._lookup(key, produce) == {"lyrics": "x"}
    assert produce.await_count == 2


# ── The timing of single words ─────────────────────────────────────────────

_TIMED = "[00:06.05]<00:06.05>Hello, <00:08.90>it's <00:09.24>me <00:10.34>\n[00:12.00]One\n[00:15.00]Two"
_CLEAN = "[00:06.05]Hello, it's me\n[00:12.00]One\n[00:15.00]Two"
_LINES_ONLY = "[00:06.00]Hello, it's me\n[00:09.00]A line more\n[00:12.20]one!\n[00:15.00]Two"


@pytest.mark.parametrize(
    ("sheet", "expected"),
    [
        (_TIMED, True),
        (_CLEAN, False),
        ("[00:06.05]<00:06.05>Hello, it's me <00:10.34>", False),
        ("[00:06.05]<00:06.05>\n[00:07.05]<00:07.05>", False),
        ("I <3 you <3", False),
        (None, False),
    ],
)
def test_has_word_timing_needs_two_timed_words_in_a_line(sheet, expected):
    assert has_word_timing(sheet) is expected


def test_has_word_timing_is_quick_with_an_endless_line():
    # From outside, and read on the event loop: seconds here held up a cast.
    sheet = "[00:01.00]<00:01.00>" + "a " * 100_000
    started = time.perf_counter()
    assert not has_word_timing(sheet)
    assert time.perf_counter() - started < 1


def test_without_word_timing_leaves_an_ordinary_sheet_exactly_as_it_is():
    sheet = " I <3 you \r\n[00:01.00] padded "
    assert without_word_timing(sheet) == sheet


def test_words_are_never_read_from_the_marks():
    assert parse_lyrics(_TIMED) == parse_lyrics(_CLEAN)
    assert not has_sung_lines("[00:06.05]<00:06.05> <00:10.34>")


def _hit(source: str, **fields) -> dict:
    synced = None if source == "lrc.red" else True
    return {
        "artist": "Artist",
        "id": source,
        "isSync": synced,
        "name": "Song",
        "source": source,
        "duration": 200,
        **fields,
    }


class TestWordTiming:
    """/auto with lrclib's match in front and lrc.red beside it."""

    @pytest.fixture
    def providers(self):
        """The hits either one finds, and the mocks they are asked through."""
        hits = {
            LyricSource.LRCLIB: [_hit("lrclib.net", _lyrics=_LINES_ONLY)],
            LyricSource.LRCRED: [_hit("lrc.red")],
        }
        search = {source: AsyncMock(return_value=found) for source, found in hits.items()}
        fetch = AsyncMock(return_value=_TIMED)
        with (
            patch.dict(SEARCH_FETCHERS, search),
            patch.dict(GET_FETCHERS, {LyricSource.LRCRED: fetch}),
        ):
            yield {"hits": hits, "search": search, "fetch": fetch}

    @staticmethod
    def _auto(client, **params) -> dict:
        song = {"name": "Song", "artist": "Artist", "duration": 200}
        return client.get(
            "/lyrics/auto", params={**song, "sources": "lrclib.net,lrc.red", **params}
        ).json()

    def test_an_equally_good_sheet_with_timed_words_wins(self, client, providers):
        found = self._auto(client, words=True)
        assert (found["source"], found["lyrics"]) == ("lrc.red", _TIMED)

    def test_only_for_whoever_asked_for_words(self, client, providers):
        found = self._auto(client)
        assert (found["source"], found["lyrics"]) == ("lrclib.net", _LINES_ONLY)
        providers["fetch"].assert_not_awaited()

    def test_asking_both_ways_searches_the_providers_once(self, client, providers):
        for words in (False, True, False, True):
            assert has_word_timing(self._auto(client, words=words)["lyrics"]) is words
        assert [m.await_count for m in providers["search"].values()] == [1, 1]
        providers["fetch"].assert_awaited_once()

    def test_the_best_match_itself_keeps_its_marks_only_on_request(self, client, providers):
        providers["hits"][LyricSource.LRCLIB].clear()
        assert self._auto(client)["lyrics"] == _CLEAN
        assert self._auto(client, words=True)["lyrics"] == _TIMED
        providers["fetch"].assert_awaited_once()

    @pytest.mark.parametrize(
        "worse",
        [
            {"duration": 230},
            {"duration": None},
            {"name": "Another one"},
            {"artist": "Somebody else"},
        ],
    )
    def test_a_worse_match_does_not_win_by_its_words(self, client, providers, worse):
        providers["hits"][LyricSource.LRCRED][0].update(worse)
        assert self._auto(client, words=True)["source"] == "lrclib.net"
        providers["fetch"].assert_not_awaited()

    @pytest.mark.parametrize("as_named", [{"name": "Song!"}, {"artist": "Artiste"}])
    def test_the_lines_decide_rather_than_how_the_title_is_written(
        self, client, providers, as_named
    ):
        providers["hits"][LyricSource.LRCRED][0].update(as_named)
        assert self._auto(client, words=True)["source"] == "lrc.red"

    def test_the_second_hit_may_be_the_one_with_word_times(self, client, providers):
        providers["hits"][LyricSource.LRCRED][:] = [
            _hit("lrc.red", id="lines", _lyrics=_CLEAN),
            _hit("lrc.red", id="words", _lyrics=_TIMED),
        ]
        assert self._auto(client, words=True)["id"] == "words"
        assert self._instead(client, _LINES_ONLY).json()["id"] == "words"

    def test_word_times_are_looked_for_again_after_an_outage(self, client, providers):
        search = providers["search"][LyricSource.LRCRED]
        search.side_effect = OSError("down")
        assert self._auto(client, words=True)["source"] == "lrclib.net"
        search.side_effect = None
        assert self._auto(client, words=True)["source"] == "lrc.red"

    @pytest.mark.parametrize(
        "answer",
        [{"return_value": _CLEAN}, {"return_value": None}, {"side_effect": OSError("down")}],
    )
    def test_the_best_match_stands_where_the_other_has_no_words(self, client, providers, answer):
        providers["fetch"].configure_mock(**answer)
        found = self._auto(client, words=True)
        assert (found["source"], found["lyrics"]) == ("lrclib.net", _LINES_ONLY)

    @pytest.mark.parametrize(
        "lines",
        [
            pytest.param(_LINES_ONLY.replace("[00:", "[01:"), id="another version"),
            pytest.param("[00:06.00]Hallo\n[00:12.00]Eins\n[00:15.00]Zwei", id="other words"),
        ],
    )
    def test_words_timed_for_something_else_are_not_taken(self, client, providers, lines):
        providers["hits"][LyricSource.LRCLIB][0]["_lyrics"] = lines
        assert self._auto(client, words=True)["source"] == "lrclib.net"
        providers["fetch"].assert_awaited_once()

    @pytest.mark.parametrize("down", ["search", "fetch"])
    def test_an_outage_is_told_from_there_being_no_word_times(self, client, providers, down):
        mock = providers[down]
        mock = mock[LyricSource.LRCRED] if down == "search" else mock
        mock.side_effect = OSError("down")
        assert self._auto(client, words=True)["wordsUnknown"] is True
        mock.side_effect = None
        providers["hits"][LyricSource.LRCRED].clear()
        reset_cache()
        assert self._auto(client, words=True)["wordsUnknown"] is False

    @staticmethod
    def _instead(client, theirs, **params):
        song = {"name": "Song", "artist": "Artist", "duration": 200, "source": "NetEase", "id": "7"}
        fetch = AsyncMock(**theirs) if isinstance(theirs, dict) else AsyncMock(return_value=theirs)
        with patch.dict(GET_FETCHERS, {LyricSource.NETEASE: fetch}):
            return client.get(
                "/lyrics/words-instead",
                params={**song, "sources": "lrclib.net,lrc.red", **params},
            )

    @pytest.mark.parametrize("best", [True, False])
    def test_a_sheet_somebody_has_gives_way_to_one_with_words(self, client, providers, best):
        """Whether or not that is today's best match anyway."""
        if best:
            providers["hits"][LyricSource.LRCLIB].clear()
        found = self._instead(client, _LINES_ONLY).json()
        assert (found["source"], found["lyrics"]) == ("lrc.red", _TIMED)

    @pytest.mark.parametrize(
        "theirs",
        [
            pytest.param(_LINES_ONLY.replace("[00:", "[01:"), id="another version"),
            pytest.param("Just other words", id="without times, another song"),
            pytest.param(None, id="gone"),
        ],
    )
    def test_a_sheet_somebody_has_is_the_one_compared(self, client, providers, theirs):
        assert self._instead(client, theirs).json() is None

    @pytest.mark.parametrize("words", [True, False])
    def test_a_sheet_without_times_gives_way_to_any_that_has_them(self, client, providers, words):
        if not words:
            providers["hits"][LyricSource.LRCRED].clear()
        plain = "Hello, it's me\nA line more\nOne\nTwo"
        found = self._instead(client, plain).json()
        assert found["lyrics"] == (_TIMED if words else _LINES_ONLY)

    def test_lines_give_way_to_words_only(self, client, providers):
        providers["hits"][LyricSource.LRCRED].clear()
        assert self._instead(client, _LINES_ONLY).json() is None

    @pytest.mark.parametrize("best", [True, False])
    def test_a_length_not_known_to_fit_replaces_nothing(self, client, providers, best):
        for found in providers["hits"].values():
            found[0]["duration"] = None
        if best:
            providers["hits"][LyricSource.LRCLIB].clear()
        assert self._instead(client, _LINES_ONLY).json() is None

    @pytest.mark.parametrize("down", ["search", "fetch", "theirs"])
    def test_an_outage_leaves_open_whether_a_sheet_gives_way(self, client, providers, down):
        theirs = _LINES_ONLY
        if down == "theirs":
            theirs = {"side_effect": OSError("down")}
        elif down == "fetch":
            providers["fetch"].side_effect = OSError("down")
        else:
            providers["search"][LyricSource.LRCRED].side_effect = OSError("down")
        assert self._instead(client, theirs).status_code == 503

    def test_a_sheet_that_came_with_the_search_is_not_fetched(self, client, providers):
        providers["hits"][LyricSource.LRCRED][0]["_lyrics"] = _TIMED
        assert self._auto(client, words=True)["lyrics"] == _TIMED
        providers["fetch"].assert_not_awaited()

    def test_a_sheet_by_its_id_has_marks_only_on_request(self, client, providers):
        params = {"source": "lrc.red", "id": "X"}
        assert client.get("/lyrics/by-remote-id", params=params).json() == _CLEAN
        timed = client.get("/lyrics/by-remote-id", params={**params, "words": True})
        assert timed.json() == _TIMED
        providers["fetch"].assert_awaited_once()

    def test_the_search_says_which_candidates_time_their_words(self, client, providers):
        found = client.get(
            "/lyrics/search", params={"name": "Song", "sources": "lrclib.net,lrc.red"}
        ).json()
        assert found["lrclib.net"][0]["hasWords"] is False
        assert found["lrc.red"][0]["hasWords"] is True
        assert "_lyrics" not in found["lrc.red"][0]

    async def test_internal_users_see_no_marks(self, providers):
        providers["hits"][LyricSource.LRCLIB].clear()
        sources = [LyricSource.LRCRED]
        lines = parse_lyrics(_CLEAN)[1]
        song = {"title": "Song", "artist": "Artist", "duration": 200}
        assert (await lyrics_lookup.auto_for_party(song, sources))["lines"] == lines
        sheet = {"source": "lrc.red", "id": "X", "picked": True}
        assert (await lyrics_lookup.sheet_for_apps(sheet, sources))["lines"] == lines


class TestWhoseWordTimes:
    """Several sources time the words of a song."""

    @pytest.fixture
    def ask(self, client):
        def run(path="auto", best=_LINES_ONLY, **sheets) -> dict:
            names = {"red": "lrc.red", "netease": "NetEase", "lastwave": "Lastwave"}
            hits = {LyricSource.LRCLIB: [_hit("lrclib.net", _lyrics=best)]}
            if "lrclib" in sheets:
                second = _hit("lrclib.net", id="second", _lyrics=sheets.pop("lrclib"))
                hits[LyricSource.LRCLIB].append(second)
            for name, sheet in sheets.items():
                source = LyricSource(names[name])
                hits[source] = [_hit(source.value, isSync=None, _lyrics=sheet)]
            search = {s: AsyncMock(return_value=hits.get(s)) for s in SEARCH_FETCHERS}
            own = AsyncMock(return_value=best)
            with (
                patch.dict(SEARCH_FETCHERS, search),
                patch.dict(GET_FETCHERS, {LyricSource.LRCLIB: own}),
            ):
                return client.get(
                    f"/lyrics/{path}",
                    params={
                        "name": "Song",
                        "artist": "Artist",
                        "duration": 200,
                        "words": True,
                        "source": "lrclib.net",
                        "id": "lrclib.net",
                    },
                ).json()

        return run

    OFF = _TIMED.replace("[00:", "[01:").replace("<00:", "<01:")

    @pytest.mark.parametrize("best", [_LINES_ONLY, _TIMED])
    def test_the_most_precise_source_wins(self, ask, best):
        every = {"red": _TIMED, "netease": _TIMED, "lastwave": _TIMED, "lrclib": _TIMED}
        assert ask(best=best, **every)["source"] == "lrc.red"
        reset_cache()
        del every["red"]
        assert ask(best=best, **every)["source"] == "NetEase"

    def test_the_least_precise_is_better_than_none(self, ask):
        found = ask(red=_LINES_ONLY, lrclib=_TIMED)
        assert (found["id"], found["lyrics"]) == ("second", _TIMED)

    def test_the_best_match_keeps_its_own_when_no_better_one_fits(self, ask):
        assert ask(best=_TIMED, red=self.OFF)["source"] == "lrclib.net"
        reset_cache()
        assert ask("words-instead", best=_TIMED, red=self.OFF)["lyrics"] == _TIMED

    def test_two_that_agree_outvote_the_best_match(self, ask):
        found = ask(red=self.OFF, netease=self.OFF)
        assert (found["source"], found["lyrics"]) == ("lrc.red", self.OFF)

    def test_two_of_the_same_origin_do_not(self, ask):
        assert ask(lastwave=self.OFF, lrclib=self.OFF)["id"] == "lrclib.net"

    def test_a_sheet_that_has_words_by_now_is_the_one_to_take(self, ask):
        """By somebody who got it from a Beacon that did not read them."""
        found = ask("words-instead", best=_TIMED, lastwave=_TIMED)
        assert (found["source"], found["id"]) == ("lrclib.net", "lrclib.net")
        reset_cache()
        assert ask("words-instead", best=_TIMED, red=_TIMED)["source"] == "lrc.red"


class TestTimesBeforeNone:
    """lrclib has the song without times, NetEase does not say whether it has."""

    PLAIN = "Hello, it's me\nA line more\nOne\nTwo"

    @pytest.fixture
    def sheets(self):
        return {"n1": _LINES_ONLY}

    @pytest.fixture
    def auto(self, client, sheets):
        async def fetch(song_id: str) -> str | None:
            self.asked.append(song_id)
            if isinstance(sheets[song_id], Exception):
                raise sheets[song_id]
            return sheets[song_id]

        def run(*hits: dict, **plain) -> dict:
            found = {
                LyricSource.LRCLIB: [
                    _hit("lrclib.net", **{"isSync": False, "_lyrics": self.PLAIN, **plain})
                ],
                LyricSource.NETEASE: [_hit("NetEase", **{"isSync": None, **hit}) for hit in hits],
            }
            search = {source: AsyncMock(return_value=found[source]) for source in found}
            with (
                patch.dict(SEARCH_FETCHERS, search),
                patch.dict(GET_FETCHERS, {LyricSource.NETEASE: fetch}),
            ):
                return client.get(
                    "/lyrics/auto",
                    params={
                        "name": "Song",
                        "artist": "Artist",
                        "duration": 200,
                        "sources": "lrclib.net,NetEase",
                        "words": True,
                    },
                ).json()

        self.asked: list[str] = []
        return run

    def test_one_that_turns_out_timed_wins(self, auto):
        assert auto({"id": "n1"})["lyrics"] == _LINES_ONLY

    def test_it_is_looked_for_past_one_that_is_not(self, auto, sheets):
        sheets.update(n0="Hello", n2=None)
        assert auto({"id": "n0"}, {"id": "n2"}, {"id": "n1"})["lyrics"] == _LINES_ONLY

    def test_without_any_the_best_match_stands(self, auto, sheets):
        sheets["n1"] = "Hello"
        found = auto({"id": "n1"})
        assert (found["source"], found["wordsUnknown"]) == ("lrclib.net", False)

    @pytest.mark.parametrize("duration", [260, None])
    def test_the_length_still_comes_first(self, auto, duration):
        assert auto({"id": "n1", "duration": duration})["source"] == "lrclib.net"
        assert self.asked == []

    @pytest.mark.parametrize(("same", "source"), [(True, "NetEase"), (False, "lrclib.net")])
    def test_a_title_less_close_has_to_have_the_same_lines(self, auto, sheets, same, source):
        if not same:
            sheets["n1"] = "[00:01.00]Quite\n[00:02.00]another\n[00:03.00]song"
        assert auto({"id": "n1", "name": "Song 2"})["source"] == source

    def test_an_outage_leaves_it_open(self, auto, sheets):
        sheets["n1"] = OSError("down")
        found = auto({"id": "n1"})
        assert (found["source"], found["wordsUnknown"]) == ("lrclib.net", True)
        sheets["n1"] = _LINES_ONLY
        assert auto({"id": "n1"})["source"] == "NetEase"

    def test_only_so_many_are_asked_for(self, auto, sheets):
        sheets.update({f"p{i}": "Hello" for i in range(9)})
        auto(*({"id": f"p{i}"} for i in range(9)))
        assert len(self.asked) == 5

    def test_nobody_is_asked_beside_one_with_times(self, auto):
        plain = {"isSync": True, "_lyrics": _LINES_ONLY}
        assert auto({"id": "n1", "_times_words": False}, **plain)["source"] == "lrclib.net"
        assert self.asked == []


# ── the corrections of a linked server (core/server_link.py) ──────────────


def test_a_pull_keeps_corrections_made_while_the_server_was_asked(monkeypatch):
    """The answer may be from before both the one sent meanwhile (s1) and the
    one made meanwhile (s2)."""
    link = {"url": "http://server", "key": "k", "pending_lyrics_offsets": {"s1": 1.0}}
    sheet = {"source": "NetEase", "id": "1"}

    def answer(*args, **kwargs):
        link["pending_lyrics_offsets"] = {"s2": 2.0}
        return {"offsets": {"s1": 9.0, "s2": 9.0, "s3": 3.0}, "sheets": {"s2": sheet, "s3": sheet}}

    monkeypatch.setattr(server_link, "_read", lambda: dict(link))
    monkeypatch.setattr(server_link, "_account_of", lambda link: "alice")
    monkeypatch.setattr(server_link, "_note_answered", lambda: None)
    monkeypatch.setattr(server_link, "_call", answer)

    offsets, sheets = server_link.pull_lyrics_offsets("alice")

    assert offsets == {"s1": 1.0, "s2": 2.0, "s3": 3.0}
    assert sheets == {"s3": sheet}
