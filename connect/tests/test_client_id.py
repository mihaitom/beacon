from core import client_id


def _restart():
    client_id.forget_cached_ids()


def test_id_stays_the_same_while_it_cannot_be_saved(monkeypatch, tmp_path):
    # Below a file there can be no folder, whoever asks.
    (tmp_path / "file").write_text("")
    monkeypatch.setenv("CONNECT_DATA_DIR", str(tmp_path / "file" / "data"))
    first = client_id.stable_id(client_id.JELLYFIN)
    assert len(first) == 32
    assert all(client_id.stable_id(client_id.JELLYFIN) == first for _ in range(5))


def test_id_survives_a_restart():
    first = client_id.stable_id(client_id.JELLYFIN)
    _restart()
    assert client_id.stable_id(client_id.JELLYFIN) == first


def test_jellyfin_and_plex_get_separate_ids():
    assert client_id.stable_id(client_id.JELLYFIN) != client_id.stable_id(client_id.PLEX)


def test_id_saved_next_to_the_code_is_carried_over(tmp_path):
    (tmp_path / "legacy").mkdir()
    (tmp_path / "legacy" / ".plex-client-id").write_text("old-id\n")

    assert client_id.stable_id(client_id.PLEX) == "old-id"
    assert client_id.stored_id(client_id.PLEX) == "old-id"


def test_saved_id_wins_over_the_old_location(tmp_path):
    saved = client_id.stable_id(client_id.PLEX)
    (tmp_path / "legacy").mkdir()
    (tmp_path / "legacy" / ".plex-client-id").write_text("old-id")
    _restart()

    assert client_id.stable_id(client_id.PLEX) == saved
