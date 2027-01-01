"""core/move_in_beacon.py - what Beacon itself keeps of an account, taken
along when that account moves into Beacon's own library.

core/move_in.py reads what the old server holds. The play history, lyrics
timing, uploaded Milkdrop presets, settings and casting rules are connect's
own, filed under server type, address and user name. Here they are copied
from the old server's account to the library's: the old account keeps all of
it, so going back stays possible, and moving again adds only what is new.

A play history is a dated record of what somebody listened to, so it is only
taken where the old server itself says whose login the linked one is. The
name typed when linking is not enough.

Not taken: device keys (a paired device holds a login for the old server)
and the choice of libraries, which names folders of the old server.
"""

import asyncio
import logging
from dataclasses import dataclass, field
from typing import NamedTuple

from core import (
    account_settings,
    cast_permissions,
    lyrics_offsets,
    lyrics_sheets,
    milkdrop_presets,
    play_history,
    server_link,
)
from core.cast_permissions import normalize_server_url
from core.device_keys import settings_identity_of
from core.lyrics_offsets import Correction, same_sheet
from core.play_history import Account
from core.session import SessionState, session_account
from media import resolve_account, server_ids, server_type_name

logger = logging.getLogger("connect.move_in")

Identity = tuple[str, str, str]


@dataclass
class Held:
    """What Beacon keeps for the account on the old server."""

    key: str
    #: Who asked. Nobody else gets it, should the session have changed hands
    #: between the check and its confirmation.
    owner: Account | None = None
    accounts: list[Account] = field(default_factory=list)
    identities: list[Identity] = field(default_factory=list)
    #: (server type, address) whose casting rules may come along.
    cast_rules: tuple[str, str] | None = None
    #: The old server's ids of the songs its history and timings name.
    songs: set[str] = field(default_factory=set)
    plays: int = 0
    lyrics: int = 0
    settings: int = 0
    presets: int = 0
    #: Whether the old server said whose login it is. Without, nothing of
    #: Beacon's own is looked for.
    confirmed: bool = False

    def report(self) -> dict:
        return {
            # Whether Beacon has a history there at all: no new plays can
            # also mean that they all came before.
            "history": bool(self.accounts),
            "confirmed": self.confirmed,
            "plays": self.plays,
            "lyrics": self.lyrics,
            "settings": self.settings,
            "presets": self.presets,
            "castRules": self.cast_rules is not None,
        }


async def _confirmed(linked) -> tuple[str, set[str]]:
    """The name the old server gives for this login, "" when it does not
    say, and the addresses its accounts may be filed under."""
    addresses = {linked.base_url}
    kind = server_type_name(linked)
    hint = ""
    if kind == "subsonic":
        # An administrator may ask getUser about anybody: only the name the
        # login itself carries is the account's own.
        hint = linked.username
        if not hint:
            return "", addresses
    who = await resolve_account(linked, hint)
    name = who.username if who.verified else ""
    if hint and name.casefold() != hint.casefold():
        return "", addresses
    if kind == "plex" and who.server_id:
        # A server token does not name its account; the login at plex.tv did.
        addresses.add(who.server_id)
        name = await asyncio.to_thread(
            cast_permissions.known_plex_account, linked.token, who.server_id
        )
    return name, addresses


def _find(session: SessionState, key: str, kind: str, name: str, addresses: set[str]) -> Held:
    own = session_account(session)
    held = Held(key, own)
    if own is None:
        return held
    places = {normalize_server_url(address) for address in addresses}

    def same(identity: Identity) -> bool:
        server_type, url, username = identity
        return (
            server_type.lower() == kind
            and normalize_server_url(url) in places
            and username.casefold() == name.casefold()
        )

    held.accounts = [a for a in play_history.accounts() if a != own and same(a)]
    held.identities = [i for i in account_settings.identities() if same(i)]
    for account in held.accounts:
        held.songs |= play_history.song_ids(account)
        offsets = _corrected(account)
        held.lyrics += len(offsets)
        held.songs |= offsets | _picked(account)
    held.plays = play_history.count_to_adopt(own, held.accounts)
    held.presets = len(_new_presets(own, held.accounts))
    # Through the linked server, while signed in to the library.
    offsets = _through(key, _corrected(own))
    held.lyrics += len(offsets)
    held.songs |= offsets | _through(key, play_history.song_ids(own) | _picked(own))
    target = settings_identity_of(session)
    if target:
        held.settings = len(_missing_settings(held.identities, target))
    return held


