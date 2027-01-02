"""core/session.py — Per-user Connect session state.

One SessionState per signed-in account, shared by its devices. /config works
out which one from the verified login and hands the device a key to it
(core/session_keys.py), which comes back as X-Connect-Session or ?session=.
"""

import asyncio
import logging
import os
import secrets
import time
from collections import OrderedDict, deque
from collections.abc import Callable
from dataclasses import dataclass

from fastapi import Depends, Header, HTTPException, Query

from delivery import BaseDelivery, DeliveryManager
from media import MediaClient, SubsonicClient
from media.login_errors import REASON_REJECTED, LoginFailed

from . import auth, icy_metadata, local_mixes, radio_ads, radio_history, title_match
from .claims import claims, is_remote
from .device_volume import pushes_volume
from .local_address import on_default_address
from .loop_health import peak_lag
from .play_history import Account
from .radio_position import RadioPositionTracker
from .radio_relay import RadioRelay
from .song_ahead import SongsAhead
from .state import (
    AppState,
    EventBus,
    delivery_class_for,
    list_target_pairs,
    radio_dispatch_url,
    stream_url,
    supports_radio_position,
)
from .stream_format import radio_content_type
from .streamer import strip_stream_extension
from .visualizer_feed import ASSUMED_DEVICE_LEAD_SECONDS, VisualizerFeed

logger = logging.getLogger("connect.session")

# What a request without a key gets, if it exists: only the tests make one.
DEFAULT_SESSION_ID = "default"

# How many past titles are kept per station (see SessionState's own
# radio_title_history). A title is around 70 bytes stored, so this is ~70KB
# per station — the cheap end of what a log is worth, and chosen for how
# far back it reaches rather than for what it costs: a music station
# changes title roughly every three and a half minutes, which makes this
# some 60 hours of uninterrupted listening, or a good month of a couple of
# hours a day on the same station.
#
# core/radio_history.py appends rather than rewriting, so this number costs
# nothing per title to raise — see its own docstring.
_RADIO_HISTORY_PER_STATION = 1000

# How many stations are remembered at once, least-recently-heard dropped
# first. A session outlives any single station — someone is free to hop
# around all evening — and without a bound these histories are the one part
# of it that only ever grows.
_RADIO_HISTORY_STATIONS = 20

# A title already logged this recently is the same broadcast coming round
# again rather than something new. Not a theoretical concern: sampled live
# on 2026-09-05, Deutschlandfunk cycles three fixed strings (the programme
# name, the station's own slogan, the current item) on a roughly one-minute
# loop, which without this buries a station's whole history under three
# repeating rows within the hour. Long enough to cover that kind of
# rotation, short enough that a track genuinely played again later in the
# day still earns its own entry.
_RADIO_HISTORY_REPEAT_WINDOW = 30 * 60.0


@dataclass
class _RelayStart:
    """A relay still waiting for its station's first answer, and how many
    requests are waiting with it."""

    relay: RadioRelay
    task: asyncio.Task
    waiters: int = 0


class RadioStartSupersededError(HTTPException):
    """A newer start or stop arrived while this station was connecting. An
    HTTP error of its own, so a route that does not expect it answers with a
    conflict rather than going on with a relay that is already stopped."""

    def __init__(self) -> None:
        super().__init__(status_code=409, detail="Another station was started or stopped meanwhile")


