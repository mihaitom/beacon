"""Tests for core/icy_metadata.py — reading a radio stream's ICY
"now playing" tag."""

import logging
from contextlib import asynccontextmanager
from unittest.mock import MagicMock, patch

import httpx
import pytest

import core.icy_metadata as icy_mod


def _icy_block(audio: bytes, title: str | None) -> bytes:
    """One metaint-sized chunk of audio, followed by its own metadata block
    - a length byte (in units of 16) and that many bytes of `StreamTitle=`
    text, padded with nulls to the next 16-byte boundary. `title=None`
    produces a zero-length block (no title change this tick), same as a
    real stream's silent majority of blocks."""
    if title is None:
        return audio + b"\x00"
    text = f"StreamTitle='{title}';".encode()
    padded_len = -(-len(text) // 16) * 16  # round up to the next multiple of 16
    return audio + bytes([padded_len // 16]) + text.ljust(padded_len, b"\x00")


def _mock_stream(headers: dict, chunks: list[bytes]):
    """Mocks _client.stream("GET", url, headers=...) — an async context
    manager yielding a response whose .aiter_bytes() streams `chunks`."""
    resp = MagicMock()
    resp.headers = headers
    resp.raise_for_status = MagicMock()

    async def aiter_bytes():
        for chunk in chunks:
            yield chunk

    resp.aiter_bytes = aiter_bytes

    @asynccontextmanager
    async def stream(method, url, headers=None):
        yield resp

    return stream


class TestIcyDemuxer:
    """IcyDemuxer is what _watch_once() now delegates to, and the only
    thing core/radio_relay.py's RadioRelay reuses from this module - these
    exercise the audio-byte return value directly, which _watch_once()
    itself never needed and so never had its own test coverage for."""

    def test_returns_the_audio_bytes_and_reports_the_title(self):
        metaint = 8
        block = icy_mod.IcyDemuxer(metaint, (titles := []).append)

        audio = block.feed(_icy_block(b"a" * metaint, "Artist - Track"))

        assert audio == b"a" * metaint
        assert titles == ["Artist - Track"]

    def test_holds_back_audio_until_a_split_metadata_block_completes(self):
        metaint = 8
        titles = []
        demuxer = icy_mod.IcyDemuxer(metaint, titles.append)
        whole = _icy_block(b"a" * metaint, "Artist - Track")
        first_half, second_half = whole[:10], whole[10:]

        audio_1 = demuxer.feed(first_half)
        assert titles == []  # metadata block not complete yet
        audio_2 = demuxer.feed(second_half)

        assert audio_1 + audio_2 == b"a" * metaint
        assert titles == ["Artist - Track"]

    def test_passes_through_audio_across_several_silent_blocks(self):
        metaint = 4
        demuxer = icy_mod.IcyDemuxer(metaint, lambda _: None)
        chunk = (
            _icy_block(b"a" * metaint, None)
            + _icy_block(b"b" * metaint, None)
            + _icy_block(b"c" * metaint, None)
        )

        audio = demuxer.feed(chunk)

        assert audio == b"aaaabbbbcccc"

    def test_never_calls_back_for_a_zero_length_metadata_block(self):
        metaint = 4
        demuxer = icy_mod.IcyDemuxer(metaint, (titles := []).append)

        demuxer.feed(_icy_block(b"x" * metaint, None))

        assert titles == []


class TestIcyMuxer:
    """The mirror image of IcyDemuxer, for routes/stream.py's own re-served
    radio endpoints — see IcyMuxer's own docstring for why this exists.
    Round-trips through IcyDemuxer/`_icy_block()` where useful, since that's
    the exact framing a real device (or this module's own demuxer) expects
    back out."""

    def test_no_title_known_yet_emits_zero_length_blocks(self):
        metaint = 4
        muxer = icy_mod.IcyMuxer(metaint, lambda: None)

        out = muxer.feed(b"a" * metaint)

        assert out == _icy_block(b"a" * metaint, None)

    def test_emits_a_real_block_for_the_current_title(self):
        metaint = 8
        muxer = icy_mod.IcyMuxer(metaint, lambda: "Artist - Track")

        out = muxer.feed(b"a" * metaint)

        assert out == _icy_block(b"a" * metaint, "Artist - Track")

    def test_does_not_repeat_an_unchanged_title(self):
        """Same convention a real station follows and IcyDemuxer.feed()
        already expects on the way in: a block is only a real StreamTitle
        payload the tick the title *changes*, zero-length every other
        tick — repeating the full payload every block would work too, but
        the whole point of the convention is not paying for that."""
        metaint = 4
        muxer = icy_mod.IcyMuxer(metaint, lambda: "Artist - Track")

        first = muxer.feed(b"a" * metaint)
        second = muxer.feed(b"b" * metaint)

        assert first == _icy_block(b"a" * metaint, "Artist - Track")
        assert second == _icy_block(b"b" * metaint, None)

    def test_a_later_title_change_is_picked_up(self):
        metaint = 4
        titles = iter(["First Title", "First Title", "Second Title"])
        muxer = icy_mod.IcyMuxer(metaint, lambda: next(titles))

        blocks = [muxer.feed(b"a" * metaint) for _ in range(3)]

        assert blocks[0] == _icy_block(b"a" * metaint, "First Title")
        assert blocks[1] == _icy_block(b"a" * metaint, None)
        assert blocks[2] == _icy_block(b"a" * metaint, "Second Title")

    def test_boundaries_do_not_need_to_line_up_with_feed_calls(self):
        """Same reason IcyDemuxer.feed() buffers on the way in: a chunk
        from the relay's own fan-out (8KiB reads, core/radio_relay.py) has
        no reason to land exactly on a metaint boundary."""
        metaint = 6
        muxer = icy_mod.IcyMuxer(metaint, lambda: None)

        out = b"".join(muxer.feed(bytes([b])) for b in range(metaint * 2))

        assert out == _icy_block(bytes(range(metaint)), None) + _icy_block(
            bytes(range(metaint, metaint * 2)), None
        )

    def test_round_trips_through_icy_demuxer(self):
        """The actual contract: whatever this produces, a real device's own
        ICY parser (or this module's own IcyDemuxer, standing in for one)
        must be able to read straight back — audio bytes recovered exactly,
        and every title change reported once."""
        metaint = 5
        titles = iter(["Song A", "Song A", "Song B", "Song B"])
        muxer = icy_mod.IcyMuxer(metaint, lambda: next(titles))
        source = [b"12345", b"67890", b"abcde", b"fghij"]

        muxed = b"".join(muxer.feed(chunk) for chunk in source)

        demuxer = icy_mod.IcyDemuxer(metaint, (seen := []).append)
        audio = demuxer.feed(muxed)

        assert audio == b"".join(source)
        assert seen == ["Song A", "Song B"]

    def test_on_inject_fires_only_for_real_title_changes(self):
        """routes/stream.py's own record_injection() (and, downstream,
        routes/upnp.py's ICY round-trip measurement) only cares about real
        title changes — not the zero-length "nothing changed" blocks that
        make up the overwhelming majority of them."""
        metaint = 4
        titles = iter(["Song A", "Song A", "Song A", "Song B"])
        injected = []
        muxer = icy_mod.IcyMuxer(metaint, lambda: next(titles), injected.append)

        for _ in range(4):
            muxer.feed(b"a" * metaint)

        assert injected == ["Song A", "Song B"]

    def test_on_inject_is_never_called_for_a_none_title(self):
        metaint = 4
        muxer = icy_mod.IcyMuxer(metaint, lambda: None, (injected := []).append)

        muxer.feed(b"a" * metaint)

        assert injected == []

    def test_works_without_an_on_inject_callback(self):
        """The default (None) — most callers of IcyMuxer don't care about
        this at all, and omitting it must not raise."""
        metaint = 4
        muxer = icy_mod.IcyMuxer(metaint, lambda: "Title")

        out = muxer.feed(b"a" * metaint)

        assert out == _icy_block(b"a" * metaint, "Title")


class TestCleanStreamTitle:
    """Stations whose playout system stuffs its own bookkeeping through
    StreamTitle - see clean_stream_title()'s own comment for the live
    sample this is built from."""

    def test_pulls_the_track_out_of_the_iheart_attribute_run(self):
        title = (
            'Fun. - text="We Are Young" song_spot="M" MediaBaseId="1827386" '
            'itunesTrackId="0" amgTrackId="-1" amgArtistId="0" TAID="414211" '
            'TPID="16978031" cartcutId="0709588001"'
        )

        assert icy_mod.clean_stream_title(title) == "Fun. - We Are Young"

    def test_survives_a_truncated_final_attribute(self):
        """A block cannot exceed 4080 bytes (see clean_stream_title), so a
        long enough run has to be cut off mid-value. Not what the sampled
        station does - it sends 336 complete bytes - but nothing here needs
        the closing quote to be there."""
        title = (
            'Fun. - text="We Are Young" song_spot="M" '
            'amgArtworkURL="http://image.iheart.com/content/music/prod/WMG4/Thum'
        )

        assert icy_mod.clean_stream_title(title) == "Fun. - We Are Young"

    def test_reads_a_text_attribute_that_carries_the_whole_title(self):
        assert (
            icy_mod.clean_stream_title('text="Someone - Some Song" song_spot="M"')
            == "Someone - Some Song"
        )

    def test_drops_a_block_that_is_only_bookkeeping(self):
        """An ad break: tagged, but with no title in it at all. Empty means
        IcyDemuxer keeps the previous title on screen rather than showing a
        MediaBaseId."""
        assert icy_mod.clean_stream_title('song_spot="F" MediaBaseId="0"') == ""

    def test_leaves_an_ordinary_title_alone(self):
        # Including the two shapes that must not be mistaken for the run:
        # a hyphenated word, and a title with quotes of its own.
        assert icy_mod.clean_stream_title("Artist - Track") == "Artist - Track"
        assert icy_mod.clean_stream_title("ARD-Infosamstag") == "ARD-Infosamstag"
        assert (
            icy_mod.clean_stream_title('Weird Al - "Weird Al" Yankovic')
            == 'Weird Al - "Weird Al" Yankovic'
        )

    def test_the_demuxer_reports_the_cleaned_title(self):
        """The point of cleaning inside IcyDemuxer: every reader - the
        watch, the relay, and the title IcyMuxer mirrors back out to a
        device - gets the same cleaned text without doing it itself."""
        metaint = 8
        demuxer = icy_mod.IcyDemuxer(metaint, (titles := []).append)

        demuxer.feed(_icy_block(b"a" * metaint, 'Fun. - text="We Are Young" song_spot="M"'))

        assert titles == ["Fun. - We Are Young"]


class TestParseBitrate:
    def test_reads_a_plain_value(self):
        assert icy_mod.parse_bitrate("320") == 320

    def test_reads_the_first_of_a_multi_rate_header(self):
        """Some Shoutcast servers advertise every rate the stream is offered
        at; the first is the one this connection is receiving."""
        assert icy_mod.parse_bitrate("128,128,64") == 128

    def test_ignores_what_it_cannot_use(self):
        # This number goes straight in front of a listener, so anything
        # doubtful is better dropped than shown.
        assert icy_mod.parse_bitrate(None) is None
        assert icy_mod.parse_bitrate("") is None
        assert icy_mod.parse_bitrate("quite fast") is None
        assert icy_mod.parse_bitrate("0") is None
        assert icy_mod.parse_bitrate("999999") is None


class TestParseCodec:
    def test_names_the_families_a_station_actually_serves(self):
        assert icy_mod.parse_codec("audio/mpeg") == "MP3"
        assert icy_mod.parse_codec("audio/aacp") == "AAC"
        assert icy_mod.parse_codec("application/ogg") == "OGG"

    def test_survives_parameters_and_casing(self):
        assert icy_mod.parse_codec("Audio/MPEG; charset=utf-8") == "MP3"

    def test_leaves_an_unknown_type_unnamed(self):
        assert icy_mod.parse_codec(None) is None
        assert icy_mod.parse_codec("application/octet-stream") is None


class TestWatchOnce:
    async def test_reports_the_stream_info_from_the_response_headers(self):
        metaint = 8
        chunk = _icy_block(b"a" * metaint, "Artist - Track")
        stream = _mock_stream(
            {"icy-metaint": str(metaint), "icy-br": "320", "content-type": "audio/mpeg"}, [chunk]
        )
        reported = []
        with patch.object(icy_mod._client, "stream", stream):
            await icy_mod._watch_once(
                "http://station", lambda _: None, lambda *a: reported.append(a)
            )
        assert reported == [(320, "MP3")]

    async def test_reports_stream_info_even_for_a_station_with_no_metaint(self):
        """`icy-br` and `icy-metaint` are independent headers. Giving up on
        the titles (which is what no metaint means) is no reason to throw
        away what the connection did learn about the stream itself."""
        stream = _mock_stream({"icy-br": "128", "content-type": "audio/aacp"}, [b"whatever"])
        reported = []
        with patch.object(icy_mod._client, "stream", stream):
            worth_retrying = await icy_mod._watch_once(
                "http://station", lambda _: None, lambda *a: reported.append(a)
            )
        assert worth_retrying is False
        assert reported == [(128, "AAC")]

    async def test_reports_nothing_declared_as_nothing(self):
        """Both together, None included: a station that has stopped
        declaring something must not leave the previous connection's answer
        standing."""
        stream = _mock_stream({"icy-metaint": "8"}, [_icy_block(b"a" * 8, "T")])
        reported = []
        with patch.object(icy_mod._client, "stream", stream):
            await icy_mod._watch_once(
                "http://station", lambda _: None, lambda *a: reported.append(a)
            )
        assert reported == [(None, None)]

    async def test_gives_up_immediately_when_the_station_declares_no_metaint(self):
        stream = _mock_stream({}, [b"whatever"])
        titles = []
        with patch.object(icy_mod._client, "stream", stream):
            worth_retrying = await icy_mod._watch_once("http://station", titles.append)
        assert worth_retrying is False
        assert titles == []

    async def test_extracts_a_single_title(self):
        metaint = 8
        chunk = _icy_block(b"a" * metaint, "Artist - Track")
        stream = _mock_stream({"icy-metaint": str(metaint)}, [chunk])
        titles = []
        with patch.object(icy_mod._client, "stream", stream):
            worth_retrying = await icy_mod._watch_once("http://station", titles.append)
        assert worth_retrying is True
        assert titles == ["Artist - Track"]

    async def test_reports_only_when_the_title_actually_changes_in_the_source(self):
        # The source itself repeats the same StreamTitle block on every
        # metadata tick until the track actually changes - this just checks
        # that a real track change downstream (two distinct titles) both
        # come through, not that repeats get deduplicated (they're each a
        # separate on_title_change call; stores/playback.ts's own state
        # assignment is what makes a same-value update a no-op).
        metaint = 8
        audio = b"a" * metaint
        chunks = [
            _icy_block(audio, "Song One"),
            _icy_block(audio, None),
            _icy_block(audio, "Song Two"),
        ]
        stream = _mock_stream({"icy-metaint": str(metaint)}, chunks)
        titles = []
        with patch.object(icy_mod._client, "stream", stream):
            await icy_mod._watch_once("http://station", titles.append)
        assert titles == ["Song One", "Song Two"]

    async def test_reassembles_a_metadata_block_split_across_network_chunks(self):
        metaint = 8
        block = _icy_block(b"a" * metaint, "Split Title")
        # However the network happens to fragment it, the byte content is
        # identical - split well inside the metadata block itself, not on
        # some convenient boundary.
        split_at = metaint + 3
        stream = _mock_stream({"icy-metaint": str(metaint)}, [block[:split_at], block[split_at:]])
        titles = []
        with patch.object(icy_mod._client, "stream", stream):
            await icy_mod._watch_once("http://station", titles.append)
        assert titles == ["Split Title"]

    async def test_ignores_a_blank_title(self):
        metaint = 8
        chunk = _icy_block(b"a" * metaint, "")
        stream = _mock_stream({"icy-metaint": str(metaint)}, [chunk])
        titles = []
        with patch.object(icy_mod._client, "stream", stream):
            await icy_mod._watch_once("http://station", titles.append)
        assert titles == []


class TestWatch:
    async def test_returns_for_good_on_a_station_with_no_icy_support(self):
        stream = _mock_stream({}, [b"whatever"])
        with (
            patch.object(icy_mod._client, "stream", stream),
            patch.object(icy_mod.asyncio, "sleep") as mock_sleep,
        ):
            await icy_mod.watch("http://station", lambda t: None)
        mock_sleep.assert_not_called()

    async def test_reconnects_after_a_drop_and_keeps_reporting_titles(self):
        metaint = 8
        chunk = _icy_block(b"a" * metaint, "Artist - Track")
        call_count = 0

        @asynccontextmanager
        async def stream(method, url, headers=None):
            nonlocal call_count
            call_count += 1
            resp = MagicMock()
            resp.headers = {"icy-metaint": str(metaint)}
            resp.raise_for_status = MagicMock()

            async def aiter_bytes():
                yield chunk
                if call_count == 1:
                    raise httpx.ReadError("dropped")

            resp.aiter_bytes = aiter_bytes
            yield resp

        titles = []

        # A plain sentinel exception to break watch()'s otherwise-infinite
        # loop once the reconnect this test cares about has been proven -
        # watch() itself has no other exit condition while metadata keeps
        # coming.
        class _StopTest(Exception):
            pass

        async def fake_sleep(seconds):
            if call_count >= 2:
                raise _StopTest()

        with (
            patch.object(icy_mod._client, "stream", stream),
            patch.object(icy_mod.asyncio, "sleep", fake_sleep),
        ):
            try:
                await icy_mod.watch("http://station", titles.append)
            except _StopTest:
                pass

        assert call_count == 2
        assert titles == ["Artist - Track", "Artist - Track"]

    async def test_follows_the_redirect_a_load_balancing_station_answers_with(self):
        # A station's published URL is very often a load balancer that 302s
        # to whichever node answers this particular request
        # (rockantenne.de's own hands out s1/s2/s5/s6-webradio.*). This used
        # to raise on the redirect instead of ever reaching the audio, so a
        # working station looked permanently unreachable and said so in the
        # log every five seconds for as long as it played.
        metaint = 8
        chunk = _icy_block(b"a" * metaint, "Artist - Track")

        def handler(request: httpx.Request) -> httpx.Response:
            if request.url.host == "balancer":
                return httpx.Response(302, headers={"location": "http://node/stream"})
            return httpx.Response(200, headers={"icy-metaint": str(metaint)}, content=chunk)

        # Built off the real client's own setting rather than hardcoding
        # True — this asserts the module is configured to get through a
        # redirect, not that a client built here happens to be.
        client = httpx.AsyncClient(
            transport=httpx.MockTransport(handler),
            follow_redirects=icy_mod._client.follow_redirects,
        )
        titles = []
        async with client:
            with patch.object(icy_mod, "_client", client):
                await icy_mod._watch_once("http://balancer/stream", titles.append)

        assert titles == ["Artist - Track"]


class TestWatchFailureHandling:
    """A watch runs for the whole time a station plays, potentially hours,
    and reconnects on every failure — so what it does when a station simply
    can't be reached decides whether the log stays readable."""

    @staticmethod
    def _failing_stream(error: Exception):
        """Stands in for _client.stream(...), which raises at call time —
        before `async with` ever gets to enter anything."""

        def stream(method, url, headers=None):
            raise error

        return stream

    async def _run_until(self, error: Exception, attempts: int) -> list[float]:
        """Lets watch() fail `attempts` times, returning the delay it slept
        for after each. watch() has no other exit condition while a station
        keeps failing, hence the sentinel."""
        delays: list[float] = []

        class _StopTest(Exception):
            pass

        async def fake_sleep(seconds):
            delays.append(seconds)
            if len(delays) >= attempts:
                raise _StopTest()

        with (
            patch.object(icy_mod._client, "stream", self._failing_stream(error)),
            patch.object(icy_mod.asyncio, "sleep", fake_sleep),
        ):
            try:
                await icy_mod.watch("http://station", lambda t: None)
            except _StopTest:
                pass
        return delays

    async def test_logs_a_run_of_identical_failures_once_not_once_per_attempt(self, caplog):
        with caplog.at_level(logging.DEBUG, logger="connect.icy_metadata"):
            await self._run_until(httpx.ConnectError("All connection attempts failed"), 4)

        info = [r for r in caplog.records if r.levelno == logging.INFO]
        assert len(info) == 1
        assert "All connection attempts failed" in info[0].message
        # The repeats aren't thrown away, just demoted out of the way.
        assert len([r for r in caplog.records if r.levelno == logging.DEBUG]) == 3

    async def test_logs_one_line_per_failure_not_the_libraries_own_three(self, caplog):
        # httpx's HTTPStatusError message is three lines (the status, the
        # redirect target, a docs link) - one routine background retry used
        # to take three lines of log.
        error = httpx.HTTPStatusError(
            "Redirect response '302 Found' for url 'http://station'\n"
            "Redirect location: 'http://node'\n"
            "For more information check: https://example.test",
            request=httpx.Request("GET", "http://station"),
            response=httpx.Response(302),
        )
        with caplog.at_level(logging.INFO, logger="connect.icy_metadata"):
            await self._run_until(error, 2)

        assert len(caplog.records) == 1
        assert "\n" not in caplog.records[0].message
        assert "For more information check" not in caplog.records[0].message

    async def test_backs_off_instead_of_reconnecting_every_five_seconds_forever(self):
        delays = await self._run_until(httpx.ConnectError("nope"), 6)
        assert delays == [5.0, 10.0, 20.0, 40.0, 60.0, 60.0]


class _Done(Exception):
    """Ends a watch() from inside its own wait."""


async def _delays_of_a_dropping_watch(steady_after: float, error=None) -> list[float]:
    """The reconnect delays of a station that delivers and then drops."""
    delays: list[float] = []

    async def record(delay):
        delays.append(delay)
        if len(delays) == 4:
            raise _Done

    resp = MagicMock()
    resp.headers = {"icy-metaint": "8"}

    async def aiter_bytes():
        yield b"a"
        yield b"a"
        raise error or httpx.ReadError("dropped")

    resp.aiter_bytes = aiter_bytes

    @asynccontextmanager
    async def stream(method, url, headers=None):
        yield resp

    with (
        patch.object(icy_mod._client, "stream", stream),
        patch.object(icy_mod, "STEADY_SECONDS", steady_after),
        patch.object(icy_mod.asyncio, "sleep", record),
        pytest.raises(_Done),
    ):
        await icy_mod.watch("http://station", lambda title: None)
    return delays


async def test_drops_far_apart_do_not_add_up_to_a_longer_delay():
    assert await _delays_of_a_dropping_watch(steady_after=0.0) == [5, 5, 5, 5]


async def test_a_station_that_drops_at_once_is_asked_less_and_less_often():
    assert await _delays_of_a_dropping_watch(steady_after=30.0) == [5, 10, 20, 40]


async def test_an_error_without_a_message_does_not_end_the_watch():
    assert len(await _delays_of_a_dropping_watch(30.0, httpx.ReadTimeout(""))) == 4


def test_an_unusable_metaint_means_no_metadata():
    assert icy_mod.parse_metaint("16000") == 16000
    assert [icy_mod.parse_metaint(v) for v in (None, "", "none", "16000,16000")] == [0] * 4


async def test_a_watch_survives_an_unusable_metaint():
    with patch.object(icy_mod._client, "stream", _mock_stream({"icy-metaint": "none"}, [b"a"])):
        assert await icy_mod._watch_once("http://station", lambda title: None) is False


@pytest.mark.parametrize(
    ("raw", "title"),
    [
        ("Die Ärzte - Schrei nach Liebe".encode(), "Die Ärzte - Schrei nach Liebe"),
        ("Die Ärzte - Schrei nach Liebe".encode("latin-1"), "Die Ärzte - Schrei nach Liebe"),
        ("Guns N’ Roses".encode("cp1252"), "Guns N’ Roses"),
        (b"\xc4rzte \x81", "Ärzte \x81"),  # not even valid cp1252
    ],
)
def test_reads_titles_in_the_encodings_stations_use(raw, title):
    text = b"StreamTitle='" + raw + b"';"
    units = -(-len(text) // 16)
    titles: list[str] = []
    icy_mod.IcyDemuxer(1, titles.append).feed(
        b"a" + bytes([units]) + text.ljust(units * 16, b"\x00")
    )
    assert titles == [title]