def _new_offsets(own: Account, held: Held, song_ids: dict[str, str]) -> dict[str, Correction]:
    """The lyrics timing by the library's song. One the account corrected in
    the library itself stays, and so does a match picked there, which takes no
    timing made for another."""
    have = set(lyrics_offsets.load(own))
    sheets = lyrics_sheets.load(own)
    offsets: dict[str, Correction] = {}
    for account in (own, *held.accounts):
        for ref, correction in lyrics_offsets.corrections(account).items():
            server, plain = server_ids.split(ref)
            if server not in ("", held.key):
                continue
            # Plain on the old account, named by server on the library's.
            if (account == own) != (server == held.key):
                continue
            song = song_ids.get(plain)
            if not song or song in have:
                continue
            if correction.seconds:
                pick = sheets.get(song)
                made_for = correction.sheet
                if pick and pick["picked"] and made_for and not same_sheet(pick, made_for):
                    continue
                offsets.setdefault(song, correction)
            elif account == own:
                # Put back through the linked server: newer than what the
                # old account still has.
                have.add(song)
    return offsets


def _new_sheets(own: Account, held: Held, song_ids: dict[str, str]) -> dict[str, dict]:
    """The lyrics sheets by the library's song, for the timing above to fit.
    One the account already has in the library stays."""
    have = set(lyrics_sheets.load(own))
    sheets: dict[str, dict] = {}
    for account in (own, *held.accounts):
        for ref, sheet in lyrics_sheets.load(account).items():
            server, plain = server_ids.split(ref)
            # As in _new_offsets().
            if server not in ("", held.key) or (account == own) != (server == held.key):
                continue
            song = song_ids.get(plain)
            if song and song not in have:
                sheets.setdefault(song, sheet)
    return sheets


async def matched(held: Held, song_ids: dict[str, str]) -> None:
    """Counts again once the library has said which songs it has: a timing
    taken by an earlier move is not new."""
    if held.owner is None or not held.lyrics:
        return
    try:
        offsets = await asyncio.to_thread(_new_offsets, held.owner, held, song_ids)
        held.lyrics = len(offsets)
    except Exception as e:
        logger.warning(f"[move-in] {held.key}: lyrics timing not counted: {e!r}")


def _corrected(account: Account) -> set[str]:
    """The songs whose lyrics the account moved; zero is one put back."""
    return {song for song, seconds in lyrics_offsets.load(account).items() if seconds}


def _picked(account: Account) -> set[str]:
    return {song for song, sheet in lyrics_sheets.load(account).items() if sheet["picked"]}


def _through(key: str, songs: set[str]) -> set[str]:
    return {ref for server, ref in map(server_ids.split, songs) if server == key}


async def find(session: SessionState, linked, key: str) -> Held:
    """What there is to take. Never raises: the marks move without it."""
    try:
        name, addresses = await _confirmed(linked)
        if not name:
            logger.info(f"[move-in] {key} does not say whose login it is: Beacon's own data stays")
            return Held(key)
        kind = server_type_name(linked)
        held = await asyncio.to_thread(_find, session, key, kind, name, addresses)
        held.confirmed = True
        held.cast_rules = await asyncio.to_thread(_rules_to_take, session, linked, kind, addresses)
        return held
    except Exception as e:
        logger.warning(f"[move-in] {key}: Beacon's own data not looked up: {e!r}")
        return Held(key)


# ── settings ─────────────────────────────────────────────────────────────────

_LEFT = frozenset({"libraryFolders", "partyLibraryFolders", "releaseNotesSeen"})
# Collections, joined entry by entry: what names one in each.
_PER_SPEAKER = ("speakerEqualizers", "speakerFormats")
_NAMED = {"customThemes": "id", "equalizerPresets": "name"}


def _joined(name: str, have, old):
    """A collection with what only the old account had added."""
    if name in _PER_SPEAKER and isinstance(have, dict) and isinstance(old, dict):
        return {**old, **have}
    if name in _NAMED and isinstance(have, list) and isinstance(old, list):
        by = _NAMED[name]
        known = {entry.get(by) for entry in have if isinstance(entry, dict)}
        return have + [e for e in old if isinstance(e, dict) and e.get(by) not in known]
    return have


def _missing_settings(identities: list[Identity], target: Identity) -> dict:
    """What the account has not set in the library itself: a choice made
    there since is the newer one."""
    have = account_settings.load(*target)
    new = dict(have)
    for identity in identities:
        for name, value in account_settings.load(*identity).items():
            if name in _LEFT:
                continue
            new[name] = _joined(name, new[name], value) if name in new else value
    return {name: value for name, value in new.items() if name not in have or have[name] != value}


# ── casting rules ────────────────────────────────────────────────────────────


def _rules_to_take(
    session: SessionState, linked, kind: str, addresses: set[str]
) -> tuple[str, str] | None:
    """They are everyone's, so only from and to a server the account
    administers, and never over rules the library already has."""
    server = getattr(linked, "link", None)
    if not session.account_is_admin or not getattr(server, "is_admin", False):
        return None
    if cast_permissions.is_restricted(session.account_server_type, session.account_server_url):
        return None
    # A Plex login files its rules under the server's id, not an address.
    for address in sorted(addresses, key=lambda a: (not a.startswith("plex://"), a)):
        if cast_permissions.is_restricted(kind, address):
            return (kind, address)
    return None