class SessionState:
    def __init__(self, session_id: str):
        # Names the session inside connect (core/session_keys.py). Not what a
        # request is let in with, and not in the address a speaker fetches.
        self.session_id = session_id
        self.stream_key = secrets.token_hex(16)
        # Set by /config's `username` field — shown to other sessions as
        # "in use by {display_name}" for claimed devices.
        self.display_name: str = ""
        # The account /config resolved from the credential, as opposed to
        # the `username` the request body claimed. Used only by
        # core/cast_permissions.py to decide whether this session may cast
        # (see docs/plans/cast-permissions.md) — deliberately not what
        # display_name/claims key on, which stay display-only. Empty until
        # /config has verified a credential, and left empty when the
        # getUser lookup itself failed (an unverified account is treated as
        # not listed whenever a server has a restriction).
        self.account_server_type: str = ""
        self.account_server_url: str = ""
        self.account_username: str = ""
        self.account_is_admin: bool = False
        # False when the server did not say, which is not "no admin" to the UI.
        self.account_role_known: bool = False
        # (server_type, url, username) as this login's renderer spells them:
        # what routes/account_settings.py files its settings under, which is
        # not the verified account above (that one prefers a server id).
        self.settings_identity: tuple[str, str, str] | None = None
        # Where each of its devices has them, by the server type, address and
        # user name it signed in with: a Plex server has several addresses,
        # and what was typed can be an email address.
        self.settings_identities: dict[tuple[str, str, str], tuple[str, str, str]] = {}
        # Navidrome's own API token for the smart playlist editor (see
        # routes/navidrome.py). Memory only, like the session itself; the
        # password it was issued for is never kept.
        self.navidrome_token: str = ""
        self.state = AppState()
        self.songs_ahead = SongsAhead()
        # Serializes /play, /play-url, /pause, /resume, /seek, /stop for this
        # session — without it, two concurrent dispatches (e.g. rapid
        # next/next, or a click while a previous switch is still in flight)
        # can run their `await target.play(...)` calls interleaved, and
        # whichever's device I/O happens to finish last "wins" regardless of
        # which the user actually issued last, leaving the wrong track
        # audibly playing while session.state.current_track/the UI show the
        # one the user actually asked for (or vice versa). See play_seq
        # below for the other half of the fix (dropping a request that's
        # already been superseded, instead of just serializing execution
        # order).
        self.play_lock = asyncio.Lock()
        # Highest PlayRequest/PlayUrlRequest.seq accepted so far — see
        # play_lock's comment. The frontend hands out a strictly increasing
        # seq per dispatch (services/connect/playback.ts); a request whose
        # seq is lower than this has already been superseded by one that
        # (from the user's perspective) came after it, so it's dropped
        # before ever reaching the target device, not just before
        # overwriting session state. seq=0 (the default for any caller that
        # doesn't send one, e.g. tests) opts out of the check entirely.
        self.play_seq: int = 0
        # The same "stale response overwrites a newer one" race as play_seq
        # above, for /config: each call asks the media server before applying
        # its result, and whichever answer came last would win, not the call
        # that did. The number of the call applied last; an older one that
        # finishes after it is discarded.
        self.config_seq: int = 0
        # Default is an unconfigured Subsonic client — overwritten by /config
        # with either a Subsonic or Jellyfin client.
        self.media: MediaClient = SubsonicClient("")
        self.event_bus = EventBus()
        # Runs the fullscreen visualizer's frequency analysis, but only
        # while a GET /visualizer subscriber is actually watching it — see
        # core/visualizer_feed.py.
        self.visualizer = VisualizerFeed(self)
        self.last_seen: float = time.time()
        # Set only once /config has verified the supplied credential actually
        # authenticates against the (optionally locked) media server — see
        # routes/devices.py's configure() and require_authenticated_session
        # below. Everything that reveals or controls LAN devices depends on
        # this instead of just require_token, since nginx attaches
        # X-Connect-Token to every same-origin request itself (see
        # ng.conf.template) — it identifies "a request from this deployment's
        # frontend", not "a logged-in media-server user".
        self.authenticated: bool = False
        # This session's radio "now playing" tag (ICY StreamTitle) and the
        # background task reading it off the stream - see
        # start_radio_metadata_watch()/stop_radio_metadata_watch() below.
        self.radio_title: str | None = None
        # What the station itself declares it broadcasts at, in kbps, or
        # None for one that declares nothing usable — read once per
        # connection out of the `icy-br` response header, by whichever of
        # the two ICY readers is running (see _set_radio_bitrate). Shown
        # next to the elapsed time while a station plays; deliberately the
        # *station's* number rather than anything Beacon re-encodes to, so
        # it reads the same whether you are listening here or casting.
        self.radio_bitrate: int | None = None
        # ...and what it is encoded as ("MP3", "AAC", ...), from the same
        # response's Content-Type. None for a station whose type this
        # doesn't recognise; see core/icy_metadata.py's parse_codec().
        self.radio_codec: str | None = None
        # Every title this session has seen, per station, oldest first —
        # what LyricsDrawer.vue shows in place of the lyrics a radio
        # station never has. Keyed by stream URL because that is the only
        # station identity _set_radio_title() has to go on, and kept per
        # station rather than as one merged log so that coming back to a
        # station finds its own history intact instead of somebody else's
        # interleaved with it. Survives stop_radio_metadata_watch() for the
        # same reason, and a restart or a reap on top of that — see
        # core/radio_history.py, and _station_history() below for when the
        # stored copy is read back in.
        self.radio_title_history: OrderedDict[str, deque[dict]] = OrderedDict()
        self._radio_metadata_url: str | None = None
        self._radio_metadata_task: asyncio.Task | None = None
        # The shared relay a radio station routed through Beacon's own
        # backend runs on (core/radio_relay.py) — None whenever radio isn't
        # playing, or is playing "direct to device" (the opt-in exception,
        # see routes/playback.py's PlayUrlRequest.cast_directly). Mutually
        # exclusive with _radio_metadata_task above: a relayed station
        # reports its own title changes (via the same _set_radio_title
        # callback) instead of a second, independent ICY watch.
        self.radio_relay: RadioRelay | None = None
        # The one still connecting, until it becomes the one above. Whoever
        # starts or stops a station replaces it here, which is how the
        # request waiting for it learns that it has been overtaken.
        self._radio_relay_start: _RelayStart | None = None
        # Polls a Chromecast/DLNA target's own reported position while
        # radio is casting to it — see core/radio_position.py's module
        # docstring for why only those two protocols, and why one tracker
        # serves both the radio visualizer's clock and the "still
        # buffering" status flag. None whenever radio isn't casting to a
        # target that qualifies (including Sonos/AirPlay, and not casting
        # at all) — routes/playback.py's /play-url is the only place this
        # gets set to something else, replacing whatever was here before.
        self.radio_position_tracker: RadioPositionTracker | None = None
        # ICY StreamTitle round-trip measurement — the live position signal
        # a relayed Sonos gets *instead* of RadioPositionTracker (see that
        # module's own docstring for why x-rincon-mp3radio:// dispatch,
        # delivery/sonos.py's own _dispatch_uri(), leaves it without one).
        # (title, time.monotonic() it was actually injected) for whatever
        # titled ICY block core/icy_metadata.py's IcyMuxer most recently
        # sent this device — routes/upnp.py's AVTransport NOTIFY handler
        # consumes (clears) this the moment a matching echo arrives, so one
        # injection is only ever measured once. Shares the small,
        # accepted cross-talk risk of any single session-scoped field: a
        # multi-target cast where more than one device asks for ICY could
        # have one device's injection matched against another's echo — not
        # currently reachable in practice (only Sonos, over this one
        # dispatch, has ever been observed asking for it at all — see
        # scripts/icy_sync_probe.py), and the failure mode if it ever
        # happens is a stale/never-updated lag estimate, not a wrong
        # *audio* moment.
        self.radio_icy_pending_injection: tuple[str, float] | None = None
        # The title most recently recorded into radio_icy_pending_injection
        # above, session-wide rather than per connection. IcyMuxer's own
        # `_last_sent` cannot answer this: there is one muxer per device
        # connection, each starting from None, so every *new* connection
        # re-sends whatever title is currently playing as though it had just
        # changed. A Sonos opens several connections per cast (six, in one
        # scripts/icy_sync_probe.py run), and each of those re-armed the
        # pending measurement at "now" while the device had been playing
        # that same title for a while already — the next routine NOTIFY
        # carrying it then measured an arbitrary interval that has nothing
        # to do with any buffer. Only a title that is new to the *session*
        # marks a real "this became audible just now" moment worth timing.
        self.radio_icy_last_injected: str | None = None
        # The *smallest* plausible round-trip lag measured so far, in
        # seconds — what core/visualizer_feed.py's _FirstByteClock reads
        # once at least one has landed; None (falls back to that class's own
        # fixed guess) until then.
        #
        # Smallest, not most recent: an echo says "the device is currently
        # reporting this title", not "the device started playing it just
        # now". Sonos moderates its own AVTransport eventing heavily and
        # will happily go half a minute without sending anything, so an
        # individual measurement can only ever come out *too large* — never
        # too small, since the device cannot report a title before playing
        # it. That makes the minimum the estimator, and every later sample
        # only able to improve it. scripts/icy_sync_probe.py reached the
        # same conclusion against real hardware and says so in its own
        # output ("min delta ... <- the estimator would use this", "spread
        # -> event moderation. The plan's min-estimator eats it"); only the
        # min part never made it into this side. Measured live 2026-09-05
        # without it: a single routine state=PLAYING NOTIFY, 26s after the
        # previous event, produced a "lag" of 16.63s for a device whose real
        # buffer is under five.
        self.radio_icy_measured_lag: float | None = None
        # time.monotonic() of the last recovery redispatch of a relayed
        # station — see routes/upnp.py's _redispatch_relayed_station(),
        # which rate-limits itself off this. Zeroed whenever the relay
        # itself changes, so a fresh station starts with a fresh allowance
        # rather than inheriting the previous one's cooldown.
        self.last_radio_redispatch: float = 0.0
        # time.monotonic() of the moment a cast device first opened its own
        # connection to the relay for the station playing now — set by
        # routes/stream.py's radio_stream(), read by radio_is_buffering()
        # as the one observed (rather than assumed) part of its answer. The
        # device's buffer fills from that connection at exactly 1x, measured
        # 2026-09-10 (see docs/investigations/radio/buffering-bar-outlasts-the-sound.md), so
        # wall time since it is how much audio the device holds.
        #
        # Earliest connection wins until the next dispatch clears it: a
        # Sonos opens several per cast (see radio_stream()'s
        # record_injection), and a later one re-arming this would extend the
        # window every time. A redispatch (routes/upnp.py) does clear it —
        # that device really does buffer again from scratch.
        self.radio_device_connected_at: float | None = None

    def touch(self) -> None:
        self.last_seen = time.time()

    def start_radio_metadata_watch(self, url: str) -> None:
        """Called from routes/radio.py's own /radio-metadata/start (local
        playback - see core/icy_metadata.py's own docstring for why that
        needs an explicit call at all) and from /play-url (casting radio -
        already knows the URL there). Idempotent for the same URL, so a
        casting client's periodic /play-url retries (see PlayUrlRequest's
        own force/seq handling) don't restart the watch, and each dropping
        the previous one, every time. Not idempotent against a task that
        has already finished, though — a station with no ICY support at
        all returns for good on its own (see icy_metadata.watch()'s own
        docstring), and a done task is exactly what a still-current URL
        looks like right after that, correctly never restarted; a task
        that instead died from an unexpected exception is retried the
        same way, rather than silently staying dead forever."""
        if (
            self._radio_metadata_url == url
            and self._radio_metadata_task is not None
            and not self._radio_metadata_task.done()
        ):
            return
        self.stop_radio_metadata_watch()
        self._radio_metadata_url = url
        self._radio_metadata_task = asyncio.create_task(
            icy_metadata.watch(url, self._set_radio_title, self._set_radio_stream_info)
        )

    def stop_radio_metadata_watch(self) -> None:
        if self._radio_metadata_task is not None:
            self._radio_metadata_task.cancel()
            self._radio_metadata_task = None
        self._radio_metadata_url = None
        # All three are guarded the same way: routes/playback.py's
        # /play-url calls this *after* start_radio_relay() has taken the
        # same ICY reading over (the two are mutually exclusive, see
        # start_radio_relay()), so clearing unconditionally would wipe
        # exactly what the relay is reporting. stop_radio_relay() owns the
        # clear in that case, and both teardown paths in routes/playback.py
        # call it right after this one.
        #
        # The title used to be cleared unconditionally, on the assumption
        # that the next title change brings it straight back. It does not:
        # a station only sends a *changed* title, so the next one can be a
        # whole track away, and /play-url runs this on every dispatch for
        # an already-running relay (its retries, a re-dispatch after a
        # device event) - each one blanking the now-playing line in the
        # player bar and on Now Playing until the track changed. The
        # station's log kept filling the whole time, since that is written
        # when the title arrives rather than read from here, which is what
        # made this look like a display bug in one place only.
        if self.radio_relay is None:
            self.radio_title = None
            self.radio_bitrate = None
            self.radio_codec = None

    @property
    def current_radio_station_url(self) -> str | None:
        """Which station the titles arriving right now belong to. The two
        sources are mutually exclusive — a relayed station reports its own
        titles instead of a second ICY watch, see radio_relay's own comment
        — so there is never a question of which one to believe."""
        if self.radio_relay is not None:
            return self.radio_relay.url
        return self._radio_metadata_url

    def radio_title_log(
        self,
        *,
        since: float | None = None,
        before: float | None = None,
        limit: int | None = None,
        query: str | None = None,
        exact: bool = False,
    ) -> list[dict]:
        """The current station's own history, newest first — the order it
        is read in. Empty whenever nothing is playing, which is also what
        makes this safe to ask for unconditionally.

        All three arguments exist because routes/radio.py's /radio-metadata
        is polled every 8 seconds and used to answer with the whole log
        every time. At the cap of _RADIO_HISTORY_PER_STATION that is some
        70KB of unchanged JSON per poll, roughly 30MB an hour, on a
        connection that is quite often a phone on mobile data — for a list
        that grows by one entry every few minutes.

        `since` (exclusive) is what the poll uses: everything newer than
        the newest entry the caller already has, which is nothing at all on
        the overwhelming majority of polls. `before` (exclusive) and
        `limit` page backwards through the rest as the reader scrolls. A
        page shorter than the limit it asked for is the end of the log,
        which is what saves a separate "is there more" flag.

        `query` filters over the whole log rather than over a page of it —
        the point of searching here is to reach what the reader has not
        scrolled to yet. The match is word-based and lenient (case, accents
        and punctuation ignored, artist and track searched together in any
        order, a half-typed word matched by prefix, a misspelling by
        similarity) — see core/title_match.py. `exact` drops the misspelling
        match, the mode the app's own filter fields have. It combines with
        `limit` (the newest matches), and the caller pages by *not* paging:
        see routes/radio.py's own note on why a search answers in one go.

        The timestamps used as cursors are `time.time()` floats recorded
        per title (see _record_radio_title()), so two entries sharing one
        is not a case that occurs."""
        url = self.current_radio_station_url
        if not url:
            return []

        matches_title = title_match.matcher(query, exact) if query else None

        out: list[dict] = []
        # reversed() over the deque, so this walks newest first and can
        # stop as soon as it is past what was asked for, rather than
        # materializing a thousand-entry list to slice a handful off it.
        for entry in reversed(self._station_history(url)):
            at = entry["at"]
            if since is not None and at <= since:
                break
            if before is not None and at >= before:
                continue
            if matches_title is not None and not matches_title(entry["title"]):
                continue
            out.append(entry)
            if limit is not None and len(out) >= limit:
                break
        return out

    def _station_history(self, url: str) -> deque[dict]:
        """One station's log, faulting in what a previous run (or a
        previous session under the same login) stored the first time this
        session touches that station.

        Per station rather than all at once, and lazily rather than in
        __init__, because both of the alternatives pay for logs nobody
        asked for: a SessionState is built for every request carrying an
        unknown session id and most never touch radio at all, and somebody
        who has tried fifty stations is still only listening to one."""
        history = self.radio_title_history.get(url)
        if history is None:
            history = deque(
                (
                    entry
                    # Also applied to what was stored before this rule
                    # existed (or before it learned a shape), so a log
                    # cleans itself up the next time its station is
                    # played rather than carrying old ads forever. The
                    # file itself is left alone; it is rewritten only by
                    # the trim in core/radio_history.py.
                    for entry in radio_history.load_station(
                        self.session_id, url, _RADIO_HISTORY_PER_STATION
                    )
                    if not radio_ads.looks_like_advert(entry["title"])
                ),
                maxlen=_RADIO_HISTORY_PER_STATION,
            )
            self.radio_title_history[url] = history
            while len(self.radio_title_history) > _RADIO_HISTORY_STATIONS:
                self.radio_title_history.popitem(last=False)
        self.radio_title_history.move_to_end(url)
        return history

    def _set_radio_title(self, title: str) -> None:
        """Both readers land here — see start_radio_metadata_watch() and
        start_radio_relay(), which hand this same callback over.

        An advertisement (core/radio_ads.py) is dropped rather than shown:
        it neither becomes what is playing nor enters the log. Clearing the
        title rather than leaving the previous one is deliberate — the
        previous song is genuinely no longer playing, and the frontend
        renders a station with no title as just its name, which is what an
        ad break should look like on a lock screen."""
        if radio_ads.looks_like_advert(title):
            self.radio_title = None
            return
        self.radio_title = title
        self._record_radio_title(title)

    def _set_radio_stream_info(self, bitrate: int | None, codec: str | None) -> None:
        """Handed to both ICY readers — core/icy_metadata.py's watch for a
        station played locally or dispatched straight to a device, and
        core/radio_relay.py's relay for one re-served through Beacon. Only
        ever one of them runs at a time, so there is no question of which
        reading wins.

        Both values are set together, None included: they come from one
        response's headers, so a reconnect to a station that has stopped
        declaring something must drop it rather than leave the previous
        connection's answer standing."""
        self.radio_bitrate = bitrate
        self.radio_codec = codec

    def _record_radio_title(self, title: str) -> None:
        """Adds one title to its station's log, unless it is that station
        coming round again (see _RADIO_HISTORY_REPEAT_WINDOW).

        Nothing is filtered by what a title *means*. Sampled live on
        2026-09-05: a station sends its programme name ("Informationen am
        Morgen"), its own slogan ("Deutschlandfunk - Alles von Relevanz")
        and a news item through the very same field a song comes through,
        and the slogan carries the exact "Artist - Title" shape a song
        does. Any rule that dropped headlines would drop songs with it, so
        everything is kept and telling them apart is left to the reader —
        see the frontend's own splitting of an entry into artist/title.

        The one exception is upstream of here, in _set_radio_title(): an
        advertisement whose artist half is the advertiser's own domain
        (core/radio_ads.py) never reaches this at all. That is a shape no
        artist name has, rather than a judgement about the words, and
        keeping those out matters more than it looks — a single ad break
        contributes four entries, which would push real songs out of the
        far end of a log that only holds so many."""
        url = self.current_radio_station_url
        if not url:
            return

        history = self._station_history(url)

        # Wall-clock, not monotonic: this is read as a time of day by
        # whoever is looking at the drawer, possibly on another device.
        now = time.time()
        for entry in reversed(history):
            if now - entry["at"] > _RADIO_HISTORY_REPEAT_WINDOW:
                break
            if entry["title"] == title:
                return
        entry = {"title": title, "at": now}
        history.append(entry)
        radio_history.append(self.session_id, url, entry, _RADIO_HISTORY_PER_STATION)

    async def _radio_relay_orphaned(self) -> bool:
        """Nothing has been listening to this session's relay for long
        enough to call the station over — see core/radio_relay.py's
        _ORPHAN_TIMEOUT_SECONDS for what that conclusion rests on and
        _watch_for_orphan() for what declining (False) means.

        Two different endings, because a relay serves two different things:

        - **A station this session is casting** (state.radio_info — set by
          /play-url and by nothing else, the same question
          /radio-metadata/stop already asks to tell the two apart).
          Whatever was playing it has gone, so this brings the session to
          the standstill /stop would leave it in and tells every client
          watching — as `orphaned`, because the two standstills are not the
          same to a client: /stop is this person ending the cast and hands
          playback back to their own speakers, while this one is the
          station being stopped somewhere else entirely, where starting to
          play it here instead is the last thing anyone asked for (see
          build_status_dict()'s flag and playback.ts's cast-ended handler).
          The device itself is deliberately *not* commanded to stop: it
          has been silent since it closed its connection here, and a
          teardown nobody asked for is how a session once stopped a
          speaker another Beacon instance was using (see
          docs/investigations/casting/session-reap-stops-another-users-speaker.md).
        - **A station playing locally**, where the relay is started lazily
          by /stream/radio-local and would have been stopped by
          /radio-metadata/stop. Nothing else here belongs to it — the app
          simply never got that call out (a closed window, a killed app) —
          and the next /stream/radio-local starts a fresh one anyway.

        Paused is the one absence that means nothing: /pause ends the relay
        itself, so a pause seen here is one the device made on its own (a
        Sonos auto-pausing seconds into its dispatch), and it is expected
        back on /resume."""
        st = self.state
        if st.radio_info is not None and st.clock.is_paused:
            return False
        casting = st.radio_info is not None
        await self.stop_radio_relay()
        if not casting:
            return True
        st.radio_info = None
        st.is_streaming = False
        st.active_delivery = None
        st.last_dispatch_key = None
        # Same reason /stop notifies it here rather than leaving it to the
        # next tick — see that handler.
        self.visualizer.notify()
        await claims.release_all_for_session(self.session_id)
        logger.info("[radio] Station ended — nothing was listening to it any more")
        await self.event_bus.broadcast(build_status_dict(self, orphaned=True))
        return True

    def reusable_radio_relay(self, url: str) -> RadioRelay | None:
        """The running relay, if it can serve a new request for `url`. One
        that gave up on a refusal can't, except right after: the app's own
        retries ask here too, and must not become a knock on the station each."""
        relay = self.radio_relay
        if relay is None or relay.url != url:
            return None
        if relay.refused_status is not None and relay.refusal_has_expired():
            return None
        return relay

    @property
    def cast_station_starting(self) -> bool:
        """Whether a station is connecting for a speaker: /play-url holds
        play_lock throughout, a local player's request never takes it."""
        return self._radio_relay_start is not None and self.play_lock.locked()

    def _new_radio_relay(
        self,
        url: str,
        content_type: str,
        max_bitrate_kbps: int | None,
        preferred_format: str | None,
    ) -> RadioRelay:
        """A relay whose reports count only for as long as it is the
        session's own, connecting or running."""

        def is_current() -> bool:
            start = self._radio_relay_start
            return relay is self.radio_relay or (start is not None and relay is start.relay)

        def on_title(title: str) -> None:
            if is_current():
                self._set_radio_title(title)

        def on_stream_info(bitrate: int | None, codec: str | None) -> None:
            if is_current():
                self._set_radio_stream_info(bitrate, codec)

        async def on_orphaned() -> bool:
            if is_current():
                return await self._radio_relay_orphaned()
            await relay.stop()
            return True

        relay = RadioRelay(
            url,
            content_type,
            on_title,
            on_stream_info,
            on_orphaned,
            max_bitrate_kbps=max_bitrate_kbps,
            preferred_format=preferred_format,
        )
        return relay

    async def start_radio_relay(
        self,
        url: str,
        content_type: str,
        max_bitrate_kbps: int | None = None,
        preferred_format: str | None = None,
    ) -> RadioRelay:
        """Starts (or, for a different station, restarts) the shared relay
        — see core/radio_relay.py. Idempotent for the same URL, same
        reasoning as start_radio_metadata_watch().

        `max_bitrate_kbps` and `preferred_format` are the listener's own
        quality setting (see routes/playback.py's PlayUrlRequest). A relay already running for
        this station keeps whatever it was started with: re-deciding it
        would mean tearing the station down and reconnecting mid-listen,
        and the setting takes effect on the next station either way.

        Not under play_lock: /play-url calls this holding it, and a local
        player must not wait for a cast. Instead the newest start or stop
        wins, and a start overtaken by one raises RadioStartSupersededError."""
        running = self.reusable_radio_relay(url)
        if running is not None:
            self.stop_radio_metadata_watch()
            return running
        start = self._radio_relay_start
        if start is None or start.relay.url != url:
            await self.stop_radio_relay()
            relay = self._new_radio_relay(url, content_type, max_bitrate_kbps, preferred_format)
            start = _RelayStart(relay, asyncio.create_task(relay.start()))
            self._radio_relay_start = start
        relay = start.relay
        start.waiters += 1
        try:
            # Shielded: one request going away must not fail the others
            # waiting for the same station.
            await asyncio.shield(start.task)
        except BaseException:
            if start.waiters == 1 and self._radio_relay_start is start:
                await self.stop_radio_relay()
            raise
        finally:
            start.waiters -= 1
        if self.radio_relay is relay:
            return relay  # another request waiting for it was first
        if self._radio_relay_start is not start:
            raise RadioStartSupersededError
        self._radio_relay_start = None
        self.radio_relay = relay
        self.last_radio_redispatch = 0.0
        # The relay reads the titles itself, so a watch left over from direct
        # playback would be a second connection to the station - and one that
        # reconnects on its own forever. Stopped only now that radio_relay is
        # set, so the relay's first title survives (see
        # stop_radio_metadata_watch()).
        self.stop_radio_metadata_watch()
        return relay

    def stop_mix(self) -> None:
        """End the running mix, if any - see AppState.mix."""
        mix, self.state.mix = self.state.mix, None
        self.state.preview = None
        if mix is not None:
            mix.stop()

    async def stop_radio_relay(self) -> None:
        # radio_position_tracker (core/radio_position.py) shares this exact
        # lifetime boundary — both represent "radio is currently casting"
        # and tear down together, at every call site this already has.
        # Unconditional, not nested in the guard below: the tracker doesn't
        # need a relay to exist (it polls the device directly), so it can
        # be set even in cast_directly mode, where radio_relay itself never
        # is.
        self.radio_position_tracker = None
        # See stop_radio_metadata_watch()'s own comment for why the clear
        # lives here as well as there, rather than only there - this is the
        # half of it that runs when a relay *is* what was reporting.
        self.radio_title = None
        self.radio_bitrate = None
        self.radio_codec = None
        self.radio_icy_pending_injection = None
        self.radio_icy_last_injected = None
        self.radio_icy_measured_lag = None
        if self._radio_relay_start is not None:
            start, self._radio_relay_start = self._radio_relay_start, None
            await start.relay.stop()
        if self.radio_relay is not None:
            relay, self.radio_relay = self.radio_relay, None
            self.last_radio_redispatch = 0.0
            # Whatever connection a device had is over with the relay it was
            # to — nothing left for radio_is_buffering() to measure against.
            self.radio_device_connected_at = None
            await relay.stop()


