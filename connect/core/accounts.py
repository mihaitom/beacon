"""core/accounts.py - the folders of the media servers and their users.

    servers/<type>-<address>/server.json
    servers/<type>-<address>/users/<user>/settings.json
    servers/<type>-<address>/users/<user>/secrets.json

Beacon has no users of its own: an account is a name on a server somebody
signs in to, so its folder lies in that server's. A server an account has
linked is an entry in that account's secrets.json and has no folder here.

The folder names are readable and follow from the account alone: no index to
keep, and two accounts never share one, since everything a file system could
confuse is written as %XX. An account's secrets lie behind that name.
"""

import hashlib
import os
import re
import string
import unicodedata
from collections.abc import Iterator

from core.paths import data_dir
from core.store import Document

# Capitals as the media servers take them: Navidrome treats A and a as one
# name, but "ß" and "ss", or "Ö" and "ö", as two accounts. casefold() would
# put those into one folder, with each other's logins.
_LOWER = str.maketrans(string.ascii_uppercase, string.ascii_lowercase)

_SCHEME_RE = re.compile(r"^[a-z][a-z0-9+.-]*://", re.IGNORECASE)
_DEFAULT_PORT_RE = re.compile(r":(443|80)$")

# The folder of Beacon's own library, whichever port it listens on. Every
# other server's begins with its type and a hyphen.
_OWN_LIBRARY = "beacon"
# Where it listens unless told otherwise (start.sh). Without its music mounted
# nobody says where it is, and the folder has to be the same all the same.
_OWN_LIBRARY_ADDRESS = "127.0.0.1:7072"

_PLAIN = frozenset("-_@+ .")
# Windows keeps these names for devices, with any extension.
_RESERVED = re.compile(r"^(con|prn|aux|nul|com\d|lpt\d)(\.|$)")
# In bytes: file systems allow 255, and Windows 260 characters for the path.
_MAX_NAME = 100


def normalize_server_url(url: str) -> str:
    """The address without scheme, trailing slash, host case and a default
    port, so two ways of writing the same login are the same account.

    The scheme goes too: a server behind a reverse proxy commonly answers
    http:// with a redirect to https://, so a login typed without the "s"
    works as well. Observed live 2026-08-23: a phone signed in that way saw
    nothing of the cast its own account had started from the desktop, and
    could take the speaker away from it. The frontend adopts /config's
    resolved_url after a redirect, but a second session logging in over the
    other scheme would otherwise be a stranger, and the casting rules would
    not apply to it."""
    rest = _SCHEME_RE.sub("", url.strip())
    rest = rest.rstrip("/")
    slash = rest.find("/")
    authority = (rest if slash == -1 else rest[:slash]).lower()
    path = "" if slash == -1 else rest[slash:]
    return _DEFAULT_PORT_RE.sub("", authority) + path


def _escaped(char: str) -> str:
    return "".join(f"%{byte:02X}" for byte in char.encode("utf-8", "surrogatepass"))


def _is_plain(char: str) -> bool:
    """Letters and digits of any script, but nothing a file system could take
    for another: capitals, or a letter with a second spelling in Unicode."""
    if char in _PLAIN:
        return True
    return (
        char.isalnum() and char == char.casefold() and unicodedata.normalize("NFKC", char) == char
    )


def folder_name(text: str) -> str:
    """`text` as the name of a folder; different for every different text."""
    if not text:
        return "%"
    chars = [char if _is_plain(char) else _escaped(char) for char in text]
    # A leading dot hides the folder (and "." and ".." are taken), Windows
    # drops a dot or a space at the end.
    if text[0] in ". " or _RESERVED.match(text):
        chars[0] = _escaped(text[0])
    if text[-1] in ". ":
        chars[-1] = _escaped(text[-1])
    name = "".join(chars)
    if len(name.encode()) <= _MAX_NAME:
        return name
    # "%-" occurs in no name written out in full.
    start = name.encode()[:40].decode(errors="ignore")
    return f"{start}%-{hashlib.sha256(text.encode('utf-8', 'surrogatepass')).hexdigest()}"


def _servers_dir() -> str:
    return os.path.join(data_dir(), "servers")


def _server_dir(server_type: str, server_url: str) -> str:
    kind, address = server_type.lower(), normalize_server_url(server_url)
    own = normalize_server_url(os.getenv("BEACON_LIBRARY_URL", "")) or _OWN_LIBRARY_ADDRESS
    if kind == "subsonic" and address == own:
        return os.path.join(_servers_dir(), _OWN_LIBRARY)
    return os.path.join(_servers_dir(), folder_name(f"{kind}-{address}"))


def _user_dir(server_type: str, server_url: str, username: str) -> str:
    name = folder_name(username.translate(_LOWER))
    return os.path.join(_server_dir(server_type, server_url), "users", name)


def server(server_type: str, server_url: str) -> Document:
    return Document(os.path.join(_server_dir(server_type, server_url), "server.json"))


def settings(server_type: str, server_url: str, username: str) -> Document:
    return Document(os.path.join(_user_dir(server_type, server_url, username), "settings.json"))


def secrets(server_type: str, server_url: str, username: str) -> Document:
    path = os.path.join(_user_dir(server_type, server_url, username), "secrets.json")
    return Document(path, private=True)


def identity(server_type: str, server_url: str, username: str) -> dict:
    """Stored in each of an account's files: whose they are."""
    return {"server_type": server_type, "server_url": server_url, "username": username}


def _folders(path: str) -> list[str]:
    try:
        return sorted(entry.path for entry in os.scandir(path) if entry.is_dir())
    except OSError:
        return []


def _documents(server_dirs: list[str], name: str, private: bool) -> Iterator[Document]:
    for server_dir in server_dirs:
        for user_dir in _folders(os.path.join(server_dir, "users")):
            path = os.path.join(user_dir, name)
            if os.path.exists(path):
                yield Document(path, private=private)


def all_servers() -> Iterator[Document]:
    for server_dir in _folders(_servers_dir()):
        path = os.path.join(server_dir, "server.json")
        if os.path.exists(path):
            yield Document(path)


def all_settings() -> Iterator[Document]:
    return _documents(_folders(_servers_dir()), "settings.json", False)


def all_secrets() -> Iterator[Document]:
    return _documents(_folders(_servers_dir()), "secrets.json", True)


def secrets_on(server_type: str, server_url: str) -> Iterator[Document]:
    """Those of every account of one server."""
    return _documents([_server_dir(server_type, server_url)], "secrets.json", True)
