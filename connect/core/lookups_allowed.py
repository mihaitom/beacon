"""core/lookups_allowed.py - which outside services an account lets connect ask.

The app keeps to its own settings before it asks connect for anything. This is
for what connect looks up by itself: for a party while the host's window
sleeps, for an app of the account's own, and for where a DJ mix ends.
"""

import asyncio
from typing import TYPE_CHECKING

from core import account_settings
from lyrics import ACTIVE_SOURCES, LyricSource
from lyrics.lookup import first_sung_line

if TYPE_CHECKING:
    from core.mix_engine import MixItem, VocalsFn
    from core.session import SessionState

# (server type, address, user name), see SessionState.settings_identity.
Identity = tuple[str, str, str]


def _setting(identity: Identity | None, name: str):
    return account_settings.load(*identity).get(name) if identity else None


def lyric_sources(identity: Identity | None) -> list[LyricSource]:
    """The lyrics services chosen under Settings > Services; empty when all
    are switched off. All of them where nothing was chosen, or only what this
    version does not know, as the app reads it (stores/lyricsProviders.ts)."""
    chosen = _setting(identity, "lyricsProviders")
    if not isinstance(chosen, list):
        return list(ACTIVE_SOURCES)
    known = [source for source in ACTIVE_SOURCES if source.value in chosen]
    return known if known or not chosen else list(ACTIVE_SOURCES)


def fanart(identity: Identity | None) -> bool:
    return _setting(identity, "fanartEnabled") is not False


def vocals_fn(session: "SessionState") -> "VocalsFn":
    """first_sung_line() for this session's mixes. Reads the setting for each
    song, as a mix can run for hours."""

    async def ask(item: "MixItem") -> float | None:
        sources = await asyncio.to_thread(lyric_sources, session.settings_identity)
        return await first_sung_line(item, sources)

    return ask