# How long a sign-in counts before its media server is asked again: a password
# changed there ends it, without the devices that know the new one noticing.
_RECHECK_SECONDS = 600


@dataclass
class _SignIn:
    session_id: str
    # As it was signed in with. None where nothing can be asked again.
    media: MediaClient | None
    checked: float


class SessionRegistry:
    def __init__(self):
        self._sessions: dict[str, SessionState] = {}
        # What the signed-in devices show (core/session_keys.py), and the
        # session each opens.
        self._keys: dict[str, _SignIn] = {}
        self._rechecks: set[asyncio.Task] = set()
        self._lock = asyncio.Lock()

    async def get_or_create(self, session_id: str) -> SessionState:
        async with self._lock:
            session = self._sessions.get(session_id)
            if session is None:
                session = SessionState(session_id)
                self._sessions[session_id] = session
            session.touch()
            return session

    def get(self, session_id: str) -> SessionState | None:
        """Read-only lookup — unlike get_or_create, does not create a session
        or touch last_seen. For displaying another session's info (e.g. the
        display_name behind a device claim) without side effects."""
        return self._sessions.get(session_id)

    def let_in(self, key: str, session: SessionState, media: MediaClient | None = None) -> None:
        self._keys[key] = _SignIn(session.session_id, media, time.monotonic())

    def by_key(self, key: str) -> SessionState | None:
        sign_in = self._keys.get(key)
        return self._sessions.get(sign_in.session_id) if sign_in else None

    def forget_key(self, key: str) -> None:
        """One device signed out. The others of its account stay."""
        self._keys.pop(key, None)

    def recheck(self, key: str) -> None:
        """Asks the media server now and then whether it still takes the login
        behind `key`. In the background: whoever is asking does not wait."""
        sign_in = self._keys.get(key)
        now = time.monotonic()
        if sign_in is None or sign_in.media is None or now - sign_in.checked < _RECHECK_SECONDS:
            return
        sign_in.checked = now
        task = asyncio.create_task(self._ask_again(key, sign_in))
        self._rechecks.add(task)
        task.add_done_callback(self._rechecks.discard)

    async def _ask_again(self, key: str, sign_in: _SignIn) -> None:
        try:
            await asyncio.to_thread(sign_in.media.ping)
        except LoginFailed as e:
            # Anything but a clear no says nothing about the login.
            if e.reason == REASON_REJECTED and self._keys.get(key) is sign_in:
                self.forget_key(key)
                logger.info(f"[session] {sign_in.session_id}: a login is no longer valid")
        except Exception as e:
            logger.debug(f"[session] {sign_in.session_id}: login not checked: {e}")

    def by_stream_key(self, stream_key: str) -> SessionState | None:
        return next((s for s in self.all() if s.stream_key == stream_key), None)

    def sign_out(self, session: SessionState) -> None:
        """Nobody gets into the session any more until the next /config."""
        session.authenticated = False
        self._forget_keys(session.session_id)

    def _forget_keys(self, session_id: str) -> None:
        self._keys = {k: s for k, s in self._keys.items() if s.session_id != session_id}

    def all(self) -> list[SessionState]:
        return list(self._sessions.values())

    async def remove(self, session_id: str) -> SessionState | None:
        async with self._lock:
            self._forget_keys(session_id)
            return self._sessions.pop(session_id, None)


