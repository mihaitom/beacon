"""media/server_ids.py - which media server an id belongs to.

Two servers can both have an album `42`. An id of a linked server
(core/linked_servers.py) is therefore `srv:<key>:<id>` everywhere outside
the code that talks to that server; the main server's ids stay as they are.
"""

import re

_PREFIXED = re.compile(r"srv:([0-9a-z]{4,32}):(.+)", re.DOTALL)

#: Stands in for a folder id where a server does not list its libraries.
WHOLE_SERVER = "*"


def split(item_id) -> tuple[str, str]:
    """(server key, the server's own id); the key is "" for the main server."""
    match = _PREFIXED.fullmatch(item_id) if isinstance(item_id, str) else None
    return (match[1], match[2]) if match else ("", item_id)


def join(key: str, item_id) -> str:
    return f"srv:{key}:{item_id}" if key else str(item_id)


def server_of(item_id) -> str:
    return split(item_id)[0]
