"""core/account_settings.py — settings that follow the *person*, not the
device: language, personalized-recommendations opt-in, enabled lyrics
providers, autoplay batch size. Device-local settings (audio quality,
caches, the playback resume snapshot, ...) already live in the renderer's
own localStorage, namespaced per account there (services/accountKey.ts) so
different accounts sharing one device/browser don't leak into each other. These four are different:
the same person switching devices should see their own choice follow them,
which needs a server-side store connect didn't have before.

connect has no account-identity concept otherwise — require_token only
checks the instance-wide CONNECT_TOKEN. The (server_type, server_url,
username) triple below is not a credential, just a partition key: the
actual security boundary is still CONNECT_TOKEN, gating routes/
account_settings.py exactly like every other machine-to-machine endpoint
here.

One settings.json per account, in its folder (core/accounts.py).
"""

import logging

from core import accounts
from core.store import section

logger = logging.getLogger("connect.account_settings")

# What a paired desktop app and its server share (routes/device_link.py), and
# the only fields that public route accepts. A new setting goes here or into
# NOT_LINKED_FIELDS (tests/test_account_settings_linked.py).
LINKED_FIELDS = frozenset(
    {
        "locale",
        "recommendationsEnabled",
        "lyricsProviders",
        "castRadioDirectly",
        "listenbrainzUsername",
        "songColumns",
        "albumColumns",
        "artistColumns",
        "fanartEnabled",
        "transitions",
        "replayGain",
        "speakerEqualizers",
        "speakerFormats",
        "equalizerPresets",
        "customThemes",
        "milkdrop",
        "libraryFolders",
        "partyLibraryFolders",
    }
)

# What each keeps for itself: releaseNotesSeen names an app version, and the
# two run different ones; the tools tidyStepsAway is about are not in the
# desktop app.
NOT_LINKED_FIELDS = frozenset({"releaseNotesSeen", "tidyStepsAway"})


# Settings of features Beacon no longer has: forget_retired() takes them away.
RETIRED_FIELDS = ("lastfmUsername",)


def forget_retired() -> None:
    """Drops retired settings from every account. Writes only where there
    was one, and leaves a damaged file as it is."""

    def drop(data: dict) -> None:
        settings = data.get("settings")
        if isinstance(settings, dict):
            for field in RETIRED_FIELDS:
                settings.pop(field, None)

    for document in accounts.all_settings():
        document.update(drop, keep_damaged=True)


def load_all() -> list[dict]:
    """Every account's settings, for a question about the installation."""
    return [section(document.read(), "settings") for document in accounts.all_settings()]


def identities() -> list[tuple[str, str, str]]:
    """Who has settings here: (server type, address, user name), as the
    device that saved them last spelled it."""
    found = []
    for document in accounts.all_settings():
        who = section(document.read(), "identity")
        parts = tuple(who.get(k) for k in ("server_type", "server_url", "username"))
        if all(isinstance(part, str) for part in parts):
            found.append(parts)
    return found


def load(server_type: str, server_url: str, username: str) -> dict:
    """Whatever's been synced for this account so far — `{}` for an account
    that has never pushed anything (not an error; the caller's own local
    value is what a phone/desktop that's never synced should keep using)."""
    return section(accounts.settings(server_type, server_url, username).read(), "settings")


def save(server_type: str, server_url: str, username: str, patch: dict) -> dict:
    """Merges `patch` into whatever's already stored for this account (a
    POST that only names one changed field must not clobber the others —
    same reasoning as the renderer's own setters, which each only touch
    their own key) and returns the merged settings. Raises OSError when they
    cannot be stored: the app would otherwise take them for synced and never
    send them again."""
    changed: list[str] = []

    def merge(data: dict) -> None:
        settings = section(data, "settings")
        changed.extend(k for k, v in patch.items() if k not in settings or settings[k] != v)
        if not changed and "settings" in data:
            # A paired desktop mirrors the server's settings on every read
            # (routes/account_settings.py), nearly always unchanged: no
            # write, and no line in the log for it.
            return
        # Also for the log's anonymizer (core/log_names.py), which takes its
        # account names and server hosts from here.
        data["identity"] = accounts.identity(server_type, server_url, username)
        data["settings"] = {**settings, **patch}

    stored = accounts.settings(server_type, server_url, username).update(merge, must_save=True)
    if changed:
        logger.info(f"[account-settings] Saved for {server_type}:{username}: {changed}")
    return section(stored, "settings")