registry = SessionRegistry()


def session_account(session: SessionState) -> Account | None:
    """The account this session's listening history and settings are filed
    under. None for a session the server gave no name for (possible on
    Plex): with nothing to file it under, it has none."""
    if not session.account_username:
        return None
    return Account(
        session.account_server_type, session.account_server_url, session.account_username
    )


def holder_name(holder: str | None, target_type: str, name: str) -> str | None:
    """Who to show as holding a speaker: a local session's name, or the
    label another connect gave its claim (core/claims.py)."""
    if holder is None:
        return None
    if is_remote(holder):
        return claims.remote_label(holder, target_type, name)
    session = registry.get(holder)
    return session.display_name if session else None


def _session_of(x_connect_session: str | None, session: str | None) -> SessionState | None:
    key = x_connect_session or session
    return registry.by_key(key) if key else registry.get(DEFAULT_SESSION_ID)


async def get_session(
    x_connect_session: str | None = Header(default=None),
    session: str | None = Query(default=None),
) -> SessionState:
    """For the few routes that answer before anyone is signed in. They get an
    empty session then, which is not kept."""
    existing = _session_of(x_connect_session, session)
    if existing is None:
        return SessionState("")
    existing.touch()
    return existing


async def require_authenticated_session(
    x_connect_session: str | None = Header(default=None),
    session: str | None = Query(default=None),
) -> SessionState:
    """401 unless the request shows the key /config gave out for a verified
    login. Behind nginx the token alone says nothing about who is asking (it
    is added to every request), so this is what every route wants that is not
    part of signing in."""
    existing = _session_of(x_connect_session, session)
    if existing is None or not existing.authenticated:
        raise HTTPException(
            status_code=401,
            detail="Session not authenticated — call /config with valid media-server "
            "credentials first",
        )
    existing.touch()
    registry.recheck(x_connect_session or session or "")
    return existing


