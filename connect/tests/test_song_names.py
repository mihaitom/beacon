"""Tests for core/song_names.py: whether two credits name the same artist."""

import pytest

from core.song_names import is_by


@pytest.mark.parametrize(
    ("wanted", "artist"),
    [
        ("Queen", "Queen & David Bowie"),
        ("Queen & David Bowie", "Queen"),
        ("Jay-Z & Kanye West", "Kanye West, JAY Z"),
        ("Prince", "Prince and the Revolution"),
        ("Bowie, David", "David Bowie"),
        ("Gull", "The Piers feat. Gull"),
    ],
)
def test_an_artist_is_found_among_others(wanted, artist):
    assert is_by(wanted, artist)


@pytest.mark.parametrize(
    ("wanted", "artist"),
    [("Queen", "Queen Latifah"), ("Prince", "Prince Royce"), ("Air", "Air Supply"), ("", "Air")],
)
def test_a_name_within_another_is_somebody_else(wanted, artist):
    assert not is_by(wanted, artist)
    assert not is_by(artist, wanted)
