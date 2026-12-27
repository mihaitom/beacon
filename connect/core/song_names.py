"""core/song_names.py - whether two titles or two artists' names are the
same, however they are written."""

import re
from difflib import SequenceMatcher
from functools import lru_cache

from core import deezer

# From here on two titles are taken for the same.
SAME_TITLE = 0.75
FEATURING = re.compile(
    r"\s*(?:\((?:feat|ft|featuring)\b[^()]*\)|\[(?:feat|ft|featuring)\b[^\[\]]*\]"
    r"|\s(?:feat\.|ft\.|featuring)\s.*$)",
    re.IGNORECASE,
)
_PLAIN_VERSION = re.compile(r"\s*[(\[](?:album|original) version[)\]]", re.IGNORECASE)
# What a ripper names a track it knows nothing about.
NO_TITLE = re.compile(r"(?:audio ?track|track|titel|piste|spur|pista|traccia)? ?\d*", re.IGNORECASE)
# Another recording of the song, however alike the rest of the title is.
VERSION_WORDS = frozenset(
    [
        "live",
        "demo",
        "remix",
        "mix",
        "edit",
        "instrumental",
        "acoustic",
        "karaoke",
        "unplugged",
        "reprise",
        "dub",
        "extended",
    ]
)
_IN_BRACKETS = re.compile(r"\s*[(\[][^()\[\]]*[)\]]")
# What makes a longer title a version of the song, not another one.
_VERSIONS = VERSION_WORDS | {"version", "radio", "remaster", "remastered"}
_ROMAN = {"ii": "2", "iii": "3", "iv": "4", "v": "5", "vi": "6", "vii": "7", "viii": "8", "ix": "9"}


@lru_cache(maxsize=8192)
def title_key(title: str) -> tuple[str, frozenset, frozenset]:
    """(folded title, its version words, its numbers)."""
    bare = _PLAIN_VERSION.sub("", FEATURING.sub("", title[:300]))
    # plain() leaves nothing of a title that is all punctuation.
    text = deezer.plain(deezer.without_edition(bare)) or title[:300].strip().casefold()
    words = text.split()
    numbers = frozenset(_ROMAN.get(word, word.lstrip("0")) for word in words if _is_number(word))
    # "Part I" and "Part 1" are the same, and so is no number at all.
    return text, VERSION_WORDS.intersection(words), numbers - {"1", ""}


def _is_number(word: str) -> bool:
    return word in _ROMAN or (word.isascii() and word.isdigit())


def ratio_of(a: str, b: str) -> float:
    if a == b:
        return 1.0
    return SequenceMatcher(None, a, b, autojunk=False).ratio()


def similar(a: str, b: str) -> float:
    """0..1. "Song (Live)" and "Song", or "Part 1" and "Part 2", stay below
    what counts as the same title."""
    text_a, versions_a, numbers_a = title_key(a)
    text_b, versions_b, numbers_b = title_key(b)
    ratio = ratio_of(text_a, text_b)
    if versions_a != versions_b or numbers_a != numbers_b:
        return min(ratio, SAME_TITLE - 0.05)
    return ratio


# Where a title goes on to say which part or version of the song it is.
_ADDITION = re.compile(r"\s*[(\[:,/]|\s+-\s")


def _named_within(title: str, longer: str) -> bool:
    """Whether `longer` is the title with something added: "Song (Live)" is
    "Song", and "One More Time" is not "One"."""
    key, (whole, _, _) = title_key(title)[0], title_key(longer)
    if any(title_key(longer[: m.start()])[0] == key for m in _ADDITION.finditer(longer)):
        return True
    added = whole.removeprefix(f"{key} ")
    return added != whole and VERSION_WORDS.issuperset(added.split())


def same_artist(a: str, b: str) -> bool:
    """Spaces aside: similar() takes the 2 of "2 Eivissa" for a number that
    "2Eivissa" lacks."""
    joined = [title_key(name)[0].replace(" ", "") for name in (a, b)]
    return joined[0] == joined[1] or similar(a, b) >= SAME_TITLE


def same_title(a: str, b: str) -> bool:
    """Also "Song (Live)" and "Song", which MusicBrainz often files under one
    sound."""
    return (
        ratio_of(title_key(a)[0], title_key(b)[0]) >= SAME_TITLE
        or _named_within(a, b)
        or _named_within(b, a)
    )


# What stands between the names of a credit.
_BETWEEN = re.compile(
    r"\s*[,;/&+]\s*|\s+(?:and|und|y|et|e|x|with|vs\.?|feat\.?|ft\.?|featuring)\s+", re.IGNORECASE
)


def is_by(wanted: str, artist: str) -> bool:
    """Whether a song's artist is the one wanted, also together with others.
    Whole names count: "Queen" is not "Queen Latifah"."""
    if same_artist(wanted, artist):
        return True
    words = [sorted(deezer.plain(name).split()) for name in (wanted, artist)]
    if words[0] and words[0] == words[1]:
        return True  # "Bowie, David"
    one, other = ([n for n in _BETWEEN.split(name) if n.strip()] for name in (wanted, artist))
    return _all_among(one, other) or _all_among(other, one)


def _all_among(names: list[str], others: list[str]) -> bool:
    return bool(names) and all(any(same_artist(n, o) for o in others) for n in names)


def same_song(title: str, other: str) -> bool:
    """Whether the other title is the song's, or a version of it: "One More
    Time" is none of "One"."""
    if same_title(title, other):
        return True
    # What is in brackets is about the version, whatever it says.
    for one, two in ((title, other), (_bare(title), _bare(other))):
        song, key = title_key(one)[0], title_key(two)[0]
        if key == song:
            return True
        if key.startswith(f"{song} ") and not _VERSIONS.isdisjoint(key[len(song) :].split()):
            return True
    return False


def _bare(title: str) -> str:
    return _IN_BRACKETS.sub("", title).strip() or title