def still_signed_in(
    x_connect_session: str | None = Header(default=None),
    session: str | None = Query(default=None),
) -> Callable[[], bool]:
    """For a connection that stays open: whether it would still be let in."""

    def check() -> bool:
        existing = _session_of(x_connect_session, session)
        registry.recheck(x_connect_session or session or "")
        return existing is not None and existing.authenticated

    return check


def manages_installation(session: SessionState) -> bool:
    """Whether this session may change what everyone on this Beacon shares.
    The desktop app belongs to the person signed in to it."""
    return session.account_is_admin or not auth.HOSTED


async def require_installation_admin(
    session: SessionState = Depends(require_authenticated_session),
) -> SessionState:
    if not manages_installation(session):
        raise HTTPException(status_code=403, detail="Server administrator rights required")
    return session


# How far the probed length may differ from the music server's own before it
# is treated as measuring something else entirely (a redirect to a different
# file, a live stream) and ignored. Generous: the two legitimately disagree
# by up to a second from whole-second rounding alone, and by a bit more for
# formats whose metadata duration is derived from a bitrate estimate.
_DURATION_SANITY_WINDOW = 5.0


def playback_duration(st) -> float:
    """Where in the current track playback ends, in seconds.

    Once ffmpeg has written the last of it, that is where the audio sent
    ends (AppState.sent_audio_end): the device stops there whatever the
    track's listed length says. A VBR MP3 without a Xing header can be
    listed half a minute off its real length, and a seek into one lands
    somewhere near the asked-for second, not on it (#56).

    Before that, the length ffmpeg measured off the file itself (hundredths
    of a second — see core/streamer.py's _DURATION_RE) over the music
    server's metadata, which is whole seconds and, for Jellyfin/Plex,
    truncated rather than rounded. Scheduling the end of a track off the
    metadata figure ends it early by that rounding error, which is audible
    on tracks that stop abruptly: the queue advances, the device gets a new
    URI, and the tail is simply gone.

    Falls back to the metadata duration whenever nothing was probed (the
    forced/probe-failed fallback tiers, radio) or the probed value disagrees
    with it wildly enough to look like it measured something else — see
    _DURATION_SANITY_WINDOW."""
    sent = st.sent_audio_end
    if sent is not None and sent[0] == st.clock.play_generation:
        return sent[1]
    metadata = float(st.current_track.duration) if st.current_track else 0.0
    probed = st.current_output_format.source_duration
    if probed is None or metadata <= 0:
        return metadata
    if abs(probed - metadata) > _DURATION_SANITY_WINDOW:
        return metadata
    return probed


def compute_position(session: SessionState) -> float:
    """Return elapsed seconds into the current track, clamped to track duration.

    See PlaybackClock.elapsed() for the buffering-delay correction — this just
    adds the duration clamp, since the clock itself doesn't know about tracks.
    """
    st = session.state
    if not st.is_streaming or not st.clock.play_start_time:
        return 0.0
    elapsed = st.clock.elapsed()
    if st.mix is not None:
        # A mix's clock counts stream time; the timeline says where in which
        # song that is (core/mix_timeline.py).
        heard = st.mix.timeline.at_time(max(elapsed, 0.0))
        elapsed = heard.position if heard is not None and heard.song_id else 0.0
    if st.current_track:
        return min(elapsed, float(st.current_track.duration))
    return elapsed


def clock_position(session: SessionState) -> float:
    """Where to freeze the clock when playback stops: the song position,
    or for a mix its stream time - what its clock counts, and what a
    resume maps back to a song (core/mix_cast.py)."""
    st = session.state
    if st.mix is not None:
        return max(st.clock.elapsed(), 0.0) if st.is_streaming else st.clock.resume_offset
    return compute_position(session)


def radio_is_buffering(session: SessionState) -> bool:
    """Whether a cast device is still filling its own startup buffer for the
    station currently playing — build_status_dict()'s `radio_buffering`,
    which SeekBar.vue swaps in for its live-elapsed readout.

    Two ways of knowing, because only some devices tell us. A
    RadioPositionTracker (core/radio_position.py) is the real answer where
    one exists: it watches the device's own reported position and latches
    `ready` the moment it actually starts moving.

    Where none exists, this falls back to how long the device has been
    connected to the relay, against the expected size of its buffer. Only
    the second half of that is a guess: the connection is observed (see
    SessionState.radio_device_connected_at) and the relay was measured
    handing it exactly 1x real time, so wall time since it *is* the audio
    the device holds. That case used to just report False, which read as
    "done buffering" — and since 2026-09-04 it is the *normal* case for a relayed
    Sonos, the device with the largest measured buffer of the three
    (4.7-5.0s, see core/visualizer_feed.py's ASSUMED_DEVICE_LEAD_SECONDS):
    core/state.py's first_radio_position_delivery() excludes it from
    position tracking entirely, because over x-rincon-mp3radio:// it reports
    a flat 0.00s. So the seek bar went straight to counting up from 0:00
    while the speaker was still silent — the indicator was missing on
    exactly the cast that needs it most. AirPlay lands here too, having no
    radio position to poll at all.

    radio_icy_measured_lag first if one exists, the fixed guess otherwise —
    but as of core/icy_metadata.py's ICY_ROUND_TRIP_ENV that measurement is
    no longer armed by default, so this now normally means the fixed guess
    every time. Not a loss: core/visualizer_feed.py's _FirstByteClock
    docstring has the measurement itself (noisy, and biased low in a way
    that gets *worse* with more samples) tried and rejected for the exact
    same "how long is this device's own startup buffer" question, in favor
    of that same fixed guess. Re-enabling the env var brings this back too,
    for whoever next wants the real device data over the guess.

    Local playback is never "buffering" here: there is no cast device in
    the picture, and the browser's own <audio> element handles its own."""
    st = session.state
    if not st.radio_info or not st.is_streaming or st.clock.is_paused:
        return False
    tracker = session.radio_position_tracker
    if tracker is not None:
        return not tracker.ready
    if st.active_delivery is None:
        return False
    lead = session.radio_icy_measured_lag
    if lead is None:
        lead = ASSUMED_DEVICE_LEAD_SECONDS
    # The device's buffer fills from the moment *it* connected to the relay,
    # which this session records rather than assumes (see
    # SessionState.radio_device_connected_at). /play-url's own clock.start()
    # runs after target.play() has returned and the device connects inside
    # that call, so the fallback below starts the window late by whatever is
    # left of the dispatch after that — which is time the device has already
    # spent buffering.
    connected_at = session.radio_device_connected_at
    if connected_at is not None:
        return time.monotonic() - connected_at < lead
    # No connection of the device's own to go by: casting straight to the
    # station (PlayUrlRequest.cast_directly) never opens one here. Wall time
    # since the dispatch is the only reference left.
    #
    # elapsed_since_stream_start(), not elapsed(): it re-zeroes on /resume
    # and /seek, correctly — a device that reconnects re-incurs that same
    # startup buffer, and a Sonos auto-pause/resume seconds into its own
    # dispatch is routine (see core/radio_position.py).
    return st.clock.elapsed_since_stream_start() < lead


# Fields a feature adds to the status of sessions it has a stake in - party
# mode's wishes, for the host's cast (core/party_queue.py). Registered
# rather than imported here, so this module does not depend on them.
STATUS_EXTRAS: list = []


def _current_song_status(session: SessionState) -> dict | None:
    t = session.state.current_track
    if t is None:
        return None
    return {
        "id": t.id,
        "artist": t.artist,
        "album": t.album,
        "cover_art_url": session.media.get_cover_art_url(t.cover_art_id),
        "duration": t.duration,
        "title": t.title,
    }


def _targets_status(session: SessionState) -> list[dict]:
    st = session.state
    targets = []
    # What a device would be handed for the station playing right now — the
    # Sonos half of supports_radio_position() depends on it (see
    # core/state.py). Empty when no station is playing, which is also when
    # the flag it feeds means nothing to anybody.
    radio_url = radio_dispatch_url(session.stream_key, st.radio_info) if st.radio_info else ""
    for target_type, name in list_target_pairs(st.active_delivery):
        key = f"{target_type}:{name}"
        volume, muted = st.device_volumes.get(key, (None, None))
        targets.append(
            {
                "name": name,
                "type": target_type,
                "volume": volume,
                "muted": muted,
                # Whether this device reports its own volume changes, so a
                # client can stop asking it every few seconds — per device,
                # not per type: two DLNA renderers differ on whether they
                # accept a subscription at all. See core/device_volume.py.
                "volume_push": pushes_volume(target_type, name),
                # Whether this device's own reported position is worth
                # watching for a *station* — what makes the radio
                # visualizer and the buffering indicator possible for a
                # cast (see core/radio_position.py). Reported rather than
                # left to the client to work out: the frontend used to keep
                # its own copy of the delivery-type list in
                # stores/connect.ts, hand-synced with core/state.py's, with
                # nothing to catch the two drifting apart — and the copy
                # could not have known about the Sonos-while-relayed
                # exception at all, since that depends on the URL this
                # session is dispatching.
                "supports_radio_position": supports_radio_position(target_type, radio_url),
                # The device's own repeat setting, None where unknown - see
                # routes/upnp.py's _REPEATING_PLAY_MODES.
                "device_repeat": st.device_repeat.get(key),
            }
        )
    return targets


