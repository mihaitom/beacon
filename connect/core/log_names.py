"""The names connect knows that a log should not give away: the speakers it
found, the accounts that signed in or synced settings, and the media
servers' hosts. The log view replaces them with stand-ins before the log
is shared (src/renderer/src/services/logAnonymizer.ts); addresses in
general it finds by their shape, so only names need a list.

Speakers come from the last scan and from what is kept about them - the
settings made for one, a pairing - so one that is off, or not found yet
right after a start, is on the list too. A speaker never set up for
anything and not on the network now is not: the view's note to look the
log over stays.
"""

from urllib.parse import urlsplit

from core import account_settings, linked_servers
from core.session import registry
from core.state import ctx
from delivery import credentials

#: Shorter than this, a name is too likely a word of the log itself.
_MIN_LENGTH = 2

#: Account settings kept per speaker, keyed "type:name".
_PER_SPEAKER = ("speakerEqualizers", "speakerFormats")


def _host(url: str) -> str:
    try:
        return urlsplit(url if "://" in url else f"//{url}").hostname or ""
    except ValueError:
        return ""


def known_names() -> dict[str, list[str]]:
    speakers = {d.get("name", "") for found in ctx.discovered.values() for d in found}
    accounts: set[str] = set()
    hosts: set[str] = set()

    for session in registry.all():
        accounts |= {session.display_name, session.account_username}
        hosts.add(_host(session.account_server_url))
        if session.settings_identity:
            _, url, username = session.settings_identity
            accounts.add(username)
            hosts.add(_host(url))

    for stored in account_settings.load_all().values():
        identity = stored.get("identity") or {}
        accounts.add(str(identity.get("username", "")))
        hosts.add(_host(str(identity.get("server_url", ""))))
        for field in _PER_SPEAKER:
            per_speaker = stored.get(field)
            if isinstance(per_speaker, dict):
                speakers |= {key.partition(":")[2] for key in per_speaker}

    speakers |= set(credentials.list_paired())

    for servers in linked_servers.stored_all().values():
        for server in servers:
            accounts.add(str(server.get("username", "")))
            hosts.add(_host(str(server.get("url", ""))))

    def keep(names: set[str]) -> list[str]:
        return sorted(n for n in names if len(n.strip()) >= _MIN_LENGTH)

    # A loopback host is no one's: left as it is, like its address.
    hosts -= {"localhost"}
    return {"speakers": keep(speakers), "accounts": keep(accounts), "hosts": keep(hosts)}