def _take_rules(session: SessionState, source: tuple[str, str]) -> bool:
    """False when there are none to take any more, or the library got its
    own: both may have changed since the check."""
    target = (session.account_server_type, session.account_server_url)
    policy = cast_permissions.policy(*source)
    if policy is None or cast_permissions.is_restricted(*target):
        return False
    mode, default_allow = policy
    outside_mode, outside_accounts = cast_permissions.outside_policy(*source)
    cast_permissions.set_policy(
        *target,
        cast_permissions.allowed_accounts(*source),
        mode,
        default_allow,
        outside_mode,
        outside_accounts,
        cast_permissions.home_networks(*source),
    )
    return True


def _new_presets(own: Account, sources: list[Account]) -> dict[str, tuple[Account, int]]:
    """The presets to bring, each with who has its newest version and that
    version's stamp. A deletion on the old server stays there: moving in only
    adds. No more than the account has room for."""
    here = {entry["id"]: entry["updated_at"] for entry in milkdrop_presets.index(own)}
    newest: dict[str, tuple[Account, int]] = {}
    for account in sources:
        for entry in milkdrop_presets.index(account):
            preset, stamp = entry["id"], entry["updated_at"]
            known = newest[preset][1] if preset in newest else here.get(preset, 0)
            if not entry["deleted"] and stamp > known:
                newest[preset] = (account, stamp)
    room = max(milkdrop_presets.MAX_PER_ACCOUNT - len(here), 0)
    left_out = [preset for preset in newest if preset not in here][room:]
    for preset in left_out:
        del newest[preset]
    return newest


def _take_presets(own: Account, sources: list[Account]) -> int:
    """How many came."""
    count = 0
    new = _new_presets(own, sources)
    for account in sources:
        ids = [preset for preset, (owner, _) in new.items() if owner == account]
        # SQLite takes so many values in one query.
        for start in range(0, len(ids), 500):
            rows = milkdrop_presets.rows(account, ids[start : start + 500])
            taken = milkdrop_presets.merge(own, [row for row in rows if row["preset"] is not None])
            count += len(taken)
            if taken:
                server_link.note_milkdrop_presets(own, {i: new[i][1] for i in taken})
    return count


# ── taking it ────────────────────────────────────────────────────────────────


class Choice(NamedTuple):
    """What of it the account wants."""

    plays: bool = True
    #: The settings, and with them lyrics timing and presets.
    settings: bool = True
    cast_rules: bool = True


def _take(
    session: SessionState, held: Held, song_ids: dict[str, str], here: dict, want: Choice
) -> dict:
    own = session_account(session)
    if own is None or own != held.owner:
        return Held(held.key).report()
    report = {
        **Held(held.key).report(),
        "history": bool(held.accounts),
        "confirmed": held.confirmed,
    }
    songs = {}
    for ref, song_id in song_ids.items():
        song = {"song_id": song_id, **here.get(song_id, {})}
        songs[ref] = songs[server_ids.join(held.key, ref)] = song

    if want.plays:
        report["plays"] = play_history.adopt(own, held.accounts, songs)
        seen = play_history.milestones(own)
        if held.accounts and seen:
            # The route there refuses any of these left out.
            server_link.note_milestones(own, {"plays": 0, "hours": 0, "streak": 0, **seen})
    if want.settings:
        _take_settings(session, own, held, song_ids, report)
    if want.cast_rules and held.cast_rules:
        report["castRules"] = _take_rules(session, held.cast_rules)
    if server_link.is_linked(own):
        server_link.wake()
    return report


def _take_settings(
    session: SessionState, own: Account, held: Held, song_ids: dict[str, str], report: dict
) -> None:
    offsets = _new_offsets(own, held, song_ids)
    if offsets:
        taken = lyrics_offsets.save(
            own,
            {song: correction.seconds for song, correction in offsets.items()},
            {song: correction.sheet for song, correction in offsets.items()},
        )
        server_link.note_lyrics_offsets(own, taken)
    report["lyrics"] = len(offsets)
    sheets = _new_sheets(own, held, song_ids)
    if sheets:
        lyrics_sheets.save(own, sheets)
        server_link.note_lyrics_sheets(own, sheets)

    report["presets"] = _take_presets(own, held.accounts)

    target = settings_identity_of(session)
    settings = _missing_settings(held.identities, target) if target else {}
    if settings:
        account_settings.save(*target, settings)
        server_link.note_settings_changed(target, settings)
    report["settings"] = len(settings)


async def take(
    session: SessionState,
    held: Held,
    song_ids: dict[str, str],
    here: dict,
    want: Choice = Choice(),
):
    """Copies what of it is wanted, `song_ids` being the old server's songs
    and what the library found them as, `here` those songs as it shows them.
    What came, or None when it failed: the marks have moved by then."""
    try:
        return await asyncio.to_thread(_take, session, held, song_ids, here, want)
    except Exception:
        logger.exception("[move-in] Beacon's own data not taken")
        return None