def _stream_info(st) -> dict:
    fmt = st.current_output_format
    return {
        # "transcoding" is derived rather than a stored flag: every copy-tier
        # label ends in "(copy)" (see core/streamer.py's resolve_output_format())
        # and nothing else ever does, so this can't drift out of sync with the
        # label text the way a second, hand-set boolean could.
        "label": fmt.label,
        "content_type": fmt.content_type,
        "transcoding": "copy" not in fmt.label,
        "source_codec": fmt.source_codec,
        "source_sample_rate": fmt.source_sample_rate,
        "source_bit_depth": fmt.source_bit_depth,
        "source_bitrate_kbps": fmt.source_bitrate_kbps,
        "source_channels": fmt.source_channels,
        # Only set where the output is actually forced away from the
        # source's own numbers, and why this track is being transcoded at
        # all — see OutputFormat's own comment on both.
        "target_sample_rate": fmt.target_sample_rate,
        "target_bit_depth": fmt.target_bit_depth,
        "target_channels": fmt.target_channels,
        "target_bitrate_kbps": fmt.target_bitrate_kbps,
        "transcode_reason": fmt.transcode_reason,
        "transcode_reasons": fmt.transcode_reasons,
        "active_connections": st.active_stream_connections,
        # Process-wide, not session-scoped — see core/loop_health.py. A short
        # window (30s) rather than the module's full 120s history: this is
        # meant to answer "is anything wrong *right now*", not carry a stall
        # from ten minutes ago forward on every status tick after it.
        "loop_lag": peak_lag(30.0),
    }


def next_locked(session: SessionState) -> bool:
    """With transitions on: the song after the current one is settled in the
    mix, so it has to stay where it is in the queue (stores/playback.ts's
    lockedNextIndex)."""
    st = session.state
    return (
        st.mix is not None
        and st.preview is None
        # What is settled then is the picked song itself, not its next.
        and st.mix.picked is None
        and st.mix.next_locked(clock_position(session))
    )


def settled_items(session: SessionState) -> list:
    """The song heard and the ones the mix has settled on after it (see
    MixEngine.settled()); empty without a mix over the queue."""
    st = session.state
    if st.mix is None or st.preview is not None:
        return []
    return st.mix.settled(clock_position(session))


def _locked_song_ids(session: SessionState) -> list[str]:
    """The songs next_locked() holds for, which need not be the very next in
    the queue."""
    settled = settled_items(session)[1:] if next_locked(session) else []
    return [item.song_id for item in settled]


def build_status_dict(
    session: SessionState,
    displaced: bool = False,
    interrupted: bool = False,
    orphaned: bool = False,
    delivery_error: dict | None = None,
    skipped_server: dict | None = None,
) -> dict:
    """Build the full status payload shared by /status and SSE /events.

    `displaced` is only ever True for the single broadcast displace_target()
    fires right after a takeover steals this session's device — it tells the
    frontend this particular streaming->false transition was a takeover, not
    the user stopping playback themselves, so it should just go quiet
    instead of picking playback back up over local speakers (see
    playback.ts's connect.$subscribe handler).

    `interrupted` is the same shape for a different event: the single
    broadcast fired when a cast device dropped its connection and never came
    back. It says "this stopped and nobody asked for it" - the frontend turns
    that into a toast offering to pick playback back up. A one-shot flag on
    the payload rather than state on the session, deliberately: there is
    nothing to clear afterwards, and a client connecting later should not be
    told about an interruption it never witnessed.

    `orphaned` is the third, for a station given up on because nothing was
    listening to it any more (_radio_relay_orphaned()). It says the same
    thing `displaced` does about this streaming->false transition - the
    person at this app did not ask for it, so nothing here should start
    making sound on its own - and it is a separate flag only because the
    reason differs: the device left, rather than being taken away. Not
    `interrupted`, whose offer to carry on has nothing left to act on by
    then: that resume re-dispatches active_delivery/current_track (see
    core/stream_disconnect.py's resume_after_interruption()), and a station has
    neither.

    `delivery_error` is a fourth one of the same shape, for the one failure
    that has no request to answer: a device that accepted what it was
    given and then reported on its own event channel that it isn't playing
    it (see routes/upnp.py). Same body delivery/errors.py builds for a
    failed dispatch, so the frontend has one thing to understand rather
    than two.

    `skipped_server` is the fifth: the key and state of a linked server whose
    songs the queue goes past (core/server_away.py)."""
    elapsed = compute_position(session)
    st = session.state

    status = {
        "current_song": _current_song_status(session),
        "stream_info": _stream_info(st),
        # The full queue (history included) and where current_track sits in
        # it — see AppState.queue's comment. Lets every client sharing this
        # session (not just whichever one dispatched it) mirror the same
        # queue/now-playing in its own UI, see stores/playback.ts's
        # queue-adoption logic.
        "queue": st.queue,
        "current_song_index": st.queue_index,
        # Standing shuffle/repeat preferences — see AppState.shuffle/
        # repeat_mode's comment. original_queue matters together with
        # shuffle: it's what stores/playback.ts's toggleShuffle() reverts
        # `queue` to when switching shuffle off, so every client needs the
        # same one, not just the same on/off flag.
        "original_queue": st.original_queue,
        "shuffle": st.shuffle,
        "repeat_mode": st.repeat_mode,
        # Reported for the same reason as the two above: it is a standing
        # preference of the *session*, and every client sharing it has to be
        # able to show the truth rather than whatever its own storage
        # happens to remember. Left out until 2026-08-28, which made the
        # backend's own top-up (maybe_autoplay_topup in core/queue_advance.py)
        # look like it ignored the setting: this value only ever changes on
        # /play and /queue, so a phone that had Autoplay off but only ever
        # sent transport commands never corrected it, watched the queue grow
        # anyway, and had no way to find out why.
        "autoplay_enabled": st.autoplay_enabled,
        # The newest dispatch this session took (play_seq). A client numbers
        # its next request above it: connect sets it from its own clock when
        # it moves the queue itself (core/queue_jump.py), and a client whose
        # clock runs behind would otherwise have its clicks dropped as stale
        # until its clock caught up - Autoplay switching itself back off.
        "play_seq": session.play_seq,
        "next_locked": next_locked(session),
        "locked_song_ids": _locked_song_ids(session),
        # With transitions on: when the next song blends in, for clients to
        # show it coming (see MixEngine.transitions()).
        "transitions": st.mix.transitions(clock_position(session))
        if st.mix is not None and st.preview is None
        else [],
        # A preview over the queue (core/mix_cast.py), which the queue
        # fields above do not show - see stores/playback.ts's preview.
        "preview": st.preview.describe() if st.preview is not None else None,
        "elapsed": elapsed,
        # Seconds until the song picked by hand fades in over current_song
        # (core/mix_cast.py's fade_to()), else None. The queue already stands
        # at the picked one.
        "starts_in": st.mix.pick_starts_in(clock_position(session)) if st.mix is not None else None,
        "ended": st.track_ended,
        # See AppState.song_starts.
        "song_starts": st.song_starts,
        # Whether current_song already counts as played: connect counts a cast
        # itself (core/cast_plays.py), and a window only follows.
        "play_counted": st.listen.counted,
        "paused": st.clock.is_paused,
        "radio": st.radio_info,
        # True while a cast device is still filling its own startup buffer
        # for the current station — see radio_is_buffering() for the two
        # ways of knowing that, and why the second one had to be added.
        "radio_buffering": radio_is_buffering(session),
        "streaming": st.is_streaming,
        "targets": _targets_status(session),
        "total_songs": len(st.queue),
        "displaced": displaced,
        "interrupted": interrupted,
        "orphaned": orphaned,
        "delivery_error": delivery_error,
        "skipped_server": skipped_server,
    }
    for extra in STATUS_EXTRAS:
        status.update(extra(session))
    return status


