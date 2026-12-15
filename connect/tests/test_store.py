"""core/store.py and core/accounts.py: how a file is written, and whose
folder it lies in."""

import os
import threading
import unicodedata

import pytest

from core import accounts, store
from core.accounts import folder_name
from core.store import Document, installation


@pytest.fixture
def document(tmp_path):
    return Document(str(tmp_path / "folder" / "a.json"), private=True)


def _damage(document, content="{not json"):
    os.makedirs(os.path.dirname(document.path), exist_ok=True)
    with open(document.path, "w") as f:
        f.write(content)


def _content(path):
    with open(path) as f:
        return f.read()


def test_a_document_is_for_its_owner_alone_when_private(document):
    document.update(lambda data: data.update(a=1))
    assert document.read() == {"a": 1}
    assert os.name == "nt" or os.stat(document.path).st_mode & 0o077 == 0


def test_an_interrupted_write_leaves_the_file_as_it_was(document, monkeypatch):
    document.update(lambda data: data.update(a=1))

    def full(*args, **kwargs):
        raise OSError("No space left on device")

    monkeypatch.setattr(store.json, "dump", full)
    assert document.update(lambda data: data.update(a=2)) == {"a": 1}
    with pytest.raises(OSError):
        document.update(lambda data: data.update(a=2), must_save=True)
    assert document.read() == {"a": 1}
    assert os.listdir(os.path.dirname(document.path)) == ["a.json"]


def test_nothing_is_written_for_no_change(document, monkeypatch):
    document.update(lambda data: data.update(a={"b": 1}))
    monkeypatch.setattr(Document, "replace", lambda *a: pytest.fail("written"))
    document.update(lambda data: data["a"].update(b=1))


@pytest.mark.parametrize("content", ["{not json", "[1, 2]"])
def test_a_damaged_file_is_kept_aside(document, content):
    _damage(document, content)
    assert document.read() == {}
    document.update(lambda data: data.update(noted=1), keep_damaged=True)
    assert _content(document.path) == content

    document.update(lambda data: data.update(a=1))
    assert document.read() == {"a": 1}
    assert _content(f"{document.path}.corrupt") == content


def test_a_damaged_file_that_will_not_move_is_replaced(document, monkeypatch):
    _damage(document)
    real_replace = os.replace

    def refuse(src, dst):
        if str(dst).endswith(".corrupt"):
            raise PermissionError("read-only directory")
        real_replace(src, dst)

    monkeypatch.setattr(store.os, "replace", refuse)
    document.update(lambda data: data.update(a=1))
    assert document.read() == {"a": 1}


def test_a_file_that_cannot_be_read_just_now_is_not_written_over(document, monkeypatch):
    document.update(lambda data: data.update(rules=1))

    def busy(self):
        raise PermissionError("in use")

    with monkeypatch.context() as m:
        m.setattr(Document, "_parse", busy)
        assert document.update(lambda data: data.update(a=1)) == {}
        with pytest.raises(OSError):
            document.update(lambda data: data.update(a=1), must_save=True)
    assert document.read() == {"rules": 1}


def test_modules_sharing_a_file_do_not_undo_each_other():
    barrier = threading.Barrier(20)

    def write(i):
        barrier.wait()
        installation().update(lambda data: data.update({str(i): i}))

    threads = [threading.Thread(target=write, args=(i,)) for i in range(20)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    assert len(installation().read()) == 20


# ── folders ──────────────────────────────────────────────────────────────────


def test_ordinary_names_stay_readable():
    assert folder_name("thomas") == "thomas"
    assert folder_name("thomas@example.com") == "thomas@example.com"
    assert folder_name("jörg müller") == "jörg müller"
    path = accounts.settings("subsonic", "https://Music.Example.com/", "Thomas").path
    assert path.endswith(
        os.path.join("servers", "subsonic-music.example.com", "users", "thomas", "settings.json")
    )


# Names somebody could choose to land in another account's folder, or that a
# file system takes for another.
TRICKY = [
    "",
    "%",
    "a",
    "a.",
    "a ",
    ".a",
    "..",
    ".",
    "a/b",
    "a\\b",
    "a%2Fb",
    "a:b",
    "con",
    "%63on",
    "con.txt",
    "ö",
    "ö",
    "Å",
    "å",
    "\uf900",
    "\u8c48",
    "a\0",
    "\ud800",
    "x" * 300,
    "x" * 301,
]


def test_no_two_names_share_a_folder():
    names = [folder_name(name) for name in TRICKY]
    # As a file system that ignores case and Unicode's spellings sees them.
    seen = {unicodedata.normalize("NFC", name.casefold()) for name in names}
    assert len(seen) == len(TRICKY)
    for name in names:
        assert not set(name) & set('/\\:*?"<>|\0')
        assert name[0] not in ". " and name[-1] not in ". "
        assert len(name.encode()) < 150


@pytest.mark.parametrize("name", ["con", "nul.txt", "com1", "lpt9.a.b"])
def test_windows_device_names_are_no_folders(name):
    assert folder_name(name) == f"%{ord(name[0]):02X}{name[1:]}"
    assert folder_name(f"{name[:3]}tact") == f"{name[:3]}tact"


def _folder_of(name):
    return os.path.dirname(accounts.secrets("subsonic", "https://nav", name).path)


@pytest.mark.parametrize(
    "a, b",
    [("ß", "ss"), ("\u212a", "k"), ("\ufb01", "fi"), (" alice ", "alice"), ("Ö", "ö"), ("ẞ", "ß")],
)
def test_two_accounts_of_a_server_never_share_a_folder(a, b):
    assert _folder_of(a).casefold() != _folder_of(b).casefold()


def test_capitals_make_no_other_account():
    assert _folder_of("Alice") == _folder_of("alice")


@pytest.mark.skipif(os.name == "nt", reason="Windows has no such rights")
def test_a_file_left_by_a_crash_does_not_lend_its_rights(document):
    _damage(document, "{}")
    with open(f"{document.path}.tmp", "w") as f:
        f.write("half")
    os.chmod(f"{document.path}.tmp", 0o666)
    document.update(lambda data: data.update(a=1))
    assert os.stat(document.path).st_mode & 0o077 == 0


def test_a_user_cannot_leave_the_servers_folder(tmp_path):
    path = accounts.secrets("subsonic", "https://../../x", "../../alice").path
    assert os.path.normpath(path) == path
    assert path.startswith(str(tmp_path / "data" / "servers"))


def test_the_own_library_keeps_its_folder_whatever_its_port(monkeypatch):
    at_default = accounts.server("subsonic", "http://127.0.0.1:7072").path
    assert os.path.basename(os.path.dirname(at_default)) == "beacon"
    monkeypatch.setenv("BEACON_LIBRARY_URL", "http://127.0.0.1:8123")
    assert accounts.server("subsonic", "http://127.0.0.1:8123").path == at_default
    assert accounts.server("subsonic", "http://127.0.0.1:7072").path != at_default
    assert accounts.server("jellyfin", "http://127.0.0.1:8123").path != at_default


def test_only_one_servers_secrets_are_looked_through():
    for url in ("https://a", "https://b"):
        accounts.secrets("subsonic", url, "alice").replace({"url": url})
    found = [d.read()["url"] for d in accounts.secrets_on("subsonic", "https://a")]
    assert found == ["https://a"]
    assert len(list(accounts.all_secrets())) == 2