async def mark_interrupted(session: SessionState) -> None:
    """Record that playback stopped without anyone asking, and tell every
    client watching this session.

    Lives here rather than next to either of its callers because it has
    two: core/stream_disconnect.py's mark_disconnected_if_not_reconnected(), for a
    device that closed its GET /stream connection and never came back, and
    delivery/airplay.py, whose push to the device failed outright. The two
    arrive at the same conclusion by very different routes — one after a
    grace period spent waiting for a reconnect that never happened, the
    other immediately, because a failed push leaves nothing ambiguous.

    The order below is load-bearing and was arrived at by two separate
    live bugs, so it is worth stating rather than rediscovering:

    - The position is read *before* is_streaming flips. compute_position()
      reads that flag itself and returns 0.0 once it is False, so reading
      it afterwards makes every interruption look like it happened at
      0:00, wherever the device actually was.
    - The clock is then paused at that position rather than left running.
      PlaybackClock.elapsed() has no notion of is_streaming and keeps
      advancing with the wall clock whether or not anything is playing.
      Without this, a resume minutes later seeks FFmpeg to wherever the
      clock got to — past the track's own end on anything but an immediate
      one, which FFmpeg answers with silence and no error. Observed live
      2026-08-24: a drop ~10s into a 222s track, resumed ~10 minutes
      later, produced a 200 response and no audio at all.

    `interrupted=True` marks this particular streaming->false transition as
    "nobody asked for this", which is what lets the frontend offer to pick
    playback back up instead of just going quiet. Beacon deliberately does
    not resume on its own for the pull-based targets: a device stopping by
    itself and a person pressing stop on the speaker are indistinguishable
    from here. AirPlay's failed push *is* distinguishable, but it reports
    through this same function anyway, so the interruption looks identical
    to the user whichever target it came from.
    """
    st = session.state
    position = clock_position(session)
    if st.stopped_at is not None and st.stopped_at[0] == st.clock.play_generation:
        # Noticed only now: the clock ran on in silence meanwhile.
        position = min(position, st.stopped_at[1])
    st.is_streaming = False
    st.clock.pause(position)
    if st.mix is not None:
        st.mix.freeze()
    await session.event_bus.broadcast(build_status_dict(session, interrupted=True))


async def mark_delivery_failed(session: SessionState, delivery_error: dict) -> None:
    """Record that a device already told to play never started, and say why.

    For a failure no request is left to answer: a device refusing the stream
    after play() has already returned (see delivery/airplay.py, and the late
    LOAD answer in delivery/chromecast.py). Stops the session exactly
    as mark_interrupted() does, for the same reasons, but offers no resume:
    nothing had started that could be picked up again."""
    st = session.state
    position = clock_position(session)
    st.is_streaming = False
    st.clock.pause(position)
    if st.mix is not None:
        st.mix.freeze()
    await session.event_bus.broadcast(build_status_dict(session, delivery_error=delivery_error))


def track_label(session: SessionState) -> str | None:
    """Short "what's playing" label for a session — used to annotate a
    claimed device in /discover (e.g. "in use by X, playing Y") so another
    session can see what they'd be taking over before doing so."""
    st = session.state
    if st.current_track:
        t = st.current_track
        return f"{t.artist} - {t.title}" if t.artist else t.title
    if st.radio_info:
        return st.radio_info.get("title")
    return None


# ── Claim enforcement / takeover ─────────────────────────────────────────────


async def check_claims(
    target: BaseDelivery | DeliveryManager, session: SessionState, force: bool = False
) -> tuple[dict | None, list[tuple[str, str, str]]]:
    """Claim every (type, name) pair the resolved delivery touches — including
    Sonos multiroom followers pulled in by grouping, since list_target_pairs()
    reflects the *resolved* delivery, not just the request's explicit targets.

    force=False (Phase 1 default): refuses on any conflict — returns a
    device_in_use error dict and an empty displaced list.

    force=True (Phase 2 takeover): always succeeds — returns None and the
    list of (type, name, previous_owner) pairs that got displaced, for the
    caller to pass to displace_target() so the previous owner's delivery
    actually stops and its SSE reflects the loss.
    """
    pairs = list_target_pairs(target)
    if force:
        displaced = await claims.force_claim_many(pairs, session.session_id)
        return None, displaced

    conflict = await claims.claim_many(pairs, session.session_id)
    if conflict is None:
        return None, []
    target_type, name, owner = conflict
    return {
        "device": {"name": name, "type": target_type},
        "error": "device_in_use",
        "owner": holder_name(owner, target_type, name) or "another session",
    }, []


async def release_claims(target, session: SessionState) -> None:
    """Release every (type, name) claim `target` holds for `session` — used
    when a delivery's play() raises right after the claim was granted, so a
    failed dispatch doesn't leave the device locked to this session
    (device_in_use for everyone else) with nothing actually playing on it."""
    for target_type, name in list_target_pairs(target):
        await claims.release(target_type, name, session.session_id)


def check_ownership(target_type: str, name: str, session: SessionState) -> dict | None:
    """Read-only claim check for actions (e.g. volume) on a device that's
    already claimed elsewhere — unlike check_claims(), this never claims the
    device itself, it only rejects when a *different* session currently owns
    it. Returns the same device_in_use error shape as check_claims(), or None
    when the device is unclaimed or owned by this session."""
    owner = claims.holder_of(target_type, name)
    if owner is None or owner == session.session_id:
        return None
    return {
        "device": {"name": name, "type": target_type},
        "error": "device_in_use",
        "owner": holder_name(owner, target_type, name) or "another session",
    }


async def displace_target(owner_session: SessionState, target_type: str, name: str) -> None:
    """Stop delivery to a single (type, name) target within owner_session,
    without touching the rest of its active_delivery — e.g. a takeover only
    steals the one Sonos speaker/Chromecast a new session claimed, not every
    device owner_session is still legitimately streaming to.

    Broadcasts on owner_session's own event_bus afterwards, so its existing
    SSE connection naturally reflects the loss — no separate push mechanism
    needed (see use-connect-session.ts's "external stop" effect).

    Mutates active_delivery/is_streaming under owner_session's own
    play_lock, same as /play, /pause, /seek etc. (see that field's
    docstring) — otherwise one of those handlers running concurrently on
    the victim session can finish just after this function reads/writes
    that state and clobber it (e.g. overwrite the "displaced" broadcast
    below with its own default displaced=False once it resumes and
    broadcasts its own status). Bounded by a timeout rather than awaited
    unconditionally: the caller here (_claim_or_takeover) is itself
    already holding *its own* session's play_lock, so an unbounded wait
    would risk a cross-session deadlock if two sessions force-takeover
    each other's devices in the same instant. On timeout, falls back to
    the old best-effort (racy but non-blocking) behavior rather than
    hanging the request."""

    def _apply(st) -> BaseDelivery | None:
        """Re-reads st.active_delivery (rather than trusting a value
        captured before the lock) since it may have changed while this
        function was waiting to acquire the lock — e.g. the victim's own
        /stop already cleared it. Returns the stopped delivery, or None if
        there's nothing left to stop."""
        active = st.active_delivery
        cls = delivery_class_for(target_type)
        if active is None or cls is None:
            return None
        if isinstance(active, DeliveryManager):
            lost = next(
                (d for d in active.deliveries if isinstance(d, cls) and d.target == name), None
            )
            if lost is None:
                return None
            remaining = [d for d in active.deliveries if d is not lost]
        elif isinstance(active, cls) and active.target == name:
            lost = active
            remaining = []
        else:
            return None

        if not remaining:
            st.is_streaming = False
            st.active_delivery = None
        elif len(remaining) == 1:
            st.active_delivery = remaining[0]
        else:
            st.active_delivery = DeliveryManager.from_deliveries(remaining)
        # See active_delivery_seq's own comment in core/state.py — bumped
        # here regardless of which of the two call sites below reached
        # this (the locked path doesn't strictly need it, already
        # serialized against /play by play_lock itself, but there's no
        # harm in it being consistent either way).
        st.active_delivery_seq += 1
        return lost

    st = owner_session.state
    try:
        async with asyncio.timeout(2.0):
            async with owner_session.play_lock:
                lost = _apply(st)
    except TimeoutError:
        logger.warning(
            f"[displace] Timed out waiting for {owner_session.session_id}'s play_lock; "
            "applying displacement without it"
        )
        lost = _apply(st)

    if lost is None:
        return

    try:
        await lost.stop()
    except Exception as e:
        logger.debug(f"[displace] stopping displaced delivery failed: {e}")

    await owner_session.event_bus.broadcast(build_status_dict(owner_session, displaced=True))


# ── Session lifecycle ────────────────────────────────────────────────────────

SESSION_REAP_INTERVAL = 60
SESSION_IDLE_TIMEOUT = int(os.getenv("SESSION_IDLE_TIMEOUT", str(60 * 30)))
# How long a *paused* cast keeps its speaker, its claim and its queue after
# the last client went away — see reap_once(), which measures it against the
# same last_seen as SESSION_IDLE_TIMEOUT, since /pause is itself a request
# and touches it. Deliberately much longer than the ordinary idle timeout:
# coming back to a paused cast after a while is normal use, and stopping the
# device under somebody is the one teardown nobody asked for. But it is a
# limit rather than an exemption — an unbounded one left a Sonos claimed
# from 17:01 to 22:17 with nobody listening (observed live 2026-09-11).
PAUSED_IDLE_TIMEOUT = int(os.getenv("PAUSED_IDLE_TIMEOUT", str(60 * 60 * 2)))


def current_stream_dispatch(session: SessionState) -> tuple[str, str]:
    """(url, content_type) a device is handed for what this session plays now.

    Radio goes by its own dispatch URL - it has no track loaded, and the
    /stream proxy answers 204 without one - announced as the station's type
    probed at play time; a device told anything else refuses an AAC station
    (see core/stream_format.py). A track goes through /stream, as whatever
    /play resolved, which is what /stream sends."""
    st = session.state
    if st.radio_info:
        return (
            radio_dispatch_url(session.stream_key, st.radio_info),
            radio_content_type(st.radio_info),
        )
    content_type = st.current_output_format.content_type
    return stream_url(session.stream_key, content_type), content_type


def _current_track_play_args(
    session: SessionState,
) -> tuple[str, str, str | None, float | None, str]:
    """Return (title, artist, album_art_url, duration, album) for the current
    track, used when restarting the stream (resume/seek) so Now-Playing
    metadata isn't lost. album_art_url uses internal=True — it's fetched
    directly by the cast device (Sonos/Chromecast/AirPlay/DLNA), not the
    browser, so it must use a LAN-reachable address (see MediaClient.
    get_cover_art_url's docstring)."""
    track = session.state.current_track
    if not track:
        return "Connect", "", None, None, ""
    return (
        track.title,
        track.artist,
        session.media.get_cover_art_url(track.cover_art_id, internal=True),
        float(track.duration),
        track.album,
    )


def current_reconnect_args(
    session: SessionState,
) -> tuple[str, str, str, str | None, float | None, str, str]:
    """Return (url, title, artist, album_art_url, duration, album,
    content_type) to hand back to target.play() when reconnecting to
    whatever's currently loaded — used by /resume and /seek. A queued track
    goes back through the FFmpeg /stream proxy; radio has no track loaded
    (session.state.current_track is None for it — see /play-url) and must
    reconnect to its own raw URL instead, or the device gets a 204 from
    /stream and silently stops. content_type reuses whatever /play already
    resolved for current_track (see core/streamer.py's resolve_output_format())
    — the track hasn't changed, so there's no need to probe again."""
    st = session.state
    url, content_type = current_stream_dispatch(session)
    if st.radio_info:
        return url, st.radio_info["title"], "", None, None, "", content_type
    title, artist, album_art_url, duration, album = _current_track_play_args(session)
    if st.mix is not None:
        duration = None  # a mix goes on with the queue
    return url, title, artist, album_art_url, duration, album, content_type


def is_this_sessions_stream(session: SessionState, uri: str) -> bool:
    """Whether a device reporting `uri` plays this session's /stream URL.

    Compared without the format extension the dispatched URL carries
    (stream_url()'s `content_type`) and the device reports back verbatim,
    rather than rebuilding it from the session's current format — which can
    have moved on, or not be set yet, since the dispatch. And on the default
    address: the device was handed the one in its own network."""
    return strip_stream_extension(on_default_address(uri)) == stream_url(session.stream_key)


def is_this_sessions_station(session: SessionState, uri: str) -> bool:
    """Whether a device reporting `uri` plays the station this session sent
    it: Beacon's own relay of it, or the station's own URL when it went to
    the device directly (core/state.py's radio_dispatch_url()). Compared
    whole, unlike a /stream URL: a station URL ending in a format extension
    of its own is not ours to trim off."""
    dispatched = radio_dispatch_url(session.stream_key, session.state.radio_info)
    return on_default_address(uri) == on_default_address(dispatched)


async def _device_is_still_ours(session: SessionState) -> bool:
    """Whether the device this session was casting to is still playing the
    stream *this* session handed it — see reap_once() for why that question
    exists at all.

    Compares the device's own reported URI against what was dispatched: our
    /stream URL (which carries this instance's port and this session's id,
    so a different Beacon instance's stream is distinguishable even when it
    happens to use the same session id — session ids come from the media
    server login, so two instances serving the same user genuinely share
    one) or, for radio, whatever went out for the station.

    A device that can't answer, or fails to, counts as ours: unchanged
    behaviour for AirPlay and anything else with no transport to query, and
    the safer default for our own housekeeping — leaving a speaker playing
    forever is a worse outcome than a stop that was already justified when
    the session was still alive."""
    st = session.state
    if st.active_delivery is None:
        return False
    try:
        uri = await st.active_delivery.current_uri()
    except Exception as e:
        logger.debug(f"[reap] {session.session_id}: could not read device URI: {e}")
        return True
    if uri is None:
        return True
    if st.radio_info:
        matches = is_this_sessions_station(session, uri)
    else:
        matches = is_this_sessions_stream(session, uri)
    if matches:
        return True
    logger.info(
        f"[reap] {session.session_id}: leaving {st.active_delivery!r} alone — it plays "
        f"{uri[:80]!r}, not this session's stream"
    )
    return False


async def reap_once() -> list[str]:
    """Release claims and forget any session that's been idle past
    SESSION_IDLE_TIMEOUT, stopping its device if it's still sitting on our
    stream. Returns the session ids that were reaped, mainly so tests don't
    need to duplicate this logic to assert on it.

    "Idle" is deliberately more than just last_seen, and a paused cast gets
    its own, much longer PAUSED_IDLE_TIMEOUT — see the loop below."""
    now = time.time()
    reaped = []
    for session in registry.all():
        if now - session.last_seen <= SESSION_IDLE_TIMEOUT:
            continue
        # last_seen alone is NOT enough to call a session idle, because
        # nothing about casting touches it once a track is under way: the
        # /events heartbeat needs a client with the app open, and each GET
        # /stream connection touches it exactly once, when the device opens
        # it — one touch per *track*, not per minute.
        #
        # So a track longer than SESSION_IDLE_TIMEOUT, played with no app
        # window anywhere, ages its own session past the timeout while it is
        # audibly playing. Observed live 2026-08-23: an 80-minute mix cast
        # to a Sonos with every tab closed was reaped 31 minutes in and its
        # speaker stopped — proven on the wire, our Stop at 00:27:50.133 UTC
        # and the device's FIN 840ms later. From the outside that is
        # indistinguishable from the unexplained drops in
        # docs/investigations/casting/mid-track-drop/symptom-and-ruled-out-theories.md,
        # which is how it went unnoticed.
        #
        # Whatever is still streaming is by definition not abandoned, so it
        # is not reaped at all.
        #
        # A paused cast is still_streaming as far as this flag goes (nothing
        # clears it on /pause, so a pause-time disconnect isn't mistaken for
        # a device drop — see core/stream_disconnect.py's
        # mark_disconnected_if_not_reconnected). It gets its own, far longer
        # grace instead of that same exemption: somebody may well come back
        # to it, but "may well" runs out, and an unbounded exemption meant a
        # paused session was never reaped at all, however long ago anyone
        # last touched it.
        if session.state.is_streaming:
            idle_for = now - session.last_seen
            if not session.state.clock.is_paused or idle_for <= PAUSED_IDLE_TIMEOUT:
                logger.debug(
                    f"[reap] {session.session_id}: idle since {idle_for:.0f}s but still "
                    f"{'paused' if session.state.clock.is_paused else 'streaming'} — left alone"
                )
                continue
            logger.info(
                f"[reap] {session.session_id}: paused and untouched for "
                f"{idle_for / 60:.0f}min — releasing its device"
            )
        # Nothing is flowing any more (or a pause has outlasted its grace),
        # but the device may still be sitting on this session's stream — a
        # false-positive drop, or a queue that ended without the device
        # letting go. Stop it only if it really is
        # still ours: a reap is the one teardown nobody asked for, and the
        # speaker is shared far more widely than this process can see.
        # Observed live 2026-08-22: a session whose cast had ended hours
        # earlier was reaped and stopped its old speaker, which by then a
        # *different* Beacon instance on the same host was streaming to —
        # that instance saw a device drop with no cause of its own.
        if session.state.active_delivery and await _device_is_still_ours(session):
            try:
                await session.state.active_delivery.stop()
            except Exception as e:
                logger.debug(f"[reap] {session.session_id}: stopping device failed: {e}")
        await session.visualizer.shutdown()
        session.stop_radio_metadata_watch()
        await session.stop_radio_relay()
        session.stop_mix()
        local_mixes.stop_session(session.session_id)
        await claims.release_all_for_session(session.session_id)
        await registry.remove(session.session_id)
        reaped.append(session.session_id)
    return reaped


async def reap_stale_sessions() -> None:
    """Background task (see main.py's lifespan): calls reap_once() every
    SESSION_REAP_INTERVAL, forever."""
    while True:
        await asyncio.sleep(SESSION_REAP_INTERVAL)
        await reap_once()
